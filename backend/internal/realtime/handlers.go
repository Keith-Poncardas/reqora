package realtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

var (
	errInvalidWSTicket = security.NewAPIError(
		http.StatusUnauthorized,
		"invalid_ws_ticket",
		"Invalid, expired, or already used WebSocket ticket.",
	)
	errWSInvalidOrigin = security.NewAPIError(
		http.StatusForbidden,
		"invalid_origin",
		"WebSocket connection origin is not allowed.",
	)
	errWSCapacityExceeded = security.NewAPIError(
		http.StatusServiceUnavailable,
		"ws_capacity_exceeded",
		"Real-time server capacity is temporarily full. Please retry shortly.",
	)
)

// HandlerDeps bundles dependencies required to mount WebSocket ticket and
// upgrade endpoints.
type HandlerDeps struct {
	Env              config.Env
	WSConfig         config.WSConfig
	AllowedOrigins   []string
	SessionIdleTTL   time.Duration
	TrustedProxyHops int
	Repo             TicketRepository
	Hub              *Hub
	Audit            *audit.Service
	Logger           *slog.Logger
	Now              func() time.Time
}

// Handler exposes POST /api/auth/ws-ticket and GET /api/ws.
type Handler struct {
	env              config.Env
	cfg              config.WSConfig
	allowedOrigins   map[string]struct{}
	sessionIdleTTL   time.Duration
	trustedProxyHops int
	repo             TicketRepository
	hub              *Hub
	audit            *audit.Service
	logger           *slog.Logger
	now              func() time.Time
}

// NewHandler constructs a validated realtime HTTP Handler.
func NewHandler(deps HandlerDeps) *Handler {
	cfg := applyDefaultWSConfig(deps.WSConfig)
	allowSet := make(map[string]struct{}, len(deps.AllowedOrigins))
	for _, raw := range deps.AllowedOrigins {
		if norm, err := config.NormalizeOrigin(raw); err == nil {
			allowSet[norm] = struct{}{}
		}
	}
	idleTTL := deps.SessionIdleTTL
	if idleTTL <= 0 {
		idleTTL = 24 * time.Hour
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	return &Handler{
		env:              deps.Env,
		cfg:              cfg,
		allowedOrigins:   allowSet,
		sessionIdleTTL:   idleTTL,
		trustedProxyHops: deps.TrustedProxyHops,
		repo:             deps.Repo,
		hub:              deps.Hub,
		audit:            deps.Audit,
		logger:           deps.Logger,
		now:              nowFn,
	}
}

// RegisterRoutes mounts POST /api/auth/ws-ticket (authenticated + dedicated
// per-user rate limit) and GET /api/ws (Origin-checked + ticket-authenticated).
func (h *Handler) RegisterRoutes(mux *http.ServeMux, limiter *security.RateLimiter) {
	if mux == nil || h == nil {
		return
	}

	requireAuth := auth.RequireAuth(h.env)
	ticketHandler := http.Handler(http.HandlerFunc(h.handleCreateTicket))
	if limiter != nil {
		policy := security.RateLimitPolicy{
			Name:       "ws_ticket_user",
			RatePerSec: float64(h.cfg.RateLimitTicketPerMin) / 60.0,
			Burst:      h.cfg.RateLimitTicketBurst,
			KeyFunc:    security.KeyByUserOrIP(h.trustedProxyHops),
		}
		ticketHandler = security.RateLimitMiddleware(limiter, policy, h.trustedProxyHops, h.audit, h.logger)(ticketHandler)
	}

	mux.Handle("POST "+WSTicketPath, requireAuth(ticketHandler))
	mux.Handle("GET "+WSPath, http.HandlerFunc(h.handleWebSocketUpgrade))
}

// wsTicketResponse is the JSON body returned by POST /api/auth/ws-ticket.
type wsTicketResponse struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expires_at"`
	WSPath    string    `json:"ws_path"`
	WSURL     string    `json:"ws_url,omitempty"`
}

