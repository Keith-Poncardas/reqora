package projects_test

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
	"reqora/backend/internal/security"
)

type memAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (m *memAuditRecorder) Record(_ context.Context, ev audit.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev)
	return nil
}

func (m *memAuditRecorder) snapshot() []audit.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]audit.Event, len(m.events))
	copy(out, m.events)
	return out
}

type noopHealthChecker struct{}

func (noopHealthChecker) Check(context.Context) error { return nil }

type memMemberRow struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	UserID    uuid.UUID
	Role      auth.GlobalRole
	AddedBy   *uuid.UUID
	RemovedAt *time.Time
	CreatedAt time.Time
}

type memProjectsRepo struct {
	mu       sync.Mutex
	users    map[uuid.UUID]auth.User
	projects map[uuid.UUID]projects.Project
	members  []memMemberRow
}

func newMemProjectsRepo(seedUsers ...auth.User) *memProjectsRepo {
	r := &memProjectsRepo{
		users:    make(map[uuid.UUID]auth.User, len(seedUsers)),
		projects: make(map[uuid.UUID]projects.Project),
	}
	for _, u := range seedUsers {
		r.users[u.ID] = u
	}
	return r
}

func (r *memProjectsRepo) addActiveMember(projectID, userID uuid.UUID, role auth.GlobalRole, addedBy uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	mid, _ := id.NewV7()
	ab := addedBy
	r.members = append(r.members, memMemberRow{
		ID:        mid,
		ProjectID: projectID,
		UserID:    userID,
		Role:      role,
		AddedBy:   &ab,
		CreatedAt: time.Now().UTC(),
	})
}

func (r *memProjectsRepo) activeMemberCountLocked(projectID uuid.UUID) int {
	n := 0
	for _, m := range r.members {
		if m.ProjectID == projectID && m.RemovedAt == nil {
			n++
		}
	}
	return n
}

func (r *memProjectsRepo) activeMembershipLocked(projectID, userID uuid.UUID) (int, bool) {
	for i, m := range r.members {
		if m.ProjectID == projectID && m.UserID == userID && m.RemovedAt == nil {
			return i, true
		}
	}
	return -1, false
}

func (r *memProjectsRepo) ResolveProjectAccess(_ context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	p.MemberCount = r.activeMemberCountLocked(projectID)
	if globalRole == auth.RoleOwner {
		p.MyRole = auth.RoleOwner
		return p, nil
	}
	idx, ok := r.activeMembershipLocked(projectID, userID)
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	p.MyRole = r.members[idx].Role
	return p, nil
}

func (r *memProjectsRepo) ListProjectsForUser(_ context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]projects.Project, 0)
	for _, p := range r.projects {
		p.MemberCount = r.activeMemberCountLocked(p.ID)
		if globalRole == auth.RoleOwner {
			p.MyRole = auth.RoleOwner
			out = append(out, p)
			continue
		}
		if idx, ok := r.activeMembershipLocked(p.ID, userID); ok {
			p.MyRole = r.members[idx].Role
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsArchived() != out[j].IsArchived() {
			return !out[i].IsArchived()
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (r *memProjectsRepo) CreateProject(_ context.Context, ownerID uuid.UUID, name, description string, now time.Time) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, _ := id.NewV7()
	mid, _ := id.NewV7()
	p := projects.Project{
		ID:          pid,
		Name:        name,
		Description: description,
		CreatedBy:   ownerID,
		CreatedAt:   now.UTC(),
		UpdatedAt:   now.UTC(),
		MyRole:      auth.RoleOwner,
		MemberCount: 1,
	}
	r.projects[pid] = p
	ab := ownerID
	r.members = append(r.members, memMemberRow{
		ID:        mid,
		ProjectID: pid,
		UserID:    ownerID,
		Role:      auth.RoleOwner,
		AddedBy:   &ab,
		CreatedAt: now.UTC(),
	})
	return p, nil
}

func (r *memProjectsRepo) UpdateProject(_ context.Context, projectID uuid.UUID, name, description string, now time.Time) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return projects.Project{}, projects.ErrProjectArchived
	}
	p.Name = name
	p.Description = description
	p.UpdatedAt = now.UTC()
	p.MyRole = auth.RoleOwner
	p.MemberCount = r.activeMemberCountLocked(projectID)
	r.projects[projectID] = p
	return p, nil
}

