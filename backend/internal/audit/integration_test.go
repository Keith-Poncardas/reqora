package audit_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
)

func requireTestDatabaseURL(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping audit PostgreSQL integration tests")
	}
	return dsn
}

func openPool(t *testing.T, dsn string) *pgxpool.Pool {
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
		t.Fatalf("database.NewPool failed: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// testDBAdvisoryLockID matches internal/database's lock ID to serialize
// schema reset/migration tests across parallel Go test packages.
const testDBAdvisoryLockID int64 = 73910021

func TestPostgresAuditRepository_ReqoraAppAppendOnly(t *testing.T) {
	adminDSN := requireTestDatabaseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminPool := openPool(t, adminDSN)
	lockConn, err := adminPool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire advisory lock conn failed: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock($1)", testDBAdvisoryLockID); err != nil {
		lockConn.Release()
		t.Fatalf("pg_advisory_lock failed: %v", err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = lockConn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", testDBAdvisoryLockID)
		lockConn.Release()
	})

	if _, err := database.MigrateDownAll(ctx, adminDSN); err != nil {
		t.Fatalf("MigrateDownAll failed: %v", err)
	}
	if _, err := database.MigrateUp(ctx, adminDSN); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}

	scriptPath := filepath.Join("..", "..", "scripts", "setup_roles.sql")
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read setup_roles.sql failed: %v", err)
	}
	if _, err := adminPool.Exec(ctx, string(scriptBytes)); err != nil {
		t.Fatalf("apply setup_roles.sql failed: %v", err)
	}

	const appPassword = "reqora_audit_int_pass"
	if _, err := adminPool.Exec(ctx, "ALTER ROLE reqora_app WITH PASSWORD '"+appPassword+"'"); err != nil {
		t.Fatalf("alter reqora_app password failed: %v", err)
	}

	parsed, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL failed: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPassword)
	appPool := openPool(t, parsed.String())

	repo, err := audit.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("NewPostgresRepository failed: %v", err)
	}
	svc := audit.NewService(repo, nil)

	ip := netip.MustParseAddr("::ffff:203.0.113.77")
	longUA := strings.Repeat("é", audit.MaxUserAgentRunes+20)

	err = svc.Record(ctx, audit.Event{
		EventType:  audit.EventSecurityRateLimitExceeded,
		TargetType: "endpoint",
		IPAddress:  &ip,
		UserAgent:  longUA,
		Metadata: map[string]any{
			"policy":     "global_ip",
			"path":       "/api/healthz",
			"csrf_token": "should-never-be-stored",
			"dsn_hint":   "postgres://reqora_app:leakedpass@host/db?sslmode=require",
		},
	})
	if err != nil {
		t.Fatalf("svc.Record as reqora_app failed: %v", err)
	}

	var (
		rowID      uuid.UUID
		eventType  string
		ipText     string
		userAgent  string
		metadataJS []byte
	)
	err = appPool.QueryRow(ctx,
		`SELECT id, event_type, host(ip_address), user_agent, metadata
		   FROM audit_logs
		  WHERE event_type = $1
		  ORDER BY created_at DESC
		  LIMIT 1`,
		string(audit.EventSecurityRateLimitExceeded),
	).Scan(&rowID, &eventType, &ipText, &userAgent, &metadataJS)
	if err != nil {
		t.Fatalf("query inserted audit_logs row failed: %v", err)
	}

	if rowID.Version() != 7 {
		t.Fatalf("expected UUIDv7 audit row ID, got version %d", rowID.Version())
	}
	if ipText != "203.0.113.77" {
		t.Fatalf("expected normalized IPv4 203.0.113.77, got %q", ipText)
	}
	if len([]rune(userAgent)) != audit.MaxUserAgentRunes {
		t.Fatalf("expected user_agent truncated to %d runes, got %d", audit.MaxUserAgentRunes, len([]rune(userAgent)))
	}

	var meta map[string]any
	if err := json.Unmarshal(metadataJS, &meta); err != nil {
		t.Fatalf("unmarshal stored metadata failed: %v", err)
	}
	if meta["csrf_token"] != "[REDACTED]" {
		t.Fatalf("expected csrf_token redacted in DB, got %v", meta["csrf_token"])
	}
	if strings.Contains(string(metadataJS), "should-never-be-stored") || strings.Contains(string(metadataJS), "leakedpass") {
		t.Fatalf("stored audit metadata leaked secret: %s", string(metadataJS))
	}

	// Verify reqora_app remains blocked from mutating or deleting audit_logs.
	_, updErr := appPool.Exec(ctx, `UPDATE audit_logs SET event_type = 'tampered' WHERE id = $1`, rowID)
	assertInsufficientPrivilege(t, updErr, "UPDATE audit_logs")

	_, delErr := appPool.Exec(ctx, `DELETE FROM audit_logs WHERE id = $1`, rowID)
	assertInsufficientPrivilege(t, delErr, "DELETE audit_logs")

	// Seed an owner + project and additional audit events to verify reqora_app
	// SELECT keyset pagination and filtering with LEFT JOIN null resilience.
	ownerID := uuid.Must(uuid.NewV7())
	projectID := uuid.Must(uuid.NewV7())
	if _, err := appPool.Exec(ctx,
		`INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role)
		 VALUES ($1, 'sub-audit-owner', 'audit-owner@example.com', 'Audit Owner', 'https://example.com/a.png', 'owner')`,
		ownerID,
	); err != nil {
		t.Fatalf("seed owner user: %v", err)
	}
	if _, err := appPool.Exec(ctx,
		`INSERT INTO projects (id, name, description, created_by)
		 VALUES ($1, 'Audit Project', 'desc', $2)`,
		projectID, ownerID,
	); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	baseTime := time.Now().UTC().Add(-2 * time.Minute)
	time.Sleep(2 * time.Millisecond)
	if err := svc.Record(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  audit.EventProjectCreated,
		TargetType: "project",
		TargetID:   &projectID,
		CreatedAt:  baseTime,
	}); err != nil {
		t.Fatalf("record project.created: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := svc.Record(ctx, audit.Event{
		ActorID:   &ownerID,
		EventType: audit.EventAuthLoginFailure,
		CreatedAt: baseTime.Add(1 * time.Minute),
	}); err != nil {
		t.Fatalf("record auth.login_failure: %v", err)
	}

	// Keyset page 1 (limit=2) returns newest 2 entries with has_more=true.
	page1, err := svc.List(ctx, audit.ListFilter{Limit: 2})
	if err != nil {
		t.Fatalf("svc.List page1 failed: %v", err)
	}
	if len(page1.Entries) != 2 || !page1.HasMore || page1.NextCursor == nil {
		t.Fatalf("unexpected page1 result: %+v", page1)
	}
	if page1.Entries[0].EventType != audit.EventAuthLoginFailure {
		t.Fatalf("expected newest entry auth.login_failure, got %s", page1.Entries[0].EventType)
	}

	// Keyset page 2 (before=next_cursor) returns the remaining oldest entry with NULL actor/project.
	page2, err := svc.List(ctx, audit.ListFilter{Limit: 2, BeforeID: page1.NextCursor})
	if err != nil {
		t.Fatalf("svc.List page2 failed: %v", err)
	}
	if len(page2.Entries) != 1 || page2.HasMore || page2.Entries[0].ActorID != nil || page2.Entries[0].ProjectID != nil {
		t.Fatalf("unexpected page2 result: %+v", page2)
	}

	// Filtered query by project_id + actor_id + event_type + date range.
	fromTS := baseTime.Add(-10 * time.Second)
	toTS := baseTime.Add(10 * time.Second)
	filtered, err := svc.List(ctx, audit.ListFilter{
		EventType: string(audit.EventProjectCreated),
		ProjectID: &projectID,
		ActorID:   &ownerID,
		From:      &fromTS,
		To:        &toTS,
		Limit:     10,
	})
	if err != nil {
		t.Fatalf("svc.List filtered failed: %v", err)
	}
	if len(filtered.Entries) != 1 || filtered.Entries[0].ProjectName == nil || *filtered.Entries[0].ProjectName != "Audit Project" {
		t.Fatalf("unexpected filtered result: %+v", filtered)
	}
}

func assertInsufficientPrivilege(t *testing.T, err error, op string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected insufficient_privilege (42501) for %s, got nil", op)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected SQLSTATE 42501 for %s, got %v", op, err)
	}
}
