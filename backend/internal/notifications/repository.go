package notifications

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository defines durable persistence operations for Reqora's in-app
// notifications, active project recipient lookups, and atomic PostgreSQL
// email debouncing (reusable by P5-S1 security alerts).
type Repository interface {
	Create(ctx context.Context, in CreateInput, now time.Time) (Notification, int, error)
	ListForRecipient(ctx context.Context, recipientID uuid.UUID, filter ListFilter, now time.Time) (ListResult, error)
	CountUnread(ctx context.Context, recipientID uuid.UUID) (int, error)
	MarkRead(ctx context.Context, recipientID, notificationID uuid.UUID, now time.Time) (MarkReadResult, error)
	MarkAllRead(ctx context.Context, recipientID uuid.UUID, now time.Time) (MarkAllReadResult, error)
	ClaimEmailDebounce(ctx context.Context, userID uuid.UUID, scopeKey string, window time.Duration, now time.Time) (bool, error)
	ReleaseEmailDebounce(ctx context.Context, userID uuid.UUID, scopeKey string, claimedAt time.Time) error
	ListProjectDevelopersAndOwners(ctx context.Context, projectID uuid.UUID) ([]Recipient, error)
	ListProjectClientsAndSubmitter(ctx context.Context, projectID, submitterID uuid.UUID) ([]Recipient, error)
	ListAllProjectParticipants(ctx context.Context, projectID uuid.UUID) ([]Recipient, error)
	ListOwners(ctx context.Context) ([]Recipient, error)
	GetUserRecipient(ctx context.Context, userID uuid.UUID) (Recipient, bool, error)
	GetProjectName(ctx context.Context, projectID uuid.UUID) (string, error)
}

