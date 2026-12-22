package requests

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles dependencies required to construct a requests HTTP Handler.
type HandlerDeps struct {
	Env              config.Env
	TrustedProxyHops int
	Service          *Service
	ProjectsService  *projects.Service
	Logger           *slog.Logger
}

// Handler serves project-scoped REST endpoints for client request creation,
// listing, detail lookup, submitter-only Submitted editing, and withdrawal.
type Handler struct {
	env              config.Env
	trustedProxyHops int
	service          *Service
	projectsSvc      *projects.Service
	log              *slog.Logger
}

// NewHandler constructs a requests HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:              deps.Env,
		trustedProxyHops: deps.TrustedProxyHops,
		service:          deps.Service,
		projectsSvc:      deps.ProjectsService,
		log:              deps.Logger,
	}
}

// RegisterRoutes mounts all project-scoped client request CRUD and Kanban
// status transition endpoints with role-appropriate project authorization and
// active-project enforcement on mutations.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	anyMember := projects.AuthorizeProject(h.env, h.projectsSvc, projects.AccessAnyMember, h.log)
	devOrOwner := projects.AuthorizeProject(h.env, h.projectsSvc, projects.AccessDeveloperOrOwner, h.log)
	activeProject := projects.RequireActiveProject()

	mux.Handle("GET /api/projects/{projectId}/requests", anyMember(http.HandlerFunc(h.handleListRequests)))
	mux.Handle("POST /api/projects/{projectId}/requests", anyMember(activeProject(http.HandlerFunc(h.handleCreateRequest))))
	mux.Handle("GET /api/projects/{projectId}/requests/{requestId}", anyMember(http.HandlerFunc(h.handleGetRequest)))
	mux.Handle("PATCH /api/projects/{projectId}/requests/{requestId}", anyMember(activeProject(http.HandlerFunc(h.handleUpdateRequest))))
	mux.Handle("POST /api/projects/{projectId}/requests/{requestId}/withdraw", anyMember(activeProject(http.HandlerFunc(h.handleWithdrawRequest))))
	mux.Handle("PATCH /api/projects/{projectId}/requests/{requestId}/status", devOrOwner(activeProject(http.HandlerFunc(h.handleTransitionStatus))))
	mux.Handle("GET /api/projects/{projectId}/requests/{requestId}/comments", anyMember(http.HandlerFunc(h.handleListComments)))
	mux.Handle("POST /api/projects/{projectId}/requests/{requestId}/comments", anyMember(activeProject(http.HandlerFunc(h.handleCreateComment))))
	mux.Handle("DELETE /api/projects/{projectId}/requests/{requestId}/comments/{commentId}", anyMember(activeProject(http.HandlerFunc(h.handleDeleteComment))))
}

// nullableString distinguishes an omitted JSON field from an explicit null or
// string value during PATCH decoding while preserving DisallowUnknownFields.
type nullableString struct {
	Set   bool
	Value *string
}

// UnmarshalJSON records field presence and decodes either JSON null or a string.
func (ns *nullableString) UnmarshalJSON(data []byte) error {
	ns.Set = true
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		ns.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return err
	}
	ns.Value = &s
	return nil
}

// createRequestBody defines the strict JSON contract for POST .../requests.
// Intentionally omits any priority, urgency, severity, or status fields so
// DisallowUnknownFields rejects them deterministically with HTTP 400.
type createRequestBody struct {
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	RequestType  string  `json:"request_type"`
	ReferenceURL *string `json:"reference_url"`
}

// updateRequestBody defines the strict JSON contract for PATCH .../requests/{requestId}.
// Intentionally omits any priority, urgency, severity, or status fields.
type updateRequestBody struct {
	Title        *string        `json:"title"`
	Description  *string        `json:"description"`
	RequestType  *string        `json:"request_type"`
	ReferenceURL nullableString `json:"reference_url"`
}

// transitionStatusBody defines the strict JSON contract for
// PATCH .../requests/{requestId}/status. Intentionally omits any priority,
// urgency, severity, or manual ordering fields.
type transitionStatusBody struct {
	Status        string  `json:"status"`
	DeclineReason *string `json:"decline_reason"`
}

// handleListRequests handles GET /api/projects/{projectId}/requests.
func (h *Handler) handleListRequests(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	rawStatus := strings.TrimSpace(r.URL.Query().Get("status"))
	rawType := strings.TrimSpace(r.URL.Query().Get("type"))
	rawSince := strings.TrimSpace(r.URL.Query().Get("since"))

	listRes, err := h.service.ListRequests(r.Context(), projCtx.Project.ID, rawStatus, rawType, rawSince)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	archived := projCtx.Project.IsArchived()
	dtos := make([]RequestDTO, 0, len(listRes.Requests))
	for _, item := range listRes.Requests {
		dtos = append(dtos, item.ToDTO(authSess.User.ID, archived))
	}
	withdrawnIDs := make([]string, 0, len(listRes.WithdrawnIDs))
	for _, wid := range listRes.WithdrawnIDs {
		withdrawnIDs = append(withdrawnIDs, wid.String())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"requests":      dtos,
		"withdrawn_ids": withdrawnIDs,
		"server_time":   listRes.ServerTime.UTC().Format("2006-01-02T15:04:05.999999999Z"),
	})
}

