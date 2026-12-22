package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/id"
)

// Repository defines PostgreSQL persistence operations for project group chat
// messages and lightweight O(members) read-receipt watermarks.
type Repository interface {
	ListMessages(ctx context.Context, input ListMessagesInput) (ListMessagesResult, error)
	CreateMessage(ctx context.Context, projectID, senderID uuid.UUID, body string, now time.Time) (ChatMessage, ChatReadReceipt, error)
	UpdateMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID, body string, now time.Time) (ChatMessage, bool, error)
	SoftDeleteMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID, now time.Time) (ChatMessage, error)
	UpsertReadReceipt(ctx context.Context, projectID, userID, lastReadMessageID uuid.UUID, now time.Time) (UpsertReadReceiptResult, error)
}

// PostgresRepository implements Repository against Neon PostgreSQL via pgxpool.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository constructs a validated PostgresRepository backed by pool.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("chat postgres repository requires a non-nil pgxpool.Pool")
	}
	return &PostgresRepository{pool: pool}, nil
}

// chatScanner abstracts pgx.Row and pgx.Rows for shared row scan helpers.
type chatScanner interface {
	Scan(dest ...any) error
}

// selectLatestChatMessagesQuery returns the 10 columns scanned by
// scanChatMessageRow for the most recent page of a project's chat using
// idx_chat_messages_project_id_desc. Deleted message bodies are masked to ”
// directly in SQL as defense-in-depth.
const selectLatestChatMessagesQuery = `
SELECT
    cm.id,
    cm.project_id,
    cm.sender_id,
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = cm.project_id
               AND pm.user_id = cm.sender_id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS sender_role,
    CASE
        WHEN cm.deleted_at IS NULL THEN cm.body
        ELSE ''
    END AS body,
    cm.edited_at,
    cm.deleted_at,
    cm.created_at
FROM chat_messages cm
JOIN users u ON u.id = cm.sender_id
WHERE cm.project_id = $1
ORDER BY cm.id DESC
LIMIT $2`

// selectChatMessagesBeforeQuery returns the 10 columns scanned by
// scanChatMessageRow for backward keyset pagination (older messages strictly
// before a UUIDv7 cursor) using idx_chat_messages_project_id_desc.
const selectChatMessagesBeforeQuery = `
SELECT
    cm.id,
    cm.project_id,
    cm.sender_id,
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = cm.project_id
               AND pm.user_id = cm.sender_id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS sender_role,
    CASE
        WHEN cm.deleted_at IS NULL THEN cm.body
        ELSE ''
    END AS body,
    cm.edited_at,
    cm.deleted_at,
    cm.created_at
FROM chat_messages cm
JOIN users u ON u.id = cm.sender_id
WHERE cm.project_id = $1
  AND cm.id < $2
ORDER BY cm.id DESC
LIMIT $3`

// selectChatMessagesAfterQuery returns the 10 columns scanned by
// scanChatMessageRow for forward keyset pagination (newer messages strictly
// after a UUIDv7 cursor) in ascending chronological order.
const selectChatMessagesAfterQuery = `
SELECT
    cm.id,
    cm.project_id,
    cm.sender_id,
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = cm.project_id
               AND pm.user_id = cm.sender_id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS sender_role,
    CASE
        WHEN cm.deleted_at IS NULL THEN cm.body
        ELSE ''
    END AS body,
    cm.edited_at,
    cm.deleted_at,
    cm.created_at
FROM chat_messages cm
JOIN users u ON u.id = cm.sender_id
WHERE cm.project_id = $1
  AND cm.id > $2
ORDER BY cm.id ASC
LIMIT $3`

