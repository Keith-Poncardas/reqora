package requests

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"reqora/backend/internal/id"
)

// selectRequestCommentsQuery returns the 11 columns scanned by
// scanRequestCommentRow in chronological UUIDv7 order (id ASC), using
// idx_request_comments_active_thread and resolving each author's effective
// project role while preserving historical attribution after member removal.
const selectRequestCommentsQuery = `
SELECT
    rc.id,
    rc.request_id,
    rc.project_id,
    rc.author_id,
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = rc.project_id
               AND pm.user_id = rc.author_id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS author_role,
    rc.body,
    rc.deleted_at,
    rc.created_at,
    rc.updated_at
FROM request_comments rc
JOIN users u ON u.id = rc.author_id
WHERE rc.request_id = $1
  AND rc.project_id = $2
  AND rc.deleted_at IS NULL
ORDER BY rc.id ASC`

// lockCommentForUpdateQuery returns the 3 columns scanned by
// scanLockedCommentRow to enforce project-, request-, and author-scoped soft
// deletion inside a transaction.
const lockCommentForUpdateQuery = `
SELECT
    id,
    author_id,
    deleted_at
FROM request_comments
WHERE id = $1
  AND request_id = $2
  AND project_id = $3
  AND deleted_at IS NULL
FOR UPDATE`

// ListComments returns all active (non-deleted) comments for a non-withdrawn
// request strictly scoped to projectID, ordered chronologically (id ASC).
// Returns ErrRequestNotFound when the request does not exist in projectID or
// has been withdrawn.
func (r *PostgresRepository) ListComments(ctx context.Context, projectID, requestID uuid.UUID) ([]RequestComment, error) {
	var exists bool
	const checkRequestQuery = `
SELECT EXISTS (
    SELECT 1
    FROM requests
    WHERE id = $1
      AND project_id = $2
      AND withdrawn_at IS NULL
)`
	if err := r.pool.QueryRow(ctx, checkRequestQuery, requestID, projectID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("verify request for comments list: %w", err)
	}
	if !exists {
		return nil, ErrRequestNotFound
	}

	rows, err := r.pool.Query(ctx, selectRequestCommentsQuery, requestID, projectID)
	if err != nil {
		return nil, fmt.Errorf("list request comments: %w", err)
	}
	defer rows.Close()

	comments := make([]RequestComment, 0)
	for rows.Next() {
		item, err := scanRequestCommentRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan request comment row: %w", err)
		}
		comments = append(comments, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate request comments: %w", err)
	}
	return comments, nil
}

// CreateComment atomically verifies the parent project is active and the target
// request exists in projectID (non-withdrawn), inserts a UUIDv7 comment row
// protected by fk_request_comments_request_project, bumps requests.updated_at,
// and returns the hydrated comment plus authoritative active comment count.
func (r *PostgresRepository) CreateComment(ctx context.Context, projectID, requestID, authorID uuid.UUID, body string, now time.Time) (CreateCommentResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CreateCommentResult{}, fmt.Errorf("begin create comment tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return CreateCommentResult{}, err
	}

	req, err := lockRequestForUpdateTx(ctx, tx, projectID, requestID)
	if err != nil {
		return CreateCommentResult{}, err
	}
	if req.WithdrawnAt != nil {
		return CreateCommentResult{}, ErrRequestNotFound
	}

	commentID, err := id.NewV7()
	if err != nil {
		return CreateCommentResult{}, fmt.Errorf("generate comment id: %w", err)
	}

	ts := now.UTC()
	const insertQuery = `
INSERT INTO request_comments (
    id,
    request_id,
    project_id,
    author_id,
    body,
    created_at,
    updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $6)`
	if _, err := tx.Exec(ctx, insertQuery, commentID, requestID, projectID, authorID, body, ts); err != nil {
		return CreateCommentResult{}, fmt.Errorf("insert request comment: %w", err)
	}

	if err := bumpRequestUpdatedAtTx(ctx, tx, projectID, requestID, ts); err != nil {
		return CreateCommentResult{}, err
	}

	authorName, authorAvatar, authorRole, err := lookupCommentAuthorTx(ctx, tx, projectID, authorID)
	if err != nil {
		return CreateCommentResult{}, err
	}

	commentCount, err := countActiveCommentsTx(ctx, tx, projectID, requestID)
	if err != nil {
		return CreateCommentResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return CreateCommentResult{}, fmt.Errorf("commit create comment tx: %w", err)
	}

	return CreateCommentResult{
		Comment: RequestComment{
			ID:              commentID,
			RequestID:       requestID,
			ProjectID:       projectID,
			AuthorID:        authorID,
			AuthorName:      authorName,
			AuthorAvatarURL: authorAvatar,
			AuthorRole:      authorRole,
			Body:            body,
			DeletedAt:       nil,
			CreatedAt:       ts,
			UpdatedAt:       ts,
		},
		CommentCount:     commentCount,
		RequestUpdatedAt: ts,
	}, nil
}

