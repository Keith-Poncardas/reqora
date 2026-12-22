package invites_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	"reqora/backend/internal/invites"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/security"
)

type noopHealthChecker struct{}

func (noopHealthChecker) Check(context.Context) error { return nil }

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

// memStore implements both projects.Repository (subset needed for AuthorizeProject)
// and invites.Repository over shared in-memory slices so RBAC + approval flows
// share exact membership state.
type memStore struct {
	mu       sync.Mutex
	users    map[uuid.UUID]auth.User
	projects map[uuid.UUID]projects.Project
	members  []memMember
	invites  []invites.ProjectInvite
	requests []invites.AccessRequest
}

type memMember struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	UserID    uuid.UUID
	Role      auth.GlobalRole
	RemovedAt *time.Time
}

func newMemStore(users ...auth.User) *memStore {
	s := &memStore{
		users:    make(map[uuid.UUID]auth.User, len(users)),
		projects: make(map[uuid.UUID]projects.Project),
	}
	for _, u := range users {
		s.users[u.ID] = u
	}
	return s
}

func (s *memStore) seedProject(p projects.Project, ownerID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[p.ID] = p
	s.members = append(s.members, memMember{ID: uuid.New(), ProjectID: p.ID, UserID: ownerID, Role: auth.RoleOwner})
}

func (s *memStore) seedMember(projectID, userID uuid.UUID, role auth.GlobalRole) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members = append(s.members, memMember{ID: uuid.New(), ProjectID: projectID, UserID: userID, Role: role})
}

func (s *memStore) hasActiveMemberLocked(projectID, userID uuid.UUID) (auth.GlobalRole, bool) {
	for _, m := range s.members {
		if m.ProjectID == projectID && m.UserID == userID && m.RemovedAt == nil {
			return m.Role, true
		}
	}
	return "", false
}

// --- projects.Repository implementation ---