// selectChatMessageByIDQuery returns the 10 columns scanned by
// scanChatMessageRow for a single hydrated message inside a transaction.
const selectChatMessageByIDQuery = `
SELECT
    cm.id,
    cm.project_id,
    cm.sender_id,
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = cm.project_id
               AND pm.user_id = cm.sender_id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS sender_role,
    CASE
        WHEN cm.deleted_at IS NULL THEN cm.body
        ELSE ''
    END AS body,
    cm.edited_at,
    cm.deleted_at,
    cm.created_at
FROM chat_messages cm
JOIN users u ON u.id = cm.sender_id
WHERE cm.id = $1
  AND cm.project_id = $2`

// selectChatReadReceiptsQuery returns the 6 columns scanned by
// scanChatReadReceiptRow for active project members (excluding soft-removed
// members from "Seen by" avatars while preserving historical chat messages).
const selectChatReadReceiptsQuery = `
SELECT
    crr.project_id,
    crr.user_id,
    u.full_name,
    u.avatar_url,
    crr.last_read_message_id,
    crr.last_read_at
FROM chat_read_receipts crr
JOIN users u ON u.id = crr.user_id
WHERE crr.project_id = $1
  AND crr.last_read_message_id IS NOT NULL
  AND (
      u.global_role = 'owner'
      OR EXISTS (
          SELECT 1
          FROM project_members pm
          WHERE pm.project_id = crr.project_id
            AND pm.user_id = crr.user_id
            AND pm.removed_at IS NULL
      )
  )
ORDER BY crr.last_read_at DESC, crr.user_id ASC`

// lockChatMessageForUpdateQuery returns the 4 columns scanned by
// scanLockedChatMessageRow to enforce project isolation, author ownership, and
// non-deleted invariants atomically inside a transaction.
const lockChatMessageForUpdateQuery = `
SELECT
    id,
    sender_id,
    body,
    deleted_at
FROM chat_messages
WHERE id = $1
  AND project_id = $2
FOR UPDATE`

// ListMessages retrieves a UUIDv7 keyset-paginated slice of project chat
// messages (always chronologically ascending in the returned slice) alongside
// all active project members' read-receipt watermarks.
func (r *PostgresRepository) ListMessages(ctx context.Context, input ListMessagesInput) (ListMessagesResult, error) {
	limit := input.Limit
	if limit <= 0 || limit > MaxPageLimit {
		limit = DefaultPageLimit
	}
	fetchLimit := limit + 1

	var (
		rows pgx.Rows
		err  error
		desc bool
	)
	switch {
	case input.BeforeID != nil:
		desc = true
		rows, err = r.pool.Query(ctx, selectChatMessagesBeforeQuery, input.ProjectID, *input.BeforeID, fetchLimit)
	case input.AfterID != nil:
		desc = false
		rows, err = r.pool.Query(ctx, selectChatMessagesAfterQuery, input.ProjectID, *input.AfterID, fetchLimit)
	default:
		desc = true
		rows, err = r.pool.Query(ctx, selectLatestChatMessagesQuery, input.ProjectID, fetchLimit)
	}
	if err != nil {
		return ListMessagesResult{}, fmt.Errorf("list chat messages: %w", err)
	}
	defer rows.Close()

	messages := make([]ChatMessage, 0, limit)
	for rows.Next() {
		item, scanErr := scanChatMessageRow(rows)
		if scanErr != nil {
			return ListMessagesResult{}, fmt.Errorf("scan chat message row: %w", scanErr)
		}
		messages = append(messages, item)
	}
	if err := rows.Err(); err != nil {
		return ListMessagesResult{}, fmt.Errorf("iterate chat messages: %w", err)
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}

	// Descending queries (latest / before) must be reversed so the caller always
	// receives chronological ascending order (oldest -> newest).
	if desc {
		for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
			messages[left], messages[right] = messages[right], messages[left]
		}
	}

	var nextCursor *uuid.UUID
	if hasMore && len(messages) > 0 {
		if desc {
			oldest := messages[0].ID
			nextCursor = &oldest
		} else {
			newest := messages[len(messages)-1].ID
			nextCursor = &newest
		}
	}

	receipts, err := r.listReadReceipts(ctx, input.ProjectID)
	if err != nil {
		return ListMessagesResult{}, err
	}

	return ListMessagesResult{
		Messages:     messages,
		ReadReceipts: receipts,
		HasMore:      hasMore,
		NextCursor:   nextCursor,
		ServerTime:   time.Now().UTC(),
	}, nil
}

