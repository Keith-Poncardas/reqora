package requests_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/id"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/requests"
	"reqora/backend/internal/security"
)

type noopHealthChecker struct{}

func (noopHealthChecker) Check(context.Context) error { return nil }

type memAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (m *memAuditRecorder) Record(_ context.Context, event audit.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	return nil
}

func (m *memAuditRecorder) countByType(et audit.EventType) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, ev := range m.events {
		if ev.EventType == et {
			n++
		}
	}
	return n
}

type memProjectsRepo struct {
	mu       sync.Mutex
	projects map[uuid.UUID]projects.Project
	members  map[uuid.UUID]map[uuid.UUID]auth.GlobalRole
}

func newMemProjectsRepo() *memProjectsRepo {
	return &memProjectsRepo{
		projects: make(map[uuid.UUID]projects.Project),
		members:  make(map[uuid.UUID]map[uuid.UUID]auth.GlobalRole),
	}
}

func (m *memProjectsRepo) addProject(p projects.Project) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.projects[p.ID] = p
	if m.members[p.ID] == nil {
		m.members[p.ID] = make(map[uuid.UUID]auth.GlobalRole)
	}
}

func (m *memProjectsRepo) addMember(projectID, userID uuid.UUID, role auth.GlobalRole) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.members[projectID] == nil {
		m.members[projectID] = make(map[uuid.UUID]auth.GlobalRole)
	}
	m.members[projectID][userID] = role
}

func (m *memProjectsRepo) setArchived(projectID uuid.UUID, archived bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[projectID]
	if archived {
		now := time.Now().UTC()
		p.ArchivedAt = &now
	} else {
		p.ArchivedAt = nil
	}
	m.projects[projectID] = p
}