// handleCreateTicket issues a 256-bit single-use WebSocket ticket bound to the
// caller's active session, persisting only its SHA-256 hex digest in ws_tickets.
func (h *Handler) handleCreateTicket(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	authSess, ok := auth.SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.NewAPIError(http.StatusUnauthorized, "unauthorized", "Authentication required."))
		return
	}

	// Accept an empty body or an empty JSON object {}, rejecting unknown fields.
	if r.Body != nil {
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				security.WriteAPIError(w, security.ErrPayloadTooLarge)
				return
			}
			security.WriteAPIError(w, security.ErrInvalidJSON)
			return
		}
		if len(bytes.TrimSpace(rawBody)) > 0 {
			var empty struct{}
			dec := json.NewDecoder(bytes.NewReader(rawBody))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&empty); err != nil {
				security.WriteAPIError(w, security.ErrInvalidJSON)
				return
			}
			var trailing any
			if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
				security.WriteAPIError(w, security.ErrInvalidJSON)
				return
			}
		}
	}

	rawTicket, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	now := h.now().UTC()
	expiresAt := now.Add(h.cfg.TicketTTL)
	ticketHash := security.HashToken(rawTicket)

	if err := h.repo.CreateTicket(r.Context(), authSess.User.ID, authSess.Session.ID, ticketHash, expiresAt, now); err != nil {
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(wsTicketResponse{
		Ticket:    rawTicket,
		ExpiresAt: expiresAt,
		WSPath:    WSPath,
		WSURL:     h.cfg.PublicURL,
	})
}

// handleWebSocketUpgrade validates the browser Origin header against
// ALLOWED_ORIGINS, atomically consumes the single-use ?ticket= parameter,
// verifies hub capacity, clears HTTP server deadlines, and upgrades the socket.
func (h *Handler) handleWebSocketUpgrade(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	// 1. Strict Origin allowlist verification (CSWSH protection on GET upgrade).
	if !h.isAllowedOrigin(r) {
		h.recordInvalidOrigin(r)
		security.WriteAPIError(w, errWSInvalidOrigin)
		return
	}

	// 2. Validate and atomically consume the single-use SHA-256 hashed ticket.
	rawTicket := strings.TrimSpace(r.URL.Query().Get("ticket"))
	if rawTicket == "" || len(rawTicket) > MaxRawTicketLength {
		h.recordInvalidTicket(r, "missing_or_malformed")
		security.WriteAPIError(w, errInvalidWSTicket)
		return
	}

	consumed, err := h.repo.ConsumeTicket(r.Context(), security.HashToken(rawTicket), h.now().UTC(), h.sessionIdleTTL)
	if err != nil {
		if errors.Is(err, ErrInvalidTicket) {
			h.recordInvalidTicket(r, "invalid_or_expired_or_replayed")
			security.WriteAPIError(w, errInvalidWSTicket)
			return
		}
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	// 3. Enforce global capacity cap before completing the upgrade.
	if !h.hub.CanAcceptUser(consumed.UserID) {
		security.WriteAPIError(w, errWSCapacityExceeded)
		return
	}

	// 4. Clear HTTP server ReadTimeout/WriteTimeout deadlines so Render
	// long-lived WebSocket connections are managed solely by Ping/Pong heartbeats.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	// Origin has already been strictly normalized and validated against
	// ALLOWED_ORIGINS above, so disable coder/websocket's duplicate host check
	// (which rejects cross-origin Vercel SPA -> Render WS upgrades).
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("websocket upgrade failed", "error", err.Error())
		}
		return
	}

	_ = h.hub.ServeClient(r.Context(), conn, consumed)
}

// isAllowedOrigin verifies that r carries a non-empty Origin header matching
// the normalized ALLOWED_ORIGINS allowlist.
func (h *Handler) isAllowedOrigin(r *http.Request) bool {
	originHeader := strings.TrimSpace(r.Header.Get("Origin"))
	if originHeader == "" {
		return false
	}
	norm, err := config.NormalizeOrigin(originHeader)
	if err != nil {
		return false
	}
	_, ok := h.allowedOrigins[norm]
	return ok
}

// recordInvalidOrigin writes a best-effort security.invalid_origin audit entry.
func (h *Handler) recordInvalidOrigin(r *http.Request) {
	if h.audit == nil {
		return
	}
	reason := "ws_origin_not_allowed"
	if strings.TrimSpace(r.Header.Get("Origin")) == "" {
		reason = "ws_missing_origin"
	}
	ev := security.AuditEventFromRequest(r, h.trustedProxyHops, audit.EventSecurityInvalidOrigin, map[string]any{
		"reason": reason,
	})
	h.audit.RecordBestEffort(r.Context(), ev)
}

// recordInvalidTicket writes a best-effort security.ws_ticket_invalid audit
// entry without ever persisting the raw ticket string.
func (h *Handler) recordInvalidTicket(r *http.Request, reason string) {
	if h.audit == nil {
		return
	}
	ev := security.AuditEventFromRequest(r, h.trustedProxyHops, audit.EventSecurityWSTicketInvalid, map[string]any{
		"reason": reason,
	})
	h.audit.RecordBestEffort(r.Context(), ev)
}