// Named SQL queries verified for SELECT/Scan column-count parity in notifications_test.go.
const (
	insertNotificationQuery = `
		WITH inserted AS (
			INSERT INTO notifications (
				id, recipient_id, project_id, actor_id, type, title, body, entity_type, entity_id, created_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			RETURNING id, recipient_id, project_id, actor_id, type, title, body, entity_type, entity_id, read_at, created_at
		)
		SELECT
			n.id,
			n.recipient_id,
			n.project_id,
			p.name AS project_name,
			n.actor_id,
			u.full_name AS actor_name,
			u.avatar_url AS actor_avatar_url,
			n.type,
			n.title,
			n.body,
			n.entity_type,
			n.entity_id,
			n.read_at,
			n.created_at
		FROM inserted n
		LEFT JOIN projects p ON p.id = n.project_id
		LEFT JOIN users u ON u.id = n.actor_id`

	listNotificationsLatestQuery = `
		SELECT
			n.id,
			n.recipient_id,
			n.project_id,
			p.name AS project_name,
			n.actor_id,
			u.full_name AS actor_name,
			u.avatar_url AS actor_avatar_url,
			n.type,
			n.title,
			n.body,
			n.entity_type,
			n.entity_id,
			n.read_at,
			n.created_at
		FROM notifications n
		LEFT JOIN projects p ON p.id = n.project_id
		LEFT JOIN users u ON u.id = n.actor_id
		WHERE n.recipient_id = $1
		  AND ($2::boolean = false OR n.read_at IS NULL)
		ORDER BY n.id DESC
		LIMIT $3`

	listNotificationsBeforeQuery = `
		SELECT
			n.id,
			n.recipient_id,
			n.project_id,
			p.name AS project_name,
			n.actor_id,
			u.full_name AS actor_name,
			u.avatar_url AS actor_avatar_url,
			n.type,
			n.title,
			n.body,
			n.entity_type,
			n.entity_id,
			n.read_at,
			n.created_at
		FROM notifications n
		LEFT JOIN projects p ON p.id = n.project_id
		LEFT JOIN users u ON u.id = n.actor_id
		WHERE n.recipient_id = $1
		  AND ($2::boolean = false OR n.read_at IS NULL)
		  AND n.id < $3
		ORDER BY n.id DESC
		LIMIT $4`

	countUnreadNotificationsQuery = `
		SELECT COUNT(*)::int
		FROM notifications
		WHERE recipient_id = $1 AND read_at IS NULL`

	markNotificationReadQuery = `
		WITH updated AS (
			UPDATE notifications
			SET read_at = COALESCE(read_at, $3)
			WHERE id = $1 AND recipient_id = $2
			RETURNING id, recipient_id, project_id, actor_id, type, title, body, entity_type, entity_id, read_at, created_at
		)
		SELECT
			n.id,
			n.recipient_id,
			n.project_id,
			p.name AS project_name,
			n.actor_id,
			u.full_name AS actor_name,
			u.avatar_url AS actor_avatar_url,
			n.type,
			n.title,
			n.body,
			n.entity_type,
			n.entity_id,
			n.read_at,
			n.created_at
		FROM updated n
		LEFT JOIN projects p ON p.id = n.project_id
		LEFT JOIN users u ON u.id = n.actor_id`

	markAllNotificationsReadQuery = `
		UPDATE notifications
		SET read_at = $2
		WHERE recipient_id = $1 AND read_at IS NULL`

	claimEmailDebounceQuery = `
		INSERT INTO email_debounce_state (user_id, scope_key, last_emailed_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, scope_key) DO UPDATE
		SET last_emailed_at = EXCLUDED.last_emailed_at
		WHERE email_debounce_state.last_emailed_at <= $4
		RETURNING last_emailed_at`

	releaseEmailDebounceQuery = `
		DELETE FROM email_debounce_state
		WHERE user_id = $1 AND scope_key = $2 AND last_emailed_at = $3`

	listProjectDevelopersAndOwnersQuery = `
		SELECT DISTINCT
			u.id,
			u.email,
			u.full_name,
			u.email_notifications_enabled
		FROM users u
		WHERE u.global_role = 'owner'
		   OR EXISTS (
		       SELECT 1
		       FROM project_members pm
		       WHERE pm.project_id = $1
		         AND pm.user_id = u.id
		         AND pm.removed_at IS NULL
		         AND pm.role IN ('owner', 'developer')
		   )
		ORDER BY u.id ASC`

	listProjectClientsAndSubmitterQuery = `
		SELECT DISTINCT
			u.id,
			u.email,
			u.full_name,
			u.email_notifications_enabled
		FROM users u
		WHERE EXISTS (
		       SELECT 1
		       FROM project_members pm
		       WHERE pm.project_id = $1
		         AND pm.user_id = u.id
		         AND pm.removed_at IS NULL
		         AND (pm.role = 'client' OR pm.user_id = $2)
		   )
		   OR (u.id = $2 AND u.global_role = 'owner')
		ORDER BY u.id ASC`

	listAllProjectParticipantsQuery = `
		SELECT DISTINCT
			u.id,
			u.email,
			u.full_name,
			u.email_notifications_enabled
		FROM users u
		WHERE u.global_role = 'owner'
		   OR EXISTS (
		       SELECT 1
		       FROM project_members pm
		       WHERE pm.project_id = $1
		         AND pm.user_id = u.id
		         AND pm.removed_at IS NULL
		   )
		ORDER BY u.id ASC`

	getUserRecipientQuery = `
		SELECT
			u.id,
			u.email,
			u.full_name,
			u.email_notifications_enabled
		FROM users u
		WHERE u.id = $1`

	listOwnerRecipientsQuery = `
		SELECT
			u.id,
			u.email,
			u.full_name,
			u.email_notifications_enabled
		FROM users u
		WHERE u.global_role = 'owner'
		ORDER BY u.id ASC`

	getProjectNameQuery = `
		SELECT name
		FROM projects
		WHERE id = $1`
)

// PostgresRepository implements Repository against Neon PostgreSQL via pgxpool
// using strictly parameterized queries compatible with reqora_app DML grants.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository constructs a validated PostgresRepository.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("notifications repository requires a non-nil pgxpool.Pool")
	}
	return &PostgresRepository{pool: pool}, nil
}

// notificationRowScanner abstracts pgx.Row and pgx.Rows for shared scanning.
type notificationRowScanner interface {
	Scan(dest ...any) error
}

// scanNotification scans all 14 columns of a joined notification projection.
func scanNotification(s notificationRowScanner) (Notification, error) {
	var (
		n          Notification
		rawType    string
		rawEntType *string
	)
	if err := s.Scan(
		&n.ID,
		&n.RecipientID,
		&n.ProjectID,
		&n.ProjectName,
		&n.ActorID,
		&n.ActorName,
		&n.ActorAvatarURL,
		&rawType,
		&n.Title,
		&n.Body,
		&rawEntType,
		&n.EntityID,
		&n.ReadAt,
		&n.CreatedAt,
	); err != nil {
		return Notification{}, err
	}
	n.Type = NotificationType(rawType)
	if rawEntType != nil && strings.TrimSpace(*rawEntType) != "" {
		et := EntityType(*rawEntType)
		n.EntityType = &et
	}
	return n, nil
}

// scanRecipient scans all 4 columns of a Recipient projection.
func scanRecipient(s notificationRowScanner) (Recipient, error) {
	var r Recipient
	if err := s.Scan(
		&r.UserID,
		&r.Email,
		&r.FullName,
		&r.EmailNotificationsEnabled,
	); err != nil {
		return Recipient{}, err
	}
	return r, nil
}

