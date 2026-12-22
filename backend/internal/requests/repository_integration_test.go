package requests_test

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
	"reqora/backend/internal/projects"
	"reqora/backend/internal/requests"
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

func TestPostgresRequestsCRUDLifecycle_ReqoraApp(t *testing.T) {
	adminDSN := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if adminDSN == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping requests PostgreSQL integration tests")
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

	const appPassword = "reqora_requests_int_pass"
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
	now := time.Date(2026, 12, 22, 4, 15, 0, 0, time.UTC)

	ownerRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "req-owner", Email: "owner@reqora.test", FullName: "Alex Owner", AvatarURL: "https://lh3.googleusercontent.com/owner"}, "owner@reqora.test", now)
	clientARes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "req-c1", Email: "c1@reqora.test", FullName: "Sam Client", AvatarURL: "https://lh3.googleusercontent.com/c1"}, "owner@reqora.test", now)
	clientBRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "req-c2", Email: "c2@reqora.test", FullName: "Pat Client", AvatarURL: "https://lh3.googleusercontent.com/c2"}, "owner@reqora.test", now)
	outsiderRes, _ := authRepo.UpsertGoogleUser(ctx, auth.GoogleIdentity{GoogleSub: "req-out", Email: "out@reqora.test", FullName: "Outside Client"}, "owner@reqora.test", now)

	projectsRepo, err := projects.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("projects.NewPostgresRepository: %v", err)
	}
	projectsSvc, err := projects.NewService(projects.ServiceDeps{Repo: projectsRepo, Audit: auditSvc, Logger: log})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}

	proj, err := projectsRepo.CreateProject(ctx, ownerRes.User.ID, "Portal Alpha", "Main client workspace", now)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	// Approve Client A and Client B as active project clients.
	for _, cid := range []uuid.UUID{clientARes.User.ID, clientBRes.User.ID} {
		if _, err := appPool.Exec(ctx, `INSERT INTO project_members (id, project_id, user_id, role, added_by, created_at) VALUES ($1, $2, $3, 'client', $4, $5)`,
			uuid.New(), proj.ID, cid, ownerRes.User.ID, now); err != nil {
			t.Fatalf("seed project_members: %v", err)
		}
	}

	reqRepo, err := requests.NewPostgresRepository(appPool)
	if err != nil {
		t.Fatalf("requests.NewPostgresRepository: %v", err)
	}
	reqSvc, err := requests.NewService(requests.ServiceDeps{Repo: reqRepo, Audit: auditSvc, Logger: log})
	if err != nil {
		t.Fatalf("requests.NewService: %v", err)
	}
	reqHandler := requests.NewHandler(requests.HandlerDeps{
		Env:             config.EnvTest,
		Service:         reqSvc,
		ProjectsService: projectsSvc,
		Logger:          log,
	})

	const csrfToken = "pg-requests-csrf-token-123456"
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

	handler := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:         []string{"http://localhost:5173"},
			MaxBodyBytes:           64 * 1024,
			RateLimitIPPerMin:      1000,
			RateLimitIPBurst:       1000,
			RateLimitUserPerMin:    1000,
			RateLimitUserBurst:     1000,
			RateLimitMaxBuckets:    1000,
			RateLimitAuditCooldown: time.Minute,
		},
		HealthChecker:     noopHealthChecker{},
		Audit:             auditSvc,
		Logger:            log,
		SessionMiddleware: dbSessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			reqHandler.RegisterRoutes(mux)
		},
	})

	doReq := func(method, path string, userID uuid.UUID, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if method != http.MethodGet {
			r.Header.Set("Origin", "http://localhost:5173")
			r.Header.Set(security.CSRFHeaderName, csrfToken)
		}
		r.Header.Set("X-Test-User-ID", userID.String())
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}

	base := "/api/projects/" + proj.ID.String() + "/requests"

	// 1. Client A submits a request with malicious HTML that gets sanitized server-side.
	createRec := doReq(http.MethodPost, base, clientARes.User.ID, `{
		"title": "Invoice PDF truncated",
		"description": "<script>alert(1)</script>Please fix **PDF** margins on [link](https://portal.example.com/invoices).",
		"request_type": "bug_report",
		"reference_url": "https://portal.example.com/invoices/42"
	}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createdEnv struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(createRec.Body.Bytes())).Decode(&createdEnv)
	if strings.Contains(createdEnv.Request.Description, "<script") {
		t.Fatalf("expected script tag stripped before PostgreSQL persistence")
	}

	// 2. Client B views all project requests (multi-client visibility) and outsider gets 404.
	listRec := doReq(http.MethodGet, base, clientBRes.User.ID, "")
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), createdEnv.Request.ID) {
		t.Fatalf("expected clientB to view clientA request, got %d: %s", listRec.Code, listRec.Body.String())
	}
	if outRec := doReq(http.MethodGet, base, outsiderRes.User.ID, ""); outRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unapproved outsider, got %d", outRec.Code)
	}

	// 3. Client B cannot edit Client A's request (403); Client A edits while Submitted (200).
	if forb := doReq(http.MethodPatch, base+"/"+createdEnv.Request.ID, clientBRes.User.ID, `{"title":"Unauthorized"}`); forb.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-submitter edit, got %d", forb.Code)
	}
	editRec := doReq(http.MethodPatch, base+"/"+createdEnv.Request.ID, clientARes.User.ID, `{"title":"Invoice PDF cut off on right edge","reference_url":""}`)
	if editRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for submitter edit, got %d: %s", editRec.Code, editRec.Body.String())
	}

	// 4. Create second request, test RBAC (client 403), mandatory decline_reason (400),
	//    Owner decline (200) -> reopen to under_review (200 clearing decline_reason),
	//    verify 409 on client edit/withdraw once moved beyond Submitted, and test ?since=.
	createRec2 := doReq(http.MethodPost, base, clientARes.User.ID, `{"title":"Dark mode polish","description":"Minor contrast tweak","request_type":"improvement"}`)
	var createdEnv2 struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(createRec2.Body.Bytes())).Decode(&createdEnv2)

	// Capture watermark before status transition + withdrawal.
	watermarkRec := doReq(http.MethodGet, base, ownerRes.User.ID, "")
	var watermarkEnv struct {
		ServerTime string `json:"server_time"`
	}
	_ = json.NewDecoder(bytes.NewReader(watermarkRec.Body.Bytes())).Decode(&watermarkEnv)

	statusPath2 := base + "/" + createdEnv2.Request.ID + "/status"
	if clientMove := doReq(http.MethodPatch, statusPath2, clientARes.User.ID, `{"status":"under_review"}`); clientMove.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when client tries status transition, got %d", clientMove.Code)
	}
	if badDecline := doReq(http.MethodPatch, statusPath2, ownerRes.User.ID, `{"status":"declined"}`); badDecline.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 declining without explanation, got %d", badDecline.Code)
	}
	if okDecline := doReq(http.MethodPatch, statusPath2, ownerRes.User.ID, `{"status":"declined","decline_reason":"Deferred to phase 2"}`); okDecline.Code != http.StatusOK {
		t.Fatalf("expected 200 declining request, got %d: %s", okDecline.Code, okDecline.Body.String())
	}
	reopenRec := doReq(http.MethodPatch, statusPath2, ownerRes.User.ID, `{"status":"under_review"}`)
	if reopenRec.Code != http.StatusOK {
		t.Fatalf("expected 200 reopening declined request, got %d: %s", reopenRec.Code, reopenRec.Body.String())
	}
	var reopenedEnv struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(reopenRec.Body.Bytes())).Decode(&reopenedEnv)
	if reopenedEnv.Request.DeclineReason != nil || reopenedEnv.Request.StatusUpdatedByName == nil || *reopenedEnv.Request.StatusUpdatedByName != "Alex Owner" {
		t.Fatalf("expected cleared decline_reason and hydrated status_updated_by_name, got %+v", reopenedEnv.Request)
	}

	if lockedEdit := doReq(http.MethodPatch, base+"/"+createdEnv2.Request.ID, clientARes.User.ID, `{"title":"Locked"}`); lockedEdit.Code != http.StatusConflict {
		t.Fatalf("expected 409 editing under_review request, got %d", lockedEdit.Code)
	}
	if lockedWD := doReq(http.MethodPost, base+"/"+createdEnv2.Request.ID+"/withdraw", clientARes.User.ID, ""); lockedWD.Code != http.StatusConflict {
		t.Fatalf("expected 409 withdrawing under_review request, got %d", lockedWD.Code)
	}

	// 5. Submitter withdraws first request while Submitted -> 200, then excluded from GET (404),
	//    and ?since= returns req2 as updated and req1 in withdrawn_ids.
	wdRec := doReq(http.MethodPost, base+"/"+createdEnv.Request.ID+"/withdraw", clientARes.User.ID, "")
	if wdRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on withdraw, got %d: %s", wdRec.Code, wdRec.Body.String())
	}
	if goneRec := doReq(http.MethodGet, base+"/"+createdEnv.Request.ID, clientARes.User.ID, ""); goneRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after withdrawal, got %d", goneRec.Code)
	}
	sinceRec := doReq(http.MethodGet, base+"?since="+url.QueryEscape(watermarkEnv.ServerTime), ownerRes.User.ID, "")
	if sinceRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ?since= catch-up, got %d: %s", sinceRec.Code, sinceRec.Body.String())
	}
	var sinceEnv struct {
		Requests     []requests.RequestDTO `json:"requests"`
		WithdrawnIDs []string              `json:"withdrawn_ids"`
	}
	_ = json.NewDecoder(bytes.NewReader(sinceRec.Body.Bytes())).Decode(&sinceEnv)
	if len(sinceEnv.Requests) != 1 || sinceEnv.Requests[0].ID != createdEnv2.Request.ID {
		t.Fatalf("expected only req2 in ?since= catch-up, got %+v", sinceEnv.Requests)
	}
	if len(sinceEnv.WithdrawnIDs) != 1 || sinceEnv.WithdrawnIDs[0] != createdEnv.Request.ID {
		t.Fatalf("expected req1 in ?since= withdrawn_ids, got %+v", sinceEnv.WithdrawnIDs)
	}

	// 5b. Per-request comments lifecycle, cross-project API + composite FK isolation,
	//     author-only soft-delete, historical attribution, and updated_at/comment_count sync.
	projB, err := projectsRepo.CreateProject(ctx, ownerRes.User.ID, "Portal Beta", "Isolated project", now)
	if err != nil {
		t.Fatalf("CreateProject B: %v", err)
	}
	commentsPath2 := base + "/" + createdEnv2.Request.ID + "/comments"
	c1Rec := doReq(http.MethodPost, commentsPath2, clientARes.User.ID, `{"body":"<script>alert(1)</script>Please include dark header contrast."}`)
	if c1Rec.Code != http.StatusCreated {
		t.Fatalf("create comment 1 failed: %d %s", c1Rec.Code, c1Rec.Body.String())
	}
	var c1Env struct {
		Comment      requests.RequestCommentDTO `json:"comment"`
		CommentCount int                        `json:"comment_count"`
	}
	_ = json.NewDecoder(bytes.NewReader(c1Rec.Body.Bytes())).Decode(&c1Env)
	if c1Env.CommentCount != 1 || c1Env.Comment.AuthorRole != "client" || strings.Contains(c1Env.Comment.Body, "<script") {
		t.Fatalf("unexpected comment 1 response: %+v", c1Env)
	}

	c2Rec := doReq(http.MethodPost, commentsPath2, ownerRes.User.ID, `{"body":"Acknowledged — scheduled for review."}`)
	if c2Rec.Code != http.StatusCreated {
		t.Fatalf("create comment 2 failed: %d %s", c2Rec.Code, c2Rec.Body.String())
	}

	// Cross-project API requestId mismatch rejected with 404.
	crossCommentsPath := "/api/projects/" + projB.ID.String() + "/requests/" + createdEnv2.Request.ID + "/comments"
	if crossRec := doReq(http.MethodGet, crossCommentsPath, ownerRes.User.ID, ""); crossRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-project GET comments, got %d", crossRec.Code)
	}
	// Direct PostgreSQL composite FK (fk_request_comments_request_project) rejects mismatched (request_id, project_id).
	if _, fkErr := appPool.Exec(ctx,
		`INSERT INTO request_comments (id, request_id, project_id, author_id, body, created_at, updated_at) VALUES ($1, $2, $3, $4, 'cross-project bypass', $5, $5)`,
		uuid.New(), uuid.MustParse(createdEnv2.Request.ID), projB.ID, ownerRes.User.ID, now); fkErr == nil {
		t.Fatalf("expected composite FK fk_request_comments_request_project to reject cross-project comment insert")
	}

	// Non-author (Owner) cannot delete Client A's comment (403); Client A soft-deletes own comment (200).
	if forbDel := doReq(http.MethodDelete, commentsPath2+"/"+c1Env.Comment.ID, ownerRes.User.ID, ""); forbDel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on non-author comment delete, got %d", forbDel.Code)
	}
	if okDel := doReq(http.MethodDelete, commentsPath2+"/"+c1Env.Comment.ID, clientARes.User.ID, ""); okDel.Code != http.StatusOK {
		t.Fatalf("expected 200 on author comment soft-delete, got %d: %s", okDel.Code, okDel.Body.String())
	}

	// 6. Archive project -> GET remains 200, POST create, PATCH status, and POST comment return 409 project_archived.
	if _, err := projectsRepo.ArchiveProject(ctx, proj.ID, now.Add(time.Minute)); err != nil {
		t.Fatalf("ArchiveProject: %v", err)
	}
	if archList := doReq(http.MethodGet, base, clientARes.User.ID, ""); archList.Code != http.StatusOK {
		t.Fatalf("expected 200 reading archived project requests, got %d", archList.Code)
	}
	if archComments := doReq(http.MethodGet, commentsPath2, clientARes.User.ID, ""); archComments.Code != http.StatusOK {
		t.Fatalf("expected 200 reading archived project comments, got %d", archComments.Code)
	}
	if archCreate := doReq(http.MethodPost, base, clientARes.User.ID, `{"title":"Archived test","description":"Blocked","request_type":"other"}`); archCreate.Code != http.StatusConflict {
		t.Fatalf("expected 409 creating request in archived project, got %d", archCreate.Code)
	}
	if archStatus := doReq(http.MethodPatch, statusPath2, ownerRes.User.ID, `{"status":"completed"}`); archStatus.Code != http.StatusConflict {
		t.Fatalf("expected 409 transitioning status in archived project, got %d", archStatus.Code)
	}
	if archCommentPost := doReq(http.MethodPost, commentsPath2, ownerRes.User.ID, `{"body":"Blocked on archived"}`); archCommentPost.Code != http.StatusConflict {
		t.Fatalf("expected 409 creating comment in archived project, got %d", archCommentPost.Code)
	}

	// 7. Verify append-only audit_logs entries recorded under reqora_app.
	var auditCount int
	if err := appPool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE project_id = $1 AND event_type IN ('request.created','request.updated','request.withdrawn','request.status_changed','request.comment_created','request.comment_deleted')`, proj.ID).Scan(&auditCount); err != nil {
		t.Fatalf("query audit_logs: %v", err)
	}
	if auditCount != 9 {
		t.Fatalf("expected 9 request+comment audit_logs rows, got %d", auditCount)
	}
}
