package projects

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
	"reqora/backend/internal/security"
)

// HandlerDeps bundles the dependencies required to construct a projects HTTP Handler.
type HandlerDeps struct {
	Env              config.Env
	TrustedProxyHops int
	Service          *Service
	Logger           *slog.Logger
}

// Handler serves REST endpoints for multi-project workspaces, archive/delete
// lifecycle transitions, project membership management, and Owner user role
// administration.
type Handler struct {
	env              config.Env
	trustedProxyHops int
	service          *Service
	log              *slog.Logger
}

// NewHandler constructs a projects HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:              deps.Env,
		trustedProxyHops: deps.TrustedProxyHops,
		service:          deps.Service,
		log:              deps.Logger,
	}
}

// RegisterRoutes mounts all P2-S2 project, member, and Owner admin user
// endpoints on mux with least-privilege RBAC and archived-project guards.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	requireAuth := auth.RequireAuth(h.env)
	requireOwner := auth.RequireOwner(h.env)
	anyMember := AuthorizeProject(h.env, h.service, AccessAnyMember, h.log)
	devOrOwner := AuthorizeProject(h.env, h.service, AccessDeveloperOrOwner, h.log)
	ownerProject := AuthorizeProject(h.env, h.service, AccessOwnerOnly, h.log)
	activeProject := RequireActiveProject()

	mux.Handle("GET /api/projects", requireAuth(http.HandlerFunc(h.handleListProjects)))
	mux.Handle("POST /api/projects", requireOwner(http.HandlerFunc(h.handleCreateProject)))

	mux.Handle("GET /api/projects/{projectId}", anyMember(http.HandlerFunc(h.handleGetProject)))
	mux.Handle("PATCH /api/projects/{projectId}", ownerProject(activeProject(http.HandlerFunc(h.handleUpdateProject))))
	mux.Handle("POST /api/projects/{projectId}/archive", ownerProject(http.HandlerFunc(h.handleArchiveProject)))
	mux.Handle("POST /api/projects/{projectId}/unarchive", ownerProject(http.HandlerFunc(h.handleUnarchiveProject)))
	mux.Handle("POST /api/projects/{projectId}/delete", ownerProject(http.HandlerFunc(h.handleDeleteProject)))

	mux.Handle("GET /api/projects/{projectId}/members", devOrOwner(http.HandlerFunc(h.handleListMembers)))
	mux.Handle("POST /api/projects/{projectId}/members/developers", ownerProject(activeProject(http.HandlerFunc(h.handleAssignDeveloper))))
	mux.Handle("DELETE /api/projects/{projectId}/members/{userId}", ownerProject(activeProject(http.HandlerFunc(h.handleRemoveMember))))

	mux.Handle("GET /api/admin/users", requireOwner(http.HandlerFunc(h.handleListPlatformUsers)))
	mux.Handle("PATCH /api/admin/users/{userId}/role", requireOwner(http.HandlerFunc(h.handleUpdateUserRole)))
}

type createProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type updateProjectRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type deleteProjectRequest struct {
	ConfirmName string `json:"confirm_name"`
}

type assignDeveloperRequest struct {
	UserID string `json:"user_id"`
}

type updateUserRoleRequest struct {
	GlobalRole auth.GlobalRole `json:"global_role"`
}

// handleListProjects handles GET /api/projects.
func (h *Handler) handleListProjects(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	list, err := h.service.ListProjects(r.Context(), authSess.User.ID, authSess.User.GlobalRole)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]ProjectDTO, 0, len(list))
	for _, p := range list {
		dtos = append(dtos, p.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": dtos})
}

// handleCreateProject handles POST /api/projects (Owner-only).
func (h *Handler) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	var req createProjectRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	proj, err := h.service.CreateProject(r.Context(), authSess.User.ID, req.Name, req.Description, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"project": proj.ToDTO()})
}

// handleGetProject handles GET /api/projects/{projectId}.
func (h *Handler) handleGetProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": projCtx.Project.ToDTO()})
}

// handleUpdateProject handles PATCH /api/projects/{projectId} (Owner-only, active project).
func (h *Handler) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	var req updateProjectRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	updated, err := h.service.UpdateProject(r.Context(), authSess.User.ID, projCtx.Project, UpdateProjectInput{
		Name:        req.Name,
		Description: req.Description,
	}, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": updated.ToDTO()})
}

// handleArchiveProject handles POST /api/projects/{projectId}/archive (Owner-only).
func (h *Handler) handleArchiveProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	archived, err := h.service.ArchiveProject(r.Context(), authSess.User.ID, projCtx.Project.ID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": archived.ToDTO()})
}

// handleUnarchiveProject handles POST /api/projects/{projectId}/unarchive (Owner-only).
func (h *Handler) handleUnarchiveProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	restored, err := h.service.UnarchiveProject(r.Context(), authSess.User.ID, projCtx.Project.ID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project": restored.ToDTO()})
}

