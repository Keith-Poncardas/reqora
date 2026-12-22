package invites

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles dependencies required to construct an invites HTTP Handler.
type HandlerDeps struct {
	Env              config.Env
	TurnstileConfig  config.TurnstileConfig
	TrustedProxyHops int
	Service          *Service
	ProjectsService  *projects.Service
	Audit            *audit.Service
	Logger           *slog.Logger
}

// Handler serves REST endpoints for Owner invite link management, public
// invite preview, Turnstile-verified access request submission, and
// Owner/Developer approval workflows.
type Handler struct {
	env              config.Env
	turnstileCfg     config.TurnstileConfig
	trustedProxyHops int
	service          *Service
	projectsSvc      *projects.Service
	audit            *audit.Service
	log              *slog.Logger
}

// NewHandler constructs an invites HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:              deps.Env,
		turnstileCfg:     deps.TurnstileConfig,
		trustedProxyHops: deps.TrustedProxyHops,
		service:          deps.Service,
		projectsSvc:      deps.ProjectsService,
		audit:            deps.Audit,
		log:              deps.Logger,
	}
}

// RegisterRoutes mounts all P2-S3 invite link and access approval routes on mux
// with dedicated invite IP rate limiting and reusable project RBAC middleware.
func (h *Handler) RegisterRoutes(mux *http.ServeMux, limiter *security.RateLimiter) {
	requireAuth := auth.RequireAuth(h.env)
	ownerProject := projects.AuthorizeProject(h.env, h.projectsSvc, projects.AccessOwnerOnly, h.log)
	devOrOwner := projects.AuthorizeProject(h.env, h.projectsSvc, projects.AccessDeveloperOrOwner, h.log)
	activeProject := projects.RequireActiveProject()

	wrapInviteRateLimit := func(next http.Handler) http.Handler {
		if limiter == nil {
			return next
		}
		perMin := h.turnstileCfg.RateLimitInviteIPPerMin
		if perMin <= 0 {
			perMin = 30
		}
		burst := h.turnstileCfg.RateLimitInviteIPBurst
		if burst <= 0 {
			burst = 10
		}
		policy := security.RateLimitPolicy{
			Name:       "invite_ip",
			RatePerSec: float64(perMin) / 60.0,
			Burst:      burst,
			KeyFunc:    security.KeyByIP(h.trustedProxyHops),
		}
		return security.RateLimitMiddleware(limiter, policy, h.trustedProxyHops, h.audit, h.log)(next)
	}

	// Owner-managed project invite link lifecycle.
	mux.Handle("GET /api/projects/{projectId}/invite", ownerProject(http.HandlerFunc(h.handleGetProjectInvite)))
	mux.Handle("POST /api/projects/{projectId}/invite", ownerProject(activeProject(http.HandlerFunc(h.handleCreateProjectInvite))))
	mux.Handle("POST /api/projects/{projectId}/invite/rotate", ownerProject(activeProject(http.HandlerFunc(h.handleRotateProjectInvite))))
	mux.Handle("DELETE /api/projects/{projectId}/invite", ownerProject(activeProject(http.HandlerFunc(h.handleRevokeProjectInvite))))

	// Public invite preview & Turnstile-protected client access request.
	mux.Handle("GET /api/invites/{token}", wrapInviteRateLimit(http.HandlerFunc(h.handlePreviewInvite)))
	mux.Handle("POST /api/invites/{token}/request", wrapInviteRateLimit(requireAuth(http.HandlerFunc(h.handleSubmitAccessRequest))))

	// Owner & assigned Developer access approval queues.
	mux.Handle("GET /api/access-requests/pending", requireAuth(http.HandlerFunc(h.handleListMyPendingApprovals)))
	mux.Handle("GET /api/projects/{projectId}/access-requests", devOrOwner(http.HandlerFunc(h.handleListProjectAccessRequests)))
	mux.Handle("POST /api/projects/{projectId}/access-requests/{requestId}/approve", devOrOwner(activeProject(http.HandlerFunc(h.handleApproveAccessRequest))))
	mux.Handle("POST /api/projects/{projectId}/access-requests/{requestId}/decline", devOrOwner(activeProject(http.HandlerFunc(h.handleDeclineAccessRequest))))
}

type submitAccessRequestBody struct {
	TurnstileToken string `json:"turnstile_token"`
}

