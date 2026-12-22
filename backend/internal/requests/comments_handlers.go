package requests

import (
	"net/http"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/security"
)

// createCommentBody defines the strict JSON contract for
// POST /api/projects/{projectId}/requests/{requestId}/comments.
// DisallowUnknownFields rejects injected fields (such as author_id or priority).
type createCommentBody struct {
	Body string `json:"body"`
}

// handleListComments handles GET /api/projects/{projectId}/requests/{requestId}/comments.
// Accessible to all authorized project members, including on archived projects.
func (h *Handler) handleListComments(w http.ResponseWriter, r *http.Request) {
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

	items, err := h.service.ListComments(r.Context(), projCtx.Project.ID, requestID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	archived := projCtx.Project.IsArchived()
	dtos := make([]RequestCommentDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, item.ToDTO(authSess.User.ID, archived))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"comments": dtos,
	})
}

// handleCreateComment handles POST /api/projects/{projectId}/requests/{requestId}/comments.
// Requires active project membership and an active (non-archived) project.
func (h *Handler) handleCreateComment(w http.ResponseWriter, r *http.Request) {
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

	var body createCommentBody
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	res, err := h.service.CreateComment(
		r.Context(),
		authSess.User.ID,
		projCtx.Project.ID,
		requestID,
		body.Body,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"comment":            res.Comment.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
		"comment_count":      res.CommentCount,
		"request_updated_at": res.RequestUpdatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z"),
	})
}

// handleDeleteComment handles
// DELETE /api/projects/{projectId}/requests/{requestId}/comments/{commentId}.
// Enforces author-only soft-deletion on active projects.
func (h *Handler) handleDeleteComment(w http.ResponseWriter, r *http.Request) {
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
	commentID, err := uuid.Parse(r.PathValue("commentId"))
	if err != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "comment_not_found", "Comment not found."))
		return
	}

	res, err := h.service.DeleteComment(
		r.Context(),
		authSess.User.ID,
		projCtx.Project.ID,
		requestID,
		commentID,
		h.requestMeta(r),
	)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_comment_id": res.DeletedCommentID.String(),
		"comment_count":      res.CommentCount,
		"request_updated_at": res.RequestUpdatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z"),
	})
}
