package auditapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
)

type stubAuditRepo struct {
	lastFilter audit.ListFilter
	result     audit.ListResult
	err        error
}

func (s *stubAuditRepo) Record(_ context.Context, _ audit.Event) error {
	return nil
}

func (s *stubAuditRepo) List(_ context.Context, filter audit.ListFilter) (audit.ListResult, error) {
	s.lastFilter = filter
	if s.err != nil {
		return audit.ListResult{}, s.err
	}
	return s.result, nil
}

func withRoleSession(r *http.Request, role auth.GlobalRole) *http.Request {
	userID := uuid.Must(uuid.NewV7())
	sessionID := uuid.Must(uuid.NewV7())
	ctx := auth.WithSessionContext(r.Context(), auth.AuthenticatedSession{
		Session: auth.Session{
			ID:     sessionID,
			UserID: userID,
		},
		User: auth.User{
			ID:         userID,
			Email:      string(role) + "@example.com",
			FullName:   "Test " + string(role),
			GlobalRole: role,
		},
	})
	return r.WithContext(ctx)
}

func TestHandleListAuditLogs_RBACFilteringPaginationAndValidation(t *testing.T) {
	rowID := uuid.Must(uuid.NewV7())
	actorID := uuid.Must(uuid.NewV7())
	projectID := uuid.Must(uuid.NewV7())
	nextID := uuid.Must(uuid.NewV7())
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	actorName := "Owner One"
	actorEmail := "owner@example.com"
	actorRole := "owner"
	projectName := "Inventory System"
	ip := "203.0.113.42"
	ua := "Mozilla/5.0"

	repo := &stubAuditRepo{
		result: audit.ListResult{
			Entries: []audit.Entry{
				{
					ID:          rowID,
					EventType:   audit.EventAuthLoginFailure,
					ActorID:     &actorID,
					ActorName:   &actorName,
					ActorEmail:  &actorEmail,
					ActorRole:   &actorRole,
					ProjectID:   &projectID,
					ProjectName: &projectName,
					IPAddress:   &ip,
					UserAgent:   &ua,
					Metadata:    map[string]any{"reason": "invalid_state"},
					CreatedAt:   now,
				},
			},
			NextCursor: &nextID,
			HasMore:    true,
			ServerTime: now,
		},
	}

	svc := audit.NewService(repo, nil)
	h := NewHandler(HandlerDeps{
		Env:     config.EnvTest,
		Service: svc,
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	// 1. Unauthenticated -> 401 unauthorized.
	recUnauth := httptest.NewRecorder()
	mux.ServeHTTP(recUnauth, httptest.NewRequest(http.MethodGet, "/api/admin/audit-logs", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated caller, got %d", recUnauth.Code)
	}

	// 2. Client -> 403 forbidden.
	recClient := httptest.NewRecorder()
	mux.ServeHTTP(recClient, withRoleSession(httptest.NewRequest(http.MethodGet, "/api/admin/audit-logs?project_id="+projectID.String(), nil), auth.RoleClient))
	if recClient.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for client caller, got %d", recClient.Code)
	}

	// 3. Developer -> 403 forbidden.
	recDev := httptest.NewRecorder()
	mux.ServeHTTP(recDev, withRoleSession(httptest.NewRequest(http.MethodGet, "/api/admin/audit-logs", nil), auth.RoleDeveloper))
	if recDev.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for developer caller, got %d", recDev.Code)
	}

	// 4. Owner with full filter set -> 200 OK with Cache-Control: no-store.
	beforeID := uuid.Must(uuid.NewV7())
	reqURL := "/api/admin/audit-logs?limit=10&event_type=auth.login_failure&project_id=" + projectID.String() +
		"&actor_id=" + actorID.String() +
		"&before=" + beforeID.String() +
		"&from=2026-12-20T00:00:00Z&to=2026-12-22T23:59:59Z"
	recOwner := httptest.NewRecorder()
	mux.ServeHTTP(recOwner, withRoleSession(httptest.NewRequest(http.MethodGet, reqURL, nil), auth.RoleOwner))
	if recOwner.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner caller, got %d: %s", recOwner.Code, recOwner.Body.String())
	}
	if gotCC := recOwner.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("expected Cache-Control=no-store, got %q", gotCC)
	}

	var resp ListResponse
	if err := json.Unmarshal(recOwner.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.AuditLogs) != 1 || !resp.HasMore || resp.NextCursor == nil || *resp.NextCursor != nextID.String() {
		t.Fatalf("unexpected response payload: %+v", resp)
	}
	if resp.AuditLogs[0].IPAddress == nil || *resp.AuditLogs[0].IPAddress != "203.0.113.42" {
		t.Fatalf("unexpected ip_address in DTO: %+v", resp.AuditLogs[0])
	}
	if repo.lastFilter.Limit != 10 || repo.lastFilter.EventType != "auth.login_failure" ||
		repo.lastFilter.ProjectID == nil || *repo.lastFilter.ProjectID != projectID ||
		repo.lastFilter.ActorID == nil || *repo.lastFilter.ActorID != actorID ||
		repo.lastFilter.BeforeID == nil || *repo.lastFilter.BeforeID != beforeID {
		t.Fatalf("unexpected filter forwarded to audit service: %+v", repo.lastFilter)
	}

	// 5. Validation errors -> 400 validation_error.
	badQueries := []string{
		"/api/admin/audit-logs?limit=0",
		"/api/admin/audit-logs?limit=101",
		"/api/admin/audit-logs?limit=abc",
		"/api/admin/audit-logs?before=not-a-uuid",
		"/api/admin/audit-logs?project_id=not-a-uuid",
		"/api/admin/audit-logs?actor_id=not-a-uuid",
		"/api/admin/audit-logs?event_type=INVALID_UPPER",
		"/api/admin/audit-logs?from=not-a-date",
		"/api/admin/audit-logs?to=not-a-date",
		"/api/admin/audit-logs?from=2026-12-22T12:00:00Z&to=2026-12-21T12:00:00Z",
	}
	for _, u := range badQueries {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, withRoleSession(httptest.NewRequest(http.MethodGet, u, nil), auth.RoleOwner))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d: %s", u, rec.Code, rec.Body.String())
		}
	}
}