func (m *memProjectsRepo) ResolveProjectAccess(_ context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if globalRole == auth.RoleOwner {
		p.MyRole = auth.RoleOwner
		return p, nil
	}
	role, isMember := m.members[projectID][userID]
	if !isMember {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	p.MyRole = role
	return p, nil
}
func (m *memProjectsRepo) ListProjectsForUser(context.Context, uuid.UUID, auth.GlobalRole) ([]projects.Project, error) {
	return nil, nil
}
func (m *memProjectsRepo) CreateProject(context.Context, uuid.UUID, string, string, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (m *memProjectsRepo) UpdateProject(context.Context, uuid.UUID, string, string, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (m *memProjectsRepo) ArchiveProject(context.Context, uuid.UUID, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (m *memProjectsRepo) UnarchiveProject(context.Context, uuid.UUID, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (m *memProjectsRepo) DeleteArchivedProject(context.Context, uuid.UUID, string) (projects.Project, error) {
	return projects.Project{}, nil
}
func (m *memProjectsRepo) ListProjectMembers(context.Context, uuid.UUID) ([]projects.ProjectMember, error) {
	return nil, nil
}
func (m *memProjectsRepo) AssignDeveloper(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, time.Time) (projects.ProjectMember, error) {
	return projects.ProjectMember{}, nil
}
func (m *memProjectsRepo) RemoveMember(context.Context, uuid.UUID, uuid.UUID, time.Time) (auth.GlobalRole, error) {
	return "", nil
}
func (m *memProjectsRepo) ListPlatformUsers(context.Context, *auth.GlobalRole, string) ([]projects.PlatformUser, error) {
	return nil, nil
}
func (m *memProjectsRepo) UpdateUserGlobalRole(context.Context, uuid.UUID, auth.GlobalRole, time.Time) (projects.UpdateGlobalRoleResult, error) {
	return projects.UpdateGlobalRoleResult{}, nil
}

type memRequestsRepo struct {
	mu           sync.Mutex
	projectsRepo *memProjectsRepo
	users        map[uuid.UUID]auth.User
	items        map[uuid.UUID]requests.Request
	comments     map[uuid.UUID]requests.RequestComment
}

func newMemRequestsRepo(pr *memProjectsRepo, users map[uuid.UUID]auth.User) *memRequestsRepo {
	return &memRequestsRepo{
		projectsRepo: pr,
		users:        users,
		items:        make(map[uuid.UUID]requests.Request),
		comments:     make(map[uuid.UUID]requests.RequestComment),
	}
}

func (r *memRequestsRepo) setStatus(requestID uuid.UUID, status requests.RequestStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item := r.items[requestID]
	item.Status = status
	r.items[requestID] = item
}

func (r *memRequestsRepo) isProjectArchived(projectID uuid.UUID) (bool, bool) {
	r.projectsRepo.mu.Lock()
	defer r.projectsRepo.mu.Unlock()
	p, ok := r.projectsRepo.projects[projectID]
	if !ok {
		return false, false
	}
	return p.ArchivedAt != nil, true
}

func (r *memRequestsRepo) Create(_ context.Context, projectID, submittedBy uuid.UUID, input requests.CreateRequestInput, now time.Time) (requests.Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.Request{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.Request{}, requests.ErrProjectArchived
	}
	reqID, _ := id.NewV7()
	u := r.users[submittedBy]
	item := requests.Request{
		ID:                   reqID,
		ProjectID:            projectID,
		SubmittedBy:          submittedBy,
		SubmittedByName:      u.FullName,
		SubmittedByAvatarURL: u.AvatarURL,
		Title:                input.Title,
		Description:          input.Description,
		RequestType:          input.RequestType,
		ReferenceURL:         input.ReferenceURL,
		Status:               requests.StatusSubmitted,
		CreatedAt:            now.UTC(),
		UpdatedAt:            now.UTC(),
	}
	r.items[reqID] = item
	return item, nil
}

func (r *memRequestsRepo) List(_ context.Context, projectID uuid.UUID, filter requests.ListRequestsFilter) (requests.ListRequestsResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]requests.Request, 0)
	withdrawn := make([]uuid.UUID, 0)
	for _, item := range r.items {
		if item.ProjectID != projectID {
			continue
		}
		if item.WithdrawnAt != nil {
			if filter.Since != nil && item.UpdatedAt.After(*filter.Since) {
				withdrawn = append(withdrawn, item.ID)
			}
			continue
		}
		if filter.Status != nil && item.Status != *filter.Status {
			continue
		}
		if filter.Type != nil && item.RequestType != *filter.Type {
			continue
		}
		if filter.Since != nil && !item.UpdatedAt.After(*filter.Since) {
			continue
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID.String() > out[j].ID.String()
	})
	return requests.ListRequestsResult{
		Requests:     out,
		WithdrawnIDs: withdrawn,
	}, nil
}

func (r *memRequestsRepo) GetByID(_ context.Context, projectID, requestID uuid.UUID) (requests.Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.Request{}, requests.ErrRequestNotFound
	}
	return item, nil
}

func (r *memRequestsRepo) Update(_ context.Context, projectID, requestID, actorID uuid.UUID, input requests.UpdateRequestInput, now time.Time) (requests.Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.Request{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.Request{}, requests.ErrProjectArchived
	}
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.Request{}, requests.ErrRequestNotFound
	}
	if item.SubmittedBy != actorID {
		return requests.Request{}, requests.ErrNotSubmitter
	}
	if item.Status != requests.StatusSubmitted {
		return requests.Request{}, requests.ErrRequestNotEditable
	}
	if input.Title != nil {
		item.Title = *input.Title
	}
	if input.Description != nil {
		item.Description = *input.Description
	}
	if input.RequestType != nil {
		item.RequestType = *input.RequestType
	}
	if input.ReferenceURLSet {
		item.ReferenceURL = input.ReferenceURL
	}
	item.UpdatedAt = now.UTC()
	r.items[requestID] = item
	return item, nil
}

func (r *memRequestsRepo) Withdraw(_ context.Context, projectID, requestID, actorID uuid.UUID, now time.Time) (requests.Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.Request{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.Request{}, requests.ErrProjectArchived
	}
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.Request{}, requests.ErrRequestNotFound
	}
	if item.SubmittedBy != actorID {
		return requests.Request{}, requests.ErrNotSubmitter
	}
	if item.Status != requests.StatusSubmitted {
		return requests.Request{}, requests.ErrRequestNotWithdrawable
	}
	ts := now.UTC()
	item.WithdrawnAt = &ts
	item.UpdatedAt = ts
	r.items[requestID] = item
	return item, nil
}

func (r *memRequestsRepo) TransitionStatus(_ context.Context, projectID, requestID, actorID uuid.UUID, input requests.TransitionStatusInput, now time.Time) (requests.TransitionStatusResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.TransitionStatusResult{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.TransitionStatusResult{}, requests.ErrProjectArchived
	}
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.TransitionStatusResult{}, requests.ErrRequestNotFound
	}

	prev := item.Status
	sameDecline := (item.DeclineReason == nil && input.DeclineReason == nil) ||
		(item.DeclineReason != nil && input.DeclineReason != nil && *item.DeclineReason == *input.DeclineReason)
	if item.Status == input.Status && (input.Status != requests.StatusDeclined || sameDecline) {
		return requests.TransitionStatusResult{
			Request:        item,
			PreviousStatus: prev,
			Changed:        false,
		}, nil
	}

	ts := now.UTC()
	actorCopy := actorID
	updaterName := r.users[actorID].FullName
	item.Status = input.Status
	item.DeclineReason = input.DeclineReason
	item.StatusUpdatedBy = &actorCopy
	item.StatusUpdatedByName = &updaterName
	item.StatusUpdatedAt = &ts
	item.UpdatedAt = ts
	r.items[requestID] = item
	return requests.TransitionStatusResult{
		Request:        item,
		PreviousStatus: prev,
		Changed:        true,
	}, nil
}