// SoftDeleteComment atomically verifies the parent project is active, the
// target request exists in projectID (non-withdrawn), the active comment exists
// under (projectID, requestID), and actorID is the original comment author,
// then marks deleted_at = now and bumps requests.updated_at.
func (r *PostgresRepository) SoftDeleteComment(ctx context.Context, projectID, requestID, commentID, actorID uuid.UUID, now time.Time) (DeleteCommentResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return DeleteCommentResult{}, fmt.Errorf("begin delete comment tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return DeleteCommentResult{}, err
	}

	req, err := lockRequestForUpdateTx(ctx, tx, projectID, requestID)
	if err != nil {
		return DeleteCommentResult{}, err
	}
	if req.WithdrawnAt != nil {
		return DeleteCommentResult{}, ErrRequestNotFound
	}

	lockedID, authorID, _, err := scanLockedCommentRow(tx.QueryRow(ctx, lockCommentForUpdateQuery, commentID, requestID, projectID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DeleteCommentResult{}, ErrCommentNotFound
		}
		return DeleteCommentResult{}, fmt.Errorf("lock request comment row: %w", err)
	}
	if authorID != actorID {
		return DeleteCommentResult{}, ErrNotCommentAuthor
	}

	ts := now.UTC()
	const softDeleteQuery = `
UPDATE request_comments
SET deleted_at = $1,
    updated_at = $1
WHERE id = $2
  AND request_id = $3
  AND project_id = $4
  AND deleted_at IS NULL`
	if _, err := tx.Exec(ctx, softDeleteQuery, ts, lockedID, requestID, projectID); err != nil {
		return DeleteCommentResult{}, fmt.Errorf("soft-delete request comment: %w", err)
	}

	if err := bumpRequestUpdatedAtTx(ctx, tx, projectID, requestID, ts); err != nil {
		return DeleteCommentResult{}, err
	}

	commentCount, err := countActiveCommentsTx(ctx, tx, projectID, requestID)
	if err != nil {
		return DeleteCommentResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return DeleteCommentResult{}, fmt.Errorf("commit delete comment tx: %w", err)
	}

	return DeleteCommentResult{
		DeletedCommentID: lockedID,
		CommentCount:     commentCount,
		RequestUpdatedAt: ts,
	}, nil
}

// bumpRequestUpdatedAtTx advances requests.updated_at when comments change so
// Kanban column sorting and P4-S1 ?since= reconnect catch-up stay synchronized.
func bumpRequestUpdatedAtTx(ctx context.Context, tx pgx.Tx, projectID, requestID uuid.UUID, ts time.Time) error {
	const query = `
UPDATE requests
SET updated_at = $1
WHERE id = $2
  AND project_id = $3`
	if _, err := tx.Exec(ctx, query, ts, requestID, projectID); err != nil {
		return fmt.Errorf("bump request updated_at: %w", err)
	}
	return nil
}

// countActiveCommentsTx counts non-deleted comments scoped to (projectID, requestID).
func countActiveCommentsTx(ctx context.Context, tx pgx.Tx, projectID, requestID uuid.UUID) (int, error) {
	var count int
	const query = `
SELECT COUNT(*)::int
FROM request_comments
WHERE request_id = $1
  AND project_id = $2
  AND deleted_at IS NULL`
	if err := tx.QueryRow(ctx, query, requestID, projectID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count active comments: %w", err)
	}
	return count, nil
}

// lookupCommentAuthorTx loads the author's read-only Google display metadata
// and effective project role within an active transaction.
func lookupCommentAuthorTx(ctx context.Context, tx pgx.Tx, projectID, authorID uuid.UUID) (string, string, string, error) {
	const query = `
SELECT
    u.full_name,
    u.avatar_url,
    CASE
        WHEN u.global_role = 'owner' THEN 'owner'
        ELSE COALESCE(
            (SELECT pm.role
             FROM project_members pm
             WHERE pm.project_id = $1
               AND pm.user_id = u.id
             ORDER BY (pm.removed_at IS NULL) DESC, pm.created_at DESC
             LIMIT 1),
            u.global_role
        )
    END AS author_role
FROM users u
WHERE u.id = $2`
	var fullName, avatarURL, role string
	if err := tx.QueryRow(ctx, query, projectID, authorID).Scan(&fullName, &avatarURL, &role); err != nil {
		return "", "", "", fmt.Errorf("lookup comment author profile: %w", err)
	}
	return fullName, avatarURL, role, nil
}

// scanRequestCommentRow scans the 11 columns returned by selectRequestCommentsQuery.
func scanRequestCommentRow(scanner requestScanner) (RequestComment, error) {
	var item RequestComment
	if err := scanner.Scan(
		&item.ID,
		&item.RequestID,
		&item.ProjectID,
		&item.AuthorID,
		&item.AuthorName,
		&item.AuthorAvatarURL,
		&item.AuthorRole,
		&item.Body,
		&item.DeletedAt,
		&item.CreatedAt,
		&item.UpdatedAt,
	); err != nil {
		return RequestComment{}, err
	}
	return item, nil
}

// scanLockedCommentRow scans the 3 columns returned by lockCommentForUpdateQuery.
func scanLockedCommentRow(scanner requestScanner) (uuid.UUID, uuid.UUID, *time.Time, error) {
	var idVal, authorID uuid.UUID
	var deletedAt *time.Time
	if err := scanner.Scan(&idVal, &authorID, &deletedAt); err != nil {
		return uuid.Nil, uuid.Nil, nil, err
	}
	return idVal, authorID, deletedAt, nil
}
