package notifications_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/notifications"
)

const testDBAdvisoryLockID int64 = 73910021

func openIntegrationPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := database.NewPool(ctx, config.DBConfig{
		URL:             dsn,
		MinConns:        0,
		MaxConns:        6,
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

func TestPostgresNotifications_PaginationIsolationAndEmailDebounce_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping notifications PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	adminPool := openIntegrationPool(t, adminDSN)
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

	roleSQLPath := filepath.Join("..", "..", "scripts", "setup_roles.sql")
	roleSQL, err := os.ReadFile(roleSQLPath)
	if err != nil {
		t.Fatalf("read setup_roles.sql: %v", err)
	}
	const appPass = "reqora_test_app_pass_2026"
	if _, err := adminPool.Exec(ctx, string(roleSQL)); err != nil {
		t.Fatalf("apply setup_roles.sql: %v", err)
	}
	if _, err := adminPool.Exec(ctx, "ALTER ROLE reqora_app WITH PASSWORD '"+appPass+"'"); err != nil {
		t.Fatalf("set reqora_app password: %v", err)
	}

	parsed, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPass)
	appPool := openIntegrationPool(t, parsed.String())

	repo, err := notifications.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("NewPostgresRepository failed: %v", err)
	}

	// Seed users and project via appPool (reqora_app has DML).
	ownerID := uuid.Must(uuid.NewV7())
	clientID := uuid.Must(uuid.NewV7())
	projectID := uuid.Must(uuid.NewV7())
	if _, err := appPool.Exec(ctx,
		`INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role, email_notifications_enabled)
		 VALUES ($1, 'sub-owner', 'owner@test.local', 'Owner One', 'https://example.com/o.png', 'owner', true),
		        ($2, 'sub-client', 'client@test.local', 'Client One', 'https://example.com/c.png', 'client', true)`,
		ownerID, clientID,
	); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	if _, err := appPool.Exec(ctx,
		`INSERT INTO projects (id, name, description, created_by) VALUES ($1, 'Inventory System', '', $2)`,
		projectID, ownerID,
	); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if _, err := appPool.Exec(ctx,
		`INSERT INTO project_members (id, project_id, user_id, role, added_by)
		 VALUES ($1, $2, $3, 'client', $4)`,
		uuid.Must(uuid.NewV7()), projectID, clientID, ownerID,
	); err != nil {
		t.Fatalf("seed project member: %v", err)
	}

	now := time.Now().UTC()
	entType := notifications.EntityProject
	var created []notifications.Notification
	for i := 0; i < 3; i++ {
		n, unread, err := repo.Create(ctx, notifications.CreateInput{
			RecipientID: clientID,
			ProjectID:   &projectID,
			ActorID:     &ownerID,
			Type:        notifications.TypeChatMessage,
			Title:       "New message in Inventory System",
			Body:        "Owner One: hello",
			EntityType:  &entType,
			EntityID:    &projectID,
		}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("Create %d failed: %v", i, err)
		}
		if unread != i+1 {
			t.Fatalf("expected unread=%d, got %d", i+1, unread)
		}
		created = append(created, n)
		time.Sleep(2 * time.Millisecond)
	}

	// Keyset pagination check.
	page1, err := repo.ListForRecipient(ctx, clientID, notifications.ListFilter{Limit: 2}, now)
	if err != nil || len(page1.Notifications) != 2 || !page1.HasMore || page1.NextCursor == nil {
		t.Fatalf("unexpected page1: %+v err=%v", page1, err)
	}
	page2, err := repo.ListForRecipient(ctx, clientID, notifications.ListFilter{Limit: 2, BeforeID: page1.NextCursor}, now)
	if err != nil || len(page2.Notifications) != 1 || page2.HasMore {
		t.Fatalf("unexpected page2: %+v err=%v", page2, err)
	}

	// Cross-user MarkRead must return ErrNotificationNotFound.
	if _, err := repo.MarkRead(ctx, ownerID, created[0].ID, now); !errors.Is(err, notifications.ErrNotificationNotFound) {
		t.Fatalf("expected ErrNotificationNotFound for cross-user MarkRead, got %v", err)
	}

	// Atomic 15-minute debounce check.
	scopeKey := "chat:" + projectID.String()
	claimed1, err := repo.ClaimEmailDebounce(ctx, clientID, scopeKey, 15*time.Minute, now)
	if err != nil || !claimed1 {
		t.Fatalf("expected first ClaimEmailDebounce=true, got %v err=%v", claimed1, err)
	}
	claimed2, err := repo.ClaimEmailDebounce(ctx, clientID, scopeKey, 15*time.Minute, now.Add(5*time.Minute))
	if err != nil || claimed2 {
		t.Fatalf("expected second ClaimEmailDebounce within 15m to return false, got %v err=%v", claimed2, err)
	}
	claimed3, err := repo.ClaimEmailDebounce(ctx, clientID, scopeKey, 15*time.Minute, now.Add(16*time.Minute))
	if err != nil || !claimed3 {
		t.Fatalf("expected third ClaimEmailDebounce after 15m to return true, got %v err=%v", claimed3, err)
	}

	// Verify ListOwners + security:<category> atomic debounce + security_alert row with NULL entity_type.
	owners, err := repo.ListOwners(ctx)
	if err != nil || len(owners) != 1 || owners[0].UserID != ownerID {
		t.Fatalf("expected 1 owner (%s), got %+v err=%v", ownerID, owners, err)
	}
	secClaim1, err := repo.ClaimEmailDebounce(ctx, ownerID, "security:auth_failures", 15*time.Minute, now)
	if err != nil || !secClaim1 {
		t.Fatalf("expected first security debounce claim=true, got %v err=%v", secClaim1, err)
	}
	secClaim2, err := repo.ClaimEmailDebounce(ctx, ownerID, "security:auth_failures", 15*time.Minute, now.Add(3*time.Minute))
	if err != nil || secClaim2 {
		t.Fatalf("expected second security debounce claim within 15m to return false, got %v err=%v", secClaim2, err)
	}
	secNotif, _, err := repo.Create(ctx, notifications.CreateInput{
		RecipientID: ownerID,
		Type:        notifications.TypeSecurityAlert,
		Title:       "Security alert: Repeated authentication failures",
		Body:        "10 events observed in the last 5m.",
	}, now)
	if err != nil || secNotif.Type != notifications.TypeSecurityAlert || secNotif.EntityType != nil {
		t.Fatalf("expected persisted security_alert with nil entity_type, got %+v err=%v", secNotif, err)
	}
}