func (r *memProjectsRepo) ArchiveProject(_ context.Context, projectID uuid.UUID, now time.Time) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return projects.Project{}, projects.ErrProjectAlreadyArchived
	}
	ts := now.UTC()
	p.ArchivedAt = &ts
	p.UpdatedAt = ts
	p.MyRole = auth.RoleOwner
	p.MemberCount = r.activeMemberCountLocked(projectID)
	r.projects[projectID] = p
	return p, nil
}

func (r *memProjectsRepo) UnarchiveProject(_ context.Context, projectID uuid.UUID, now time.Time) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if p.ArchivedAt == nil {
		return projects.Project{}, projects.ErrProjectNotArchived
	}
	p.ArchivedAt = nil
	p.UpdatedAt = now.UTC()
	p.MyRole = auth.RoleOwner
	p.MemberCount = r.activeMemberCountLocked(projectID)
	r.projects[projectID] = p
	return p, nil
}

func (r *memProjectsRepo) DeleteArchivedProject(_ context.Context, projectID uuid.UUID, confirmName string) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if p.ArchivedAt == nil {
		return projects.Project{}, projects.ErrProjectMustBeArchived
	}
	if strings.TrimSpace(confirmName) != p.Name {
		return projects.Project{}, projects.ErrConfirmationMismatch
	}
	delete(r.projects, projectID)
	return p, nil
}

func (r *memProjectsRepo) ListProjectMembers(_ context.Context, projectID uuid.UUID) ([]projects.ProjectMember, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]projects.ProjectMember, 0)
	for _, m := range r.members {
		if m.ProjectID == projectID && m.RemovedAt == nil {
			u := r.users[m.UserID]
			out = append(out, projects.ProjectMember{
				ID:         m.ID,
				ProjectID:  m.ProjectID,
				UserID:     m.UserID,
				Email:      u.Email,
				FullName:   u.FullName,
				AvatarURL:  u.AvatarURL,
				Role:       m.Role,
				GlobalRole: u.GlobalRole,
				AddedBy:    m.AddedBy,
				JoinedAt:   m.CreatedAt,
			})
		}
	}
	return out, nil
}

func (r *memProjectsRepo) AssignDeveloper(_ context.Context, projectID, targetUserID, ownerID uuid.UUID, now time.Time) (projects.ProjectMember, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.ProjectMember{}, projects.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return projects.ProjectMember{}, projects.ErrProjectArchived
	}
	u, ok := r.users[targetUserID]
	if !ok {
		return projects.ProjectMember{}, projects.ErrUserNotFound
	}
	if u.GlobalRole != auth.RoleDeveloper {
		return projects.ProjectMember{}, projects.ErrUserNotDeveloper
	}
	if idx, exists := r.activeMembershipLocked(projectID, targetUserID); exists {
		if r.members[idx].Role == auth.RoleDeveloper || r.members[idx].Role == auth.RoleOwner {
			return projects.ProjectMember{}, projects.ErrAlreadyMember
		}
		ts := now.UTC()
		r.members[idx].RemovedAt = &ts
	}
	mid, _ := id.NewV7()
	ab := ownerID
	row := memMemberRow{
		ID:        mid,
		ProjectID: projectID,
		UserID:    targetUserID,
		Role:      auth.RoleDeveloper,
		AddedBy:   &ab,
		CreatedAt: now.UTC(),
	}
	r.members = append(r.members, row)
	return projects.ProjectMember{
		ID:         mid,
		ProjectID:  projectID,
		UserID:     targetUserID,
		Email:      u.Email,
		FullName:   u.FullName,
		AvatarURL:  u.AvatarURL,
		Role:       auth.RoleDeveloper,
		GlobalRole: u.GlobalRole,
		AddedBy:    &ab,
		JoinedAt:   row.CreatedAt,
	}, nil
}