func (r *memRequestsRepo) resolveAuthorRole(projectID, authorID uuid.UUID) string {
	u := r.users[authorID]
	if u.GlobalRole == auth.RoleOwner {
		return string(auth.RoleOwner)
	}
	r.projectsRepo.mu.Lock()
	defer r.projectsRepo.mu.Unlock()
	if role, ok := r.projectsRepo.members[projectID][authorID]; ok {
		return string(role)
	}
	return string(u.GlobalRole)
}

func (r *memRequestsRepo) countActiveCommentsLocked(projectID, requestID uuid.UUID) int {
	n := 0
	for _, c := range r.comments {
		if c.ProjectID == projectID && c.RequestID == requestID && c.DeletedAt == nil {
			n++
		}
	}
	return n
}

func (r *memRequestsRepo) ListComments(_ context.Context, projectID, requestID uuid.UUID) ([]requests.RequestComment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return nil, requests.ErrRequestNotFound
	}
	out := make([]requests.RequestComment, 0)
	for _, c := range r.comments {
		if c.ProjectID == projectID && c.RequestID == requestID && c.DeletedAt == nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

func (r *memRequestsRepo) CreateComment(_ context.Context, projectID, requestID, authorID uuid.UUID, body string, now time.Time) (requests.CreateCommentResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.CreateCommentResult{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.CreateCommentResult{}, requests.ErrProjectArchived
	}
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.CreateCommentResult{}, requests.ErrRequestNotFound
	}
	commentID, _ := id.NewV7()
	ts := now.UTC()
	u := r.users[authorID]
	comment := requests.RequestComment{
		ID:              commentID,
		RequestID:       requestID,
		ProjectID:       projectID,
		AuthorID:        authorID,
		AuthorName:      u.FullName,
		AuthorAvatarURL: u.AvatarURL,
		AuthorRole:      r.resolveAuthorRole(projectID, authorID),
		Body:            body,
		CreatedAt:       ts,
		UpdatedAt:       ts,
	}
	r.comments[commentID] = comment
	count := r.countActiveCommentsLocked(projectID, requestID)
	item.CommentCount = count
	item.UpdatedAt = ts
	r.items[requestID] = item
	return requests.CreateCommentResult{
		Comment:          comment,
		CommentCount:     count,
		RequestUpdatedAt: ts,
	}, nil
}

func (r *memRequestsRepo) SoftDeleteComment(_ context.Context, projectID, requestID, commentID, actorID uuid.UUID, now time.Time) (requests.DeleteCommentResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	archived, exists := r.isProjectArchived(projectID)
	if !exists {
		return requests.DeleteCommentResult{}, requests.ErrProjectNotFound
	}
	if archived {
		return requests.DeleteCommentResult{}, requests.ErrProjectArchived
	}
	item, ok := r.items[requestID]
	if !ok || item.ProjectID != projectID || item.WithdrawnAt != nil {
		return requests.DeleteCommentResult{}, requests.ErrRequestNotFound
	}
	comment, ok := r.comments[commentID]
	if !ok || comment.ProjectID != projectID || comment.RequestID != requestID || comment.DeletedAt != nil {
		return requests.DeleteCommentResult{}, requests.ErrCommentNotFound
	}
	if comment.AuthorID != actorID {
		return requests.DeleteCommentResult{}, requests.ErrNotCommentAuthor
	}
	ts := now.UTC()
	comment.DeletedAt = &ts
	comment.UpdatedAt = ts
	r.comments[commentID] = comment
	count := r.countActiveCommentsLocked(projectID, requestID)
	item.CommentCount = count
	item.UpdatedAt = ts
	r.items[requestID] = item
	return requests.DeleteCommentResult{
		DeletedCommentID: commentID,
		CommentCount:     count,
		RequestUpdatedAt: ts,
	}, nil
}

type testActor struct {
	user      auth.User
	csrfToken string
}

