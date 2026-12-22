package database_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/id"
)

var expectedTables = []string{
	"users",
	"sessions",
	"ws_tickets",
	"projects",
	"project_invites",
	"project_access_requests",
	"project_members",
	"requests",
	"request_comments",
	"chat_messages",
	"chat_read_receipts",
	"notifications",
	"email_debounce_state",
	"audit_logs",
}

var expectedIndexes = []string{
	"idx_sessions_active_user",
	"idx_sessions_expires_at",
	"idx_ws_tickets_expires_at",
	"uq_project_invites_active_project",
	"uq_project_access_requests_pending",
	"idx_project_access_requests_pending_queue",
	"uq_project_members_active",
	"idx_project_members_active_user",
	"uq_requests_id_project_id",
	"idx_requests_board_active",
	"idx_requests_project_updated",
	"idx_requests_submitted_by_project",
	"idx_request_comments_active_thread",
	"idx_chat_messages_project_id_desc",
	"idx_chat_messages_sender_id",
	"idx_notifications_recipient_id_desc",
	"idx_notifications_recipient_unread",
	"idx_notifications_project_id",
	"idx_audit_logs_created_at_desc",
	"idx_audit_logs_project_created",
	"idx_audit_logs_event_created",
	"idx_audit_logs_actor_created",
}

func requireTestDatabaseURL(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration tests")
	}
	return dsn
}

func openTestPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, config.DBConfig{
		URL:             dsn,
		MinConns:        0,
		MaxConns:        4,
		MaxConnIdleTime: 2 * time.Minute,
		MaxConnLifetime: 30 * time.Minute,
		ConnectTimeout:  10 * time.Second,
		HealthTimeout:   3 * time.Second,
		QueryExecMode:   config.QueryExecModeCacheDescribe,
	})
	if err != nil {
		t.Fatalf("failed to connect to TEST_DATABASE_URL: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// testDBAdvisoryLockID serializes destructive schema reset/migration tests
// across Go test packages running concurrently against TEST_DATABASE_URL.
const testDBAdvisoryLockID int64 = 73910021

func resetAndMigrateUp(t *testing.T, dsn string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	lockPool := openTestPool(t, dsn)
	conn, err := lockPool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire advisory lock conn failed: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", testDBAdvisoryLockID); err != nil {
		conn.Release()
		t.Fatalf("pg_advisory_lock failed: %v", err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", testDBAdvisoryLockID)
		conn.Release()
	})

	if _, err := database.MigrateDownAll(ctx, dsn); err != nil {
		t.Fatalf("MigrateDownAll failed: %v", err)
	}
	if _, err := database.MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}
}

func assertPgCode(t *testing.T, err error, wantCode string, desc string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected PostgreSQL error %s (%s), got nil", wantCode, desc)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected *pgconn.PgError (%s), got %T: %v", desc, err, err)
	}
	if pgErr.Code != wantCode {
		t.Fatalf("expected SQLSTATE %s (%s), got %s (%s)", wantCode, desc, pgErr.Code, pgErr.Message)
	}
}

func mustV7(t *testing.T) string {
	t.Helper()
	u, err := id.NewV7()
	if err != nil {
		t.Fatalf("id.NewV7() failed: %v", err)
	}
	return u.String()
}

func TestMigrationsUpDownRoundTrip(t *testing.T) {
	dsn := requireTestDatabaseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Ensure clean up -> down -> up round-trip.
	resetAndMigrateUp(t, dsn)
	pool := openTestPool(t, dsn)

	for _, tbl := range expectedTables {
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, tbl).Scan(&exists)
		if err != nil {
			t.Fatalf("check table %s: %v", tbl, err)
		}
		if !exists {
			t.Fatalf("expected table %q to exist after MigrateUp", tbl)
		}
	}

	for _, idx := range expectedIndexes {
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)`, idx).Scan(&exists)
		if err != nil {
			t.Fatalf("check index %s: %v", idx, err)
		}
		if !exists {
			t.Fatalf("expected index %q to exist after MigrateUp", idx)
		}
	}

	if _, err := database.MigrateDownAll(ctx, dsn); err != nil {
		t.Fatalf("MigrateDownAll (second pass) failed: %v", err)
	}
	for _, tbl := range expectedTables {
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM information_schema.tables
				WHERE table_schema = 'public' AND table_name = $1
			)`, tbl).Scan(&exists)
		if err != nil {
			t.Fatalf("check table %s after down: %v", tbl, err)
		}
		if exists {
			t.Fatalf("table %q was not dropped by down migration", tbl)
		}
	}

	if _, err := database.MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp (re-apply) failed: %v", err)
	}
}

