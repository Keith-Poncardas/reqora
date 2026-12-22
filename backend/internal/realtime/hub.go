package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/projects"
)

const (
	// projectAuthCheckTimeout bounds database authorization checks during
	// project.subscribe frames so slow DB wakeups never stall a socket forever.
	projectAuthCheckTimeout = 5 * time.Second
)

// ProjectAccessResolver authorizes whether a connected user may subscribe to
// a project's real-time room. *projects.Service implements this interface.
type ProjectAccessResolver interface {
	ResolveProjectAccess(ctx context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error)
}

// ClientMessageHandler processes an extension client-to-server WebSocket
// message type registered by downstream modules (such as P4-S2 Group Chat).
type ClientMessageHandler func(ctx context.Context, client *Client, msg ClientMessage)

// HubDeps bundles dependencies required to construct a multiplexed Hub.
type HubDeps struct {
	Config         config.WSConfig
	AccessResolver ProjectAccessResolver
	Logger         *slog.Logger
	Now            func() time.Time
}

// Hub manages all active multiplexed WebSocket connections indexed by user,
// session, and authorized project rooms, enforcing per-user/total connection
// bounds, immediate eviction on member removal or logout, and graceful shutdown.
type Hub struct {
	cfg            config.WSConfig
	accessResolver ProjectAccessResolver
	logger         *slog.Logger
	now            func() time.Time

	mu       sync.RWMutex
	closed   bool
	clients  map[*Client]struct{}
	users    map[uuid.UUID]map[*Client]struct{}
	sessions map[uuid.UUID]map[*Client]struct{}
	rooms    map[uuid.UUID]map[*Client]struct{}
	handlers map[string]ClientMessageHandler
}

// NewHub constructs a validated multiplexed WebSocket Hub.
func NewHub(deps HubDeps) (*Hub, error) {
	if deps.AccessResolver == nil {
		return nil, errors.New("realtime hub requires a non-nil ProjectAccessResolver")
	}
	cfg := applyDefaultWSConfig(deps.Config)
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Hub{
		cfg:            cfg,
		accessResolver: deps.AccessResolver,
		logger:         deps.Logger,
		now:            nowFn,
		clients:        make(map[*Client]struct{}),
		users:          make(map[uuid.UUID]map[*Client]struct{}),
		sessions:       make(map[uuid.UUID]map[*Client]struct{}),
		rooms:          make(map[uuid.UUID]map[*Client]struct{}),
		handlers:       make(map[string]ClientMessageHandler),
	}, nil
}

// applyDefaultWSConfig populates safe defaults when tests construct a Hub with
// a zero-valued WSConfig.
func applyDefaultWSConfig(cfg config.WSConfig) config.WSConfig {
	if cfg.TicketTTL <= 0 {
		cfg.TicketTTL = 30 * time.Second
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 25 * time.Second
	}
	if cfg.PongTimeout <= cfg.PingInterval {
		cfg.PongTimeout = cfg.PingInterval + 35*time.Second
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 10 * time.Second
	}
	if cfg.MaxMessageBytes <= 0 {
		cfg.MaxMessageBytes = 8192
	}
	if cfg.SendQueueSize <= 0 {
		cfg.SendQueueSize = 64
	}
	if cfg.MaxConnsPerUser <= 0 {
		cfg.MaxConnsPerUser = 8
	}
	if cfg.MaxTotalConns <= 0 {
		cfg.MaxTotalConns = 500
	}
	if cfg.MaxSubscriptionsPerConn <= 0 {
		cfg.MaxSubscriptionsPerConn = 20
	}
	if cfg.InboundRatePerSec <= 0 {
		cfg.InboundRatePerSec = 20
	}
	if cfg.InboundBurst <= 0 {
		cfg.InboundBurst = 40
	}
	if cfg.RateLimitTicketPerMin <= 0 {
		cfg.RateLimitTicketPerMin = 30
	}
	if cfg.RateLimitTicketBurst <= 0 {
		cfg.RateLimitTicketBurst = 10
	}
	return cfg
}

// RegisterMessageHandler registers an inbound WebSocket message handler for
// custom message types (used by P4-S2 Group Chat typing/read-receipt frames).
func (h *Hub) RegisterMessageHandler(msgType string, handler ClientMessageHandler) {
	if handler == nil || strings.TrimSpace(msgType) == "" {
		return
	}
	h.mu.Lock()
	h.handlers[strings.TrimSpace(msgType)] = handler
	h.mu.Unlock()
}