// handleDeleteProject handles POST /api/projects/{projectId}/delete (Owner-only, archived project).
func (h *Handler) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	var req deleteProjectRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	if err := h.service.DeleteArchivedProject(r.Context(), authSess.User.ID, projCtx.Project.ID, req.ConfirmName, h.requestMeta(r)); err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListMembers handles GET /api/projects/{projectId}/members (Owner or assigned Developer).
func (h *Handler) handleListMembers(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	members, err := h.service.ListProjectMembers(r.Context(), projCtx.Project.ID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]ProjectMemberDTO, 0, len(members))
	for _, m := range members {
		dtos = append(dtos, m.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": dtos})
}

// handleAssignDeveloper handles POST /api/projects/{projectId}/members/developers (Owner-only, active project).
func (h *Handler) handleAssignDeveloper(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	var req assignDeveloperRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	targetUserID, err := uuid.Parse(req.UserID)
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "invalid_user_id", "A valid user_id is required."))
		return
	}

	member, err := h.service.AssignDeveloper(r.Context(), authSess.User.ID, projCtx.Project.ID, targetUserID, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"member": member.ToDTO()})
}

// handleRemoveMember handles DELETE /api/projects/{projectId}/members/{userId} (Owner-only, active project).
func (h *Handler) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}
	projCtx, ok := ProjectFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, errProjectNotFoundAPI)
		return
	}

	targetUserID, err := uuid.Parse(r.PathValue("userId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "member_not_found", "Active project member not found."))
		return
	}

	if err := h.service.RemoveMember(r.Context(), authSess.User.ID, projCtx.Project.ID, targetUserID, h.requestMeta(r)); err != nil {
		h.writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListPlatformUsers handles GET /api/admin/users (Owner-only).
func (h *Handler) handleListPlatformUsers(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	q := r.URL.Query()
	users, err := h.service.ListPlatformUsers(r.Context(), q.Get("role"), q.Get("q"))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	dtos := make([]PlatformUserDTO, 0, len(users))
	for _, u := range users {
		dtos = append(dtos, u.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": dtos})
}

// handleUpdateUserRole handles PATCH /api/admin/users/{userId}/role (Owner-only).
func (h *Handler) handleUpdateUserRole(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	targetUserID, err := uuid.Parse(r.PathValue("userId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "user_not_found", "User not found."))
		return
	}

	var req updateUserRoleRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	res, err := h.service.UpdateUserGlobalRole(r.Context(), authSess.User.ID, targetUserID, req.GlobalRole, h.requestMeta(r))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user":                  res.User.ToDTO(),
		"revoked_project_count": len(res.RevokedProjectIDs),
	})
}

// requestMeta extracts trusted client IP and bounded User-Agent for audit logs.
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

// writeDomainError maps typed project domain errors into sanitized JSON API
// errors without ever leaking SQL messages or internal error details.
func (h *Handler) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr *ValidationError
	if errors.As(err, &valErr) {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
		return
	}

	switch {
	case errors.Is(err, ErrProjectNotFound):
		security.WriteAPIError(w, errProjectNotFoundAPI)
	case errors.Is(err, ErrProjectArchived):
		security.WriteAPIError(w, errProjectArchivedAPI)
	case errors.Is(err, ErrProjectAlreadyArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_already_archived", "This project is already archived."))
	case errors.Is(err, ErrProjectNotArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_not_archived", "This project is not archived."))
	case errors.Is(err, ErrProjectMustBeArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_must_be_archived", "Archive the project before deleting it permanently."))
	case errors.Is(err, ErrConfirmationMismatch):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "confirmation_mismatch", "Confirmation name must match the exact project name."))
	case errors.Is(err, ErrUserNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "user_not_found", "User not found."))
	case errors.Is(err, ErrUserNotDeveloper):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "user_not_developer", "Promote this user to Developer before assigning them to a project."))
	case errors.Is(err, ErrAlreadyMember):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "already_member", "This developer is already assigned to the project."))
	case errors.Is(err, ErrMemberNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "member_not_found", "Active project member not found."))
	case errors.Is(err, ErrCannotRemoveOwner):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "cannot_remove_owner", "The project Owner cannot be removed."))
	case errors.Is(err, ErrCannotModifyOwnerRole):
		security.WriteAPIError(w, security.NewAPIError(http.StatusForbidden, "cannot_modify_owner_role", "Owner global role cannot be modified."))
	default:
		security.HandleInternalError(w, r, h.log, err)
	}
}

// setNoStoreHeaders prevents browsers and proxies from caching authenticated
// project, membership, or user administration payloads.
func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// writeJSON serializes payload as UTF-8 JSON with the given HTTP status code.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