func TestRequestsSchemaInvariants(t *testing.T) {
	dsn := requireTestDatabaseURL(t)
	resetAndMigrateUp(t, dsn)
	pool := openTestPool(t, dsn)
	ctx := context.Background()

	// Verify hard invariant: zero priority, urgency, or severity columns exist on requests.
	var forbiddenCount int
	err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'public'
		  AND table_name = 'requests'
		  AND column_name IN ('priority', 'urgency', 'severity')
	`).Scan(&forbiddenCount)
	if err != nil {
		t.Fatalf("query requests columns: %v", err)
	}
	if forbiddenCount != 0 {
		t.Fatalf("requests table must NOT have priority/urgency/severity columns, found %d", forbiddenCount)
	}

	userID := mustV7(t)
	projectID := mustV7(t)

	_, err = pool.Exec(ctx, `
		INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role)
		VALUES ($1, 'sub-req-test', 'client@example.com', 'Client User', 'https://example.com/avatar.png', 'client')
	`, userID)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO projects (id, name, description, created_by)
		VALUES ($1, 'Inventory System', 'Client portal', $2)
	`, projectID, userID)
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}

	// 1. Declined status without decline_reason MUST fail (23514).
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status, decline_reason)
		VALUES ($1, $2, $3, 'Bad Decline', 'Missing reason', 'bug_report', 'declined', NULL)
	`, mustV7(t), projectID, userID)
	assertPgCode(t, err, "23514", "declined with NULL decline_reason")

	// 2. Declined status with whitespace-only decline_reason MUST fail (23514).
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status, decline_reason)
		VALUES ($1, $2, $3, 'Blank Decline', 'Whitespace reason', 'bug_report', 'declined', '   ')
	`, mustV7(t), projectID, userID)
	assertPgCode(t, err, "23514", "declined with blank decline_reason")

	// 3. Declined status with valid written explanation MUST succeed.
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status, decline_reason)
		VALUES ($1, $2, $3, 'Valid Decline', 'Details', 'feature_request', 'declined', 'Out of v1 scope.')
	`, mustV7(t), projectID, userID)
	if err != nil {
		t.Fatalf("valid declined request should succeed: %v", err)
	}

	// 4. Withdrawn timestamp when status != 'submitted' MUST fail (23514).
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status, withdrawn_at)
		VALUES ($1, $2, $3, 'Bad Withdraw', 'Already started', 'quick_fix', 'in_progress', now())
	`, mustV7(t), projectID, userID)
	assertPgCode(t, err, "23514", "withdrawn_at on non-submitted status")

	// 5. Withdrawn timestamp when status == 'submitted' MUST succeed.
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status, withdrawn_at)
		VALUES ($1, $2, $3, 'Valid Withdraw', 'Changed mind', 'quick_fix', 'submitted', now())
	`, mustV7(t), projectID, userID)
	if err != nil {
		t.Fatalf("valid submitted withdrawal should succeed: %v", err)
	}

	// 6. Non-http(s) reference_url MUST fail (23514).
	for _, badURL := range []string{"javascript:alert(1)", "ftp://files.example.com/a", "/relative/path"} {
		_, err = pool.Exec(ctx, `
			INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, reference_url)
			VALUES ($1, $2, $3, 'Bad URL', 'Details', 'improvement', $4)
		`, mustV7(t), projectID, userID, badURL)
		assertPgCode(t, err, "23514", "invalid reference_url "+badURL)
	}

	// 7. Valid https:// reference_url MUST succeed.
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, reference_url)
		VALUES ($1, $2, $3, 'Good URL', 'Details', 'improvement', 'https://example.com/docs/page')
	`, mustV7(t), projectID, userID)
	if err != nil {
		t.Fatalf("valid https reference_url should succeed: %v", err)
	}
}

