package realtime_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/id"
	"reqora/backend/internal/realtime"
	"reqora/backend/internal/security"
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

func TestPostgresWSTickets_AtomicSingleUseAndSessionGuards_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping realtime PostgreSQL integration tests")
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

	// Ensure least-privilege reqora_app role has schema DML grants.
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

	ticketRepo, err := realtime.NewPostgresTicketRepository(appPool)
	if err != nil {
		t.Fatalf("NewPostgresTicketRepository: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	userID, _ := id.NewV7()
	sessionID, _ := id.NewV7()

	if _, err := appPool.Exec(ctx,
		`INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, 'client', $6, $6)`,
		userID, "sub-ws-1", "wsclient@example.com", "WS Client", "https://lh3.googleusercontent.com/a/ws", now,
	); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if _, err := appPool.Exec(ctx,
		`INSERT INTO sessions (id, user_id, token_hash, csrf_secret_hash, last_seen_at, expires_at, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $5)`,
		sessionID, userID, security.HashToken("sess-tok-1"), security.HashToken("csrf-tok-1"), now, now.Add(24*time.Hour),
	); err != nil {
		t.Fatalf("insert session: %v", err)
	}

	// 1. Concurrent atomic consumption: strictly 1 of 8 racing goroutines wins.
	rawTicket := "race-ticket-" + uuid.NewString()
	hash := security.HashToken(rawTicket)
	if err := ticketRepo.CreateTicket(ctx, userID, sessionID, hash, now.Add(30*time.Second), now); err != nil {
		t.Fatalf("CreateTicket failed: %v", err)
	}

	const racers = 8
	var wins atomic.Int32
	var wg sync.WaitGroup
	wg.Add(racers)
	for i := 0; i < racers; i++ {
		go func() {
			defer wg.Done()
			consumed, cErr := ticketRepo.ConsumeTicket(ctx, hash, now.Add(5*time.Second), 2*time.Hour)
			if cErr == nil {
				if consumed.UserID == userID && consumed.SessionID == sessionID && consumed.GlobalRole == auth.RoleClient {
					wins.Add(1)
				}
			} else if !errors.Is(cErr, realtime.ErrInvalidTicket) {
				t.Errorf("unexpected error in race: %v", cErr)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("expected strictly 1 winner in concurrent ConsumeTicket race, got %d", wins.Load())
	}

	// 2. Expired ticket is rejected.
	expHash := security.HashToken("expired-" + uuid.NewString())
	if err := ticketRepo.CreateTicket(ctx, userID, sessionID, expHash, now.Add(30*time.Second), now); err != nil {
		t.Fatalf("CreateTicket expired: %v", err)
	}
	if _, err := ticketRepo.ConsumeTicket(ctx, expHash, now.Add(31*time.Second), 2*time.Hour); !errors.Is(err, realtime.ErrInvalidTicket) {
		t.Fatalf("expected ErrInvalidTicket for expired ticket, got %v", err)
	}

	// 3. Ticket bound to a revoked session is rejected.
	revHash := security.HashToken("revoked-" + uuid.NewString())
	if err := ticketRepo.CreateTicket(ctx, userID, sessionID, revHash, now.Add(30*time.Second), now); err != nil {
		t.Fatalf("CreateTicket revoked: %v", err)
	}
	if _, err := appPool.Exec(ctx, `UPDATE sessions SET revoked_at = $1 WHERE id = $2`, now.Add(2*time.Second), sessionID); err != nil {
		t.Fatalf("revoke session: %v", err)
	}
	if _, err := ticketRepo.ConsumeTicket(ctx, revHash, now.Add(3*time.Second), 2*time.Hour); !errors.Is(err, realtime.ErrInvalidTicket) {
		t.Fatalf("expected ErrInvalidTicket for revoked session, got %v", err)
	}
}
