//go:build !production

package securitysuite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auditapi"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/chat"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/mailer"
	"reqora/backend/internal/notifications"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/realtime"
	"reqora/backend/internal/requests"
	"reqora/backend/internal/security"
)

// testDBAdvisoryLockID matches the repository-wide PostgreSQL advisory lock
// serializing schema resets across parallel Go test packages.
const testDBAdvisoryLockID int64 = 73910021

const (
	testAllowedOrigin = "http://localhost:5173"
	testStubSecret    = "security-suite-stub-secret-2026"
	testOwnerEmail    = "owner@sec.reqora.test"
)

type harnessOptions struct {
	env                  config.Env
	rateLimitIPPerMin    int
	rateLimitIPBurst     int
	rateLimitUserPerMin  int
	rateLimitUserBurst   int
	rateLimitAuthIPBurst int
	rateLimitWSTicket    int
	wsTicketTTL          time.Duration
}

func defaultHarnessOptions() harnessOptions {
	return harnessOptions{
		env:                  config.EnvTest,
		rateLimitIPPerMin:    600,
		rateLimitIPBurst:     200,
		rateLimitUserPerMin:  600,
		rateLimitUserBurst:   200,
		rateLimitAuthIPBurst: 100,
		rateLimitWSTicket:    50,
		wsTicketTTL:          30 * time.Second,
	}
}

type stubTurnstileVerifier struct {
	acceptToken string
}

func (s stubTurnstileVerifier) Verify(_ context.Context, token string, _ string) (invites.TurnstileResult, error) {
	if strings.TrimSpace(token) == s.acceptToken {
		return invites.TurnstileResult{Success: true, Hostname: "localhost"}, nil
	}
	return invites.TurnstileResult{Success: false, ErrorCodes: []string{"invalid-input-response"}}, nil
}

// securityHarness wires the complete Reqora API stack (identical to cmd/api)
// backed by real PostgreSQL for end-to-end OWASP/ASVS security testing.
type securityHarness struct {
	t         *testing.T
	dsn       string
	pool      *pgxpool.Pool
	server    *httptest.Server
	origin    string
	hub       *realtime.Hub
	auditSvc  *audit.Service
	mailerSvc *mailer.AsyncMailer
}

// testActor holds an authenticated browser-like HTTP client with cookies and
// session-bound CSRF token.
type testActor struct {
	UserID       string
	Email        string
	Role         string
	CSRFToken    string
	SessionToken string
	Client       *http.Client
}

func requireTestDatabaseURL(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping full-stack security integration tests")
	}
	return dsn
}