// Create inserts a new UUIDv7 notification row and returns the enriched
// Notification alongside the recipient's updated unread count.
func (r *PostgresRepository) Create(ctx context.Context, in CreateInput, now time.Time) (Notification, int, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Notification{}, 0, fmt.Errorf("generate notification uuid: %w", err)
	}

	var entityType *string
	if in.EntityType != nil {
		s := string(*in.EntityType)
		entityType = &s
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Notification{}, 0, fmt.Errorf("begin create notification tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	notif, err := scanNotification(tx.QueryRow(
		ctx,
		insertNotificationQuery,
		id,
		in.RecipientID,
		in.ProjectID,
		in.ActorID,
		string(in.Type),
		in.Title,
		in.Body,
		entityType,
		in.EntityID,
		now.UTC(),
	))
	if err != nil {
		return Notification{}, 0, fmt.Errorf("insert notification: %w", err)
	}

	var unreadCount int
	if err := tx.QueryRow(ctx, countUnreadNotificationsQuery, in.RecipientID).Scan(&unreadCount); err != nil {
		return Notification{}, 0, fmt.Errorf("count unread notifications: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Notification{}, 0, fmt.Errorf("commit create notification tx: %w", err)
	}
	return notif, unreadCount, nil
}

// ListForRecipient returns a UUIDv7 keyset-paginated slice of notifications
// owned by recipientID paired with the recipient's authoritative unread count.
func (r *PostgresRepository) ListForRecipient(ctx context.Context, recipientID uuid.UUID, filter ListFilter, now time.Time) (ListResult, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}
	fetchLimit := limit + 1

	var (
		rows pgx.Rows
		err  error
	)
	if filter.BeforeID != nil && *filter.BeforeID != uuid.Nil {
		rows, err = r.pool.Query(ctx, listNotificationsBeforeQuery, recipientID, filter.UnreadOnly, *filter.BeforeID, fetchLimit)
	} else {
		rows, err = r.pool.Query(ctx, listNotificationsLatestQuery, recipientID, filter.UnreadOnly, fetchLimit)
	}
	if err != nil {
		return ListResult{}, fmt.Errorf("query notifications: %w", err)
	}
	defer rows.Close()

	items := make([]Notification, 0, limit)
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return ListResult{}, fmt.Errorf("scan notification: %w", err)
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return ListResult{}, fmt.Errorf("iterate notifications: %w", err)
	}

	hasMore := false
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
	}

	var nextCursor *uuid.UUID
	if hasMore && len(items) > 0 {
		lastID := items[len(items)-1].ID
		nextCursor = &lastID
	}

	unreadCount, err := r.CountUnread(ctx, recipientID)
	if err != nil {
		return ListResult{}, err
	}

	return ListResult{
		Notifications: items,
		UnreadCount:   unreadCount,
		NextCursor:    nextCursor,
		HasMore:       hasMore,
		ServerTime:    now.UTC(),
	}, nil
}

// CountUnread returns the number of unread notifications for recipientID using
// the partial index idx_notifications_recipient_unread.
func (r *PostgresRepository) CountUnread(ctx context.Context, recipientID uuid.UUID) (int, error) {
	var count int
	if err := r.pool.QueryRow(ctx, countUnreadNotificationsQuery, recipientID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count unread notifications: %w", err)
	}
	return count, nil
}

// MarkRead idempotently marks a single recipient-owned notification as read
// and returns the updated notification plus refreshed unread count.
func (r *PostgresRepository) MarkRead(ctx context.Context, recipientID, notificationID uuid.UUID, now time.Time) (MarkReadResult, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return MarkReadResult{}, fmt.Errorf("begin mark read tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	notif, err := scanNotification(tx.QueryRow(ctx, markNotificationReadQuery, notificationID, recipientID, now.UTC()))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return MarkReadResult{}, ErrNotificationNotFound
		}
		return MarkReadResult{}, fmt.Errorf("mark notification read: %w", err)
	}

	var unreadCount int
	if err := tx.QueryRow(ctx, countUnreadNotificationsQuery, recipientID).Scan(&unreadCount); err != nil {
		return MarkReadResult{}, fmt.Errorf("count unread after mark read: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return MarkReadResult{}, fmt.Errorf("commit mark read tx: %w", err)
	}

	return MarkReadResult{
		Notification: notif,
		UnreadCount:  unreadCount,
	}, nil
}

