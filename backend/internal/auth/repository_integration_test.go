package auth_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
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

func TestPostgresAuthLifecycle_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping auth PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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

	scriptBytes, err := os.ReadFile(filepath.Join("..", "..", "scripts", "setup_roles.sql"))
	if err != nil {
		t.Fatalf("read setup_roles.sql failed: %v", err)
	}
	if _, err := adminPool.Exec(ctx, string(scriptBytes)); err != nil {
		t.Fatalf("apply setup_roles.sql failed: %v", err)
	}

	const appPassword = "reqora_auth_int_pass"
	if _, err := adminPool.Exec(ctx, "ALTER ROLE reqora_app WITH PASSWORD '"+appPassword+"'"); err != nil {
		t.Fatalf("alter reqora_app password failed: %v", err)
	}

	parsed, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL failed: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPassword)
	appPool := openIntegrationPool(t, parsed.String())

	auditRepo, err := audit.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("audit.NewPostgresRepository: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(auditRepo, log)

	authRepo, err := auth.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("auth.NewPostgresRepository: %v", err)
	}

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	authCfg := config.AuthConfig{
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    "owner@reqora.test",
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                1 * time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		EnableTestOAuthStub:           true,
		TestOAuthStubSecret:           "integration-stub-secret-2026",
	}

	svc, err := auth.NewService(auth.ServiceDeps{
		Env:        config.EnvTest,
		AuthConfig: authCfg,
		Repo:       authRepo,
		Audit:      auditSvc,
		Logger:     log,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", nil)
	req.RemoteAddr = "198.51.100.42:54321"
	req.Header.Set("User-Agent", "Reqora-Integration-Test/1.0")

	// Under -tags production, the test stub MUST be compiled out even against PostgreSQL.
	if !svc.TestStubEnabled() {
		if _, stubErr := svc.CompleteTestStubLogin(ctx, req, auth.GoogleIdentity{
			GoogleSub: "google-sub-owner",
			Email:     "OWNER@REQORA.TEST",
			FullName:  "Keith Owner",
			AvatarURL: "https://lh3.googleusercontent.com/a/owner",
		}); !errors.Is(stubErr, auth.ErrOAuthNotConfigured) {
			t.Fatalf("expected ErrOAuthNotConfigured under -tags production, got %v", stubErr)
		}
		return
	}

	// 1. First sign-in matching OWNER_EMAIL bootstraps global_role = 'owner'.
	ownerIssued, err := svc.CompleteTestStubLogin(ctx, req, auth.GoogleIdentity{
		GoogleSub: "google-sub-owner",
		Email:     "OWNER@REQORA.TEST",
		FullName:  "Keith Owner",
		AvatarURL: "https://lh3.googleusercontent.com/a/owner",
	})
	if err != nil {
		t.Fatalf("owner login failed: %v", err)
	}
	if ownerIssued.User.GlobalRole != auth.RoleOwner || ownerIssued.User.ID.Version() != 7 {
		t.Fatalf("expected UUIDv7 owner user, got role=%s version=%d", ownerIssued.User.GlobalRole, ownerIssued.User.ID.Version())
	}

	// Verify only SHA-256 digests are stored in PostgreSQL sessions table.
	var storedTokenHash, storedCSRFHash string
	err = appPool.QueryRow(ctx, `SELECT token_hash, csrf_secret_hash FROM sessions WHERE id = $1`, ownerIssued.Session.ID).
		Scan(&storedTokenHash, &storedCSRFHash)
	if err != nil {
		t.Fatalf("query sessions row failed: %v", err)
	}
	if storedTokenHash != security.HashToken(ownerIssued.RawSessionToken) || storedCSRFHash != security.HashToken(ownerIssued.RawCSRFToken) {
		t.Fatal("sessions table did not store expected SHA-256 hashes")
	}
	if storedTokenHash == ownerIssued.RawSessionToken || storedCSRFHash == ownerIssued.RawCSRFToken {
		t.Fatal("plaintext token stored in sessions table")
	}

	// 2. Non-owner user defaults to 'client'; role preserved on re-login even after promotion.
	clientIssued, err := svc.CompleteTestStubLogin(ctx, req, auth.GoogleIdentity{
		GoogleSub: "google-sub-dev",
		Email:     "dev@reqora.test",
		FullName:  "Initial Dev Name",
		AvatarURL: "https://lh3.googleusercontent.com/a/dev1",
	})
	if err != nil {
		t.Fatalf("client login failed: %v", err)
	}
	if clientIssued.User.GlobalRole != auth.RoleClient {
		t.Fatalf("expected client role, got %s", clientIssued.User.GlobalRole)
	}

	// Promote to developer directly to verify returning sign-in preserves promoted role.
	if _, err := appPool.Exec(ctx, `UPDATE users SET global_role = 'developer' WHERE id = $1`, clientIssued.User.ID); err != nil {
		t.Fatalf("promote developer failed: %v", err)
	}
	relogin, err := svc.CompleteTestStubLogin(ctx, req, auth.GoogleIdentity{
		GoogleSub: "google-sub-dev",
		Email:     "dev@reqora.test",
		FullName:  "Updated Dev Name",
		AvatarURL: "https://lh3.googleusercontent.com/a/dev2",
	})
	if err != nil {
		t.Fatalf("returning login failed: %v", err)
	}
	if relogin.User.GlobalRole != auth.RoleDeveloper || relogin.User.FullName != "Updated Dev Name" {
		t.Fatalf("expected preserved developer role and updated name, got %+v", relogin.User)
	}

	// 3. Duplicate email under different google_sub triggers ErrEmailConflict.
	if _, err := svc.CompleteTestStubLogin(ctx, req, auth.GoogleIdentity{
		GoogleSub: "google-sub-imposter",
		Email:     "owner@reqora.test",
		FullName:  "Imposter",
	}); !errors.Is(err, auth.ErrEmailConflict) {
		t.Fatalf("expected ErrEmailConflict, got %v", err)
	}

	// 4. Throttled last_seen_at update & idle expiry enforcement.
	now = now.Add(2 * time.Minute)
	authSess1, err := svc.AuthenticateSession(ctx, ownerIssued.RawSessionToken)
	if err != nil {
		t.Fatalf("AuthenticateSession at +2m failed: %v", err)
	}
	if !authSess1.Session.LastSeenAt.Equal(ownerIssued.Session.LastSeenAt) {
		t.Fatal("expected last_seen_at update to be throttled within 5m interval")
	}

	now = now.Add(4 * time.Minute) // total +6m
	authSess2, err := svc.AuthenticateSession(ctx, ownerIssued.RawSessionToken)
	if err != nil {
		t.Fatalf("AuthenticateSession at +6m failed: %v", err)
	}
	if !authSess2.Session.LastSeenAt.Equal(now) {
		t.Fatalf("expected last_seen_at refreshed at +6m, got %v want %v", authSess2.Session.LastSeenAt, now)
	}

	// Idle expiry (> 1h since last_seen_at) must reject session.
	now = now.Add(65 * time.Minute)
	if _, err := svc.AuthenticateSession(ctx, ownerIssued.RawSessionToken); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound after idle TTL, got %v", err)
	}

	// 5. Email notification mute toggle persists cleanly.
	updatedUser, err := svc.UpdateEmailNotifications(ctx, ownerIssued.User.ID, false)
	if err != nil {
		t.Fatalf("UpdateEmailNotifications failed: %v", err)
	}
	if updatedUser.EmailNotificationsEnabled {
		t.Fatal("expected email_notifications_enabled=false")
	}

	// 6. Logout revokes active session immediately and writes auth.logout audit log.
	now = relogin.Session.CreatedAt.Add(1 * time.Minute)
	activeDev, err := svc.AuthenticateSession(ctx, relogin.RawSessionToken)
	if err != nil {
		t.Fatalf("AuthenticateSession dev failed: %v", err)
	}
	if err := svc.Logout(ctx, req, activeDev); err != nil {
		t.Fatalf("Logout failed: %v", err)
	}
	if _, err := svc.AuthenticateSession(ctx, relogin.RawSessionToken); !errors.Is(err, auth.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound after logout revocation, got %v", err)
	}

	// 7. Verify audit_logs persisted login_success, login_failure, and logout with zero secret leakage.
	rows, err := appPool.Query(ctx, `SELECT event_type, metadata::text FROM audit_logs`)
	if err != nil {
		t.Fatalf("query audit_logs: %v", err)
	}
	defer rows.Close()

	seenEvents := map[string]bool{}
	for rows.Next() {
		var et, meta string
		if err := rows.Scan(&et, &meta); err != nil {
			t.Fatalf("scan audit_logs: %v", err)
		}
		seenEvents[et] = true
		if strings.Contains(meta, ownerIssued.RawSessionToken) || strings.Contains(meta, ownerIssued.RawCSRFToken) || strings.Contains(meta, authCfg.TestOAuthStubSecret) {
			t.Fatalf("audit_logs metadata leaked secret: %s", meta)
		}
	}
	for _, want := range []string{string(audit.EventAuthLoginSuccess), string(audit.EventAuthLoginFailure), string(audit.EventAuthLogout)} {
		if !seenEvents[want] {
			t.Fatalf("missing expected audit event %q in PostgreSQL audit_logs; saw %+v", want, seenEvents)
		}
	}
}