func newSecurityHarness(t *testing.T, opts harnessOptions) *securityHarness {
	t.Helper()
	dsn := requireTestDatabaseURL(t)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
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
		t.Fatalf("connect TEST_DATABASE_URL: %v", err)
	}
	t.Cleanup(pool.Close)

	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire advisory lock conn: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock($1)", testDBAdvisoryLockID); err != nil {
		lockConn.Release()
		t.Fatalf("pg_advisory_lock: %v", err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = lockConn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", testDBAdvisoryLockID)
		lockConn.Release()
	})

	if _, err := database.MigrateDownAll(ctx, dsn); err != nil {
		t.Fatalf("MigrateDownAll: %v", err)
	}
	if _, err := database.MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp: %v", err)
	}
	rolesSQL, err := os.ReadFile(filepath.Join("..", "..", "scripts", "setup_roles.sql"))
	if err != nil {
		t.Fatalf("read setup_roles.sql: %v", err)
	}
	if _, err := pool.Exec(ctx, string(rolesSQL)); err != nil {
		t.Fatalf("exec setup_roles.sql: %v", err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	auditRepo, err := audit.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("audit repo: %v", err)
	}
	auditSvc := audit.NewService(auditRepo, log)

	authCfg := config.AuthConfig{
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    testOwnerEmail,
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                2 * time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		RateLimitAuthIPPerMin:         opts.rateLimitAuthIPBurst * 2,
		RateLimitAuthIPBurst:          opts.rateLimitAuthIPBurst,
		EnableTestOAuthStub:           opts.env != config.EnvProduction,
		TestOAuthStubSecret:           testStubSecret,
	}
	authRepo, err := auth.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("auth repo: %v", err)
	}
	authSvc, err := auth.NewService(auth.ServiceDeps{
		Env:        opts.env,
		AuthConfig: authCfg,
		Repo:       authRepo,
		Audit:      auditSvc,
		Logger:     log,
	})
	if err != nil {
		t.Fatalf("auth service: %v", err)
	}
	authHandler := auth.NewHandler(auth.HandlerDeps{
		Env:        opts.env,
		AuthConfig: authCfg,
		Service:    authSvc,
		Audit:      auditSvc,
		Logger:     log,
	})

	var realtimeHub *realtime.Hub

	projectsRepo, err := projects.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("projects repo: %v", err)
	}
	projectsSvc, err := projects.NewService(projects.ServiceDeps{
		Repo:   projectsRepo,
		Audit:  auditSvc,
		Logger: log,
		OnMemberRemoved: func(evictCtx context.Context, projectID, userID uuid.UUID) {
			if realtimeHub != nil {
				realtimeHub.EvictUserFromProject(evictCtx, projectID, userID)
			}
		},
	})
	if err != nil {
		t.Fatalf("projects service: %v", err)
	}
	projectsHandler := projects.NewHandler(projects.HandlerDeps{
		Env:     opts.env,
		Service: projectsSvc,
		Logger:  log,
	})

	invitesRepo, err := invites.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("invites repo: %v", err)
	}
	invitesSvc, err := invites.NewService(invites.ServiceDeps{
		Repo:             invitesRepo,
		Turnstile:        stubTurnstileVerifier{acceptToken: "valid-turnstile-token"},
		TurnstileSiteKey: config.CloudflareDummyTurnstileSiteKey,
		Audit:            auditSvc,
		Logger:           log,
	})
	if err != nil {
		t.Fatalf("invites service: %v", err)
	}
	invitesHandler := invites.NewHandler(invites.HandlerDeps{
		Env: opts.env,
		TurnstileConfig: config.TurnstileConfig{
			SiteKey:                 config.CloudflareDummyTurnstileSiteKey,
			SecretKey:               config.CloudflareDummyTurnstileSecretKey,
			RateLimitInviteIPPerMin: 120,
			RateLimitInviteIPBurst:  40,
		},
		Service:         invitesSvc,
		ProjectsService: projectsSvc,
		Audit:           auditSvc,
		Logger:          log,
	})

	requestsRepo, err := requests.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("requests repo: %v", err)
	}
	requestsSvc, err := requests.NewService(requests.ServiceDeps{
		Repo:   requestsRepo,
		Audit:  auditSvc,
		Logger: log,
	})
	if err != nil {
		t.Fatalf("requests service: %v", err)
	}
	requestsHandler := requests.NewHandler(requests.HandlerDeps{
		Env:             opts.env,
		Service:         requestsSvc,
		ProjectsService: projectsSvc,
		Logger:          log,
	})

	chatRepo, err := chat.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("chat repo: %v", err)
	}
	chatSvc, err := chat.NewService(chat.ServiceDeps{
		Repo:   chatRepo,
		Logger: log,
	})
	if err != nil {
		t.Fatalf("chat service: %v", err)
	}
	chatHandler := chat.NewHandler(chat.HandlerDeps{
		Env:             opts.env,
		Service:         chatSvc,
		ProjectsService: projectsSvc,
		Logger:          log,
	})

	wsCfg := config.WSConfig{
		TicketTTL:               opts.wsTicketTTL,
		PingInterval:            25 * time.Second,
		PongTimeout:             60 * time.Second,
		WriteTimeout:            10 * time.Second,
		MaxMessageBytes:         8192,
		SendQueueSize:           64,
		MaxConnsPerUser:         8,
		MaxTotalConns:           100,
		MaxSubscriptionsPerConn: 20,
		InboundRatePerSec:       20,
		InboundBurst:            40,
		RateLimitTicketPerMin:   opts.rateLimitWSTicket * 2,
		RateLimitTicketBurst:    opts.rateLimitWSTicket,
	}
	realtimeRepo, err := realtime.NewPostgresTicketRepository(pool)
	if err != nil {
		t.Fatalf("realtime repo: %v", err)
	}
	realtimeHub, err = realtime.NewHub(realtime.HubDeps{
		Config:         wsCfg,
		AccessResolver: projectsSvc,
		Logger:         log,
	})
	if err != nil {
		t.Fatalf("realtime hub: %v", err)
	}
	authSvc.OnSessionRevoked = realtimeHub.DisconnectSession
	realtime.BindRequestHooks(realtimeHub, requestsSvc)
	realtime.BindChatHooks(realtimeHub, chatSvc)
	realtimeHandler := realtime.NewHandler(realtime.HandlerDeps{
		Env:            opts.env,
		WSConfig:       wsCfg,
		AllowedOrigins: []string{testAllowedOrigin},
		SessionIdleTTL: authCfg.SessionIdleTTL,
		Repo:           realtimeRepo,
		Hub:            realtimeHub,
		Audit:          auditSvc,
		Logger:         log,
	})

	asyncMailer, err := mailer.NewAsyncMailer(config.SMTPConfig{
		TLSMode:           config.SMTPTLSModeStartTLS,
		Timeout:           5 * time.Second,
		DebounceWindow:    15 * time.Minute,
		WorkerConcurrency: 1,
		QueueSize:         32,
		AppPublicURL:      testAllowedOrigin,
	}, log)
	if err != nil {
		t.Fatalf("async mailer: %v", err)
	}
	notificationsRepo, err := notifications.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("notifications repo: %v", err)
	}
	notificationsSvc, err := notifications.NewService(notifications.ServiceDeps{
		Repo:           notificationsRepo,
		Mailer:         asyncMailer,
		Realtime:       realtime.NewNotificationsBridge(realtimeHub),
		AppPublicURL:   testAllowedOrigin,
		DebounceWindow: 15 * time.Minute,
		Logger:         log,
	})
	if err != nil {
		t.Fatalf("notifications service: %v", err)
	}
	notifications.BindDomainHooks(notificationsSvc, requestsSvc, invitesSvc, projectsSvc, chatSvc)
	notificationsHandler := notifications.NewHandler(notifications.HandlerDeps{
		Env:     opts.env,
		Service: notificationsSvc,
		Logger:  log,
	})

	auditHandler := auditapi.NewHandler(auditapi.HandlerDeps{
		Env:     opts.env,
		Service: auditSvc,
		Logger:  log,
	})

	limiter := security.NewRateLimiter(security.RateLimiterConfig{
		MaxEntries:    1000,
		AuditCooldown: 100 * time.Millisecond,
	})

	secCfg := config.SecurityConfig{
		AllowedOrigins:         []string{testAllowedOrigin},
		TrustedProxyHops:       0,
		MaxBodyBytes:           65536,
		RateLimitIPPerMin:      opts.rateLimitIPPerMin,
		RateLimitIPBurst:       opts.rateLimitIPBurst,
		RateLimitUserPerMin:    opts.rateLimitUserPerMin,
		RateLimitUserBurst:     opts.rateLimitUserBurst,
		RateLimitMaxBuckets:    1000,
		RateLimitAuditCooldown: 100 * time.Millisecond,
	}

	handler := httpserver.NewAppHandler(httpserver.AppDeps{
		Env:               opts.env,
		Security:          secCfg,
		HealthChecker:     database.NewPoolPinger(pool),
		HealthTimeout:     3 * time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(authSvc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			authHandler.RegisterRoutes(mux, limiter)
			projectsHandler.RegisterRoutes(mux)
			invitesHandler.RegisterRoutes(mux, limiter)
			requestsHandler.RegisterRoutes(mux)
			chatHandler.RegisterRoutes(mux)
			realtimeHandler.RegisterRoutes(mux, limiter)
			notificationsHandler.RegisterRoutes(mux)
			auditHandler.RegisterRoutes(mux)
		},
	})

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		realtimeHub.Shutdown(shutdownCtx)
		asyncMailer.Shutdown(shutdownCtx)
		srv.Close()
	})

	return &securityHarness{
		t:         t,
		dsn:       dsn,
		pool:      pool,
		server:    srv,
		origin:    testAllowedOrigin,
		hub:       realtimeHub,
		auditSvc:  auditSvc,
		mailerSvc: asyncMailer,
	}
}