// MarkAllRead marks all currently unread notifications for recipientID as read.
func (r *PostgresRepository) MarkAllRead(ctx context.Context, recipientID uuid.UUID, now time.Time) (MarkAllReadResult, error) {
	ts := now.UTC()
	tag, err := r.pool.Exec(ctx, markAllNotificationsReadQuery, recipientID, ts)
	if err != nil {
		return MarkAllReadResult{}, fmt.Errorf("mark all notifications read: %w", err)
	}
	return MarkAllReadResult{
		MarkedCount: int(tag.RowsAffected()),
		UnreadCount: 0,
		ReadAt:      ts,
	}, nil
}

// ClaimEmailDebounce atomically claims an email send slot in
// email_debounce_state when no prior email was recorded for (userID, scopeKey)
// within window. Returns true if the caller may send an email now.
func (r *PostgresRepository) ClaimEmailDebounce(ctx context.Context, userID uuid.UUID, scopeKey string, window time.Duration, now time.Time) (bool, error) {
	cleanedKey := ClampSingleLine(scopeKey, MaxScopeKeyRunes)
	if cleanedKey == "" {
		return false, ValidationError{Message: "email debounce scope key cannot be empty."}
	}
	if window <= 0 {
		window = DefaultDebounceWindow
	}
	ts := now.UTC()
	cutoff := ts.Add(-window)

	var claimedAt time.Time
	err := r.pool.QueryRow(ctx, claimEmailDebounceQuery, userID, cleanedKey, ts, cutoff).Scan(&claimedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("claim email debounce: %w", err)
	}
	return true, nil
}

// ReleaseEmailDebounce rolls back a freshly claimed email_debounce_state row
// matching exact claimedAt when async enqueueing fails so the user is not
// suppressed for the full debounce window without any email queued.
func (r *PostgresRepository) ReleaseEmailDebounce(ctx context.Context, userID uuid.UUID, scopeKey string, claimedAt time.Time) error {
	cleanedKey := ClampSingleLine(scopeKey, MaxScopeKeyRunes)
	if cleanedKey == "" || userID == uuid.Nil || claimedAt.IsZero() {
		return nil
	}
	if _, err := r.pool.Exec(ctx, releaseEmailDebounceQuery, userID, cleanedKey, claimedAt.UTC()); err != nil {
		return fmt.Errorf("release email debounce: %w", err)
	}
	return nil
}

// ListProjectDevelopersAndOwners returns all active Developers assigned to
// projectID plus all global Owners.
func (r *PostgresRepository) ListProjectDevelopersAndOwners(ctx context.Context, projectID uuid.UUID) ([]Recipient, error) {
	return r.queryRecipients(ctx, listProjectDevelopersAndOwnersQuery, projectID)
}

// ListProjectClientsAndSubmitter returns all active Clients in projectID plus
// submitterID if still an active project member or global Owner.
func (r *PostgresRepository) ListProjectClientsAndSubmitter(ctx context.Context, projectID, submitterID uuid.UUID) ([]Recipient, error) {
	return r.queryRecipients(ctx, listProjectClientsAndSubmitterQuery, projectID, submitterID)
}

// ListAllProjectParticipants returns all active members of projectID plus all
// global Owners.
func (r *PostgresRepository) ListAllProjectParticipants(ctx context.Context, projectID uuid.UUID) ([]Recipient, error) {
	return r.queryRecipients(ctx, listAllProjectParticipantsQuery, projectID)
}

// ListOwners returns all global Owner accounts for security anomaly alerting.
func (r *PostgresRepository) ListOwners(ctx context.Context) ([]Recipient, error) {
	return r.queryRecipients(ctx, listOwnerRecipientsQuery)
}

// GetUserRecipient loads a single recipient by userID.
func (r *PostgresRepository) GetUserRecipient(ctx context.Context, userID uuid.UUID) (Recipient, bool, error) {
	rec, err := scanRecipient(r.pool.QueryRow(ctx, getUserRecipientQuery, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Recipient{}, false, nil
		}
		return Recipient{}, false, fmt.Errorf("get user recipient: %w", err)
	}
	return rec, true, nil
}

// GetProjectName loads a project's display name for notification copy.
func (r *PostgresRepository) GetProjectName(ctx context.Context, projectID uuid.UUID) (string, error) {
	var name string
	if err := r.pool.QueryRow(ctx, getProjectNameQuery, projectID).Scan(&name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "Project", nil
		}
		return "", fmt.Errorf("get project name: %w", err)
	}
	return name, nil
}

func (r *PostgresRepository) queryRecipients(ctx context.Context, query string, args ...any) ([]Recipient, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query notification recipients: %w", err)
	}
	defer rows.Close()

	recipients := make([]Recipient, 0)
	for rows.Next() {
		rec, err := scanRecipient(rows)
		if err != nil {
			return nil, fmt.Errorf("scan notification recipient: %w", err)
		}
		recipients = append(recipients, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate notification recipients: %w", err)
	}
	return recipients, nil
}
