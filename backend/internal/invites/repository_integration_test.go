package invites_test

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
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/database"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/projects"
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

func TestPostgresInviteTurnstileApprovalFlow_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping invites PostgreSQL integration tests")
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

	scriptBytes, err := os.ReadFile(filepath.Join("..", "..", "scripts", "setup_roles.sql"))
	if err != nil {
		t.Fatalf("read setup_roles.sql failed: %v", err)
	}
	if _, err := adminPool.Exec(ctx, string(scriptBytes)); err != nil {
		t.Fatalf("apply setup_roles.sql failed: %v", err)
	}

	const appPassword = "reqora_invites_int_pass"
	if _, err := adminPool.Exec(ctx, "ALTER ROLE reqora_app WITH PASSWORD '"+appPassword+"'"); err != nil {
		t.Fatalf("alter reqora_app password failed: %v", err)
	}

	parsed, err := url.Parse(adminDSN)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL failed: %v", err)
	}
	parsed.User = url.UserPassword("reqora_app", appPassword)
	appPool := openIntegrationPool(t, parsed.String())

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditRepo, err := audit.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("audit.NewPostgresRepository: %v", err)
	}
	auditSvc := audit.NewService(auditRepo, log)

	authRepo, err := auth.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("auth.NewPostgresRepository: %v", err)
	}
	now := time.Date(2026, 12, 22, 0, 20, 0, 0, time.UTC)

	ownerRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "inv-owner", Email: "owner@reqora.test", FullName: "Alex Owner"}, "owner@reqora.test", now)
	devRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "inv-dev", Email: "dev@reqora.test", FullName: "Maya Dev"}, "owner@reqora.test", now)
	clientARes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "inv-c1", Email: "c1@reqora.test", FullName: "Sam Client"}, "owner@reqora.test", now)
	clientBRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "inv-c2", Email: "c2@reqora.test", FullName: "Pat Client"}, "owner@reqora.test", now)

	owner := ownerRes.User
	dev := devRes.User
	clientA := clientARes.User
	clientB := clientBRes.User

	projectsRepo, _ := projects.NewPostgresRepository(appPool)
	projectsSvc, _ := projects.NewService(projects.ServiceDeps{Repo: projectsRepo, Audit: auditSvc, Logger: log, Now: func() time.Time { return now }})
	projectsHandler := projects.NewHandler(projects.HandlerDeps{Env: config.EnvTest, Service: projectsSvc, Logger: log})

	// Promote Maya to Developer and create project + assign Maya.
	if _, err := projectsSvc.UpdateUserGlobalRole(ctx, owner.ID, dev.ID, auth.RoleDeveloper, projects.RequestMeta{}); err != nil {
		t.Fatalf("promote developer: %v", err)
	}
	proj, err := projectsSvc.CreateProject(ctx, owner.ID, "Inventory System", "Warehouse tracker", projects.RequestMeta{})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := projectsSvc.AssignDeveloper(ctx, owner.ID, proj.ID, dev.ID, projects.RequestMeta{}); err != nil {
		t.Fatalf("assign developer: %v", err)
	}

	siteverify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("response") == "turnstile-ok" {
			_, _ = w.Write([]byte(`{"success":true,"hostname":"localhost"}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer siteverify.Close()

	verifier, _ := invites.NewHTTPTurnstileVerifier(invites.HTTPTurnstileConfig{
		SecretKey:  "pg-turnstile-secret",
		VerifyURL:  siteverify.URL,
		HTTPClient: siteverify.Client(),
	})
	invitesRepo, _ := invites.NewPostgresRepository(appPool)
	invitesSvc, _ := invites.NewService(invites.ServiceDeps{
		Repo:             invitesRepo,
		Turnstile:        verifier,
		TurnstileSiteKey: "pg-site-key",
		Audit:            auditSvc,
		Logger:           log,
		Now:              func() time.Time { return now },
	})
	invitesHandler := invites.NewHandler(invites.HandlerDeps{
		Env: config.EnvTest,
		TurnstileConfig: config.TurnstileConfig{
			SiteKey:                 "pg-site-key",
			SecretKey:               "pg-turnstile-secret",
			VerifyURL:               siteverify.URL,
			RateLimitInviteIPPerMin: 120,
			RateLimitInviteIPBurst:  40,
		},
		Service:         invitesSvc,
		ProjectsService: projectsSvc,
		Audit:           auditSvc,
		Logger:          log,
	})

	const csrfToken = "pg-invites-csrf-token-123456"
	csrfHash := security.HashToken(csrfToken)
	dbSessionMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawID := strings.TrimSpace(r.Header.Get("X-Test-User-ID"))
			if rawID == "" {
				next.ServeHTTP(w, r)
				return
			}
			uid := uuid.MustParse(rawID)
			var u auth.User
			var role string
			if err := appPool.QueryRow(r.Context(), `SELECT id, email, full_name, avatar_url, global_role FROM users WHERE id = $1`, uid).Scan(
				&u.ID, &u.Email, &u.FullName, &u.AvatarURL, &role,
			); err != nil {
				t.Fatalf("load user: %v", err)
			}
			u.GlobalRole = auth.GlobalRole(role)
			ctx := security.WithActorID(r.Context(), u.ID)
			ctx = security.WithCSRFHash(ctx, csrfHash)
			ctx = auth.WithSessionContext(ctx, auth.AuthenticatedSession{
				User:    u,
				Session: auth.Session{ID: uuid.New(), UserID: u.ID, CSRFSecretHash: csrfHash},
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}

	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 1000})
	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"http://localhost:5173"},
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    200,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  200,
			RateLimitMaxBuckets: 1000,
		},
		HealthChecker:     noopHealthChecker{},
		HealthTimeout:     time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: dbSessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			projectsHandler.RegisterRoutes(mux)
			invitesHandler.RegisterRoutes(mux, limiter)
		},
	})

	doReq := func(method, path string, actorID *uuid.UUID, body string) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		if actorID != nil {
			req.Header.Set("X-Test-User-ID", actorID.String())
		}
		if method != http.MethodGet {
			req.Header.Set("Origin", "http://localhost:5173")
			req.Header.Set(security.CSRFHeaderName, csrfToken)
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}

	// 1. Owner generates invite.
	createRec := doReq(http.MethodPost, "/api/projects/"+proj.ID.String()+"/invite", &owner.ID, ``)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create invite: %d %s", createRec.Code, createRec.Body.String())
	}
	var inv1 struct {
		Invite invites.ProjectInviteDTO `json:"invite"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &inv1)

	// 2. ClientA fails Turnstile -> 400 + audit; then succeeds -> 201 pending; duplicate -> 409.
	if rec := doReq(http.MethodPost, "/api/invites/"+inv1.Invite.Token+"/request", &clientA.ID, `{"turnstile_token":"invalid"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid Turnstile, got %d", rec.Code)
	}
	reqARec := doReq(http.MethodPost, "/api/invites/"+inv1.Invite.Token+"/request", &clientA.ID, `{"turnstile_token":"turnstile-ok"}`)
	if reqARec.Code != http.StatusCreated {
		t.Fatalf("submit clientA request: %d %s", reqARec.Code, reqARec.Body.String())
	}
	var arA struct {
		AccessRequest invites.AccessRequestDTO `json:"access_request"`
	}
	_ = json.Unmarshal(reqARec.Body.Bytes(), &arA)

	if rec := doReq(http.MethodPost, "/api/invites/"+inv1.Invite.Token+"/request", &clientA.ID, `{"turnstile_token":"turnstile-ok"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate pending, got %d", rec.Code)
	}

	reqBRec := doReq(http.MethodPost, "/api/invites/"+inv1.Invite.Token+"/request", &clientB.ID, `{"turnstile_token":"turnstile-ok"}`)
	if reqBRec.Code != http.StatusCreated {
		t.Fatalf("submit clientB request: %d", reqBRec.Code)
	}
	var arB struct {
		AccessRequest invites.AccessRequestDTO `json:"access_request"`
	}
	_ = json.Unmarshal(reqBRec.Body.Bytes(), &arB)

	// 3. Neither pending client can access project.
	if rec := doReq(http.MethodGet, "/api/projects/"+proj.ID.String(), &clientA.ID, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for pending clientA, got %d", rec.Code)
	}

	// 4. Assigned Developer approves clientA and declines clientB.
	if rec := doReq(http.MethodPost, "/api/projects/"+proj.ID.String()+"/access-requests/"+arA.AccessRequest.ID+"/approve", &dev.ID, ``); rec.Code != http.StatusOK {
		t.Fatalf("approve clientA: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/projects/"+proj.ID.String()+"/access-requests/"+arB.AccessRequest.ID+"/decline", &dev.ID, ``); rec.Code != http.StatusOK {
		t.Fatalf("decline clientB: %d %s", rec.Code, rec.Body.String())
	}

	// 5. ClientA now accesses project (200); ClientB still blocked (404).
	if rec := doReq(http.MethodGet, "/api/projects/"+proj.ID.String(), &clientA.ID, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for approved clientA, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/projects/"+proj.ID.String(), &clientB.ID, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for declined clientB, got %d", rec.Code)
	}

	// 6. Atomic rotate + revoke invalidates old tokens while keeping ClientA active.
	rotRec := doReq(http.MethodPost, "/api/projects/"+proj.ID.String()+"/invite/rotate", &owner.ID, ``)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("rotate invite: %d", rotRec.Code)
	}
	var inv2 struct {
		Invite invites.ProjectInviteDTO `json:"invite"`
	}
	_ = json.Unmarshal(rotRec.Body.Bytes(), &inv2)
	if rec := doReq(http.MethodGet, "/api/invites/"+inv1.Invite.Token, nil, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 old invite after rotate, got %d", rec.Code)
	}
	if rec := doReq(http.MethodDelete, "/api/projects/"+proj.ID.String()+"/invite", &owner.ID, ``); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke invite: %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/invites/"+inv2.Invite.Token, nil, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 revoked invite, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/projects/"+proj.ID.String(), &clientA.ID, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected approved clientA to retain access after revoke, got %d", rec.Code)
	}

	// 7. Verify all canonical audit_logs rows persisted under reqora_app.
	for _, evType := range []audit.EventType{
		audit.EventInviteCreated,
		audit.EventInviteRotated,
		audit.EventInviteRevoked,
		audit.EventSecurityTurnstileFailed,
		audit.EventAccessRequested,
		audit.EventAccessApproved,
		audit.EventAccessDeclined,
	} {
		var count int
		if err := appPool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event_type = $1`, string(evType)).Scan(&count); err != nil || count == 0 {
			t.Fatalf("expected audit_logs entry for %s (count=%d, err=%v)", evType, count, err)
		}
	}
}