// handleGetProjectInvite handles GET /api/projects/{projectId}/invite (Owner-only).
func (h *Handler) handleGetProjectInvite(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	inv, err := h.service.GetActiveInvite(r.Context(), projCtx.Project.ID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	if inv == nil {
		writeJSON(w, http.StatusOK, map[string]any{"invite": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invite": inv.ToDTO()})
}

// handleCreateProjectInvite handles POST /api/projects/{projectId}/invite (Owner-only, active project).
func (h *Handler) handleCreateProjectInvite(w http.ResponseWriter, r *http.Request) {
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

	inv, err := h.service.CreateInvite(r.Context(), authSess.User.ID, projCtx.Project.ID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"invite": inv.ToDTO()})
}

// handleRotateProjectInvite handles POST /api/projects/{projectId}/invite/rotate (Owner-only, active project).
func (h *Handler) handleRotateProjectInvite(w http.ResponseWriter, r *http.Request) {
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

	inv, err := h.service.RotateInvite(r.Context(), authSess.User.ID, projCtx.Project.ID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invite": inv.ToDTO()})
}

// handleRevokeProjectInvite handles DELETE /api/projects/{projectId}/invite (Owner-only, active project).
func (h *Handler) handleRevokeProjectInvite(w http.ResponseWriter, r *http.Request) {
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

	if err := h.service.RevokeInvite(r.Context(), authSess.User.ID, projCtx.Project.ID, h.requestMeta(r)); err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePreviewInvite handles GET /api/invites/{token} (public; optional session).
func (h *Handler) handlePreviewInvite(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	var (
		viewerID   *uuid.UUID
		viewerRole *auth.GlobalRole
	)
	if authSess, ok := auth.SessionFromContext(r.Context()); ok {
		uid := authSess.User.ID
		role := authSess.User.GlobalRole
		viewerID = &uid
		viewerRole = &role
	}

	preview, err := h.service.GetInvitePreview(r.Context(), r.PathValue("token"), viewerID, viewerRole)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, preview.ToDTO())
}

// handleSubmitAccessRequest handles POST /api/invites/{token}/request (authenticated + Turnstile).
func (h *Handler) handleSubmitAccessRequest(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	var body submitAccessRequestBody
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	created, err := h.service.SubmitAccessRequest(
		r.Context(),
		r.PathValue("token"),
		authSess.User.ID,
		authSess.User.GlobalRole,
		body.TurnstileToken,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"access_request": created.ToDTO()})
}

// handleListMyPendingApprovals handles GET /api/access-requests/pending.
func (h *Handler) handleListMyPendingApprovals(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	list, err := h.service.ListPendingAccessRequestsForUser(r.Context(), authSess.User.ID, authSess.User.GlobalRole)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]AccessRequestDTO, 0, len(list))
	for _, item := range list {
		dtos = append(dtos, item.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_requests": dtos,
		"total_count":     len(dtos),
	})
}

// handleListProjectAccessRequests handles GET /api/projects/{projectId}/access-requests (Owner or assigned Developer).
func (h *Handler) handleListProjectAccessRequests(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	projCtx, ok := projects.ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
		return
	}

	list, err := h.service.ListProjectAccessRequests(r.Context(), projCtx.Project.ID, r.URL.Query().Get("status"))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]AccessRequestDTO, 0, len(list))
	for _, item := range list {
		dtos = append(dtos, item.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_requests": dtos})
}

// handleApproveAccessRequest handles POST /api/projects/{projectId}/access-requests/{requestId}/approve.
func (h *Handler) handleApproveAccessRequest(w http.ResponseWriter, r *http.Request) {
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
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "access_request_not_found", "Access request not found."))
		return
	}

	approved, err := h.service.ApproveAccessRequest(r.Context(), authSess.User.ID, projCtx.Project.ID, requestID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_request": approved.ToDTO()})
}

// handleDeclineAccessRequest handles POST /api/projects/{projectId}/access-requests/{requestId}/decline.
func (h *Handler) handleDeclineAccessRequest(w http.ResponseWriter, r *http.Request) {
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
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "access_request_not_found", "Access request not found."))
		return
	}

	declined, err := h.service.DeclineAccessRequest(r.Context(), authSess.User.ID, projCtx.Project.ID, requestID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_request": declined.ToDTO()})
}

func (h *Handler) requestMeta(r *http.Request) RequestMeta {
	var ipPtr *netip.Addr
	if ip, ok := security.ClientIP(r, h.trustedProxyHops); ok {
		ipCopy := ip
		ipPtr = &ipCopy
	}
	return RequestMeta{
		IPAddress: ipPtr,
		UserAgent: audit.TruncateUserAgent(r.UserAgent()),
	}
}

func (h *Handler) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr *ValidationError
	if errors.As(err, &valErr) {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
		return
	}

	switch {
	case errors.Is(err, ErrProjectNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Project not found."))
	case errors.Is(err, ErrProjectArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_archived", "This project is archived and read-only."))
	case errors.Is(err, ErrInviteNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "invite_not_found", "This invite link is invalid or has been revoked."))
	case errors.Is(err, ErrInviteAlreadyExists):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "invite_already_exists", "An active invite link already exists for this project. Rotate it to generate a new link."))
	case errors.Is(err, ErrTurnstileFailed):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "turnstile_failed", "Verification challenge failed. Please try again."))
	case errors.Is(err, ErrTurnstileUnavailable):
		security.WriteAPIError(w, security.NewAPIError(http.StatusServiceUnavailable, "turnstile_unavailable", "Verification service is temporarily unavailable. Please try again."))
	case errors.Is(err, ErrAlreadyMember):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "already_member", "You already have access to this project."))
	case errors.Is(err, ErrRequestAlreadyPending):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "request_already_pending", "Your access request is already pending approval."))
	case errors.Is(err, ErrAccessRequestNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "access_request_not_found", "Access request not found."))
	case errors.Is(err, ErrRequestAlreadyReviewed):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "request_already_reviewed", "This access request has already been reviewed."))
	default:
		security.HandleInternalError(w, r, h.log, err)
	}
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
