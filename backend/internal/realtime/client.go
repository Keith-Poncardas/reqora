package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"reqora/backend/internal/auth"
)

const (
	// maxConsecutiveRateViolations closes abusive sockets with 1008 Policy
	// Violation after sustained inbound message flooding.
	maxConsecutiveRateViolations = 3
)

// Client represents a single authenticated multiplexed WebSocket connection
// belonging to one user session.
type Client struct {
	id          uuid.UUID
	hub         *Hub
	conn        *websocket.Conn
	userID      uuid.UUID
	sessionID   uuid.UUID
	globalRole  auth.GlobalRole
	fullName    string
	avatarURL   string
	connectedAt time.Time

	send      chan []byte
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once

	mu              sync.Mutex
	closed          bool
	subscribed      map[uuid.UUID]struct{}
	inboundTokens   float64
	inboundRefillAt time.Time
	rateViolations  int
}

// newClient initializes a Client bound to conn and identity with bounded
// outbound queue and per-socket inbound token bucket state.
func newClient(parentCtx context.Context, hub *Hub, conn *websocket.Conn, identity ConsumedTicket, now time.Time) *Client {
	ctx, cancel := context.WithCancel(parentCtx)
	return &Client{
		id:              uuid.New(),
		hub:             hub,
		conn:            conn,
		userID:          identity.UserID,
		sessionID:       identity.SessionID,
		globalRole:      identity.GlobalRole,
		fullName:        identity.FullName,
		avatarURL:       identity.AvatarURL,
		connectedAt:     now.UTC(),
		send:            make(chan []byte, hub.cfg.SendQueueSize),
		ctx:             ctx,
		cancel:          cancel,
		subscribed:      make(map[uuid.UUID]struct{}),
		inboundTokens:   float64(hub.cfg.InboundBurst),
		inboundRefillAt: now.UTC(),
	}
}

// UserID returns the authenticated user's UUID for this socket.
func (c *Client) UserID() uuid.UUID { return c.userID }

// SessionID returns the authenticated session UUID bound to this socket.
func (c *Client) SessionID() uuid.UUID { return c.sessionID }

// GlobalRole returns the user's global RBAC role resolved at ticket consumption.
func (c *Client) GlobalRole() auth.GlobalRole { return c.globalRole }

// FullName returns the user's read-only Google display name.
func (c *Client) FullName() string { return c.fullName }

// AvatarURL returns the user's read-only Google avatar URL.
func (c *Client) AvatarURL() string { return c.avatarURL }

// SendEvent marshals ev and enqueues it onto the client's bounded outbound
// queue without blocking. Returns false when the client is closed or slow.
func (c *Client) SendEvent(ev Event) bool {
	data, err := json.Marshal(ev)
	if err != nil {
		return false
	}
	return c.enqueue(data)
}

// enqueue appends a pre-serialized JSON frame to the outbound channel without
// blocking. Returns false if the client is already closed or its buffer is full.
func (c *Client) enqueue(data []byte) bool {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	select {
	case c.send <- data:
		c.mu.Unlock()
		return true
	default:
		c.mu.Unlock()
		return false
	}
}

// isClosed reports whether closeWithCode has already initiated shutdown for c.
func (c *Client) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// closeWithCode terminates the underlying WebSocket connection once with code
// and reason asynchronously so callers (eviction, logout, shutdown) never block
// on a peer's close handshake, cancelling c.ctx only after conn.Close finishes
// writing the WebSocket Close control frame so peers reliably receive code.
func (c *Client) closeWithCode(code websocket.StatusCode, reason string) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()

		go func() {
			_ = c.conn.Close(code, reason)
			c.cancel()
		}()
	})
}

// allowInbound enforces the per-socket token-bucket inbound message rate limit.
func (c *Client) allowInbound(now time.Time) (allowed bool, violations int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	elapsed := now.Sub(c.inboundRefillAt).Seconds()
	if elapsed > 0 {
		c.inboundTokens = math.Min(
			float64(c.hub.cfg.InboundBurst),
			c.inboundTokens+elapsed*float64(c.hub.cfg.InboundRatePerSec),
		)
		c.inboundRefillAt = now
	}

	if c.inboundTokens >= 1.0 {
		c.inboundTokens -= 1.0
		c.rateViolations = 0
		return true, 0
	}

	c.rateViolations++
	return false, c.rateViolations
}

// readLoop reads inbound JSON command frames up to WS_MAX_MESSAGE_BYTES,
// enforces per-socket rate limiting, and routes commands to Hub.
func (c *Client) readLoop() {
	c.conn.SetReadLimit(c.hub.cfg.MaxMessageBytes)

	for {
		msgType, payload, err := c.conn.Read(c.ctx)
		if err != nil {
			// Oversized frame or peer disconnect cleanly terminates the loop.
			return
		}
		if msgType != websocket.MessageText {
			c.sendError(nil, "bad_request", "Only UTF-8 JSON text frames are supported.")
			continue
		}

		allowed, violations := c.allowInbound(c.hub.now().UTC())
		if !allowed {
			c.sendError(nil, "rate_limited", "Too many WebSocket messages sent. Please slow down.")
			if violations >= maxConsecutiveRateViolations {
				c.closeWithCode(websocket.StatusPolicyViolation, "inbound rate limit exceeded")
				return
			}
			continue
		}

		var msg ClientMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			c.sendError(nil, "bad_request", "Malformed JSON WebSocket message.")
			continue
		}

		c.hub.handleClientMessage(c.ctx, c, msg)
	}
}

// writeLoop flushes outbound JSON frames sequentially and sends periodic
// protocol-level Ping frames to keep Render free-tier proxies alive and detect
// half-open sockets via Pong timeout.
func (c *Client) writeLoop() {
	pingTicker := time.NewTicker(c.hub.cfg.PingInterval)
	defer pingTicker.Stop()

	pongWait := c.hub.cfg.PongTimeout - c.hub.cfg.PingInterval
	if pongWait < time.Second {
		pongWait = time.Second
	}

	for {
		select {
		case <-c.ctx.Done():
			return
		case data := <-c.send:
			writeCtx, cancel := context.WithTimeout(c.ctx, c.hub.cfg.WriteTimeout)
			err := c.conn.Write(writeCtx, websocket.MessageText, data)
			cancel()
			if err != nil {
				c.closeWithCode(websocket.StatusGoingAway, "write timeout")
				return
			}
		case <-pingTicker.C:
			pingCtx, cancel := context.WithTimeout(c.ctx, pongWait)
			err := c.conn.Ping(pingCtx)
			cancel()
			if err != nil && !errors.Is(c.ctx.Err(), context.Canceled) {
				c.closeWithCode(websocket.StatusGoingAway, "heartbeat timeout")
				return
			}
		}
	}
}

// sendError enqueues a sanitized TypeError frame to the client.
func (c *Client) sendError(projectID *uuid.UUID, code, message string) {
	c.SendEvent(NewEvent(TypeError, projectID, ErrorPayload{
		Code:    code,
		Message: message,
	}))
}