// CanAcceptUser reports whether the Hub is open and has capacity to accept a
// new connection for userID (accounting for oldest-socket superseding when
// userID is already at WS_MAX_CONNS_PER_USER).
func (h *Hub) CanAcceptUser(userID uuid.UUID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if h.closed {
		return false
	}
	if len(h.clients) < h.cfg.MaxTotalConns {
		return true
	}
	// If this user is already at their per-user cap, superseding their oldest
	// socket keeps total connection count unchanged.
	return len(h.users[userID]) >= h.cfg.MaxConnsPerUser
}

// ServeClient registers conn in the Hub, transmits the initial "connected"
// frame, and pumps reads/writes until the socket closes or the Hub shuts down.
func (h *Hub) ServeClient(parentCtx context.Context, conn *websocket.Conn, identity ConsumedTicket) error {
	now := h.now().UTC()
	client := newClient(parentCtx, h, conn, identity, now)

	evicted, err := h.register(client)
	if err != nil {
		_ = conn.Close(websocket.StatusTryAgainLater, "server at capacity")
		return err
	}
	if evicted != nil {
		evicted.closeWithCode(CloseCodeSuperseded, "superseded by newer connection")
	}

	defer func() {
		h.unregister(client)
		client.closeWithCode(websocket.StatusNormalClosure, "connection closed")
	}()

	// Send initial connected handshake confirmation.
	client.SendEvent(Event{
		Type:      TypeConnected,
		Timestamp: now,
		Payload: ConnectedPayload{
			UserID:     identity.UserID.String(),
			ServerTime: now,
		},
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		client.writeLoop()
	}()

	client.readLoop()
	if !client.isClosed() {
		client.cancel()
	}
	wg.Wait()
	return nil
}

// IsUserOnline reports whether userID currently has at least one active
// WebSocket connection (used by P4-S3 for 15-minute offline-only email debouncing).
func (h *Hub) IsUserOnline(userID uuid.UUID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.users[userID]) > 0
}

// IsSubscribed reports whether client is currently subscribed to projectID.
func (h *Hub) IsSubscribed(client *Client, projectID uuid.UUID) bool {
	if client == nil {
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	room := h.rooms[projectID]
	if room == nil {
		return false
	}
	_, ok := room[client]
	return ok
}

// ActiveConnections returns the current total number of active sockets.
func (h *Hub) ActiveConnections() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// BroadcastProject serializes ev once and delivers it non-blockingly to every
// socket currently subscribed to projectID, evicting slow clients cleanly.
func (h *Hub) BroadcastProject(projectID uuid.UUID, ev Event) {
	if projectID == uuid.Nil {
		return
	}
	if ev.ProjectID == "" {
		ev.ProjectID = projectID.String()
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = h.now().UTC()
	}

	data, err := json.Marshal(ev)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("failed to marshal project broadcast event", "type", ev.Type, "error", err.Error())
		}
		return
	}

	h.mu.RLock()
	room := h.rooms[projectID]
	if len(room) == 0 {
		h.mu.RUnlock()
		return
	}
	recipients := make([]*Client, 0, len(room))
	for c := range room {
		recipients = append(recipients, c)
	}
	h.mu.RUnlock()

	h.deliverBytes(recipients, data)
}

// SendToUser serializes ev once and delivers it non-blockingly to all active
// sockets belonging to userID (used by P4-S3 real-time notifications).
func (h *Hub) SendToUser(userID uuid.UUID, ev Event) {
	if userID == uuid.Nil {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = h.now().UTC()
	}

	data, err := json.Marshal(ev)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("failed to marshal user event", "type", ev.Type, "error", err.Error())
		}
		return
	}

	h.mu.RLock()
	userSet := h.users[userID]
	if len(userSet) == 0 {
		h.mu.RUnlock()
		return
	}
	recipients := make([]*Client, 0, len(userSet))
	for c := range userSet {
		recipients = append(recipients, c)
	}
	h.mu.RUnlock()

	h.deliverBytes(recipients, data)
}

