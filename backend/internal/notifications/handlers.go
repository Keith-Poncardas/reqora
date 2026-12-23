package notifications

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/mailer"
	"reqora/backend/internal/security"
)

// HandlerDeps bundles dependencies required to construct a notifications Handler.
type HandlerDeps struct {
	Env              config.Env
	Service          *Service
	Audit            *audit.Service
	RateLimiter      *security.RateLimiter
	TrustedProxyHops int
	Logger           *slog.Logger
}

// Handler serves Reqora's recipient-isolated notification REST endpoints and
// the Owner-only synchronous email delivery verification endpoint.
type Handler struct {
	env              config.Env
	service          *Service
	audit            *audit.Service
	limiter          *security.RateLimiter
	trustedProxyHops int
	logger           *slog.Logger
}

// NewHandler constructs a notifications HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:              deps.Env,
		service:          deps.Service,
		audit:            deps.Audit,
		limiter:          deps.RateLimiter,
		trustedProxyHops: deps.TrustedProxyHops,
		logger:           deps.Logger,
	}
}

// RegisterRoutes mounts the 4 authenticated notification endpoints and the
// rate-limited Owner-only POST /api/admin/email/test endpoint on mux.
// Mutating routes automatically inherit Origin and CSRF protection from
// httpserver.NewAppHandler.
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	requireAuth := auth.RequireAuth(h.env)
	requireOwner := auth.RequireOwner(h.env)

	mux.Handle("GET /api/notifications", requireAuth(http.HandlerFunc(h.handleList)))
	mux.Handle("GET /api/notifications/unread-count", requireAuth(http.HandlerFunc(h.handleUnreadCount)))
	mux.Handle("PATCH /api/notifications/{notificationId}/read", requireAuth(http.HandlerFunc(h.handleMarkRead)))
	mux.Handle("POST /api/notifications/read-all", requireAuth(http.HandlerFunc(h.handleMarkAllRead)))

	testEmailHandler := http.Handler(http.HandlerFunc(h.handleSendTestEmail))
	if h.limiter != nil {
		policy := security.RateLimitPolicy{
			Name:       "admin_email_test",
			RatePerSec: 5.0 / 60.0,
			Burst:      2,
			KeyFunc:    security.KeyByUserOnly(),
		}
		testEmailHandler = security.RateLimitMiddleware(h.limiter, policy, h.trustedProxyHops, h.audit, h.logger)(testEmailHandler)
	}
	mux.Handle("POST /api/admin/email/test", requireAuth(requireOwner(testEmailHandler)))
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

type sendTestEmailRequest struct {
	To string `json:"to"`
}

// handleSendTestEmail handles POST /api/admin/email/test (Owner-only,
// rate-limited, CSRF & Origin protected). It synchronously delivers a test
// email via the active transport, records an append-only admin.email_test audit
// entry, and returns delivery confirmation or a sanitized error.
func (h *Handler) handleSendTestEmail(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	session, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	var body sendTestEmailRequest
	if r.Body != nil {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				security.WriteAPIError(w, security.ErrPayloadTooLarge)
				return
			}
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "Unable to read request body."))
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil {
				security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "Request body must be valid JSON containing only optional 'to'."))
				return
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "bad_request", "Request body must contain a single JSON object."))
				return
			}
		}
	}

	recipient := strings.TrimSpace(body.To)
	if recipient == "" {
		recipient = session.User.Email
	}

	res, err := h.service.SendTestEmail(r.Context(), session.User.FullName, recipient)
	h.recordTestEmailAudit(r, session.User.ID, res, err)

	if err != nil {
		var valErr ValidationError
		switch {
		case errors.As(err, &valErr):
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadRequest, "validation_error", valErr.Message))
		case errors.Is(err, mailer.ErrMailerDisabled):
			security.WriteAPIError(w, security.NewAPIError(http.StatusServiceUnavailable, "email_not_configured", "Email delivery is not configured on this server."))
		default:
			security.WriteAPIError(w, security.NewAPIError(http.StatusBadGateway, "email_delivery_failed", "Email delivery failed: "+err.Error()))
		}
		return
	}

	writeJSON(w, http.StatusOK, res)
}

func (h *Handler) recordTestEmailAudit(r *http.Request, actorID uuid.UUID, res TestEmailResult, sendErr error) {
	if h.audit == nil {
		return
	}
	meta := map[string]any{
		"transport":        res.Transport,
		"delivered":        sendErr == nil && res.Delivered,
		"recipient_domain": mailer.RecipientDomain(res.Recipient),
		"duration_ms":      res.DurationMS,
	}
	if sendErr != nil {
		meta["error"] = sendErr.Error()
	}
	ev := security.AuditEventFromRequest(r, h.trustedProxyHops, audit.EventAdminEmailTest, meta)
	ev.ActorID = &actorID
	ev.TargetType = "email_transport"
	h.audit.RecordBestEffort(r.Context(), ev)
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
