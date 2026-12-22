// Package realtime implements Reqora's single-use WebSocket ticket issuance
// and atomic consumption, multiplexed per-user WebSocket hub with strict
// project room authorization, immediate member/session eviction, abuse caps,
// and live Kanban board & per-request comment fan-out.
//
// Hard Domain Invariant: No priority, urgency, or severity fields exist
// anywhere in real-time broadcast DTOs or event envelopes.
package realtime

import (
	"errors"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"reqora/backend/internal/auth"
)

const (
	// WSPath is the canonical HTTP path for WebSocket upgrades.
	WSPath = "/api/ws"
	// WSTicketPath is the canonical authenticated REST endpoint issuing
	// short-lived, single-use WebSocket upgrade tickets.
	WSTicketPath = "/api/auth/ws-ticket"
	// MaxRawTicketLength caps the accepted ?ticket= query string length before
	// hashing to avoid unnecessary CPU/memory allocation on abusive requests.
	MaxRawTicketLength = 128

	// CloseCodeSessionRevoked is sent when a user logs out (POST /api/auth/logout),
	// instructing the frontend SPA to halt automatic reconnection immediately.
	CloseCodeSessionRevoked websocket.StatusCode = 4001
	// CloseCodeSuperseded is sent when a user exceeds WS_MAX_CONNS_PER_USER
	// and their oldest socket is closed to make room for the new connection.
	CloseCodeSuperseded websocket.StatusCode = 4008
)

// Sentinel errors returned by ticket repository and hub helpers.
var (
	// ErrInvalidTicket indicates the presented WebSocket ticket is missing,
	// malformed, unknown, expired, already consumed, or bound to a revoked/idle session.
	ErrInvalidTicket = errors.New("invalid, expired, or already consumed websocket ticket")
	// ErrHubCapacityExceeded indicates the server reached WS_MAX_TOTAL_CONNS.
	ErrHubCapacityExceeded = errors.New("websocket connection capacity reached")
)

// IssuedTicket describes a newly issued single-use WebSocket ticket returned
// once to the caller while only its SHA-256 hash is persisted in PostgreSQL.
type IssuedTicket struct {
	Ticket    string
	ExpiresAt time.Time
}

// ConsumedTicket carries the authenticated user and session identity resolved
// atomically when a single-use WebSocket ticket is consumed during handshake.
type ConsumedTicket struct {
	TicketID   uuid.UUID
	UserID     uuid.UUID
	SessionID  uuid.UUID
	GlobalRole auth.GlobalRole
	FullName   string
	AvatarURL  string
}
