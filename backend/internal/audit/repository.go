package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"reqora/backend/internal/id"
)

// DBExecer is the narrow database execution interface required for append-only
// writes in PostgresRepository. Both *pgxpool.Pool and pgx.Tx satisfy it.
type DBExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// DBQuerier extends DBExecer with read-only Query support used by Owner audit
// log listing. Both *pgxpool.Pool and pgx.Tx satisfy it.
type DBQuerier interface {
	DBExecer
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// auditLogSelectColumns defines the canonical 15-column SELECT projection used
// by PostgresRepository.List and verified for exact Scan parity in audit_test.go.
const auditLogSelectColumns = `
    a.id,
    a.event_type,
    a.actor_id,
    u.full_name AS actor_name,
    u.email AS actor_email,
    u.avatar_url AS actor_avatar_url,
    u.global_role AS actor_role,
    a.project_id,
    p.name AS project_name,
    a.target_type,
    a.target_id,
    host(a.ip_address) AS ip_address,
    a.user_agent,
    a.metadata,
    a.created_at`

// PostgresRepository is an append-only writer and read-only query repository
// for the PostgreSQL audit_logs table. It intentionally exposes only INSERT
// and SELECT operations to align with the least-privilege reqora_app role.
type PostgresRepository struct {
	db DBExecer
}

// NewPostgresRepository constructs an audit repository backed by db.
func NewPostgresRepository(db DBExecer) (*PostgresRepository, error) {
	if db == nil {
		return nil, errors.New("audit database execer is required")
	}
	return &PostgresRepository{db: db}, nil
}

// Record validates, sanitizes, and inserts a single immutable audit_logs row
// with a fresh UUIDv7 identifier.
func (r *PostgresRepository) Record(ctx context.Context, event Event) error {
	if r == nil || r.db == nil {
		return errors.New("audit repository is not initialized")
	}

	eventType, err := ValidateEventType(event.EventType)
	if err != nil {
		return err
	}

	rowID, err := id.NewV7()
	if err != nil {
		return fmt.Errorf("generate audit event id: %w", err)
	}

	metadataJSON, err := SanitizeMetadata(event.Metadata)
	if err != nil {
		return err
	}

	createdAt := event.CreatedAt.UTC()
	if event.CreatedAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	var targetType *string
	if trimmedTarget := strings.TrimSpace(event.TargetType); trimmedTarget != "" {
		targetType = &trimmedTarget
	}

	var userAgent *string
	if truncatedUA := TruncateUserAgent(event.UserAgent); truncatedUA != "" {
		userAgent = &truncatedUA
	}

	ipAddr := NormalizeIP(event.IPAddress)

	const query = `
INSERT INTO audit_logs (
    id,
    actor_id,
    project_id,
    event_type,
    target_type,
    target_id,
    ip_address,
    user_agent,
    metadata,
    created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7::inet, $8, $9::jsonb, $10)`

	if _, err := r.db.Exec(
		ctx,
		query,
		rowID,
		event.ActorID,
		event.ProjectID,
		eventType,
		targetType,
		event.TargetID,
		ipAddr,
		userAgent,
		string(metadataJSON),
		createdAt,
	); err != nil {
		return fmt.Errorf("insert audit_logs row: %w", err)
	}
	return nil
}

// List returns a UUIDv7 keyset-paginated page of audit_logs rows matching
// filter, ordered newest-first (a.id DESC) with zero OFFSET queries.
func (r *PostgresRepository) List(ctx context.Context, filter ListFilter) (ListResult, error) {
	if r == nil || r.db == nil {
		return ListResult{}, errors.New("audit repository is not initialized")
	}
	querier, ok := r.db.(DBQuerier)
	if !ok {
		return ListResult{}, errors.New("audit repository database connection does not support queries")
	}

	validated, err := ValidateListFilter(filter)
	if err != nil {
		return ListResult{}, err
	}

	query, args := buildListQuery(validated)
	rows, err := querier.Query(ctx, query, args...)
	if err != nil {
		return ListResult{}, fmt.Errorf("query audit_logs: %w", err)
	}
	defer rows.Close()

	entries := make([]Entry, 0, validated.Limit+1)
	for rows.Next() {
		entry, scanErr := scanAuditLogEntry(rows)
		if scanErr != nil {
			return ListResult{}, fmt.Errorf("scan audit_logs row: %w", scanErr)
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return ListResult{}, fmt.Errorf("iterate audit_logs rows: %w", err)
	}

	hasMore := false
	if len(entries) > validated.Limit {
		hasMore = true
		entries = entries[:validated.Limit]
	}

	var nextCursor *uuid.UUID
	if hasMore && len(entries) > 0 {
		lastID := entries[len(entries)-1].ID
		nextCursor = &lastID
	}

	return ListResult{
		Entries:    entries,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		ServerTime: time.Now().UTC(),
	}, nil
}

// buildListQuery constructs a strictly parameterized SELECT query with UUIDv7
// keyset pagination (a.id < $N ORDER BY a.id DESC LIMIT $M) and zero OFFSET.
func buildListQuery(filter ListFilter) (string, []any) {
	var where []string
	args := make([]any, 0, 7)

	addCond := func(clauseFmt string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(clauseFmt, len(args)))
	}

	if filter.EventType != "" {
		addCond("a.event_type = $%d", filter.EventType)
	}
	if filter.ProjectID != nil {
		addCond("a.project_id = $%d", *filter.ProjectID)
	}
	if filter.ActorID != nil {
		addCond("a.actor_id = $%d", *filter.ActorID)
	}
	if filter.From != nil {
		addCond("a.created_at >= $%d", filter.From.UTC())
	}
	if filter.To != nil {
		addCond("a.created_at <= $%d", filter.To.UTC())
	}
	if filter.BeforeID != nil {
		addCond("a.id < $%d", *filter.BeforeID)
	}

	args = append(args, filter.Limit+1)
	limitPlaceholder := len(args)

	var b strings.Builder
	b.WriteString("SELECT")
	b.WriteString(auditLogSelectColumns)
	b.WriteString("\nFROM audit_logs a\nLEFT JOIN users u ON u.id = a.actor_id\nLEFT JOIN projects p ON p.id = a.project_id")
	if len(where) > 0 {
		b.WriteString("\nWHERE ")
		b.WriteString(strings.Join(where, "\n  AND "))
	}
	b.WriteString(fmt.Sprintf("\nORDER BY a.id DESC\nLIMIT $%d", limitPlaceholder))

	return b.String(), args
}

// scanAuditLogEntry scans one 15-column row matching auditLogSelectColumns.
func scanAuditLogEntry(row pgx.Row) (Entry, error) {
	var (
		e           Entry
		eventType   string
		metadataRaw []byte
	)
	if err := row.Scan(
		&e.ID,
		&eventType,
		&e.ActorID,
		&e.ActorName,
		&e.ActorEmail,
		&e.ActorAvatarURL,
		&e.ActorRole,
		&e.ProjectID,
		&e.ProjectName,
		&e.TargetType,
		&e.TargetID,
		&e.IPAddress,
		&e.UserAgent,
		&metadataRaw,
		&e.CreatedAt,
	); err != nil {
		return Entry{}, err
	}

	e.EventType = EventType(eventType)
	e.CreatedAt = e.CreatedAt.UTC()
	e.Metadata = decodeSafeMetadata(metadataRaw)
	return e, nil
}

// decodeSafeMetadata parses stored JSONB metadata into a non-nil map so API
// responses always emit a JSON object ("{}" when empty or malformed).
func decodeSafeMetadata(raw []byte) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded == nil {
		return map[string]any{}
	}
	return decoded
}