type testHarness struct {
	handler      http.Handler
	auditRec     *memAuditRecorder
	projectsRepo *memProjectsRepo
	requestsRepo *memRequestsRepo
	requestsSvc  *requests.Service
	owner        testActor
	dev          testActor
	clientA      testActor
	clientB      testActor
	outsider     testActor
	projectA     uuid.UUID
	projectB     uuid.UUID
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditRec := &memAuditRecorder{}
	auditSvc := audit.NewService(auditRec, log)

	usersByID := make(map[uuid.UUID]auth.User)
	csrfByUser := make(map[uuid.UUID]string)
	makeActor := func(name, email string, role auth.GlobalRole) testActor {
		uid, _ := id.NewV7()
		u := auth.User{
			ID:         uid,
			Email:      email,
			FullName:   name,
			AvatarURL:  "https://lh3.googleusercontent.com/" + uid.String(),
			GlobalRole: role,
		}
		csrf, _ := security.GenerateOpaqueToken(32)
		usersByID[uid] = u
		csrfByUser[uid] = security.HashToken(csrf)
		return testActor{user: u, csrfToken: csrf}
	}

	owner := makeActor("Alex Owner", "owner@reqora.test", auth.RoleOwner)
	dev := makeActor("Maya Dev", "dev@reqora.test", auth.RoleDeveloper)
	clientA := makeActor("Sam Client", "sam@client.test", auth.RoleClient)
	clientB := makeActor("Pat Client", "pat@client.test", auth.RoleClient)
	outsider := makeActor("Outside User", "outsider@other.test", auth.RoleClient)

	projectsRepo := newMemProjectsRepo()
	projA, _ := id.NewV7()
	projB, _ := id.NewV7()
	projectsRepo.addProject(projects.Project{ID: projA, Name: "Inventory System", CreatedBy: owner.user.ID})
	projectsRepo.addProject(projects.Project{ID: projB, Name: "Billing Portal", CreatedBy: owner.user.ID})
	projectsRepo.addMember(projA, dev.user.ID, auth.RoleDeveloper)
	projectsRepo.addMember(projA, clientA.user.ID, auth.RoleClient)
	projectsRepo.addMember(projA, clientB.user.ID, auth.RoleClient)
	projectsRepo.addMember(projB, outsider.user.ID, auth.RoleClient)

	projectsSvc, err := projects.NewService(projects.ServiceDeps{Repo: projectsRepo, Audit: auditSvc, Logger: log})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}

	reqRepo := newMemRequestsRepo(projectsRepo, usersByID)
	tick := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	reqSvc, err := requests.NewService(requests.ServiceDeps{
		Repo:   reqRepo,
		Audit:  auditSvc,
		Logger: log,
		Now: func() time.Time {
			tick = tick.Add(time.Second)
			return tick
		},
	})
	if err != nil {
		t.Fatalf("requests.NewService: %v", err)
	}
	reqHandler := requests.NewHandler(requests.HandlerDeps{
		Env:             config.EnvTest,
		Service:         reqSvc,
		ProjectsService: projectsSvc,
		Logger:          log,
	})

	sessionMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawID := strings.TrimSpace(r.Header.Get("X-Test-User-ID"))
			if rawID == "" {
				next.ServeHTTP(w, r)
				return
			}
			uid := uuid.MustParse(rawID)
			u := usersByID[uid]
			csrfHash := csrfByUser[uid]
			ctx := security.WithActorID(r.Context(), u.ID)
			ctx = security.WithCSRFHash(ctx, csrfHash)
			ctx = auth.WithSessionContext(ctx, auth.AuthenticatedSession{
				User:    u,
				Session: auth.Session{ID: uuid.New(), UserID: u.ID, CSRFSecretHash: csrfHash},
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}

	secCfg := config.SecurityConfig{
		AllowedOrigins:         []string{"http://localhost:5173"},
		MaxBodyBytes:           64 * 1024,
		RateLimitIPPerMin:      1000,
		RateLimitIPBurst:       1000,
		RateLimitUserPerMin:    1000,
		RateLimitUserBurst:     1000,
		RateLimitMaxBuckets:    1000,
		RateLimitAuditCooldown: time.Minute,
	}

	h := httpserver.NewAppHandler(httpserver.AppDeps{
		Env:               config.EnvTest,
		Security:          secCfg,
		HealthChecker:     noopHealthChecker{},
		Audit:             auditSvc,
		Logger:            log,
		SessionMiddleware: sessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			reqHandler.RegisterRoutes(mux)
		},
	})

	return &testHarness{
		handler:      h,
		auditRec:     auditRec,
		projectsRepo: projectsRepo,
		requestsRepo: reqRepo,
		requestsSvc:  reqSvc,
		owner:        owner,
		dev:          dev,
		clientA:      clientA,
		clientB:      clientB,
		outsider:     outsider,
		projectA:     projA,
		projectB:     projB,
	}
}

