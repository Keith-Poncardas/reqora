package projects_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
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
	"reqora/backend/internal/id"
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

func TestPostgresProjectsRBACLifecycle_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping projects PostgreSQL integration tests")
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

	const appPassword = "reqora_projects_int_pass"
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
	now := time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)

	ownerRes, err := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{
		GoogleSub: "sub-owner", Email: "owner@reqora.test", FullName: "Alex Owner", AvatarURL: "https://lh3.googleusercontent.com/owner",
	}, "owner@reqora.test", now)
	if err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	devCandRes, err := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{
		GoogleSub: "sub-dev", Email: "maya_50%@reqora.test", FullName: "Maya Dev", AvatarURL: "https://lh3.googleusercontent.com/dev",
	}, "owner@reqora.test", now)
	if err != nil {
		t.Fatalf("seed dev candidate: %v", err)
	}
	clientRes, err := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{
		GoogleSub: "sub-client", Email: "sam@reqora.test", FullName: "Sam Client", AvatarURL: "https://lh3.googleusercontent.com/client",
	}, "owner@reqora.test", now)
	if err != nil {
		t.Fatalf("seed client: %v", err)
	}

	owner := ownerRes.User
	dev := devCandRes.User
	client := clientRes.User

	projectsRepo, err := projects.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("projects.NewPostgresRepository: %v", err)
	}
	projectsSvc, err := projects.NewService(projects.ServiceDeps{
		Repo:   projectsRepo,
		Audit:  auditSvc,
		Logger: log,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}
	projectsHandler := projects.NewHandler(projects.HandlerDeps{
		Env:     config.EnvTest,
		Service: projectsSvc,
		Logger:  log,
	})

	// Dynamic user map reloaded from DB per request so global_role updates take
	// effect immediately just like real SessionMiddleware.
	const csrfToken = "pg-integration-csrf-token-123456"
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
				t.Fatalf("load session user: %v", err)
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
		SessionMiddleware: dbSessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			projectsHandler.RegisterRoutes(mux)
		},
	})

	// 1. Owner creates Project A and Project B.
	recA := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrfToken, `{"name":"Inventory System","description":"Warehouse portal"}`)
	if recA.Code != http.StatusCreated {
		t.Fatalf("create Project A: %d %s", recA.Code, recA.Body.String())
	}
	var payloadA struct {
		Project projects.ProjectDTO `json:"project"`
	}
	_ = json.Unmarshal(recA.Body.Bytes(), &payloadA)
	projAID := uuid.MustParse(payloadA.Project.ID)

	recB := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrfToken, `{"name":"Client CRM","description":"Active project"}`)
	if recB.Code != http.StatusCreated {
		t.Fatalf("create Project B: %d %s", recB.Code, recB.Body.String())
	}
	var payloadB struct {
		Project projects.ProjectDTO `json:"project"`
	}
	_ = json.Unmarshal(recB.Body.Bytes(), &payloadB)
	projBID := uuid.MustParse(payloadB.Project.ID)

	// 2. Owner searches users with literal '%' character (verifies ILIKE escaping).
	searchRec := doReq(app, http.MethodGet, "/api/admin/users?q=50%25", &owner.ID, "", "")
	if searchRec.Code != http.StatusOK {
		t.Fatalf("search admin users: %d %s", searchRec.Code, searchRec.Body.String())
	}
	var searchResp struct {
		Users []projects.PlatformUserDTO `json:"users"`
	}
	_ = json.Unmarshal(searchRec.Body.Bytes(), &searchResp)
	if len(searchResp.Users) != 1 || searchResp.Users[0].ID != dev.ID.String() {
		t.Fatalf("expected literal '50%%' search to match only Maya, got %+v", searchResp.Users)
	}

	// 3. Assigning a client before promotion fails with 400 user_not_developer.
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/members/developers", &owner.ID, csrfToken, `{"user_id":"`+dev.ID.String()+`"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 assigning non-developer, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Promote Maya to developer, assign to Project A, enroll Sam as client on Project A.
	if rec := doReq(app, http.MethodPatch, "/api/admin/users/"+dev.ID.String()+"/role", &owner.ID, csrfToken, `{"global_role":"developer"}`); rec.Code != http.StatusOK {
		t.Fatalf("promote developer: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/members/developers", &owner.ID, csrfToken, `{"user_id":"`+dev.ID.String()+`"}`); rec.Code != http.StatusCreated {
		t.Fatalf("assign developer: %d %s", rec.Code, rec.Body.String())
	}
	// Duplicate assignment fails with 409.
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/members/developers", &owner.ID, csrfToken, `{"user_id":"`+dev.ID.String()+`"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate developer assignment, got %d", rec.Code)
	}

	// Developer sees only Project A, gets 404 on Project B.
	if rec := doReq(app, http.MethodGet, "/api/projects/"+projBID.String(), &dev.ID, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unassigned developer on Project B, got %d", rec.Code)
	}

	// Enroll Sam as an active client on Project A and create historical request,
	// comment, and chat message attributed to Sam.
	clientMemberID, _ := id.NewV7()
	if _, err := appPool.Exec(ctx, `INSERT INTO project_members (id, project_id, user_id, role, added_by, created_at) VALUES ($1,$2,$3,'client',$4,$5)`,
		clientMemberID, projAID, client.ID, owner.ID, now); err != nil {
		t.Fatalf("seed client member: %v", err)
	}
	reqID, _ := id.NewV7()
	if _, err := appPool.Exec(ctx, `INSERT INTO requests (id, project_id, submitted_by, title, description, request_type) VALUES ($1,$2,$3,'Barcode bug','Scanner skips leading zero','bug_report')`,
		reqID, projAID, client.ID); err != nil {
		t.Fatalf("seed historical request: %v", err)
	}
	commentID, _ := id.NewV7()
	if _, err := appPool.Exec(ctx, `INSERT INTO request_comments (id, request_id, project_id, author_id, body) VALUES ($1,$2,$3,$4,'Confirmed on handheld device')`,
		commentID, reqID, projAID, client.ID); err != nil {
		t.Fatalf("seed historical comment: %v", err)
	}
	chatID, _ := id.NewV7()
	if _, err := appPool.Exec(ctx, `INSERT INTO chat_messages (id, project_id, sender_id, body) VALUES ($1,$2,$3,'Hello team')`,
		chatID, projAID, client.ID); err != nil {
		t.Fatalf("seed historical chat: %v", err)
	}

	// 5. Remove Sam -> immediate 404 API revocation while preserving all history.
	if rec := doReq(app, http.MethodDelete, "/api/projects/"+projAID.String()+"/members/"+client.ID.String(), &owner.ID, csrfToken, ``); rec.Code != http.StatusNoContent {
		t.Fatalf("remove client member: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(app, http.MethodGet, "/api/projects/"+projAID.String(), &client.ID, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected immediate 404 after client removal, got %d", rec.Code)
	}
	var reqAuthor, commentAuthor, chatSender uuid.UUID
	var removedAt *time.Time
	if err := appPool.QueryRow(ctx, `SELECT submitted_by FROM requests WHERE id = $1`, reqID).Scan(&reqAuthor); err != nil || reqAuthor != client.ID {
		t.Fatalf("historical request attribution lost: err=%v author=%v", err, reqAuthor)
	}
	if err := appPool.QueryRow(ctx, `SELECT author_id FROM request_comments WHERE id = $1`, commentID).Scan(&commentAuthor); err != nil || commentAuthor != client.ID {
		t.Fatalf("historical comment attribution lost: err=%v author=%v", err, commentAuthor)
	}
	if err := appPool.QueryRow(ctx, `SELECT sender_id FROM chat_messages WHERE id = $1`, chatID).Scan(&chatSender); err != nil || chatSender != client.ID {
		t.Fatalf("historical chat attribution lost: err=%v sender=%v", err, chatSender)
	}
	if err := appPool.QueryRow(ctx, `SELECT removed_at FROM project_members WHERE id = $1`, clientMemberID).Scan(&removedAt); err != nil || removedAt == nil {
		t.Fatalf("expected soft-removed project_members row preserved with removed_at, err=%v", err)
	}

	// 6. Owner cannot be removed from a project.
	if rec := doReq(app, http.MethodDelete, "/api/projects/"+projAID.String()+"/members/"+owner.ID.String(), &owner.ID, csrfToken, ``); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 removing owner, got %d", rec.Code)
	}

	// 7. Re-assigning a removed developer works cleanly; demoting developer revokes access immediately.
	if rec := doReq(app, http.MethodDelete, "/api/projects/"+projAID.String()+"/members/"+dev.ID.String(), &owner.ID, csrfToken, ``); rec.Code != http.StatusNoContent {
		t.Fatalf("remove dev: %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/members/developers", &owner.ID, csrfToken, `{"user_id":"`+dev.ID.String()+`"}`); rec.Code != http.StatusCreated {
		t.Fatalf("re-assign previously removed dev: %d %s", rec.Code, rec.Body.String())
	}
	demoteRec := doReq(app, http.MethodPatch, "/api/admin/users/"+dev.ID.String()+"/role", &owner.ID, csrfToken, `{"global_role":"client"}`)
	if demoteRec.Code != http.StatusOK || !strings.Contains(demoteRec.Body.String(), `"revoked_project_count":1`) {
		t.Fatalf("demote developer: %d %s", demoteRec.Code, demoteRec.Body.String())
	}
	if rec := doReq(app, http.MethodGet, "/api/projects/"+projAID.String(), &dev.ID, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected immediate 404 after developer demotion, got %d", rec.Code)
	}

	// 8. Edit, Archive, block writes, Unarchive, re-Archive, and Hard-Delete Project A.
	if rec := doReq(app, http.MethodPatch, "/api/projects/"+projAID.String(), &owner.ID, csrfToken, `{"name":"Inventory v2"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"Inventory V2"`) {
		t.Fatalf("edit project (expected Title Case Inventory V2): %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/delete", &owner.ID, csrfToken, `{"confirm_name":"Inventory V2"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting active project, got %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/archive", &owner.ID, csrfToken, ``); rec.Code != http.StatusOK {
		t.Fatalf("archive project: %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPatch, "/api/projects/"+projAID.String(), &owner.ID, csrfToken, `{"description":"blocked"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 patching archived project, got %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/unarchive", &owner.ID, csrfToken, ``); rec.Code != http.StatusOK {
		t.Fatalf("unarchive project: %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/archive", &owner.ID, csrfToken, ``); rec.Code != http.StatusOK {
		t.Fatalf("re-archive project: %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPost, "/api/projects/"+projAID.String()+"/delete", &owner.ID, csrfToken, `{"confirm_name":"Inventory V2"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("delete archived project under reqora_app: %d %s", rec.Code, rec.Body.String())
	}

	// 9. Verify all canonical audit events exist AND prior Project A audit rows
	// survived deletion with project_id IS NULL.
	expectedEvents := []audit.EventType{
		audit.EventProjectCreated,
		audit.EventProjectUpdated,
		audit.EventProjectArchived,
		audit.EventProjectUnarchived,
		audit.EventProjectDeleted,
		audit.EventRoleChanged,
		audit.EventMemberAdded,
		audit.EventMemberRemoved,
	}
	for _, evType := range expectedEvents {
		var count int
		if err := appPool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event_type = $1`, string(evType)).Scan(&count); err != nil {
			t.Fatalf("query audit_logs for %s: %v", evType, err)
		}
		if count == 0 {
			t.Fatalf("expected at least 1 audit_logs entry for %s", evType)
		}
	}

	var survivedCount int
	if err := appPool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE target_id = $1 AND project_id IS NULL`, projAID).Scan(&survivedCount); err != nil {
		t.Fatalf("query survived audit_logs: %v", err)
	}
	// Created, updated, archived (x2), unarchived, deleted = 6 rows with target_id = projAID and project_id IS NULL.
	if survivedCount < 6 {
		t.Fatalf("expected >= 6 preserved audit rows for deleted project %s with project_id IS NULL, got %d", projAID, survivedCount)
	}
}