func (r *memProjectsRepo) RemoveMember(_ context.Context, projectID, targetUserID uuid.UUID, now time.Time) (auth.GlobalRole, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return "", projects.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return "", projects.ErrProjectArchived
	}
	idx, ok := r.activeMembershipLocked(projectID, targetUserID)
	if !ok {
		return "", projects.ErrMemberNotFound
	}
	u := r.users[targetUserID]
	if r.members[idx].Role == auth.RoleOwner || u.GlobalRole == auth.RoleOwner {
		return "", projects.ErrCannotRemoveOwner
	}
	ts := now.UTC()
	role := r.members[idx].Role
	r.members[idx].RemovedAt = &ts
	return role, nil
}

func (r *memProjectsRepo) ListPlatformUsers(_ context.Context, roleFilter *auth.GlobalRole, searchQuery string) ([]projects.PlatformUser, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(searchQuery))
	out := make([]projects.PlatformUser, 0)
	for _, u := range r.users {
		if roleFilter != nil && u.GlobalRole != *roleFilter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(u.FullName), q) && !strings.Contains(strings.ToLower(u.Email), q) {
			continue
		}
		count := 0
		for _, m := range r.members {
			if m.UserID == u.ID && m.RemovedAt == nil {
				count++
			}
		}
		out = append(out, projects.PlatformUser{
			ID:                   u.ID,
			Email:                u.Email,
			FullName:             u.FullName,
			AvatarURL:            u.AvatarURL,
			GlobalRole:           u.GlobalRole,
			AssignedProjectCount: count,
			LastLoginAt:          u.LastLoginAt,
			CreatedAt:            u.CreatedAt,
		})
	}
	return out, nil
}

func (r *memProjectsRepo) UpdateUserGlobalRole(_ context.Context, targetUserID uuid.UUID, newRole auth.GlobalRole, now time.Time) (projects.UpdateGlobalRoleResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[targetUserID]
	if !ok {
		return projects.UpdateGlobalRoleResult{}, projects.ErrUserNotFound
	}
	if u.GlobalRole == auth.RoleOwner {
		return projects.UpdateGlobalRoleResult{}, projects.ErrCannotModifyOwnerRole
	}
	prev := u.GlobalRole
	changed := prev != newRole
	var revoked []uuid.UUID
	if changed {
		u.GlobalRole = newRole
		u.UpdatedAt = now.UTC()
		r.users[targetUserID] = u
		if prev == auth.RoleDeveloper && newRole == auth.RoleClient {
			ts := now.UTC()
			for i := range r.members {
				if r.members[i].UserID == targetUserID && r.members[i].Role == auth.RoleDeveloper && r.members[i].RemovedAt == nil {
					r.members[i].RemovedAt = &ts
					revoked = append(revoked, r.members[i].ProjectID)
				}
			}
		}
	}
	count := 0
	for _, m := range r.members {
		if m.UserID == targetUserID && m.RemovedAt == nil {
			count++
		}
	}
	return projects.UpdateGlobalRoleResult{
		User: projects.PlatformUser{
			ID:                   u.ID,
			Email:                u.Email,
			FullName:             u.FullName,
			AvatarURL:            u.AvatarURL,
			GlobalRole:           u.GlobalRole,
			AssignedProjectCount: count,
			LastLoginAt:          u.LastLoginAt,
			CreatedAt:            u.CreatedAt,
		},
		PreviousRole:      prev,
		Changed:           changed,
		RevokedProjectIDs: revoked,
	}, nil
}