func (h *securityHarness) loginStub(sub, email, fullName string) *testActor {
	h.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatalf("cookiejar: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	body, _ := json.Marshal(map[string]string{
		"google_sub": sub,
		"email":      email,
		"full_name":  fullName,
		"avatar_url": "https://lh3.googleusercontent.com/a/test-avatar",
	})
	req, err := http.NewRequest(http.MethodPost, h.server.URL+"/api/auth/test/login", bytes.NewReader(body))
	if err != nil {
		h.t.Fatalf("build login request: %v", err)
	}
	req.Header.Set("Origin", h.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.TestStubSecretHeader, testStubSecret)

	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("stub login failed: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("stub login for %s returned %d: %s", email, resp.StatusCode, string(raw))
	}

	var parsed struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
			Role  string `json:"role"`
		} `json:"user"`
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		h.t.Fatalf("decode login response: %v", err)
	}

	var sessionToken string
	for _, c := range resp.Cookies() {
		if c.Name == security.SessionCookieName {
			sessionToken = c.Value
		}
	}
	if sessionToken == "" {
		h.t.Fatalf("expected %s cookie on stub login", security.SessionCookieName)
	}

	return &testActor{
		UserID:       parsed.User.ID,
		Email:        parsed.User.Email,
		Role:         parsed.User.Role,
		CSRFToken:    parsed.CSRFToken,
		SessionToken: sessionToken,
		Client:       client,
	}
}

func (h *securityHarness) doJSON(actor *testActor, method, path string, payload any) (*http.Response, []byte) {
	h.t.Helper()
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			h.t.Fatalf("marshal payload: %v", err)
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.server.URL+path, bodyReader)
	if err != nil {
		h.t.Fatalf("new request %s %s: %v", method, path, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		req.Header.Set("Origin", h.origin)
		if actor != nil && actor.CSRFToken != "" {
			req.Header.Set(security.CSRFHeaderName, actor.CSRFToken)
		}
	}

	client := http.DefaultClient
	if actor != nil && actor.Client != nil {
		client = actor.Client
	}
	resp, err := client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s failed: %v", method, path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, raw
}

func mustDecodeMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode JSON (%s): %v", string(raw), err)
	}
	return out
}
