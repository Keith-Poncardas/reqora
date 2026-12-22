package realtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/id"
)

const (
	// expiredTicketGraceWindow keeps recently expired tickets around briefly
	// before opportunistic cleanup deletes stale rows from ws_tickets.
	expiredTicketGraceWindow = 5 * time.Minute
)

const (
	insertWSTicketQuery = `
		INSERT INTO ws_tickets (id, user_id, session_id, ticket_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`

	deleteExpiredWSTicketsQuery = `
		DELETE FROM ws_tickets
		WHERE expires_at < $1`

	consumeWSTicketQuery = `
		UPDATE ws_tickets wt
		SET consumed_at = $1
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE wt.ticket_hash = $2
		  AND wt.consumed_at IS NULL
		  AND wt.expires_at > $1
		  AND s.id = wt.session_id
		  AND s.user_id = wt.user_id
		  AND s.revoked_at IS NULL
		  AND s.expires_at > $1
		  AND s.last_seen_at + ($3::bigint * interval '1 second') > $1
		RETURNING wt.id, wt.user_id, wt.session_id, u.global_role, u.full_name, u.avatar_url`
)

// TicketRepository defines the persistence contract for creating and
// atomically consuming single-use SHA-256 hashed WebSocket tickets.
type TicketRepository interface {
	CreateTicket(ctx context.Context, userID, sessionID uuid.UUID, ticketHash string, expiresAt, now time.Time) error
	ConsumeTicket(ctx context.Context, ticketHash string, now time.Time, sessionIdleTTL time.Duration) (ConsumedTicket, error)
}

// PostgresTicketRepository implements TicketRepository backed by Neon
// PostgreSQL's ws_tickets, sessions, and users tables.
type PostgresTicketRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresTicketRepository validates pool and returns a PostgresTicketRepository.
func NewPostgresTicketRepository(pool *pgxpool.Pool) (*PostgresTicketRepository, error) {
	if pool == nil {
		return nil, errors.New("realtime ticket repository requires a non-nil pgxpool.Pool")
	}
	return &PostgresTicketRepository{pool: pool}, nil
}

// CreateTicket inserts a SHA-256 hashed single-use WebSocket ticket into
// ws_tickets and performs best-effort opportunistic pruning of expired rows.
func (r *PostgresTicketRepository) CreateTicket(ctx context.Context, userID, sessionID uuid.UUID, ticketHash string, expiresAt, now time.Time) error {
	ticketID, err := id.NewV7()
	if err != nil {
		return fmt.Errorf("generate ws_ticket id: %w", err)
	}

	nowUTC := now.UTC()
	if _, err := r.pool.Exec(ctx, insertWSTicketQuery, ticketID, userID, sessionID, ticketHash, expiresAt.UTC(), nowUTC); err != nil {
		return fmt.Errorf("insert ws_ticket: %w", err)
	}

	// Best-effort cleanup so ws_tickets stays compact on Neon free tier.
	_, _ = r.pool.Exec(ctx, deleteExpiredWSTicketsQuery, nowUTC.Add(-expiredTicketGraceWindow))
	return nil
}

// ConsumeTicket atomically marks a valid, unconsumed, unexpired WebSocket
// ticket as consumed only if its bound session is active and not idle-expired.
// Replayed, expired, unknown, or revoked-session tickets return ErrInvalidTicket.
func (r *PostgresTicketRepository) ConsumeTicket(ctx context.Context, ticketHash string, now time.Time, sessionIdleTTL time.Duration) (ConsumedTicket, error) {
	idleSeconds := int64(sessionIdleTTL.Seconds())
	if idleSeconds < 1 {
		idleSeconds = 1
	}

	row := r.pool.QueryRow(ctx, consumeWSTicketQuery, now.UTC(), ticketHash, idleSeconds)
	res, err := scanConsumedTicketRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ConsumedTicket{}, ErrInvalidTicket
		}
		return ConsumedTicket{}, fmt.Errorf("consume ws_ticket: %w", err)
	}
	return res, nil
}

// scanConsumedTicketRow scans the 6 columns returned by consumeWSTicketQuery.
func scanConsumedTicketRow(row pgx.Row) (ConsumedTicket, error) {
	var (
		res        ConsumedTicket
		globalRole string
	)
	if err := row.Scan(
		&res.TicketID,
		&res.UserID,
		&res.SessionID,
		&globalRole,
		&res.FullName,
		&res.AvatarURL,
	); err != nil {
		return ConsumedTicket{}, err
	}
	res.GlobalRole = auth.GlobalRole(globalRole)
	return res, nil
}