// testSessionMiddleware injects authenticated session & CSRF context based on a
// test-only header carrying the simulated user UUID.
func testSessionMiddleware(users map[uuid.UUID]auth.User, csrfToken string) func(http.Handler) http.Handler {
	csrfHash := security.HashToken(csrfToken)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawID := strings.TrimSpace(r.Header.Get("X-Test-User-ID"))
			if rawID == "" {
				next.ServeHTTP(w, r)
				return
			}
			uid, err := uuid.Parse(rawID)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			u, ok := users[uid]
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			ctx := security.WithActorID(r.Context(), u.ID)
			ctx = security.WithCSRFHash(ctx, csrfHash)
			ctx = auth.WithSessionContext(ctx, auth.AuthenticatedSession{
				User: u,
				Session: auth.Session{
					ID:             uuid.New(),
					UserID:         u.ID,
					CSRFSecretHash: csrfHash,
				},
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func setupProjectsTestApp(t *testing.T) (
	http.Handler,
	*memProjectsRepo,
	*memAuditRecorder,
	map[string]auth.User,
	*[]string,
	string,
) {
	t.Helper()
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	owner := auth.User{ID: uuid.New(), Email: "owner@reqora.test", FullName: "Owner One", GlobalRole: auth.RoleOwner, CreatedAt: now}
	dev := auth.User{ID: uuid.New(), Email: "dev@reqora.test", FullName: "Maya Dev", GlobalRole: auth.RoleDeveloper, CreatedAt: now}
	client := auth.User{ID: uuid.New(), Email: "client@reqora.test", FullName: "Sam Client", GlobalRole: auth.RoleClient, CreatedAt: now}
	outsider := auth.User{ID: uuid.New(), Email: "outsider@reqora.test", FullName: "Outside User", GlobalRole: auth.RoleClient, CreatedAt: now}

	repo := newMemProjectsRepo(owner, dev, client, outsider)
	auditRec := &memAuditRecorder{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(auditRec, log)

	var hookCalls []string
	var hookMu sync.Mutex
	svc, err := projects.NewService(projects.ServiceDeps{
		Repo:   repo,
		Audit:  auditSvc,
		Logger: log,
		Now:    func() time.Time { return now },
		OnMemberRemoved: func(_ context.Context, projectID, userID uuid.UUID) {
			hookMu.Lock()
			defer hookMu.Unlock()
			hookCalls = append(hookCalls, projectID.String()+":"+userID.String())
		},
	})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}
	handler := projects.NewHandler(projects.HandlerDeps{
		Env:     config.EnvTest,
		Service: svc,
		Logger:  log,
	})

	const csrfToken = "test-csrf-token-value-1234567890"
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
		SessionMiddleware: testSessionMiddleware(repo.users, csrfToken),
		ExtraRoutes: func(mux *http.ServeMux) {
			handler.RegisterRoutes(mux)
		},
	})

	actors := map[string]auth.User{
		"owner":    owner,
		"dev":      dev,
		"client":   client,
		"outsider": outsider,
	}
	return app, repo, auditRec, actors, &hookCalls, csrfToken
}

func doReq(app http.Handler, method, path string, userID *uuid.UUID, csrfToken string, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = bytes.NewBufferString(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if userID != nil {
		req.Header.Set("X-Test-User-ID", userID.String())
	}
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions {
		req.Header.Set("Origin", "http://localhost:5173")
		if csrfToken != "" {
			req.Header.Set(security.CSRFHeaderName, csrfToken)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	return rec
}

func TestProjectsRBACAndAntiEnumerationMatrix(t *testing.T) {
	app, repo, _, actors, _, csrf := setupProjectsTestApp(t)
	owner := actors["owner"]
	dev := actors["dev"]
	client := actors["client"]
	outsider := actors["outsider"]

	// 1. Unauthenticated requests return 401.
	if rec := doReq(app, http.MethodGet, "/api/projects", nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated GET /api/projects, got %d", rec.Code)
	}

	// 2. Developer and Client cannot create projects or access /api/admin/users.
	for _, actor := range []auth.User{dev, client} {
		rec := doReq(app, http.MethodPost, "/api/projects", &actor.ID, csrf, `{"name":"Blocked"}`)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 create project for %s, got %d", actor.GlobalRole, rec.Code)
		}
		rec = doReq(app, http.MethodGet, "/api/admin/users", &actor.ID, "", "")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 GET /api/admin/users for %s, got %d", actor.GlobalRole, rec.Code)
		}
		rec = doReq(app, http.MethodPatch, "/api/admin/users/"+client.ID.String()+"/role", &actor.ID, csrf, `{"global_role":"developer"}`)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 PATCH role for %s, got %d", actor.GlobalRole, rec.Code)
		}
	}

	// 3. CSRF & Origin enforcement on Owner mutation.
	noCSRF := doReq(app, http.MethodPost, "/api/projects", &owner.ID, "", `{"name":"No CSRF"}`)
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 missing CSRF token, got %d", noCSRF.Code)
	}

	// 4. Owner creates project; unknown JSON fields (e.g. priority) rejected.
	badField := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrf, `{"name":"Test","priority":"urgent"}`)
	if badField.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting unknown field priority, got %d: %s", badField.Code, badField.Body.String())
	}

	createRec := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrf, `{"name":"Inventory System","description":"Stock tracking"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create project, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var createdPayload struct {
		Project projects.ProjectDTO `json:"project"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdPayload); err != nil {
		t.Fatalf("decode created project: %v", err)
	}
	pid := uuid.MustParse(createdPayload.Project.ID)

	// Enroll dev and client on the project; outsider stays non-member.
	repo.addActiveMember(pid, dev.ID, auth.RoleDeveloper, owner.ID)
	repo.addActiveMember(pid, client.ID, auth.RoleClient, owner.ID)

	// 5. Anti-enumeration: malformed UUID, nonexistent UUID, and outsider all get 404.
	for _, path := range []string{
		"/api/projects/not-a-uuid",
		"/api/projects/" + uuid.New().String(),
		"/api/projects/" + pid.String(),
		"/api/projects/" + pid.String() + "/members",
	} {
		rec := doReq(app, http.MethodGet, path, &outsider.ID, "", "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for outsider on %s, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	// 6. Client sees project detail (200) but gets 403 on /members and mutations.
	if rec := doReq(app, http.MethodGet, "/api/projects/"+pid.String(), &client.ID, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET project for client member, got %d", rec.Code)
	}
	if rec := doReq(app, http.MethodGet, "/api/projects/"+pid.String()+"/members", &client.ID, "", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 GET members for client, got %d", rec.Code)
	}

	// 7. Assigned Developer sees project & members (200), gets 403 on Owner mutations.
	if rec := doReq(app, http.MethodGet, "/api/projects/"+pid.String()+"/members", &dev.ID, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET members for assigned developer, got %d", rec.Code)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPatch, "/api/projects/" + pid.String(), `{"name":"Hijack"}`},
		{http.MethodPost, "/api/projects/" + pid.String() + "/archive", ``},
		{http.MethodPost, "/api/projects/" + pid.String() + "/delete", `{"confirm_name":"Inventory System"}`},
		{http.MethodPost, "/api/projects/" + pid.String() + "/members/developers", `{"user_id":"` + dev.ID.String() + `"}`},
		{http.MethodDelete, "/api/projects/" + pid.String() + "/members/" + client.ID.String(), ``},
	} {
		rec := doReq(app, tc.method, tc.path, &dev.ID, csrf, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for developer on %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestArchivedImmutabilityGatedDeleteAndDemotionHook(t *testing.T) {
	app, _, auditRec, actors, hookCalls, csrf := setupProjectsTestApp(t)
	owner := actors["owner"]
	dev := actors["dev"]
	client := actors["client"]

	createRec := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrf, `{"name":"Billing Portal","description":"Invoices"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", createRec.Code, createRec.Body.String())
	}
	var cp struct {
		Project projects.ProjectDTO `json:"project"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &cp)
	pid := cp.Project.ID

	// Assign dev to active project.
	assignRec := doReq(app, http.MethodPost, "/api/projects/"+pid+"/members/developers", &owner.ID, csrf, `{"user_id":"`+dev.ID.String()+`"}`)
	if assignRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 assign developer, got %d: %s", assignRec.Code, assignRec.Body.String())
	}

	// Cannot delete active project.
	delActive := doReq(app, http.MethodPost, "/api/projects/"+pid+"/delete", &owner.ID, csrf, `{"confirm_name":"Billing Portal"}`)
	if delActive.Code != http.StatusConflict || !strings.Contains(delActive.Body.String(), `"project_must_be_archived"`) {
		t.Fatalf("expected 409 project_must_be_archived, got %d: %s", delActive.Code, delActive.Body.String())
	}

	// Archive project.
	archRec := doReq(app, http.MethodPost, "/api/projects/"+pid+"/archive", &owner.ID, csrf, ``)
	if archRec.Code != http.StatusOK {
		t.Fatalf("expected 200 archive, got %d: %s", archRec.Code, archRec.Body.String())
	}

	// Archived project allows reads, blocks mutations with 409 project_archived.
	if rec := doReq(app, http.MethodGet, "/api/projects/"+pid, &dev.ID, "", ""); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 read on archived project, got %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPatch, "/api/projects/"+pid, &owner.ID, csrf, `{"name":"Mutated"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"project_archived"`) {
		t.Fatalf("expected 409 project_archived on PATCH, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(app, http.MethodDelete, "/api/projects/"+pid+"/members/"+dev.ID.String(), &owner.ID, csrf, ``); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 project_archived on member removal, got %d", rec.Code)
	}

	// Mismatched confirm_name rejected with 400 confirmation_mismatch.
	badConfirm := doReq(app, http.MethodPost, "/api/projects/"+pid+"/delete", &owner.ID, csrf, `{"confirm_name":"Wrong Name"}`)
	if badConfirm.Code != http.StatusBadRequest || !strings.Contains(badConfirm.Body.String(), `"confirmation_mismatch"`) {
		t.Fatalf("expected 400 confirmation_mismatch, got %d: %s", badConfirm.Code, badConfirm.Body.String())
	}

	// Unarchive, demote dev -> client (triggers MemberRemovedHook + role.changed + member.removed).
	if rec := doReq(app, http.MethodPost, "/api/projects/"+pid+"/unarchive", &owner.ID, csrf, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 unarchive, got %d", rec.Code)
	}
	demoteRec := doReq(app, http.MethodPatch, "/api/admin/users/"+dev.ID.String()+"/role", &owner.ID, csrf, `{"global_role":"client"}`)
	if demoteRec.Code != http.StatusOK || !strings.Contains(demoteRec.Body.String(), `"revoked_project_count":1`) {
		t.Fatalf("expected 200 demote revoking 1 project, got %d: %s", demoteRec.Code, demoteRec.Body.String())
	}
	if len(*hookCalls) != 1 {
		t.Fatalf("expected MemberRemovedHook to fire once on dev demotion, got %d", len(*hookCalls))
	}

	// Owner cannot modify own role or promote anyone to owner.
	if rec := doReq(app, http.MethodPatch, "/api/admin/users/"+owner.ID.String()+"/role", &owner.ID, csrf, `{"global_role":"client"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 self-demotion, got %d", rec.Code)
	}
	if rec := doReq(app, http.MethodPatch, "/api/admin/users/"+client.ID.String()+"/role", &owner.ID, csrf, `{"global_role":"owner"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 setting global_role=owner, got %d", rec.Code)
	}

	// Archive again and delete with exact confirm_name.
	if rec := doReq(app, http.MethodPost, "/api/projects/"+pid+"/archive", &owner.ID, csrf, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 re-archive, got %d", rec.Code)
	}
	delOK := doReq(app, http.MethodPost, "/api/projects/"+pid+"/delete", &owner.ID, csrf, `{"confirm_name":"Billing Portal"}`)
	if delOK.Code != http.StatusNoContent {
		t.Fatalf("expected 204 archived delete, got %d: %s", delOK.Code, delOK.Body.String())
	}

	// Verify audit trail includes project.deleted with nil ProjectID and matching TargetID.
	foundDeleted := false
	for _, ev := range auditRec.snapshot() {
		if ev.EventType == audit.EventProjectDeleted && ev.ProjectID == nil && ev.TargetID != nil && ev.TargetID.String() == pid {
			foundDeleted = true
		}
	}
	if !foundDeleted {
		t.Fatalf("expected project.deleted audit event with nil ProjectID and target %s", pid)
	}
}

func TestProjectNameTitleCaseNormalizationOnCreateUpdateAndLegacyDelete(t *testing.T) {
	app, repo, _, actors, _, csrf := setupProjectsTestApp(t)
	owner := actors["owner"]

	// Direct POST /api/projects normalizes mixed case and hyphenated segments.
	createRec := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrf, `{"name":"  InVentory sYsTEM - direct-selling  ","description":"API test"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create project, got %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Project projects.ProjectDTO `json:"project"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created project: %v", err)
	}
	if created.Project.Name != "Inventory System - Direct-Selling" {
		t.Fatalf("expected Title Case created name, got %q", created.Project.Name)
	}

	// Direct PATCH /api/projects/{id} normalizes updated project names.
	patchRec := doReq(app, http.MethodPatch, "/api/projects/"+created.Project.ID, &owner.ID, csrf, `{"name":"unilevel membership & direct-selling (beta)"}`)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 patch project, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	var updated struct {
		Project projects.ProjectDTO `json:"project"`
	}
	if err := json.Unmarshal(patchRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated project: %v", err)
	}
	if updated.Project.Name != "Unilevel Membership & Direct-Selling (Beta)" {
		t.Fatalf("expected Title Case patched name, got %q", updated.Project.Name)
	}

	// Over-length and blank names are still rejected with 400 validation_error.
	blankRec := doReq(app, http.MethodPost, "/api/projects", &owner.ID, csrf, `{"name":"   "}`)
	if blankRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for blank name, got %d: %s", blankRec.Code, blankRec.Body.String())
	}
	tooLong := strings.Repeat("x", projects.MaxProjectNameRunes+1)
	overRec := doReq(app, http.MethodPatch, "/api/projects/"+created.Project.ID, &owner.ID, csrf, `{"name":"`+tooLong+`"}`)
	if overRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >120 rune name, got %d: %s", overRec.Code, overRec.Body.String())
	}

	// Legacy pre-existing archived project with non-Title-Case name still deletes
	// strictly against its stored verbatim name (no forced normalization on confirm_name).
	legacyID, err := id.NewV7()
	if err != nil {
		t.Fatalf("uuid v7: %v", err)
	}
	archivedAt := time.Now().UTC()
	repo.mu.Lock()
	repo.projects[legacyID] = projects.Project{
		ID:          legacyID,
		Name:        "legacy lowerCase project",
		Description: "Pre-existing row",
		CreatedBy:   owner.ID,
		ArchivedAt:  &archivedAt,
		CreatedAt:   archivedAt,
		UpdatedAt:   archivedAt,
	}
	repo.mu.Unlock()
	repo.addActiveMember(legacyID, owner.ID, auth.RoleOwner, owner.ID)

	wrongCaseDel := doReq(app, http.MethodPost, "/api/projects/"+legacyID.String()+"/delete", &owner.ID, csrf, `{"confirm_name":"Legacy Lowercase Project"}`)
	if wrongCaseDel.Code != http.StatusBadRequest || !strings.Contains(wrongCaseDel.Body.String(), `"confirmation_mismatch"`) {
		t.Fatalf("expected 400 confirmation_mismatch for Title Case mismatch against legacy name, got %d: %s", wrongCaseDel.Code, wrongCaseDel.Body.String())
	}

	exactLegacyDel := doReq(app, http.MethodPost, "/api/projects/"+legacyID.String()+"/delete", &owner.ID, csrf, `{"confirm_name":"legacy lowerCase project"}`)
	if exactLegacyDel.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting legacy archived project with exact stored name, got %d: %s", exactLegacyDel.Code, exactLegacyDel.Body.String())
	}
}