// EvictUserFromProject immediately removes all of userID's active sockets from
// projectID's room and pushes a best-effort project.access_revoked event so
// zero subsequent project events reach a removed member or demoted developer.
func (h *Hub) EvictUserFromProject(_ context.Context, projectID, userID uuid.UUID) {
	if projectID == uuid.Nil || userID == uuid.Nil {
		return
	}

	h.mu.Lock()
	userSet := h.users[userID]
	room := h.rooms[projectID]
	recipients := make([]*Client, 0, len(userSet))
	for c := range userSet {
		recipients = append(recipients, c)
		if room != nil {
			delete(room, c)
		}
		c.mu.Lock()
		delete(c.subscribed, projectID)
		c.mu.Unlock()
	}
	if room != nil && len(room) == 0 {
		delete(h.rooms, projectID)
	}
	h.mu.Unlock()

	if len(recipients) == 0 {
		return
	}

	ev := Event{
		Type:      TypeProjectAccessRevoked,
		ProjectID: projectID.String(),
		Timestamp: h.now().UTC(),
		Payload:   ProjectRoomPayload{ProjectID: projectID.String()},
	}
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.deliverBytes(recipients, data)
}

// DisconnectSession immediately closes all active WebSocket connections bound
// to sessionID using CloseCodeSessionRevoked (4001) on user logout.
func (h *Hub) DisconnectSession(_ context.Context, sessionID, _ uuid.UUID) {
	if sessionID == uuid.Nil {
		return
	}

	h.mu.Lock()
	sessSet := h.sessions[sessionID]
	if len(sessSet) == 0 {
		h.mu.Unlock()
		return
	}
	targets := make([]*Client, 0, len(sessSet))
	for c := range sessSet {
		targets = append(targets, c)
		h.removeClientLocked(c)
	}
	h.mu.Unlock()

	for _, c := range targets {
		c.closeWithCode(CloseCodeSessionRevoked, "session revoked")
	}
}

// Shutdown closes all active WebSocket connections cleanly with 1001 Going Away
// and prevents new registrations while the API server drains.
func (h *Hub) Shutdown(_ context.Context) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	targets := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		targets = append(targets, c)
	}
	h.clients = make(map[*Client]struct{})
	h.users = make(map[uuid.UUID]map[*Client]struct{})
	h.sessions = make(map[uuid.UUID]map[*Client]struct{})
	h.rooms = make(map[uuid.UUID]map[*Client]struct{})
	h.mu.Unlock()

	for _, c := range targets {
		c.closeWithCode(websocket.StatusGoingAway, "server shutting down")
	}
}

// deliverBytes enqueues pre-serialized bytes to each recipient without blocking
// and evicts any slow client whose bounded send queue is full.
func (h *Hub) deliverBytes(recipients []*Client, data []byte) {
	var slow []*Client
	for _, c := range recipients {
		if !c.enqueue(data) {
			slow = append(slow, c)
		}
	}
	for _, c := range slow {
		h.unregister(c)
		c.closeWithCode(websocket.StatusGoingAway, "slow client")
	}
}

// register inserts c into hub tracking maps, evicting the oldest socket for
// c.userID if WS_MAX_CONNS_PER_USER is reached.
func (h *Hub) register(c *Client) (*Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil, ErrHubCapacityExceeded
	}

	var evicted *Client
	if userSet := h.users[c.userID]; len(userSet) >= h.cfg.MaxConnsPerUser {
		for existing := range userSet {
			if evicted == nil || existing.connectedAt.Before(evicted.connectedAt) {
				evicted = existing
			}
		}
		if evicted != nil {
			h.removeClientLocked(evicted)
		}
	}

	if len(h.clients) >= h.cfg.MaxTotalConns {
		return nil, ErrHubCapacityExceeded
	}

	h.clients[c] = struct{}{}
	if h.users[c.userID] == nil {
		h.users[c.userID] = make(map[*Client]struct{})
	}
	h.users[c.userID][c] = struct{}{}

	if h.sessions[c.sessionID] == nil {
		h.sessions[c.sessionID] = make(map[*Client]struct{})
	}
	h.sessions[c.sessionID][c] = struct{}{}

	return evicted, nil
}

// unregister removes c from all hub tracking maps and subscribed project rooms.
func (h *Hub) unregister(c *Client) {
	h.mu.Lock()
	h.removeClientLocked(c)
	h.mu.Unlock()
}