func (h *testHarness) doJSON(method, path string, actor *testActor, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", "http://localhost:5173")
	}
	if actor != nil {
		req.Header.Set("X-Test-User-ID", actor.user.ID.String())
		if method != http.MethodGet && method != http.MethodHead {
			req.Header.Set(security.CSRFHeaderName, actor.csrfToken)
		}
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

func TestRequestsHandlers_ZeroPriorityAndSanitization(t *testing.T) {
	h := newTestHarness(t)
	base := "/api/projects/" + h.projectA.String() + "/requests"

	// Injecting priority, urgency, or status must be deterministically rejected with 400.
	for _, payload := range []string{
		`{"title":"Bug","description":"Details","request_type":"bug_report","priority":"urgent"}`,
		`{"title":"Bug","description":"Details","request_type":"bug_report","urgency":"asap"}`,
		`{"title":"Bug","description":"Details","request_type":"bug_report","status":"completed"}`,
	} {
		rec := h.doJSON(http.MethodPost, base, &h.clientA, payload)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for disallowed field payload %s, got %d: %s", payload, rec.Code, rec.Body.String())
		}
	}

	// Non-http(s) reference_url must be rejected with 400.
	rec := h.doJSON(http.MethodPost, base, &h.clientA, `{
		"title":"Broken link",
		"description":"Steps here",
		"request_type":"bug_report",
		"reference_url":"javascript:alert(1)"
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: reference_url, got %d: %s", rec.Code, rec.Body.String())
	}

	// Pure HTML/JS payload becomes empty after sanitization -> 400.
	rec = h.doJSON(http.MethodPost, base, &h.clientA, `{
		"title":"XSS test",
		"description":"<script>alert(1)</script><img src=x onerror=alert(1)>",
		"request_type":"bug_report"
	}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for pure malicious HTML description, got %d: %s", rec.Code, rec.Body.String())
	}

	// Mixed malicious HTML + valid Markdown sanitizes cleanly and emits zero priority keys.
	rec = h.doJSON(http.MethodPost, base, &h.clientA, `{
		"title":"Export CSV fails",
		"description":"<script>alert(1)</script>**Steps** to reproduce with [bad](javascript:alert(1)) and [docs](https://example.com/docs)",
		"request_type":"bug_report",
		"reference_url":"https://app.example.com/reports"
	}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}

	rawBody := rec.Body.String()
	for _, forbidden := range []string{"<script", "javascript:", `"priority"`, `"urgency"`, `"severity"`} {
		if strings.Contains(strings.ToLower(rawBody), forbidden) {
			t.Fatalf("response unexpectedly contained %q: %s", forbidden, rawBody)
		}
	}
	if !strings.Contains(rawBody, "[docs](https://example.com/docs)") {
		t.Fatalf("expected safe Markdown link preserved, got: %s", rawBody)
	}
}

func TestRequestsHandlers_MultiClientVisibility_SubmitterEditWithdraw_AndIsolation(t *testing.T) {
	h := newTestHarness(t)
	baseA := "/api/projects/" + h.projectA.String() + "/requests"
	baseB := "/api/projects/" + h.projectB.String() + "/requests"

	var createdHookCount, updatedHookCount, withdrawnHookCount int
	h.requestsSvc.OnRequestCreated = func(context.Context, requests.Request) { createdHookCount++ }
	h.requestsSvc.OnRequestUpdated = func(context.Context, requests.Request) { updatedHookCount++ }
	h.requestsSvc.OnRequestWithdrawn = func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) { withdrawnHookCount++ }

	// Unauthenticated caller -> 401.
	if rec := h.doJSON(http.MethodGet, baseA, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", rec.Code)
	}
	// Non-member -> 404 (BOLA anti-enumeration).
	if rec := h.doJSON(http.MethodGet, baseA, &h.outsider, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for outsider, got %d", rec.Code)
	}

	// Client A creates two requests of different types.
	rec1 := h.doJSON(http.MethodPost, baseA, &h.clientA, `{"title":"First bug","description":"Bug details","request_type":"bug_report","reference_url":"https://example.com/1"}`)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("create req1 failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var env1 struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(rec1.Body.Bytes())).Decode(&env1)

	rec2 := h.doJSON(http.MethodPost, baseA, &h.clientA, `{"title":"Feature idea","description":"Feature details","request_type":"feature_request"}`)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("create req2 failed: %d %s", rec2.Code, rec2.Body.String())
	}
	var env2 struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(rec2.Body.Bytes())).Decode(&env2)

	// Client B in the same project sees ALL non-withdrawn requests, sorted newest updated_at first, with can_edit=false.
	listRec := h.doJSON(http.MethodGet, baseA, &h.clientB, "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("clientB list failed: %d %s", listRec.Code, listRec.Body.String())
	}
	var listEnv struct {
		Requests []requests.RequestDTO `json:"requests"`
	}
	_ = json.NewDecoder(bytes.NewReader(listRec.Body.Bytes())).Decode(&listEnv)
	if len(listEnv.Requests) != 2 {
		t.Fatalf("expected 2 requests visible to clientB, got %d", len(listEnv.Requests))
	}
	if listEnv.Requests[0].ID != env2.Request.ID {
		t.Fatalf("expected newest updated request first (%s), got %s", env2.Request.ID, listEnv.Requests[0].ID)
	}
	if listEnv.Requests[0].CanEdit || listEnv.Requests[0].CanWithdraw {
		t.Fatalf("expected clientB can_edit/can_withdraw false on clientA's request")
	}

	// Query filter ?type=bug_report returns only req1; invalid filter returns 400.
	filteredRec := h.doJSON(http.MethodGet, baseA+"?type=bug_report&status=submitted", &h.clientB, "")
	if filteredRec.Code != http.StatusOK {
		t.Fatalf("filtered list failed: %d", filteredRec.Code)
	}
	var filteredEnv struct {
		Requests []requests.RequestDTO `json:"requests"`
	}
	_ = json.NewDecoder(bytes.NewReader(filteredRec.Body.Bytes())).Decode(&filteredEnv)
	if len(filteredEnv.Requests) != 1 || filteredEnv.Requests[0].ID != env1.Request.ID {
		t.Fatalf("expected only req1 for bug_report filter, got %+v", filteredEnv.Requests)
	}
	if badFilter := h.doJSON(http.MethodGet, baseA+"?type=urgent", &h.clientB, ""); badFilter.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ?type=urgent, got %d", badFilter.Code)
	}

	// Cross-project requestId access (Project B member requesting Project A's requestId) -> 404.
	if crossRec := h.doJSON(http.MethodGet, baseB+"/"+env1.Request.ID, &h.outsider, ""); crossRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on cross-project requestId fetch, got %d", crossRec.Code)
	}

	// Another client, assigned Developer, and Owner CANNOT edit or withdraw Client A's request -> 403.
	for name, actor := range map[string]*testActor{"clientB": &h.clientB, "dev": &h.dev, "owner": &h.owner} {
		if r := h.doJSON(http.MethodPatch, baseA+"/"+env1.Request.ID, actor, `{"title":"Hijack"}`); r.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when %s edits clientA request, got %d", name, r.Code)
		}
		if r := h.doJSON(http.MethodPost, baseA+"/"+env1.Request.ID+"/withdraw", actor, ""); r.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when %s withdraws clientA request, got %d", name, r.Code)
		}
	}

	// Empty PATCH object -> 400 validation_error.
	if emptyPatch := h.doJSON(http.MethodPatch, baseA+"/"+env1.Request.ID, &h.clientA, `{}`); emptyPatch.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty PATCH body, got %d", emptyPatch.Code)
	}

	// Client A can edit their own Submitted request and clear reference_url via null.
	patchRec := h.doJSON(http.MethodPatch, baseA+"/"+env1.Request.ID, &h.clientA, `{"title":"Updated bug title","reference_url":null}`)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on submitter PATCH, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var patchedEnv struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(patchRec.Body.Bytes())).Decode(&patchedEnv)
	if patchedEnv.Request.Title != "Updated bug title" || patchedEnv.Request.ReferenceURL != nil {
		t.Fatalf("unexpected patched request: %+v", patchedEnv.Request)
	}

	// Once status moves beyond Submitted, submitter cannot edit or withdraw -> 409.
	req2UUID := uuid.MustParse(env2.Request.ID)
	h.requestsRepo.setStatus(req2UUID, requests.StatusUnderReview)
	if r := h.doJSON(http.MethodPatch, baseA+"/"+env2.Request.ID, &h.clientA, `{"title":"Too late"}`); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 when editing non-submitted request, got %d", r.Code)
	}
	if r := h.doJSON(http.MethodPost, baseA+"/"+env2.Request.ID+"/withdraw", &h.clientA, ""); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 when withdrawing non-submitted request, got %d", r.Code)
	}

	// Submitter withdraws req1 while Submitted -> 200, then disappears from GET list & detail (404).
	withdrawRec := h.doJSON(http.MethodPost, baseA+"/"+env1.Request.ID+"/withdraw", &h.clientA, "")
	if withdrawRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on withdraw, got %d: %s", withdrawRec.Code, withdrawRec.Body.String())
	}
	if getWithdrawn := h.doJSON(http.MethodGet, baseA+"/"+env1.Request.ID, &h.clientA, ""); getWithdrawn.Code != http.StatusNotFound {
		t.Fatalf("expected 404 fetching withdrawn request, got %d", getWithdrawn.Code)
	}
	if doubleWithdraw := h.doJSON(http.MethodPost, baseA+"/"+env1.Request.ID+"/withdraw", &h.clientA, ""); doubleWithdraw.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on duplicate withdraw, got %d", doubleWithdraw.Code)
	}

	// Archived project allows GET read-only access while rejecting create, edit, and withdraw with 409.
	h.projectsRepo.setArchived(h.projectA, true)
	if getArch := h.doJSON(http.MethodGet, baseA, &h.clientA, ""); getArch.Code != http.StatusOK {
		t.Fatalf("expected 200 reading requests on archived project, got %d", getArch.Code)
	}
	if createArch := h.doJSON(http.MethodPost, baseA, &h.clientA, `{"title":"Blocked","description":"Body","request_type":"other"}`); createArch.Code != http.StatusConflict {
		t.Fatalf("expected 409 creating request on archived project, got %d", createArch.Code)
	}
	if editArch := h.doJSON(http.MethodPatch, baseA+"/"+env2.Request.ID, &h.clientA, `{"title":"Blocked"}`); editArch.Code != http.StatusConflict {
		t.Fatalf("expected 409 editing request on archived project, got %d", editArch.Code)
	}
	if wdArch := h.doJSON(http.MethodPost, baseA+"/"+env2.Request.ID+"/withdraw", &h.clientA, ""); wdArch.Code != http.StatusConflict {
		t.Fatalf("expected 409 withdrawing request on archived project, got %d", wdArch.Code)
	}

	// Verify lifecycle hooks and append-only audit events fired cleanly.
	if createdHookCount != 2 || updatedHookCount != 1 || withdrawnHookCount != 1 {
		t.Fatalf("unexpected hook counts: created=%d updated=%d withdrawn=%d", createdHookCount, updatedHookCount, withdrawnHookCount)
	}
	if h.auditRec.countByType(audit.EventRequestCreated) != 2 ||
		h.auditRec.countByType(audit.EventRequestUpdated) != 1 ||
		h.auditRec.countByType(audit.EventRequestWithdrawn) != 1 {
		t.Fatalf("expected request audit events recorded, got created=%d updated=%d withdrawn=%d",
			h.auditRec.countByType(audit.EventRequestCreated),
			h.auditRec.countByType(audit.EventRequestUpdated),
			h.auditRec.countByType(audit.EventRequestWithdrawn))
	}
}

func TestRequestsHandlers_StatusTransitions_RBAC_DeclineReason_AndSinceCatchUp(t *testing.T) {
	h := newTestHarness(t)
	baseA := "/api/projects/" + h.projectA.String() + "/requests"
	baseB := "/api/projects/" + h.projectB.String() + "/requests"

	var hookTransitions []string
	h.requestsSvc.OnRequestStatusChanged = func(_ context.Context, req requests.Request, prev requests.RequestStatus, _ uuid.UUID) {
		hookTransitions = append(hookTransitions, string(prev)+"->"+string(req.Status))
	}

	// Client A creates two requests.
	createReq := func(title string) requests.RequestDTO {
		rec := h.doJSON(http.MethodPost, baseA, &h.clientA, `{"title":"`+title+`","description":"Details","request_type":"bug_report"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %q failed: %d %s", title, rec.Code, rec.Body.String())
		}
		var env struct {
			Request requests.RequestDTO `json:"request"`
		}
		_ = json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&env)
		return env.Request
	}
	req1 := createReq("Card One")
	req2 := createReq("Card Two")

	// Capture server_time watermark from full list.
	initList := h.doJSON(http.MethodGet, baseA, &h.dev, "")
	if initList.Code != http.StatusOK {
		t.Fatalf("initial list failed: %d", initList.Code)
	}
	var initEnv struct {
		Requests     []requests.RequestDTO `json:"requests"`
		WithdrawnIDs []string              `json:"withdrawn_ids"`
		ServerTime   string                `json:"server_time"`
	}
	_ = json.NewDecoder(bytes.NewReader(initList.Body.Bytes())).Decode(&initEnv)
	if len(initEnv.Requests) != 2 || len(initEnv.WithdrawnIDs) != 0 || initEnv.ServerTime == "" {
		t.Fatalf("unexpected initial list envelope: %+v", initEnv)
	}

	// 1. RBAC: Unauthenticated -> 401, non-member -> 404, approved Client -> 403, cross-project -> 404.
	statusURL := baseA + "/" + req1.ID + "/status"
	if rec := h.doJSON(http.MethodPatch, statusURL, nil, `{"status":"under_review"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated status move, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.outsider, `{"status":"under_review"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 non-member status move, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.clientA, `{"status":"under_review"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 client status move, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := h.doJSON(http.MethodPatch, baseB+"/"+req1.ID+"/status", &h.owner, `{"status":"under_review"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 cross-project status move, got %d", rec.Code)
	}

	// 2. Unknown fields (priority/urgency/position) rejected with 400.
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"in_progress","priority":"high"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for injected priority field, got %d", rec.Code)
	}

	// 3. Mandatory decline_reason validation.
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"declined"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for declined without decline_reason, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"declined","decline_reason":"   "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for blank decline_reason, got %d", rec.Code)
	}
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"in_progress","decline_reason":"Should not be here"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-empty decline_reason on non-declined status, got %d", rec.Code)
	}

	// 4. Developer transitions req1 to declined with valid explanation -> 200 OK.
	decRec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"declined","decline_reason":"Covered by existing billing export."}`)
	if decRec.Code != http.StatusOK {
		t.Fatalf("expected 200 declining request, got %d: %s", decRec.Code, decRec.Body.String())
	}
	var decEnv struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(decRec.Body.Bytes())).Decode(&decEnv)
	if decEnv.Request.Status != requests.StatusDeclined ||
		decEnv.Request.DeclineReason == nil ||
		*decEnv.Request.DeclineReason != "Covered by existing billing export." ||
		decEnv.Request.StatusUpdatedBy == nil ||
		decEnv.Request.StatusUpdatedByName == nil ||
		*decEnv.Request.StatusUpdatedByName != "Maya Dev" {
		t.Fatalf("unexpected declined DTO: %+v", decEnv.Request)
	}

	// 5. Idempotent no-op transition does not emit extra audit log or hook.
	noopRec := h.doJSON(http.MethodPatch, statusURL, &h.dev, `{"status":"declined","decline_reason":"Covered by existing billing export."}`)
	if noopRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on idempotent no-op, got %d", noopRec.Code)
	}
	if len(hookTransitions) != 1 {
		t.Fatalf("expected 1 transition hook after no-op, got %v", hookTransitions)
	}

	// 6. Owner re-opens declined request directly to completed -> clears decline_reason to nil.
	compRec := h.doJSON(http.MethodPatch, statusURL, &h.owner, `{"status":"completed"}`)
	if compRec.Code != http.StatusOK {
		t.Fatalf("expected 200 moving declined -> completed, got %d: %s", compRec.Code, compRec.Body.String())
	}
	var compEnv struct {
		Request requests.RequestDTO `json:"request"`
	}
	_ = json.NewDecoder(bytes.NewReader(compRec.Body.Bytes())).Decode(&compEnv)
	if compEnv.Request.Status != requests.StatusCompleted || compEnv.Request.DeclineReason != nil {
		t.Fatalf("expected completed with cleared decline_reason, got %+v", compEnv.Request)
	}

	// 7. Client A withdraws req2; ?since=initEnv.ServerTime returns req1 in requests and req2 in withdrawn_ids.
	if wd := h.doJSON(http.MethodPost, baseA+"/"+req2.ID+"/withdraw", &h.clientA, ""); wd.Code != http.StatusOK {
		t.Fatalf("withdraw req2 failed: %d", wd.Code)
	}
	if badSince := h.doJSON(http.MethodGet, baseA+"?since=invalid-ts", &h.dev, ""); badSince.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ?since=, got %d", badSince.Code)
	}
	sinceRec := h.doJSON(http.MethodGet, baseA+"?since="+initEnv.ServerTime, &h.dev, "")
	if sinceRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid ?since=, got %d: %s", sinceRec.Code, sinceRec.Body.String())
	}
	var sinceEnv struct {
		Requests     []requests.RequestDTO `json:"requests"`
		WithdrawnIDs []string              `json:"withdrawn_ids"`
		ServerTime   string                `json:"server_time"`
	}
	_ = json.NewDecoder(bytes.NewReader(sinceRec.Body.Bytes())).Decode(&sinceEnv)
	if len(sinceEnv.Requests) != 1 || sinceEnv.Requests[0].ID != req1.ID {
		t.Fatalf("expected only transitioned req1 in ?since= results, got %+v", sinceEnv.Requests)
	}
	if len(sinceEnv.WithdrawnIDs) != 1 || sinceEnv.WithdrawnIDs[0] != req2.ID {
		t.Fatalf("expected withdrawn req2 in withdrawn_ids, got %+v", sinceEnv.WithdrawnIDs)
	}

	// 8. Transitioning a withdrawn request returns 404.
	if rec := h.doJSON(http.MethodPatch, baseA+"/"+req2.ID+"/status", &h.dev, `{"status":"under_review"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 transitioning withdrawn request, got %d", rec.Code)
	}

	// 9. Archived project blocks status transitions with 409.
	h.projectsRepo.setArchived(h.projectA, true)
	if rec := h.doJSON(http.MethodPatch, statusURL, &h.owner, `{"status":"in_progress"}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 transitioning on archived project, got %d", rec.Code)
	}

	// 10. Verify hooks and audit log count (2 actual transitions: submitted->declined, declined->completed).
	if len(hookTransitions) != 2 || hookTransitions[0] != "submitted->declined" || hookTransitions[1] != "declined->completed" {
		t.Fatalf("unexpected transition hooks: %v", hookTransitions)
	}
	if got := h.auditRec.countByType(audit.EventRequestStatusChanged); got != 2 {
		t.Fatalf("expected 2 request.status_changed audit records, got %d", got)
	}
}