func TestCrossProjectAndUniquenessConstraints(t *testing.T) {
	dsn := requireTestDatabaseURL(t)
	resetAndMigrateUp(t, dsn)
	pool := openTestPool(t, dsn)
	ctx := context.Background()

	userID := mustV7(t)
	projectA := mustV7(t)
	projectB := mustV7(t)
	reqA := mustV7(t)

	_, err := pool.Exec(ctx, `
		INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role)
		VALUES ($1, 'sub-iso', 'owner@example.com', 'Owner User', '', 'owner')
	`, userID)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO projects (id, name, created_by) VALUES ($1, 'Project A', $2)`, projectA, userID)
	if err != nil {
		t.Fatalf("insert project A: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO projects (id, name, created_by) VALUES ($1, 'Project B', $2)`, projectB, userID)
	if err != nil {
		t.Fatalf("insert project B: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO requests (id, project_id, submitted_by, title, description, request_type)
		VALUES ($1, $2, $3, 'Req A', 'Desc A', 'bug_report')
	`, reqA, projectA, userID)
	if err != nil {
		t.Fatalf("insert request A: %v", err)
	}

	// Composite FK: comment referencing reqA with projectB MUST fail (23503).
	_, err = pool.Exec(ctx, `
		INSERT INTO request_comments (id, request_id, project_id, author_id, body)
		VALUES ($1, $2, $3, $4, 'Cross-project attempt')
	`, mustV7(t), reqA, projectB, userID)
	assertPgCode(t, err, "23503", "cross-project request_comments composite FK")

	// Partial unique index: at most one active invite per project (23505).
	token1 := strings.Repeat("a", 43)
	token2 := strings.Repeat("b", 43)
	_, err = pool.Exec(ctx, `
		INSERT INTO project_invites (id, project_id, token, created_by)
		VALUES ($1, $2, $3, $4)
	`, mustV7(t), projectA, token1, userID)
	if err != nil {
		t.Fatalf("insert first active invite: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO project_invites (id, project_id, token, created_by)
		VALUES ($1, $2, $3, $4)
	`, mustV7(t), projectA, token2, userID)
	assertPgCode(t, err, "23505", "duplicate active project_invite")

	// Partial unique index: no duplicate active membership (23505).
	_, err = pool.Exec(ctx, `
		INSERT INTO project_members (id, project_id, user_id, role)
		VALUES ($1, $2, $3, 'client')
	`, mustV7(t), projectA, userID)
	if err != nil {
		t.Fatalf("insert first active member: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO project_members (id, project_id, user_id, role)
		VALUES ($1, $2, $3, 'client')
	`, mustV7(t), projectA, userID)
	assertPgCode(t, err, "23505", "duplicate active project_member")

	// Partial unique index: no duplicate pending access request (23505).
	_, err = pool.Exec(ctx, `
		INSERT INTO project_access_requests (id, project_id, user_id, status)
		VALUES ($1, $2, $3, 'pending')
	`, mustV7(t), projectB, userID)
	if err != nil {
		t.Fatalf("insert first pending access request: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO project_access_requests (id, project_id, user_id, status)
		VALUES ($1, $2, $3, 'pending')
	`, mustV7(t), projectB, userID)
	assertPgCode(t, err, "23505", "duplicate pending project_access_request")
}

func TestReqoraAppLeastPrivilege(t *testing.T) {
	dsn := requireTestDatabaseURL(t)
	resetAndMigrateUp(t, dsn)
	pool := openTestPool(t, dsn)
	ctx := context.Background()

	scriptPath := filepath.Join("..", "..", "scripts", "setup_roles.sql")
	sqlBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read setup_roles.sql: %v", err)
	}
	if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
		t.Fatalf("execute setup_roles.sql: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SET LOCAL ROLE reqora_app"); err != nil {
		t.Fatalf("SET LOCAL ROLE reqora_app failed (ensure TEST_DATABASE_URL uses DB owner/superuser): %v", err)
	}

	// INSERT and SELECT on audit_logs MUST succeed for reqora_app.
	auditID := mustV7(t)
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (id, event_type, metadata)
		VALUES ($1, 'auth.login_success', '{"provider":"google"}'::jsonb)
	`, auditID)
	if err != nil {
		t.Fatalf("reqora_app should be able to INSERT into audit_logs: %v", err)
	}

	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE id = $1`, auditID).Scan(&count); err != nil {
		t.Fatalf("reqora_app should be able to SELECT from audit_logs: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 audit_logs row, got %d", count)
	}

	// UPDATE, DELETE, TRUNCATE on audit_logs and DDL in public MUST fail with 42501.
	forbiddenStmts := []struct {
		name string
		sql  string
		args []any
	}{
		{
			name: "UPDATE audit_logs",
			sql:  `UPDATE audit_logs SET event_type = 'tampered' WHERE id = $1`,
			args: []any{auditID},
		},
		{
			name: "DELETE audit_logs",
			sql:  `DELETE FROM audit_logs WHERE id = $1`,
			args: []any{auditID},
		},
		{
			name: "TRUNCATE audit_logs",
			sql:  `TRUNCATE TABLE audit_logs`,
		},
		{
			name: "DDL CREATE TABLE in public",
			sql:  `CREATE TABLE reqora_forbidden_ddl (id int)`,
		},
	}

	for _, stmt := range forbiddenStmts {
		if _, err := tx.Exec(ctx, "SAVEPOINT sp_priv_check"); err != nil {
			t.Fatalf("savepoint failed: %v", err)
		}
		_, execErr := tx.Exec(ctx, stmt.sql, stmt.args...)
		assertPgCode(t, execErr, "42501", stmt.name)
		if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_priv_check"); err != nil {
			t.Fatalf("rollback to savepoint failed: %v", err)
		}
	}
}

func TestLiveHealthzEndpoint(t *testing.T) {
	dsn := requireTestDatabaseURL(t)
	pool := openTestPool(t, dsn)

	handler := httpserver.NewHandler(database.NewPoolPinger(pool), 3*time.Second, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected live /api/healthz 200 OK, got %d (%s)", rec.Code, rec.Body.String())
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode /api/healthz JSON: %v", err)
	}
	if payload["status"] != "ok" || payload["database"] != "ok" {
		t.Fatalf("unexpected /api/healthz payload: %v", payload)
	}
}
