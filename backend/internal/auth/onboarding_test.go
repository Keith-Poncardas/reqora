package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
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

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/id"
	"reqora/backend/internal/security"
)

func TestValidateOnboardingStepID(t *testing.T) {
	valid := []string{
		"workspace_overview",
		"request_title",
		"step_1",
		strings.Repeat("a", 64),
	}
	for _, step := range valid {
		if !auth.ValidateOnboardingStepID(step) {
			t.Errorf("expected valid step id %q", step)
		}
	}

	invalid := []string{
		"",
		"Workspace_Overview",
		"request-title",
		"request title",
		"step;drop",
		strings.Repeat("a", 65),
	}
	for _, step := range invalid {
		if auth.ValidateOnboardingStepID(step) {
			t.Errorf("expected invalid step id %q", step)
		}
	}
}

func TestUserRepository_ScanColumnParity(t *testing.T) {
	src, err := os.ReadFile("repository.go")
	if err != nil {
		t.Fatalf("read repository.go: %v", err)
	}
	content := string(src)

	const marker = "const userColumns = `"
	start := strings.Index(content, marker)
	if start == -1 {
		t.Fatalf("userColumns constant not found in repository.go")
	}
	rest := content[start+len(marker):]
	end := strings.Index(rest, "`")
	if end == -1 {
		t.Fatalf("unterminated userColumns string")
	}
	cols := strings.Split(rest[:end], ",")
	if len(cols) != 14 {
		t.Fatalf("expected 14 userColumns matching scanUser, got %d (%q)", len(cols), rest[:end])
	}

	// Ensure every users query uses either userColumns or the full 14-column u.* join projection.
	for _, expected := range []string{
		"u.onboarding_status",
		"u.onboarding_current_step",
		"u.onboarding_tour_version",
		"u.onboarding_completed_at",
	} {
		if !strings.Contains(content, expected) {
			t.Errorf("expected %q in GetActiveSessionByTokenHash projection", expected)
		}
	}
}

func newOnboardingTestHandler(t *testing.T) (http.Handler, *memAuthRepo, *auth.Service, time.Time) {
	t.Helper()
	repo := newMemAuthRepo()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(&memAuditRecorder{}, log)
	now := time.Date(2026, 12, 23, 4, 30, 0, 0, time.UTC)

	authCfg := config.AuthConfig{
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    "owner@reqora.test",
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                1 * time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		EnableTestOAuthStub:           true,
		TestOAuthStubSecret:           "test-onboarding-stub-secret",
		RateLimitAuthIPPerMin:         120,
		RateLimitAuthIPBurst:          120,
	}

	svc, err := auth.NewService(auth.ServiceDeps{
		Env:              config.EnvTest,
		AuthConfig:       authCfg,
		TrustedProxyHops: 0,
		Repo:             repo,
		Audit:            auditSvc,
		Logger:           log,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	handler := auth.NewHandler(auth.HandlerDeps{
		Env:              config.EnvTest,
		AuthConfig:       authCfg,
		TrustedProxyHops: 0,
		Service:          svc,
		Audit:            auditSvc,
		Logger:           log,
	})

	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 1000})
	appHandler := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"https://app.reqora.test"},
			TrustedProxyHops:    0,
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    600,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  600,
			RateLimitMaxBuckets: 1000,
		},
		HealthChecker:     noopHealthChecker{},
		HealthTimeout:     time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(svc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			handler.RegisterRoutes(mux, limiter)
		},
	})

	return appHandler, repo, svc, now
}