// CreateMessage atomically verifies the project is active, inserts a UUIDv7
// chat_messages row, advances the sender's own chat_read_receipts watermark in
// the same transaction, and returns the hydrated message and updated receipt.
func (r *PostgresRepository) CreateMessage(ctx context.Context, projectID, senderID uuid.UUID, body string, now time.Time) (ChatMessage, ChatReadReceipt, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ChatMessage{}, ChatReadReceipt{}, fmt.Errorf("begin create chat message tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return ChatMessage{}, ChatReadReceipt{}, err
	}

	msgID, err := id.NewV7()
	if err != nil {
		return ChatMessage{}, ChatReadReceipt{}, fmt.Errorf("generate chat message id: %w", err)
	}
	ts := now.UTC()

	const insertQuery = `
INSERT INTO chat_messages (id, project_id, sender_id, body, created_at)
VALUES ($1, $2, $3, $4, $5)`
	if _, err := tx.Exec(ctx, insertQuery, msgID, projectID, senderID, body, ts); err != nil {
		return ChatMessage{}, ChatReadReceipt{}, fmt.Errorf("insert chat message: %w", err)
	}

	receipt, _, err := upsertReadReceiptTx(ctx, tx, projectID, senderID, msgID, ts)
	if err != nil {
		return ChatMessage{}, ChatReadReceipt{}, err
	}

	msg, err := scanChatMessageRow(tx.QueryRow(ctx, selectChatMessageByIDQuery, msgID, projectID))
	if err != nil {
		return ChatMessage{}, ChatReadReceipt{}, fmt.Errorf("hydrate created chat message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ChatMessage{}, ChatReadReceipt{}, fmt.Errorf("commit create chat message tx: %w", err)
	}
	return msg, receipt, nil
}

// UpdateMessage atomically verifies the project is active, locks the target
// message scoped to projectID, enforces author ownership and non-deleted state,
// and updates body + edited_at when content changed.
func (r *PostgresRepository) UpdateMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID, body string, now time.Time) (ChatMessage, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ChatMessage{}, false, fmt.Errorf("begin update chat message tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return ChatMessage{}, false, err
	}

	lockedID, senderID, currentBody, deletedAt, err := scanLockedChatMessageRow(
		tx.QueryRow(ctx, lockChatMessageForUpdateQuery, messageID, projectID),
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ChatMessage{}, false, ErrMessageNotFound
		}
		return ChatMessage{}, false, fmt.Errorf("lock chat message for update: %w", err)
	}
	if senderID != actorID {
		return ChatMessage{}, false, ErrMessageForbidden
	}
	if deletedAt != nil {
		return ChatMessage{}, false, ErrMessageDeleted
	}

	changed := currentBody != body
	if changed {
		ts := now.UTC()
		const updateQuery = `
UPDATE chat_messages
SET body = $1,
    edited_at = $2
WHERE id = $3
  AND project_id = $4`
		if _, err := tx.Exec(ctx, updateQuery, body, ts, lockedID, projectID); err != nil {
			return ChatMessage{}, false, fmt.Errorf("update chat message body: %w", err)
		}
	}

	msg, err := scanChatMessageRow(tx.QueryRow(ctx, selectChatMessageByIDQuery, lockedID, projectID))
	if err != nil {
		return ChatMessage{}, false, fmt.Errorf("hydrate updated chat message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ChatMessage{}, false, fmt.Errorf("commit update chat message tx: %w", err)
	}
	return msg, changed, nil
}

