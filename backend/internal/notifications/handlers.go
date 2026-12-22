package notifications

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles dependencies required to construct a notifications Handler.
type HandlerDeps struct {
	Env     config.Env
	Service *Service
	Logger  *slog.Logger
}

// Handler serves Reqora's recipient-isolated notification REST endpoints.
type Handler struct {
	env     config.Env
	service *Service
	logger  *slog.Logger
}

// NewHandler constructs a notifications HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:     deps.Env,
		service: deps.Service,
		logger:  deps.Logger,
	}
}

// RegisterRoutes mounts the 4 authenticated notification endpoints on mux.
// Mutating routes automatically inherit Origin and CSRF protection from
// httpserver.NewAppHandler.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	requireAuth := auth.RequireAuth(h.env)

	mux.Handle("GET /api/notifications", requireAuth(http.HandlerFunc(h.handleList)))
	mux.Handle("GET /api/notifications/unread-count", requireAuth(http.HandlerFunc(h.handleUnreadCount)))
	mux.Handle("PATCH /api/notifications/{notificationId}/read", requireAuth(http.HandlerFunc(h.handleMarkRead)))
	mux.Handle("POST /api/notifications/read-all", requireAuth(http.HandlerFunc(h.handleMarkAllRead)))
}

// handleList handles GET /api/notifications?before=<uuid>&limit=<1..50>&unread_only=<bool>.
func (h *Handler) handleList(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	q := r.URL.Query()
	filter := ListFilter{
		Limit: DefaultPageLimit,
	}

	if rawBefore := strings.TrimSpace(q.Get("before")); rawBefore != "" {
		parsed, err := uuid.Parse(rawBefore)
		if err != nil || parsed == uuid.Nil {
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", "Invalid before cursor."))
			return
		}
		filter.BeforeID = &parsed
	}

	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		parsedLimit, err := strconv.Atoi(rawLimit)
		if err != nil || parsedLimit < 1 || parsedLimit > MaxPageLimit {
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", "limit must be an integer between 1 and 50."))
			return
		}
		filter.Limit = parsedLimit
	}

	if rawUnread := strings.TrimSpace(q.Get("unread_only")); rawUnread != "" {
		parsedUnread, err := strconv.ParseBool(rawUnread)
		if err != nil {
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", "unread_only must be true or false."))
			return
		}
		filter.UnreadOnly = parsedUnread
	}

	res, err := h.service.List(r.Context(), session.User.ID, filter)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	dtos := make([]NotificationDTO, 0, len(res.Notifications))
	for _, n := range res.Notifications {
		dtos = append(dtos, n.ToDTO())
	}

	var nextCursor *string
	if res.NextCursor != nil {
		s := res.NextCursor.String()
		nextCursor = &s
	}

	writeJSON(w, http.StatusOK, ListResponse{
		Notifications: dtos,
		UnreadCount:   res.UnreadCount,
		NextCursor:    nextCursor,
		HasMore:       res.HasMore,
		ServerTime:    res.ServerTime.UTC(),
	})
}

// handleUnreadCount handles GET /api/notifications/unread-count.
func (h *Handler) handleUnreadCount(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	count, serverTime, err := h.service.UnreadCount(r.Context(), session.User.ID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, UnreadCountResponse{
		UnreadCount: count,
		ServerTime:  serverTime.UTC(),
	})
}

// handleMarkRead handles PATCH /api/notifications/{notificationId}/read.
// Invalid UUIDs or notifications belonging to another user return 404 not_found
// to prevent BOLA enumeration.
func (h *Handler) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	notificationID, err := uuid.Parse(strings.TrimSpace(r.PathValue("notificationId")))
	if err != nil || notificationID == uuid.Nil {
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Notification not found."))
		return
	}

	res, err := h.service.MarkRead(r.Context(), session.User.ID, notificationID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, MarkReadResponse{
		Notification: res.Notification.ToDTO(),
		UnreadCount:  res.UnreadCount,
	})
}

// handleMarkAllRead handles POST /api/notifications/read-all.
func (h *Handler) handleMarkAllRead(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	res, err := h.service.MarkAllRead(r.Context(), session.User.ID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, MarkAllReadResponse{
		MarkedCount: res.MarkedCount,
		UnreadCount: res.UnreadCount,
	})
}

func (h *Handler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var valErr ValidationError
	switch {
	case errors.As(err, &valErr):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
	case errors.Is(err, ErrValidation):
		security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", "Invalid notification request."))
	case errors.Is(err, ErrNotificationNotFound):
		security.WriteAPIError(w, security.NewAPIError(http.StatusNotFound, "not_found", "Notification not found."))
	default:
		security.HandleInternalError(w, r, h.logger, err)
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
