package chat_test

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

	"reqora/backend/internal/chat"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/id"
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

func TestPostgresChat_PaginationEditDeleteAndMonotonicReadReceipts_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping chat PostgreSQL integration tests")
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
		t.Fatalf("parse admin DSN: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPass)
	appPool := openIntegrationPool(t, parsed.String())

	// Seed users, project, and active members using adminPool.
	ownerID, _ := id.NewV7()
	devID, _ := id.NewV7()
	clientID, _ := id.NewV7()
	projectID, _ := id.NewV7()

	for _, row := range []struct {
		uid   uuid.UUID
		sub   string
		email string
		name  string
		role  string
	}{
		{ownerID, "sub-owner", "owner@example.com", "Owner One", "owner"},
		{devID, "sub-dev", "dev@example.com", "Maya Dev", "developer"},
		{clientID, "sub-client", "client@example.com", "Alex Client", "client"},
	} {
		if _, err := adminPool.Exec(ctx,
			`INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role)
			 VALUES ($1, $2, $3, $4, 'https://example.com/a.png', $5)`,
			row.uid, row.sub, row.email, row.name, row.role,
		); err != nil {
			t.Fatalf("seed user %s: %v", row.role, err)
		}
	}

	if _, err := adminPool.Exec(ctx,
		`INSERT INTO projects (id, name, description, created_by) VALUES ($1, 'Inventory', '', $2)`,
		projectID, ownerID,
	); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	for _, m := range []struct {
		uid  uuid.UUID
		role string
	}{
		{devID, "developer"},
		{clientID, "client"},
	} {
		memID, _ := id.NewV7()
		if _, err := adminPool.Exec(ctx,
			`INSERT INTO project_members (id, project_id, user_id, role, added_by) VALUES ($1, $2, $3, $4, $5)`,
			memID, projectID, m.uid, m.role, ownerID,
		); err != nil {
			t.Fatalf("seed project member: %v", err)
		}
	}

	repo, err := chat.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("NewPostgresRepository: %v", err)
	}

	// Create 3 messages and verify latest-first + before + after pagination.
	var msgs []chat.ChatMessage
	for _, text := range []string{"Msg 1", "Msg 2", "Msg 3"} {
		m, _, err := repo.CreateMessage(ctx, projectID, clientID, text, time.Now().UTC())
		if err != nil {
			t.Fatalf("CreateMessage(%q): %v", text, err)
		}
		msgs = append(msgs, m)
		time.Sleep(2 * time.Millisecond)
	}

	latest, err := repo.ListMessages(ctx, chat.ListMessagesInput{ProjectID: projectID, Limit: 2})
	if err != nil {
		t.Fatalf("ListMessages latest: %v", err)
	}
	if len(latest.Messages) != 2 || latest.Messages[0].ID != msgs[1].ID || latest.Messages[1].ID != msgs[2].ID || !latest.HasMore {
		t.Fatalf("unexpected latest page: %+v", latest.Messages)
	}

	beforePage, err := repo.ListMessages(ctx, chat.ListMessagesInput{ProjectID: projectID, BeforeID: latest.NextCursor, Limit: 2})
	if err != nil {
		t.Fatalf("ListMessages before: %v", err)
	}
	if len(beforePage.Messages) != 1 || beforePage.Messages[0].ID != msgs[0].ID || beforePage.HasMore {
		t.Fatalf("unexpected before page: %+v", beforePage.Messages)
	}

	afterPage, err := repo.ListMessages(ctx, chat.ListMessagesInput{ProjectID: projectID, AfterID: &msgs[0].ID, Limit: 2})
	if err != nil {
		t.Fatalf("ListMessages after: %v", err)
	}
	if len(afterPage.Messages) != 2 || afterPage.Messages[0].ID != msgs[1].ID || afterPage.Messages[1].ID != msgs[2].ID {
		t.Fatalf("unexpected after page: %+v", afterPage.Messages)
	}

	// Author edit + non-author rejection + soft-delete SQL masking.
	if _, _, err := repo.UpdateMessage(ctx, projectID, msgs[0].ID, devID, "nope", time.Now().UTC()); !errors.Is(err, chat.ErrMessageForbidden) {
		t.Fatalf("expected ErrMessageForbidden, got %v", err)
	}
	edited, changed, err := repo.UpdateMessage(ctx, projectID, msgs[0].ID, clientID, "Msg 1 edited", time.Now().UTC())
	if err != nil || !changed || edited.EditedAt == nil || edited.Body != "Msg 1 edited" {
		t.Fatalf("UpdateMessage failed: msg=%+v changed=%v err=%v", edited, changed, err)
	}
	deleted, err := repo.SoftDeleteMessage(ctx, projectID, msgs[0].ID, clientID, time.Now().UTC())
	if err != nil || deleted.DeletedAt == nil || deleted.Body != "" {
		t.Fatalf("SoftDeleteMessage must mask body: msg=%+v err=%v", deleted, err)
	}

	// Monotonic O(members) read receipt upsert.
	res1, err := repo.UpsertReadReceipt(ctx, projectID, devID, msgs[2].ID, time.Now().UTC())
	if err != nil || !res1.Advanced || res1.Receipt.LastReadMessageID == nil || *res1.Receipt.LastReadMessageID != msgs[2].ID {
		t.Fatalf("UpsertReadReceipt forward failed: %+v err=%v", res1, err)
	}
	res2, err := repo.UpsertReadReceipt(ctx, projectID, devID, msgs[1].ID, time.Now().UTC())
	if err != nil || res2.Advanced || *res2.Receipt.LastReadMessageID != msgs[2].ID {
		t.Fatalf("UpsertReadReceipt backward should not regress: %+v err=%v", res2, err)
	}

	var receiptRows int
	if err := adminPool.QueryRow(ctx, `SELECT COUNT(*) FROM chat_read_receipts WHERE project_id = $1 AND user_id = $2`, projectID, devID).Scan(&receiptRows); err != nil {
		t.Fatalf("count receipts: %v", err)
	}
	if receiptRows != 1 {
		t.Fatalf("expected O(members) 1 row per user, got %d", receiptRows)
	}
}