// removeClientLocked deletes c from clients, users, sessions, and every room
// it joined. Caller must hold h.mu.Lock().
func (h *Hub) removeClientLocked(c *Client) {
	if _, exists := h.clients[c]; !exists {
		return
	}
	delete(h.clients, c)

	if userSet := h.users[c.userID]; userSet != nil {
		delete(userSet, c)
		if len(userSet) == 0 {
			delete(h.users, c.userID)
		}
	}

	if sessSet := h.sessions[c.sessionID]; sessSet != nil {
		delete(sessSet, c)
		if len(sessSet) == 0 {
			delete(h.sessions, c.sessionID)
		}
	}

	c.mu.Lock()
	for projectID := range c.subscribed {
		if room := h.rooms[projectID]; room != nil {
			delete(room, c)
			if len(room) == 0 {
				delete(h.rooms, projectID)
			}
		}
	}
	c.subscribed = make(map[uuid.UUID]struct{})
	c.mu.Unlock()
}

// handleClientMessage routes validated inbound client commands to built-in
// room/ping handlers or registered extension handlers.
func (h *Hub) handleClientMessage(ctx context.Context, c *Client, msg ClientMessage) {
	msgType := strings.TrimSpace(msg.Type)
	switch msgType {
	case TypePing:
		now := h.now().UTC()
		c.SendEvent(Event{
			Type:      TypePong,
			Timestamp: now,
			Payload:   PongPayload{ServerTime: now},
		})
	case TypeProjectSubscribe:
		projectID, err := uuid.Parse(strings.TrimSpace(msg.ProjectID))
		if err != nil || projectID == uuid.Nil {
			c.sendError(nil, "bad_request", "Valid project_id is required to subscribe.")
			return
		}
		h.subscribeProject(ctx, c, projectID)
	case TypeProjectUnsubscribe:
		projectID, err := uuid.Parse(strings.TrimSpace(msg.ProjectID))
		if err != nil || projectID == uuid.Nil {
			c.sendError(nil, "bad_request", "Valid project_id is required to unsubscribe.")
			return
		}
		h.unsubscribeProject(c, projectID)
	default:
		h.mu.RLock()
		handler := h.handlers[msgType]
		h.mu.RUnlock()
		if handler != nil {
			handler(ctx, c, msg)
			return
		}
		c.sendError(nil, "bad_request", "Unsupported WebSocket message type.")
	}
}

// subscribeProject verifies caller membership in projectID and joins the room
// while enforcing WS_MAX_SUBSCRIPTIONS_PER_CONN.
func (h *Hub) subscribeProject(ctx context.Context, c *Client, projectID uuid.UUID) {
	c.mu.Lock()
	_, alreadySubscribed := c.subscribed[projectID]
	subCount := len(c.subscribed)
	c.mu.Unlock()

	if !alreadySubscribed && subCount >= h.cfg.MaxSubscriptionsPerConn {
		c.sendError(&projectID, "subscription_limit_exceeded", "Maximum concurrent project subscriptions reached.")
		return
	}

	authCtx, cancel := context.WithTimeout(ctx, projectAuthCheckTimeout)
	defer cancel()
	if _, err := h.accessResolver.ResolveProjectAccess(authCtx, projectID, c.userID, c.globalRole); err != nil {
		c.sendError(&projectID, "forbidden", "Access denied for this project.")
		return
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	if _, active := h.clients[c]; !active {
		h.mu.Unlock()
		return
	}
	if h.rooms[projectID] == nil {
		h.rooms[projectID] = make(map[*Client]struct{})
	}
	h.rooms[projectID][c] = struct{}{}
	c.mu.Lock()
	c.subscribed[projectID] = struct{}{}
	c.mu.Unlock()
	h.mu.Unlock()

	c.SendEvent(Event{
		Type:      TypeProjectSubscribed,
		ProjectID: projectID.String(),
		Timestamp: h.now().UTC(),
		Payload:   ProjectRoomPayload{ProjectID: projectID.String()},
	})
}

// unsubscribeProject removes c from projectID's room and acknowledges the change.
func (h *Hub) unsubscribeProject(c *Client, projectID uuid.UUID) {
	h.mu.Lock()
	if room := h.rooms[projectID]; room != nil {
		delete(room, c)
		if len(room) == 0 {
			delete(h.rooms, projectID)
		}
	}
	c.mu.Lock()
	delete(c.subscribed, projectID)
	c.mu.Unlock()
	h.mu.Unlock()

	c.SendEvent(Event{
		Type:      TypeProjectUnsubscribed,
		ProjectID: projectID.String(),
		Timestamp: h.now().UTC(),
		Payload:   ProjectRoomPayload{ProjectID: projectID.String()},
	})
}