func (s *memStore) ResolveProjectAccess(_ context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if globalRole == auth.RoleOwner {
		p.MyRole = auth.RoleOwner
		return p, nil
	}
	role, exists := s.hasActiveMemberLocked(projectID, userID)
	if !exists {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	p.MyRole = role
	return p, nil
}

func (s *memStore) ListProjectsForUser(context.Context, uuid.UUID, auth.GlobalRole) ([]projects.Project, error) {
	return nil, nil
}
func (s *memStore) CreateProject(context.Context, uuid.UUID, string, string, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (s *memStore) UpdateProject(context.Context, uuid.UUID, string, string, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (s *memStore) ArchiveProject(_ context.Context, projectID uuid.UUID, now time.Time) (projects.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.projects[projectID]
	ts := now.UTC()
	p.ArchivedAt = &ts
	s.projects[projectID] = p
	return p, nil
}
func (s *memStore) UnarchiveProject(context.Context, uuid.UUID, time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (s *memStore) DeleteArchivedProject(context.Context, uuid.UUID, string) (projects.Project, error) {
	return projects.Project{}, nil
}
func (s *memStore) ListProjectMembers(context.Context, uuid.UUID) ([]projects.ProjectMember, error) {
	return nil, nil
}
func (s *memStore) AssignDeveloper(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, time.Time) (projects.ProjectMember, error) {
	return projects.ProjectMember{}, nil
}
func (s *memStore) RemoveMember(context.Context, uuid.UUID, uuid.UUID, time.Time) (auth.GlobalRole, error) {
	return "", nil
}
func (s *memStore) ListPlatformUsers(context.Context, *auth.GlobalRole, string) ([]projects.PlatformUser, error) {
	return nil, nil
}
func (s *memStore) UpdateUserGlobalRole(context.Context, uuid.UUID, auth.GlobalRole, time.Time) (projects.UpdateGlobalRoleResult, error) {
	return projects.UpdateGlobalRoleResult{}, nil
}

// --- invites.Repository implementation ---

func (s *memStore) GetActiveInvite(_ context.Context, projectID uuid.UUID) (*invites.ProjectInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.invites {
		if s.invites[i].ProjectID == projectID && s.invites[i].RevokedAt == nil {
			cp := s.invites[i]
			return &cp, nil
		}
	}
	return nil, nil
}

func (s *memStore) CreateInvite(_ context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (invites.ProjectInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return invites.ProjectInvite{}, invites.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return invites.ProjectInvite{}, invites.ErrProjectArchived
	}
	for _, inv := range s.invites {
		if inv.ProjectID == projectID && inv.RevokedAt == nil {
			return invites.ProjectInvite{}, invites.ErrInviteAlreadyExists
		}
	}
	invID, _ := id.NewV7()
	inv := invites.ProjectInvite{ID: invID, ProjectID: projectID, Token: token, CreatedBy: ownerID, CreatedAt: now.UTC()}
	s.invites = append(s.invites, inv)
	return inv, nil
}

func (s *memStore) RotateInvite(_ context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (invites.ProjectInvite, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return invites.ProjectInvite{}, false, invites.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return invites.ProjectInvite{}, false, invites.ErrProjectArchived
	}
	ts := now.UTC()
	rotated := false
	for i := range s.invites {
		if s.invites[i].ProjectID == projectID && s.invites[i].RevokedAt == nil {
			s.invites[i].RevokedAt = &ts
			rotated = true
		}
	}
	invID, _ := id.NewV7()
	inv := invites.ProjectInvite{ID: invID, ProjectID: projectID, Token: token, CreatedBy: ownerID, CreatedAt: ts}
	s.invites = append(s.invites, inv)
	return inv, rotated, nil
}

func (s *memStore) RevokeInvite(_ context.Context, projectID uuid.UUID, now time.Time) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return uuid.Nil, invites.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return uuid.Nil, invites.ErrProjectArchived
	}
	ts := now.UTC()
	for i := range s.invites {
		if s.invites[i].ProjectID == projectID && s.invites[i].RevokedAt == nil {
			s.invites[i].RevokedAt = &ts
			return s.invites[i].ID, nil
		}
	}
	return uuid.Nil, invites.ErrInviteNotFound
}

func (s *memStore) findActiveInviteLocked(token string) (invites.ProjectInvite, projects.Project, bool) {
	for _, inv := range s.invites {
		if inv.Token == token && inv.RevokedAt == nil {
			p, ok := s.projects[inv.ProjectID]
			if ok {
				return inv, p, true
			}
		}
	}
	return invites.ProjectInvite{}, projects.Project{}, false
}

func (s *memStore) GetInvitePreview(_ context.Context, token string, viewerUserID *uuid.UUID, viewerRole *auth.GlobalRole) (invites.InvitePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, p, ok := s.findActiveInviteLocked(token)
	if !ok {
		return invites.InvitePreview{}, invites.ErrInviteNotFound
	}
	isArchived := p.ArchivedAt != nil
	if viewerUserID == nil || viewerRole == nil {
		st := invites.ViewerStateUnauthenticated
		if isArchived {
			st = invites.ViewerStateProjectArchived
		}
		return invites.InvitePreview{ProjectName: p.Name, ProjectArchived: isArchived, ViewerState: st}, nil
	}
	if *viewerRole == auth.RoleOwner {
		pid := p.ID
		return invites.InvitePreview{ProjectName: p.Name, ProjectArchived: isArchived, ViewerState: invites.ViewerStateMember, ProjectID: &pid}, nil
	}
	if _, member := s.hasActiveMemberLocked(p.ID, *viewerUserID); member {
		pid := p.ID
		return invites.InvitePreview{ProjectName: p.Name, ProjectArchived: isArchived, ViewerState: invites.ViewerStateMember, ProjectID: &pid}, nil
	}
	if isArchived {
		return invites.InvitePreview{ProjectName: p.Name, ProjectArchived: true, ViewerState: invites.ViewerStateProjectArchived}, nil
	}
	var latest *invites.AccessRequest
	for i := range s.requests {
		r := s.requests[i]
		if r.ProjectID == p.ID && r.UserID == *viewerUserID {
			if r.Status == invites.StatusPending {
				return invites.InvitePreview{ProjectName: p.Name, ViewerState: invites.ViewerStatePending}, nil
			}
			cp := r
			latest = &cp
		}
	}
	if latest != nil && latest.Status == invites.StatusDeclined {
		return invites.InvitePreview{ProjectName: p.Name, ViewerState: invites.ViewerStateDeclined}, nil
	}
	return invites.InvitePreview{ProjectName: p.Name, ViewerState: invites.ViewerStateEligible}, nil
}

func (s *memStore) LookupActiveInviteByToken(_ context.Context, token string) (invites.ActiveInviteLookup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, p, ok := s.findActiveInviteLocked(token)
	if !ok {
		return invites.ActiveInviteLookup{}, invites.ErrInviteNotFound
	}
	return invites.ActiveInviteLookup{
		InviteID:        inv.ID,
		ProjectID:       p.ID,
		ProjectName:     p.Name,
		ProjectArchived: p.ArchivedAt != nil,
	}, nil
}

func (s *memStore) CreateAccessRequest(_ context.Context, token string, userID uuid.UUID, globalRole auth.GlobalRole, now time.Time) (invites.AccessRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, p, ok := s.findActiveInviteLocked(token)
	if !ok {
		return invites.AccessRequest{}, invites.ErrInviteNotFound
	}
	if p.ArchivedAt != nil {
		return invites.AccessRequest{}, invites.ErrProjectArchived
	}
	if globalRole == auth.RoleOwner {
		return invites.AccessRequest{}, invites.ErrAlreadyMember
	}
	if _, member := s.hasActiveMemberLocked(p.ID, userID); member {
		return invites.AccessRequest{}, invites.ErrAlreadyMember
	}
	for _, r := range s.requests {
		if r.ProjectID == p.ID && r.UserID == userID && r.Status == invites.StatusPending {
			return invites.AccessRequest{}, invites.ErrRequestAlreadyPending
		}
	}
	u := s.users[userID]
	reqID, _ := id.NewV7()
	invID := inv.ID
	ar := invites.AccessRequest{
		ID:          reqID,
		ProjectID:   p.ID,
		ProjectName: p.Name,
		UserID:      userID,
		Email:       u.Email,
		FullName:    u.FullName,
		AvatarURL:   u.AvatarURL,
		InviteID:    &invID,
		Status:      invites.StatusPending,
		CreatedAt:   now.UTC(),
	}
	s.requests = append(s.requests, ar)
	return ar, nil
}

func (s *memStore) ListProjectAccessRequests(_ context.Context, projectID uuid.UUID, statusFilter *invites.AccessRequestStatus) ([]invites.AccessRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]invites.AccessRequest, 0)
	for _, r := range s.requests {
		if r.ProjectID != projectID {
			continue
		}
		if statusFilter != nil && r.Status != *statusFilter {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *memStore) ListPendingAccessRequestsForUser(_ context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]invites.AccessRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if globalRole == auth.RoleClient {
		return []invites.AccessRequest{}, nil
	}
	out := make([]invites.AccessRequest, 0)
	for _, r := range s.requests {
		if r.Status != invites.StatusPending {
			continue
		}
		p := s.projects[r.ProjectID]
		if p.ArchivedAt != nil {
			continue
		}
		if globalRole == auth.RoleOwner {
			out = append(out, r)
			continue
		}
		if role, ok := s.hasActiveMemberLocked(r.ProjectID, userID); ok && (role == auth.RoleDeveloper || role == auth.RoleOwner) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *memStore) ApproveAccessRequest(_ context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (invites.AccessRequest, error) {
	return s.reviewLocked(projectID, requestID, reviewerID, invites.StatusApproved, now)
}

func (s *memStore) DeclineAccessRequest(_ context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (invites.AccessRequest, error) {
	return s.reviewLocked(projectID, requestID, reviewerID, invites.StatusDeclined, now)
}

func (s *memStore) reviewLocked(projectID, requestID, reviewerID uuid.UUID, decision invites.AccessRequestStatus, now time.Time) (invites.AccessRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.projects[projectID]
	if !ok {
		return invites.AccessRequest{}, invites.ErrProjectNotFound
	}
	if p.ArchivedAt != nil {
		return invites.AccessRequest{}, invites.ErrProjectArchived
	}
	for i := range s.requests {
		if s.requests[i].ID == requestID && s.requests[i].ProjectID == projectID {
			if s.requests[i].Status != invites.StatusPending {
				return invites.AccessRequest{}, invites.ErrRequestAlreadyReviewed
			}
			ts := now.UTC()
			rev := reviewerID
			s.requests[i].Status = decision
			s.requests[i].ReviewedBy = &rev
			s.requests[i].ReviewedAt = &ts
			if decision == invites.StatusApproved {
				if _, exists := s.hasActiveMemberLocked(projectID, s.requests[i].UserID); !exists {
					s.members = append(s.members, memMember{
						ID:        uuid.New(),
						ProjectID: projectID,
						UserID:    s.requests[i].UserID,
						Role:      auth.RoleClient,
					})
				}
			}
			return s.requests[i], nil
		}
	}
	return invites.AccessRequest{}, invites.ErrAccessRequestNotFound
}

func TestHTTPTurnstileVerifier_SiteverifyAndHostnameGuard(t *testing.T) {
	siteverify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		tok := r.FormValue("response")
		switch tok {
		case "valid-token":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"reqora.example.com"}`))
		case "wrong-host-token":
			_, _ = w.Write([]byte(`{"success":true,"hostname":"evil.example.com"}`))
		case "server-error":
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
		}
	}))
	defer siteverify.Close()

	verifier, err := invites.NewHTTPTurnstileVerifier(invites.HTTPTurnstileConfig{
		SecretKey:        "secret-key",
		VerifyURL:        siteverify.URL,
		AllowedHostnames: []string{"reqora.example.com"},
		HTTPClient:       siteverify.Client(),
	})
	if err != nil {
		t.Fatalf("NewHTTPTurnstileVerifier: %v", err)
	}

	res, err := verifier.Verify(context.Background(), "valid-token", "203.0.113.5")
	if err != nil || !res.Success {
		t.Fatalf("expected valid token success, got res=%+v err=%v", res, err)
	}

	resBad, err := verifier.Verify(context.Background(), "bad-token", "")
	if err != nil || resBad.Success || len(resBad.ErrorCodes) == 0 {
		t.Fatalf("expected bad token failure, got res=%+v err=%v", resBad, err)
	}

	resHost, err := verifier.Verify(context.Background(), "wrong-host-token", "")
	if err != nil || resHost.Success {
		t.Fatalf("expected hostname mismatch failure, got res=%+v err=%v", resHost, err)
	}

	if _, err := verifier.Verify(context.Background(), "server-error", ""); err == nil {
		t.Fatal("expected error on 502 from siteverify")
	}
}

func TestInvitesEndToEnd_TurnstileApprovalRotationAndIsolation(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 15, 0, 0, time.UTC)
	owner := auth.User{ID: uuid.New(), Email: "owner@reqora.test", FullName: "Alex Owner", GlobalRole: auth.RoleOwner}
	dev := auth.User{ID: uuid.New(), Email: "dev@reqora.test", FullName: "Maya Dev", GlobalRole: auth.RoleDeveloper}
	client1 := auth.User{ID: uuid.New(), Email: "c1@reqora.test", FullName: "Sam Client", GlobalRole: auth.RoleClient}
	client2 := auth.User{ID: uuid.New(), Email: "c2@reqora.test", FullName: "Pat Client", GlobalRole: auth.RoleClient}

	store := newMemStore(owner, dev, client1, client2)
	projA := projects.Project{ID: uuid.New(), Name: "Inventory System", Description: "Secret desc", CreatedBy: owner.ID, CreatedAt: now, UpdatedAt: now}
	projB := projects.Project{ID: uuid.New(), Name: "Other Workspace", CreatedBy: owner.ID, CreatedAt: now, UpdatedAt: now}
	store.seedProject(projA, owner.ID)
	store.seedProject(projB, owner.ID)
	store.seedMember(projA.ID, dev.ID, auth.RoleDeveloper)

	siteverify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.FormValue("response") == "turnstile-pass" {
			_, _ = w.Write([]byte(`{"success":true,"hostname":"localhost"}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	defer siteverify.Close()

	verifier, err := invites.NewHTTPTurnstileVerifier(invites.HTTPTurnstileConfig{
		SecretKey:  "test-turnstile-secret",
		VerifyURL:  siteverify.URL,
		HTTPClient: siteverify.Client(),
	})
	if err != nil {
		t.Fatalf("NewHTTPTurnstileVerifier: %v", err)
	}

	auditRec := &memAuditRecorder{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(auditRec, log)

	projectsSvc, err := projects.NewService(projects.ServiceDeps{Repo: store, Audit: auditSvc, Logger: log})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}
	projectsHandler := projects.NewHandler(projects.HandlerDeps{Env: config.EnvTest, Service: projectsSvc, Logger: log})

	var requestedHookCount, decisionHookCount int
	invitesSvc, err := invites.NewService(invites.ServiceDeps{
		Repo:              store,
		Turnstile:         verifier,
		TurnstileSiteKey:  "site-key-test",
		Audit:             auditSvc,
		Logger:            log,
		Now:               func() time.Time { return now },
		OnAccessRequested: func(context.Context, invites.AccessRequest) { requestedHookCount++ },
		OnAccessDecision:  func(context.Context, invites.AccessRequest) { decisionHookCount++ },
	})
	if err != nil {
		t.Fatalf("invites.NewService: %v", err)
	}

	turnstileCfg := config.TurnstileConfig{
		SiteKey:                 "site-key-test",
		SecretKey:               "test-turnstile-secret",
		VerifyURL:               siteverify.URL,
		RateLimitInviteIPPerMin: 120,
		RateLimitInviteIPBurst:  40,
	}
	invitesHandler := invites.NewHandler(invites.HandlerDeps{
		Env:             config.EnvTest,
		TurnstileConfig: turnstileCfg,
		Service:         invitesSvc,
		ProjectsService: projectsSvc,
		Audit:           auditSvc,
		Logger:          log,
	})

	const csrfToken = "invite-test-csrf-token-123456"
	csrfHash := security.HashToken(csrfToken)
	sessionMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawID := strings.TrimSpace(r.Header.Get("X-Test-User-ID"))
			if rawID == "" {
				next.ServeHTTP(w, r)
				return
			}
			uid := uuid.MustParse(rawID)
			u := store.users[uid]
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
		SessionMiddleware: sessionMW,
		ExtraRoutes: func(mux *http.ServeMux) {
			projectsHandler.RegisterRoutes(mux)
			invitesHandler.RegisterRoutes(mux, limiter)
		},
	})

	doReq := func(method, path string, actor *auth.User, body string) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = bytes.NewBufferString(body)
		}
		req := httptest.NewRequest(method, path, rdr)
		if actor != nil {
			req.Header.Set("X-Test-User-ID", actor.ID.String())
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

	// 1. Developer cannot generate invites (403); Owner generates 256-bit invite (201).
	if rec := doReq(http.MethodPost, "/api/projects/"+projA.ID.String()+"/invite", &dev, ``); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 developer creating invite, got %d", rec.Code)
	}
	createInv := doReq(http.MethodPost, "/api/projects/"+projA.ID.String()+"/invite", &owner, ``)
	if createInv.Code != http.StatusCreated {
		t.Fatalf("expected 201 create invite, got %d: %s", createInv.Code, createInv.Body.String())
	}
	var invPayload struct {
		Invite invites.ProjectInviteDTO `json:"invite"`
	}
	_ = json.Unmarshal(createInv.Body.Bytes(), &invPayload)
	token1 := invPayload.Invite.Token
	if len(token1) < 32 {
		t.Fatalf("expected high-entropy token >= 32 chars, got %d", len(token1))
	}

	// 2. Public preview exposes ONLY project_name (no project_id, no description).
	pubRec := doReq(http.MethodGet, "/api/invites/"+token1, nil, ``)
	if pubRec.Code != http.StatusOK {
		t.Fatalf("expected 200 public preview, got %d", pubRec.Code)
	}
	if strings.Contains(pubRec.Body.String(), projA.ID.String()) || strings.Contains(pubRec.Body.String(), "Secret desc") {
		t.Fatalf("public invite preview leaked private project details: %s", pubRec.Body.String())
	}
	if !strings.Contains(pubRec.Body.String(), `"viewer_state":"unauthenticated"`) {
		t.Fatalf("expected unauthenticated viewer_state, got %s", pubRec.Body.String())
	}

	// 3. Invalid/missing Turnstile fails with 400 and logs security.turnstile_failed.
	badTurn := doReq(http.MethodPost, "/api/invites/"+token1+"/request", &client1, `{"turnstile_token":"bad-token"}`)
	if badTurn.Code != http.StatusBadRequest || !strings.Contains(badTurn.Body.String(), `"turnstile_failed"`) {
		t.Fatalf("expected 400 turnstile_failed, got %d: %s", badTurn.Code, badTurn.Body.String())
	}
	missTurn := doReq(http.MethodPost, "/api/invites/"+token1+"/request", &client1, `{"turnstile_token":""}`)
	if missTurn.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 missing turnstile token, got %d", missTurn.Code)
	}

	// 4. Valid Turnstile creates pending access requests for client1 and client2; duplicate rejected (409).
	reqC1 := doReq(http.MethodPost, "/api/invites/"+token1+"/request", &client1, `{"turnstile_token":"turnstile-pass"}`)
	if reqC1.Code != http.StatusCreated {
		t.Fatalf("expected 201 access request, got %d: %s", reqC1.Code, reqC1.Body.String())
	}
	var c1Payload struct {
		AccessRequest invites.AccessRequestDTO `json:"access_request"`
	}
	_ = json.Unmarshal(reqC1.Body.Bytes(), &c1Payload)

	dupC1 := doReq(http.MethodPost, "/api/invites/"+token1+"/request", &client1, `{"turnstile_token":"turnstile-pass"}`)
	if dupC1.Code != http.StatusConflict || !strings.Contains(dupC1.Body.String(), `"request_already_pending"`) {
		t.Fatalf("expected 409 request_already_pending, got %d: %s", dupC1.Code, dupC1.Body.String())
	}

	reqC2 := doReq(http.MethodPost, "/api/invites/"+token1+"/request", &client2, `{"turnstile_token":"turnstile-pass"}`)
	if reqC2.Code != http.StatusCreated {
		t.Fatalf("expected 201 client2 request, got %d", reqC2.Code)
	}
	var c2Payload struct {
		AccessRequest invites.AccessRequestDTO `json:"access_request"`
	}
	_ = json.Unmarshal(reqC2.Body.Bytes(), &c2Payload)

	// 5. Pending clients CANNOT access the project yet (404).
	if rec := doReq(http.MethodGet, "/api/projects/"+projA.ID.String(), &client1, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for pending client on project endpoint, got %d", rec.Code)
	}

	// 6. Assigned Developer sees 2 pending requests, approves client1, declines client2.
	pendingRec := doReq(http.MethodGet, "/api/access-requests/pending", &dev, ``)
	if pendingRec.Code != http.StatusOK || !strings.Contains(pendingRec.Body.String(), `"total_count":2`) {
		t.Fatalf("expected developer pending count 2, got %d: %s", pendingRec.Code, pendingRec.Body.String())
	}

	// Cross-project requestId tampering must fail with 404.
	if rec := doReq(http.MethodPost, "/api/projects/"+projB.ID.String()+"/access-requests/"+c1Payload.AccessRequest.ID+"/approve", &owner, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 cross-project requestId approval, got %d", rec.Code)
	}

	if rec := doReq(http.MethodPost, "/api/projects/"+projA.ID.String()+"/access-requests/"+c1Payload.AccessRequest.ID+"/approve", &dev, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 developer approve client1, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/projects/"+projA.ID.String()+"/access-requests/"+c2Payload.AccessRequest.ID+"/decline", &dev, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 developer decline client2, got %d: %s", rec.Code, rec.Body.String())
	}

	// 7. Approved client1 now gets 200 on project and preview=member; declined client2 still gets 404 and preview=declined.
	if rec := doReq(http.MethodGet, "/api/projects/"+projA.ID.String(), &client1, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 approved client1 project access, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/projects/"+projA.ID.String(), &client2, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 declined client2 project access, got %d", rec.Code)
	}
	prevC1 := doReq(http.MethodGet, "/api/invites/"+token1, &client1, ``)
	if !strings.Contains(prevC1.Body.String(), `"viewer_state":"member"`) || !strings.Contains(prevC1.Body.String(), projA.ID.String()) {
		t.Fatalf("expected member viewer_state + project_id for client1, got %s", prevC1.Body.String())
	}
	prevC2 := doReq(http.MethodGet, "/api/invites/"+token1, &client2, ``)
	if !strings.Contains(prevC2.Body.String(), `"viewer_state":"declined"`) {
		t.Fatalf("expected declined viewer_state for client2, got %s", prevC2.Body.String())
	}
	// Approved client1 gets 403 on access-requests management routes.
	if rec := doReq(http.MethodGet, "/api/projects/"+projA.ID.String()+"/access-requests", &client1, ``); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 client listing access requests, got %d", rec.Code)
	}

	// 8. Rotating & revoking invite invalidates old tokens immediately while preserving client1 access.
	rotRec := doReq(http.MethodPost, "/api/projects/"+projA.ID.String()+"/invite/rotate", &owner, ``)
	if rotRec.Code != http.StatusOK {
		t.Fatalf("expected 200 rotate invite, got %d", rotRec.Code)
	}
	var rotPayload struct {
		Invite invites.ProjectInviteDTO `json:"invite"`
	}
	_ = json.Unmarshal(rotRec.Body.Bytes(), &rotPayload)
	token2 := rotPayload.Invite.Token
	if token2 == token1 {
		t.Fatal("expected rotated token to differ from original token")
	}
	if rec := doReq(http.MethodGet, "/api/invites/"+token1, nil, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for rotated-out token1, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/invites/"+token2, nil, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for new rotated token2, got %d", rec.Code)
	}

	if rec := doReq(http.MethodDelete, "/api/projects/"+projA.ID.String()+"/invite", &owner, ``); rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 revoke invite, got %d", rec.Code)
	}
	if rec := doReq(http.MethodGet, "/api/invites/"+token2, nil, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for revoked token2, got %d", rec.Code)
	}
	// Approved client1 retains full project access after rotate & revoke.
	if rec := doReq(http.MethodGet, "/api/projects/"+projA.ID.String(), &client1, ``); rec.Code != http.StatusOK {
		t.Fatalf("expected client1 to retain access after invite revocation, got %d", rec.Code)
	}

	// 9. Verify hooks and audit events (including zero raw token leakage).
	if requestedHookCount != 2 || decisionHookCount != 2 {
		t.Fatalf("expected hooks requested=2 decision=2, got %d / %d", requestedHookCount, decisionHookCount)
	}
	seen := make(map[audit.EventType]bool)
	for _, ev := range auditRec.snapshot() {
		seen[ev.EventType] = true
		rawMeta, _ := json.Marshal(ev.Metadata)
		if strings.Contains(string(rawMeta), token1) || strings.Contains(string(rawMeta), token2) {
			t.Fatalf("audit metadata leaked raw invite token in event %s", ev.EventType)
		}
	}
	for _, want := range []audit.EventType{
		audit.EventInviteCreated,
		audit.EventInviteRotated,
		audit.EventInviteRevoked,
		audit.EventSecurityTurnstileFailed,
		audit.EventAccessRequested,
		audit.EventAccessApproved,
		audit.EventAccessDeclined,
	} {
		if !seen[want] {
			t.Fatalf("missing expected audit event %s", want)
		}
	}
}