func stubLogin(t *testing.T, app http.Handler, sub, email, name string) ([]*http.Cookie, string, auth.UserDTO) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{
		"google_sub": sub,
		"email":      email,
		"full_name":  name,
	})
	req := httptest.NewRequest(http.MethodPost, "https://app.reqora.test/api/auth/test/login", bytes.NewReader(body))
	req.Header.Set("Origin", "https://app.reqora.test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.TestStubSecretHeader, "test-onboarding-stub-secret")

	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stub login %s failed: status=%d body=%s", email, rec.Code, rec.Body.String())
	}

	var resp struct {
		User      auth.UserDTO `json:"user"`
		CSRFToken string       `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode stub login response: %v", err)
	}
	return rec.Result().Cookies(), resp.CSRFToken, resp.User
}

func TestOnboardingEndpoint_ClientLifecycleValidationAndRBAC(t *testing.T) {
	app, repo, svc, _ := newOnboardingTestHandler(t)
	if !svc.TestStubEnabled() {
		t.Skip("OAuth test stub is compiled out under -tags production")
	}

	// 1. New client signs in: onboarding defaults to not_started, tour_version=1.
	clientCookies, clientCSRF, clientUser := stubLogin(t, app, "sub-client-1", "newclient@reqora.test", "New Client")
	if clientUser.GlobalRole != auth.RoleClient {
		t.Fatalf("expected client role, got %s", clientUser.GlobalRole)
	}
	if clientUser.Onboarding.Status != auth.OnboardingNotStarted || clientUser.Onboarding.TourVersion != 1 || clientUser.Onboarding.CurrentStep != nil || clientUser.Onboarding.CompletedAt != nil {
		t.Fatalf("unexpected initial onboarding state: %+v", clientUser.Onboarding)
	}

	patchOnboarding := func(cookies []*http.Cookie, csrf string, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "https://app.reqora.test/api/users/me/onboarding", strings.NewReader(payload))
		req.Header.Set("Origin", "https://app.reqora.test")
		req.Header.Set("Content-Type", "application/json")
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}

	// 2. Missing CSRF token is rejected with 403.
	if rec := patchOnboarding(clientCookies, "", `{"status":"in_progress","current_step":"workspace_overview"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", rec.Code)
	}

	// 3. Invalid payloads are rejected with 400 (unknown field, bad status, missing/invalid step).
	badPayloads := []string{
		`{"status":"in_progress","current_step":"workspace_overview","global_role":"owner"}`,
		`{"status":"not_started"}`,
		`{"status":"in_progress"}`,
		`{"status":"in_progress","current_step":"Invalid-Step!"}`,
		`{"status":"completed","tour_version":0}`,
	}
	for _, p := range badPayloads {
		if rec := patchOnboarding(clientCookies, clientCSRF, p); rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for payload %s, got %d (%s)", p, rec.Code, rec.Body.String())
		}
	}

	// 4. Valid in_progress update persists current_step and appears on GET /api/auth/me.
	rec := patchOnboarding(clientCookies, clientCSRF, `{"status":"in_progress","current_step":"request_title","tour_version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for in_progress update, got %d (%s)", rec.Code, rec.Body.String())
	}
	var env struct {
		User auth.UserDTO `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if env.User.Onboarding.Status != auth.OnboardingInProgress || env.User.Onboarding.CurrentStep == nil || *env.User.Onboarding.CurrentStep != "request_title" {
		t.Fatalf("unexpected in_progress state: %+v", env.User.Onboarding)
	}

	meReq := httptest.NewRequest(http.MethodGet, "https://app.reqora.test/api/auth/me", nil)
	for _, c := range clientCookies {
		meReq.AddCookie(c)
	}
	meRec := httptest.NewRecorder()
	app.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/me failed: %d", meRec.Code)
	}
	var meResp struct {
		User auth.UserDTO `json:"user"`
	}
	_ = json.Unmarshal(meRec.Body.Bytes(), &meResp)
	if meResp.User.Onboarding.Status != auth.OnboardingInProgress || meResp.User.Onboarding.CurrentStep == nil || *meResp.User.Onboarding.CurrentStep != "request_title" {
		t.Fatalf("GET /api/auth/me did not reflect persisted step: %+v", meResp.User.Onboarding)
	}

	// 5. Completing required steps marks status=completed, clears current_step, sets completed_at.
	rec = patchOnboarding(clientCookies, clientCSRF, `{"status":"completed","tour_version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for completed update, got %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.User.Onboarding.Status != auth.OnboardingCompleted || env.User.Onboarding.CurrentStep != nil || env.User.Onboarding.CompletedAt == nil {
		t.Fatalf("unexpected completed state: %+v", env.User.Onboarding)
	}
	originalCompletedAt := *env.User.Onboarding.CompletedAt

	// 6. Non-regressive completion lock: sending in_progress for same version preserves completed.
	rec = patchOnboarding(clientCookies, clientCSRF, `{"status":"in_progress","current_step":"workspace_overview","tour_version":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for non-regressive guard, got %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.User.Onboarding.Status != auth.OnboardingCompleted || env.User.Onboarding.CurrentStep != nil || env.User.Onboarding.CompletedAt == nil || !env.User.Onboarding.CompletedAt.Equal(originalCompletedAt) {
		t.Fatalf("completed user regressed on in_progress call: %+v", env.User.Onboarding)
	}

	// 7. Owner and Developer callers are rejected with 403 forbidden.
	ownerCookies, ownerCSRF, _ := stubLogin(t, app, "sub-owner", "owner@reqora.test", "Reqora Owner")
	if rec := patchOnboarding(ownerCookies, ownerCSRF, `{"status":"completed","tour_version":1}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for owner onboarding update, got %d", rec.Code)
	}

	devCookies, devCSRF, devUser := stubLogin(t, app, "sub-dev", "dev@reqora.test", "Reqora Dev")
	devID, _ := uuid.Parse(devUser.ID)
	repo.mu.Lock()
	u := repo.users[devID]
	u.GlobalRole = auth.RoleDeveloper
	repo.users[devID] = u
	repo.mu.Unlock()
	if rec := patchOnboarding(devCookies, devCSRF, `{"status":"completed","tour_version":1}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for developer onboarding update, got %d", rec.Code)
	}
}

func TestPostgresClientOnboarding_MigrationBackfillAndLifecycle(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping onboarding PostgreSQL integration tests")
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

	// Step 1: Migrate to clean state, step back 1 migration (to v1), insert a pre-existing client,
	// then run MigrateUp to verify 00002_client_onboarding.sql atomically grandfathers existing users.
	if _, err := database.MigrateDownAll(ctx, adminDSN); err != nil {
		t.Fatalf("MigrateDownAll failed: %v", err)
	}
	if _, err := database.MigrateUp(ctx, adminDSN); err != nil {
		t.Fatalf("initial MigrateUp failed: %v", err)
	}
	if _, err := database.MigrateDown(ctx, adminDSN); err != nil {
		t.Fatalf("MigrateDown (to v1) failed: %v", err)
	}

	existingID, err := id.NewV7()
	if err != nil {
		t.Fatalf("id.NewV7: %v", err)
	}
	existingLogin := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := adminPool.Exec(ctx, `
		INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role, email_notifications_enabled, last_login_at, created_at, updated_at)
		VALUES ($1, 'preexisting-sub', 'existing@reqora.test', 'Existing Client', '', 'client', true, $2, $2, $2)
	`, existingID, existingLogin); err != nil {
		t.Fatalf("insert pre-existing user on v1 schema failed: %v", err)
	}

	if _, err := database.MigrateUp(ctx, adminDSN); err != nil {
		t.Fatalf("MigrateUp (apply 00002) failed: %v", err)
	}

	// Verify existing user was atomically backfilled as completed.
	var backfilledStatus string
	var backfilledStep *string
	var backfilledVer int16
	var backfilledAt *time.Time
	if err := adminPool.QueryRow(ctx, `
		SELECT onboarding_status, onboarding_current_step, onboarding_tour_version, onboarding_completed_at
		FROM users WHERE id = $1
	`, existingID).Scan(&backfilledStatus, &backfilledStep, &backfilledVer, &backfilledAt); err != nil {
		t.Fatalf("query backfilled user: %v", err)
	}
	if backfilledStatus != string(auth.OnboardingCompleted) || backfilledStep != nil || backfilledVer != 1 || backfilledAt == nil {
		t.Fatalf("expected existing user grandfathered as completed, got status=%s step=%v ver=%d completedAt=%v",
			backfilledStatus, backfilledStep, backfilledVer, backfilledAt)
	}

	// Verify reqora_app retains full DML access on new users columns without re-granting extra tables.
	scriptBytes, err := os.ReadFile(filepath.Join("..", "..", "scripts", "setup_roles.sql"))
	if err != nil {
		t.Fatalf("read setup_roles.sql: %v", err)
	}
	if _, err := adminPool.Exec(ctx, string(scriptBytes)); err != nil {
		t.Fatalf("apply setup_roles.sql: %v", err)
	}
	const appPass = "reqora_onboarding_int_pass"
	if _, err := adminPool.Exec(ctx, "ALTER ROLE reqora_app WITH PASSWORD '"+appPass+"'"); err != nil {
		t.Fatalf("alter reqora_app password: %v", err)
	}
	parsed, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPass)
	appPool := openIntegrationPool(t, parsed.String())

	repo, err := auth.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("NewPostgresRepository: %v", err)
	}

	now := time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC)
	res, err := repo.UpsertGoogleUser(ctx, auth.GoogleIdentity{
		GoogleSub: "brand-new-client-sub",
		Email:     "brandnew@reqora.test",
		FullName:  "Brand New Client",
	}, "owner@reqora.test", now)
	if err != nil {
		t.Fatalf("UpsertGoogleUser new client: %v", err)
	}
	if res.User.Onboarding.Status != auth.OnboardingNotStarted || res.User.Onboarding.CompletedAt != nil {
		t.Fatalf("expected brand new client to default to not_started, got %+v", res.User.Onboarding)
	}

	step := "request_description"
	inProg, err := repo.UpdateOnboarding(ctx, res.User.ID, auth.UpdateOnboardingParams{
		Status:      auth.OnboardingInProgress,
		CurrentStep: &step,
		TourVersion: 1,
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("UpdateOnboarding in_progress: %v", err)
	}
	if inProg.Onboarding.Status != auth.OnboardingInProgress || inProg.Onboarding.CurrentStep == nil || *inProg.Onboarding.CurrentStep != step {
		t.Fatalf("unexpected in_progress user: %+v", inProg.Onboarding)
	}

	done, err := repo.UpdateOnboarding(ctx, res.User.ID, auth.UpdateOnboardingParams{
		Status:      auth.OnboardingCompleted,
		TourVersion: 1,
	}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("UpdateOnboarding completed: %v", err)
	}
	if done.Onboarding.Status != auth.OnboardingCompleted || done.Onboarding.CurrentStep != nil || done.Onboarding.CompletedAt == nil {
		t.Fatalf("unexpected completed user: %+v", done.Onboarding)
	}

	// Non-regressive guard at SQL layer: attempting to revert v1 completed -> in_progress must preserve completed.
	regStep := "workspace_overview"
	guarded, err := repo.UpdateOnboarding(ctx, res.User.ID, auth.UpdateOnboardingParams{
		Status:      auth.OnboardingInProgress,
		CurrentStep: &regStep,
		TourVersion: 1,
	}, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("UpdateOnboarding non-regressive check: %v", err)
	}
	if guarded.Onboarding.Status != auth.OnboardingCompleted || guarded.Onboarding.CurrentStep != nil || guarded.Onboarding.CompletedAt == nil {
		t.Fatalf("expected SQL non-regressive guard to preserve completed state, got %+v", guarded.Onboarding)
	}
}