// SoftDeleteMessage atomically verifies the project is active, locks the target
// message scoped to projectID, enforces author ownership and non-deleted state,
// and stamps deleted_at while preserving row order and masking body in results.
func (r *PostgresRepository) SoftDeleteMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID, now time.Time) (ChatMessage, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ChatMessage{}, fmt.Errorf("begin delete chat message tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return ChatMessage{}, err
	}

	lockedID, senderID, _, deletedAt, err := scanLockedChatMessageRow(
		tx.QueryRow(ctx, lockChatMessageForUpdateQuery, messageID, projectID),
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ChatMessage{}, ErrMessageNotFound
		}
		return ChatMessage{}, fmt.Errorf("lock chat message for delete: %w", err)
	}
	if senderID != actorID {
		return ChatMessage{}, ErrMessageForbidden
	}
	if deletedAt != nil {
		return ChatMessage{}, ErrMessageDeleted
	}

	ts := now.UTC()
	const softDeleteQuery = `
UPDATE chat_messages
SET deleted_at = $1
WHERE id = $2
  AND project_id = $3`
	if _, err := tx.Exec(ctx, softDeleteQuery, ts, lockedID, projectID); err != nil {
		return ChatMessage{}, fmt.Errorf("soft-delete chat message: %w", err)
	}

	msg, err := scanChatMessageRow(tx.QueryRow(ctx, selectChatMessageByIDQuery, lockedID, projectID))
	if err != nil {
		return ChatMessage{}, fmt.Errorf("hydrate deleted chat message: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ChatMessage{}, fmt.Errorf("commit delete chat message tx: %w", err)
	}
	return msg, nil
}

// UpsertReadReceipt atomically verifies the project is active and that
// lastReadMessageID belongs to projectID, then performs a monotonic O(members)
// upsert on chat_read_receipts so watermarks never move backward.
func (r *PostgresRepository) UpsertReadReceipt(ctx context.Context, projectID, userID, lastReadMessageID uuid.UUID, now time.Time) (UpsertReadReceiptResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return UpsertReadReceiptResult{}, fmt.Errorf("begin upsert read receipt tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return UpsertReadReceiptResult{}, err
	}

	var exists bool
	const verifyMsgQuery = `
SELECT EXISTS (
    SELECT 1
    FROM chat_messages
    WHERE id = $1
      AND project_id = $2
)`
	if err := tx.QueryRow(ctx, verifyMsgQuery, lastReadMessageID, projectID).Scan(&exists); err != nil {
		return UpsertReadReceiptResult{}, fmt.Errorf("verify read receipt message: %w", err)
	}
	if !exists {
		return UpsertReadReceiptResult{}, ErrMessageNotFound
	}

	receipt, advanced, err := upsertReadReceiptTx(ctx, tx, projectID, userID, lastReadMessageID, now.UTC())
	if err != nil {
		return UpsertReadReceiptResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return UpsertReadReceiptResult{}, fmt.Errorf("commit upsert read receipt tx: %w", err)
	}

	return UpsertReadReceiptResult{
		Receipt:  receipt,
		Advanced: advanced,
	}, nil
}