// handleCreateRequest handles POST /api/projects/{projectId}/requests.
func (h *Handler) handleCreateRequest(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	var body createRequestBody
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	created, err := h.service.CreateRequest(
		r.Context(),
		authSess.User.ID,
		projCtx.Project.ID,
		body.Title,
		body.Description,
		body.RequestType,
		body.ReferenceURL,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"request": created.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleGetRequest handles GET /api/projects/{projectId}/requests/{requestId}.
func (h *Handler) handleGetRequest(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	requestID, err := uuid.Parse(r.PathValue("requestId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "request_not_found", "Request not found."))
		return
	}

	item, err := h.service.GetRequest(r.Context(), projCtx.Project.ID, requestID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"request": item.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleUpdateRequest handles PATCH /api/projects/{projectId}/requests/{requestId}.
func (h *Handler) handleUpdateRequest(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	requestID, err := uuid.Parse(r.PathValue("requestId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "request_not_found", "Request not found."))
		return
	}

	var body updateRequestBody
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	updated, err := h.service.UpdateRequest(
		r.Context(),
		authSess.User.ID,
		projCtx.Project.ID,
		requestID,
		body.Title,
		body.Description,
		body.RequestType,
		body.ReferenceURL.Set,
		body.ReferenceURL.Value,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"request": updated.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleWithdrawRequest handles POST /api/projects/{projectId}/requests/{requestId}/withdraw.
func (h *Handler) handleWithdrawRequest(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	requestID, err := uuid.Parse(r.PathValue("requestId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "request_not_found", "Request not found."))
		return
	}

	withdrawn, err := h.service.WithdrawRequest(r.Context(), authSess.User.ID, projCtx.Project.ID, requestID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"request": withdrawn.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleTransitionStatus handles PATCH /api/projects/{projectId}/requests/{requestId}/status.
// Restricted strictly to the platform Owner and Developers assigned to projectId.
func (h *Handler) handleTransitionStatus(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	requestID, err := uuid.Parse(r.PathValue("requestId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "request_not_found", "Request not found."))
		return
	}

	var body transitionStatusBody
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	updated, err := h.service.TransitionStatus(
		r.Context(),
		authSess.User.ID,
		projCtx.Project.ID,
		requestID,
		body.Status,
		body.DeclineReason,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"request": updated.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// writeDomainError maps requests domain errors to sanitized canonical APIError
// responses without leaking SQL or internal stack details.
func (h *Handler) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr *ValidationError
	switch {
	case errors.As(err, &valErr):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
	case errors.Is(err, ErrProjectNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
	case errors.Is(err, ErrProjectArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_archived", "This project is archived and read-only."))
	case errors.Is(err, ErrRequestNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "request_not_found", "Request not found."))
	case errors.Is(err, ErrCommentNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "comment_not_found", "Comment not found."))
	case errors.Is(err, ErrNotSubmitter):
		security.WriteAPIError(w, security.NewAPIError(http.StatusForbidden, "forbidden", "Only the original submitter can modify or withdraw this request."))
	case errors.Is(err, ErrNotCommentAuthor):
		security.WriteAPIError(w, security.NewAPIError(http.StatusForbidden, "forbidden", "Only the comment author can delete this comment."))
	case errors.Is(err, ErrRequestNotEditable):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "request_not_editable", "Requests can only be edited while in Submitted status."))
	case errors.Is(err, ErrRequestNotWithdrawable):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "request_not_withdrawable", "Requests can only be withdrawn while in Submitted status."))
	default:
		security.HandleInternalError(w, r, h.log, err)
	}
}

// requestMeta extracts sanitized client IP and User-Agent metadata for auditing.
func (h *Handler) requestMeta(r *http.Request) RequestMeta {
	var ipPtr *netip.Addr
	if ip, ok := security.ClientIP(r, h.trustedProxyHops); ok {
		ipCopy := ip
		ipPtr = &ipCopy
	}
	return RequestMeta{
		IPAddress: ipPtr,
		UserAgent: r.UserAgent(),
	}
}

// setNoStoreHeaders prevents browser or proxy caching of private request data.
func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// writeJSON encodes payload as JSON with standard headers.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
