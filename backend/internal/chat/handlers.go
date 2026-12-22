package chat

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles dependencies required to construct chat HTTP handlers.
type HandlerDeps struct {
	Env             config.Env
	Service         *Service
	ProjectsService *projects.Service
	Logger          *slog.Logger
}

// Handler exposes project-scoped group chat REST endpoints.
type Handler struct {
	env         config.Env
	service     *Service
	projectsSvc *projects.Service
	logger      *slog.Logger
}

// NewHandler constructs a chat HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:         deps.Env,
		service:     deps.Service,
		projectsSvc: deps.ProjectsService,
		logger:      deps.Logger,
	}
}

// RegisterRoutes mounts all 5 project-scoped group chat endpoints behind
// projects.AuthorizeProject(AccessAnyMember) (which requires authentication)
// and projects.RequireActiveProject() on mutating routes.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	anyMember := projects.AuthorizeProject(h.env, h.projectsSvc, projects.AccessAnyMember, h.logger)
	activeProject := projects.RequireActiveProject()

	mux.Handle("GET /api/projects/{projectId}/chat/messages", anyMember(http.HandlerFunc(h.handleListMessages)))
	mux.Handle("POST /api/projects/{projectId}/chat/messages", anyMember(activeProject(http.HandlerFunc(h.handleCreateMessage))))
	mux.Handle("PATCH /api/projects/{projectId}/chat/messages/{messageId}", anyMember(activeProject(http.HandlerFunc(h.handleUpdateMessage))))
	mux.Handle("DELETE /api/projects/{projectId}/chat/messages/{messageId}", anyMember(activeProject(http.HandlerFunc(h.handleDeleteMessage))))
	mux.Handle("PUT /api/projects/{projectId}/chat/read-receipt", anyMember(activeProject(http.HandlerFunc(h.handleUpsertReadReceipt))))
}

// handleListMessages handles GET /api/projects/{projectId}/chat/messages.
// Returns latest-first keyset-paginated history (reversed to chronological ASC)
// paired with active-member read-receipt watermarks, including on archived projects.
func (h *Handler) handleListMessages(w http.ResponseWriter, r *http.Request) {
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

	query := r.URL.Query()
	limit, err := ParsePageLimit(query.Get("limit"))
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	var beforeID *uuid.UUID
	if rawBefore := strings.TrimSpace(query.Get("before")); rawBefore != "" {
		parsed, parseErr := uuid.Parse(rawBefore)
		if parseErr != nil || parsed == uuid.Nil {
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "Invalid before cursor."))
			return
		}
		beforeID = &parsed
	}

	var afterID *uuid.UUID
	if rawAfter := strings.TrimSpace(query.Get("after")); rawAfter != "" {
		parsed, parseErr := uuid.Parse(rawAfter)
		if parseErr != nil || parsed == uuid.Nil {
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "Invalid after cursor."))
			return
		}
		afterID = &parsed
	}

	if beforeID != nil && afterID != nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "before and after cursors cannot be combined."))
		return
	}

	res, err := h.service.ListMessages(r.Context(), ListMessagesInput{
		ProjectID: projCtx.Project.ID,
		BeforeID:  beforeID,
		AfterID:   afterID,
		Limit:     limit,
	})
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	archived := projCtx.Project.IsArchived()
	msgDTOs := make([]MessageDTO, 0, len(res.Messages))
	for _, m := range res.Messages {
		msgDTOs = append(msgDTOs, m.ToDTO(authSess.User.ID, archived))
	}

	receiptDTOs := make([]ReadReceiptDTO, 0, len(res.ReadReceipts))
	for _, rec := range res.ReadReceipts {
		receiptDTOs = append(receiptDTOs, rec.ToDTO())
	}

	var nextCursor *string
	if res.NextCursor != nil {
		s := res.NextCursor.String()
		nextCursor = &s
	}

	writeJSON(w, http.StatusOK, ListMessagesResponse{
		Messages:     msgDTOs,
		ReadReceipts: receiptDTOs,
		HasMore:      res.HasMore,
		NextCursor:   nextCursor,
		ServerTime:   res.ServerTime.UTC(),
	})
}

// handleCreateMessage handles POST /api/projects/{projectId}/chat/messages.
func (h *Handler) handleCreateMessage(w http.ResponseWriter, r *http.Request) {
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

	var body CreateMessageRequest
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	msg, err := h.service.CreateMessage(r.Context(), projCtx.Project.ID, authSess.User.ID, body.Body)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"message": msg.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleUpdateMessage handles PATCH /api/projects/{projectId}/chat/messages/{messageId}.
func (h *Handler) handleUpdateMessage(w http.ResponseWriter, r *http.Request) {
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

	messageID, err := uuid.Parse(r.PathValue("messageId"))
	if err != nil || messageID == uuid.Nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Message not found."))
		return
	}

	var body UpdateMessageRequest
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	msg, err := h.service.UpdateMessage(r.Context(), projCtx.Project.ID, messageID, authSess.User.ID, body.Body)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"message": msg.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleDeleteMessage handles DELETE /api/projects/{projectId}/chat/messages/{messageId}.
func (h *Handler) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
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

	messageID, err := uuid.Parse(r.PathValue("messageId"))
	if err != nil || messageID == uuid.Nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Message not found."))
		return
	}

	msg, err := h.service.DeleteMessage(r.Context(), projCtx.Project.ID, messageID, authSess.User.ID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"message": msg.ToDTO(authSess.User.ID, projCtx.Project.IsArchived()),
	})
}

// handleUpsertReadReceipt handles PUT /api/projects/{projectId}/chat/read-receipt.
func (h *Handler) handleUpsertReadReceipt(w http.ResponseWriter, r *http.Request) {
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

	var body UpsertReadReceiptRequest
	if err := security.DecodeJSON(w, r, &body); err != nil {
		return
	}

	lastReadID, err := uuid.Parse(strings.TrimSpace(body.LastReadMessageID))
	if err != nil || lastReadID == uuid.Nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", "Valid last_read_message_id is required."))
		return
	}

	res, err := h.service.UpsertReadReceipt(r.Context(), projCtx.Project.ID, authSess.User.ID, lastReadID)
	if err != nil {
		h.writeDomainError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"read_receipt": res.Receipt.ToDTO(),
		"advanced":     res.Advanced,
	})
}

// writeDomainError maps chat domain errors to canonical sanitized API responses.
func (h *Handler) writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr ValidationError
	switch {
	case errors.As(err, &valErr):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
	case errors.Is(err, ErrMessageNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Message not found."))
	case errors.Is(err, ErrMessageForbidden):
		security.WriteAPIError(w, security.NewAPIError(http.StatusForbidden, "forbidden", "Only the message author can edit or delete this message."))
	case errors.Is(err, ErrMessageDeleted):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "message_deleted", "This message has already been deleted."))
	case errors.Is(err, ErrProjectArchived):
		security.WriteAPIError(w, security.NewAPIError(http.StatusConflict, "project_archived", "This project is archived and read-only."))
	default:
		security.HandleInternalError(w, r, h.logger, err)
	}
}

// setNoStoreHeaders marks authenticated private chat responses non-cacheable.
func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// writeJSON serializes payload with application/json content type.
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