// listReadReceipts fetches all active project members' non-null read watermarks.
func (r *PostgresRepository) listReadReceipts(ctx context.Context, projectID uuid.UUID) ([]ChatReadReceipt, error) {
	rows, err := r.pool.Query(ctx, selectChatReadReceiptsQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("list chat read receipts: %w", err)
	}
	defer rows.Close()

	receipts := make([]ChatReadReceipt, 0)
	for rows.Next() {
		item, scanErr := scanChatReadReceiptRow(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan chat read receipt row: %w", scanErr)
		}
		receipts = append(receipts, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chat read receipts: %w", err)
	}
	return receipts, nil
}

// upsertReadReceiptTx executes a monotonic single-row watermark upsert on
// chat_read_receipts inside tx and returns the hydrated receipt plus whether
// the stored watermark advanced.
func upsertReadReceiptTx(ctx context.Context, tx pgx.Tx, projectID, userID, lastReadMessageID uuid.UUID, ts time.Time) (ChatReadReceipt, bool, error) {
	const upsertQuery = `
INSERT INTO chat_read_receipts (project_id, user_id, last_read_message_id, last_read_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id, user_id)
DO UPDATE SET
    last_read_message_id = EXCLUDED.last_read_message_id,
    last_read_at = EXCLUDED.last_read_at
WHERE chat_read_receipts.last_read_message_id IS NULL
   OR chat_read_receipts.last_read_message_id < EXCLUDED.last_read_message_id`

	tag, err := tx.Exec(ctx, upsertQuery, projectID, userID, lastReadMessageID, ts)
	if err != nil {
		return ChatReadReceipt{}, false, fmt.Errorf("upsert chat read receipt: %w", err)
	}
	advanced := tag.RowsAffected() > 0

	const hydrateReceiptQuery = `
SELECT
    crr.project_id,
    crr.user_id,
    u.full_name,
    u.avatar_url,
    crr.last_read_message_id,
    crr.last_read_at
FROM chat_read_receipts crr
JOIN users u ON u.id = crr.user_id
WHERE crr.project_id = $1
  AND crr.user_id = $2`

	receipt, err := scanChatReadReceiptRow(tx.QueryRow(ctx, hydrateReceiptQuery, projectID, userID))
	if err != nil {
		return ChatReadReceipt{}, false, fmt.Errorf("hydrate chat read receipt: %w", err)
	}
	return receipt, advanced, nil
}

// ensureActiveProjectTx locks the parent project row and verifies archived_at IS NULL.
func ensureActiveProjectTx(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	var archivedAt *time.Time
	const query = `
SELECT archived_at
FROM projects
WHERE id = $1
FOR UPDATE`
	if err := tx.QueryRow(ctx, query, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMessageNotFound
		}
		return fmt.Errorf("lock project for chat mutation: %w", err)
	}
	if archivedAt != nil {
		return ErrProjectArchived
	}
	return nil
}

// rollbackTx safely aborts an uncommitted transaction.
func rollbackTx(ctx context.Context, tx pgx.Tx) {
	if tx != nil {
		_ = tx.Rollback(ctx)
	}
}

// scanChatMessageRow scans the 10 columns returned by select*ChatMessages* queries.
func scanChatMessageRow(scanner chatScanner) (ChatMessage, error) {
	var item ChatMessage
	if err := scanner.Scan(
		&item.ID,
		&item.ProjectID,
		&item.SenderID,
		&item.SenderName,
		&item.SenderAvatarURL,
		&item.SenderRole,
		&item.Body,
		&item.EditedAt,
		&item.DeletedAt,
		&item.CreatedAt,
	); err != nil {
		return ChatMessage{}, err
	}
	if item.DeletedAt != nil {
		item.Body = ""
	}
	return item, nil
}

// scanChatReadReceiptRow scans the 6 columns returned by selectChatReadReceiptsQuery.
func scanChatReadReceiptRow(scanner chatScanner) (ChatReadReceipt, error) {
	var item ChatReadReceipt
	if err := scanner.Scan(
		&item.ProjectID,
		&item.UserID,
		&item.FullName,
		&item.AvatarURL,
		&item.LastReadMessageID,
		&item.LastReadAt,
	); err != nil {
		return ChatReadReceipt{}, err
	}
	return item, nil
}

// scanLockedChatMessageRow scans the 4 columns returned by lockChatMessageForUpdateQuery.
func scanLockedChatMessageRow(scanner chatScanner) (uuid.UUID, uuid.UUID, string, *time.Time, error) {
	var idVal, senderID uuid.UUID
	var body string
	var deletedAt *time.Time
	if err := scanner.Scan(&idVal, &senderID, &body, &deletedAt); err != nil {
		return uuid.Nil, uuid.Nil, "", nil, err
	}
	return idVal, senderID, body, deletedAt, nil
}
