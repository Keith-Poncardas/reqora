//go:build production

package securitysuite_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/security"
)

// noopAuthRepo satisfies auth.Repository solely for verifying that
// production-tagged binaries refuse to register or execute the OAuth test stub.
type noopAuthRepo struct{}

func (noopAuthRepo) UpsertGoogleUser(context.Context, auth.GoogleIdentity, string, time.Time) (auth.UpsertUserResult, error) {
	return auth.UpsertUserResult{}, nil
}
func (noopAuthRepo) CreateSession(context.Context, auth.CreateSessionParams) (auth.Session, error) {
	return auth.Session{}, nil
}
func (noopAuthRepo) GetActiveSessionByTokenHash(context.Context, string, time.Time, time.Duration) (auth.AuthenticatedSession, error) {
	return auth.AuthenticatedSession{}, auth.ErrSessionNotFound
}
func (noopAuthRepo) TouchSessionLastSeen(context.Context, uuid.UUID, time.Time) error  { return nil }
func (noopAuthRepo) UpdateSessionCSRFHash(context.Context, uuid.UUID, string) error    { return nil }
func (noopAuthRepo) RevokeSession(context.Context, uuid.UUID, time.Time) error         { return nil }
func (noopAuthRepo) RevokeAllUserSessions(context.Context, uuid.UUID, time.Time) error { return nil }
func (noopAuthRepo) UpdateEmailNotifications(context.Context, uuid.UUID, bool, time.Time) (auth.User, error) {
	return auth.User{}, nil
}
func (noopAuthRepo) UpdateOnboarding(context.Context, uuid.UUID, auth.UpdateOnboardingParams, time.Time) (auth.User, error) {
	return auth.User{}, nil
}

type noopAuditRec struct{}

func (noopAuditRec) Record(context.Context, audit.Event) error { return nil }

type okHealth struct{}

func (okHealth) Check(context.Context) error { return nil }

// TestProductionBuildTagDisablesOAuthTestStub verifies that compiling with
// -tags production unconditionally disables POST /api/auth/test/login even if
// APP_ENV=test and ENABLE_TEST_OAUTH_STUB=true are supplied at runtime.
func TestProductionBuildTagDisablesOAuthTestStub(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(noopAuditRec{}, log)

	authCfg := config.AuthConfig{
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    "owner@test.local",
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		RateLimitAuthIPPerMin:         60,
		RateLimitAuthIPBurst:          30,
		EnableTestOAuthStub:           true,
		TestOAuthStubSecret:           "ci-only-stub-secret-2026",
	}

	svc, err := auth.NewService(auth.ServiceDeps{
		Env:        config.EnvTest,
		AuthConfig: authCfg,
		Repo:       noopAuthRepo{},
		Audit:      auditSvc,
		Logger:     log,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	if svc.TestStubEnabled() {
		t.Fatal("expected TestStubEnabled() == false under -tags production")
	}

	handler := auth.NewHandler(auth.HandlerDeps{
		Env:        config.EnvTest,
		AuthConfig: authCfg,
		Service:    svc,
		Audit:      auditSvc,
		Logger:     log,
	})
	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 64})
	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"http://localhost:5173"},
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    100,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  100,
			RateLimitMaxBuckets: 100,
		},
		HealthChecker:     okHealth{},
		HealthTimeout:     time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(svc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			handler.RegisterRoutes(mux, limiter)
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", bytes.NewBufferString(`{"google_sub":"prod-sub","email":"owner@test.local","full_name":"Owner"}`))
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.TestStubSecretHeader, "ci-only-stub-secret-2026")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for /api/auth/test/login under -tags production, got %d (%s)", rec.Code, rec.Body.String())
	}
}
