package requests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/id"
)

// Repository defines the persistence contract for project-scoped client
// requests, isolated by project_id with transactional archived/status guards.
type Repository interface {
	Create(ctx context.Context, projectID, submittedBy uuid.UUID, input CreateRequestInput, now time.Time) (Request, error)
	List(ctx context.Context, projectID uuid.UUID, filter ListRequestsFilter) (ListRequestsResult, error)
	GetByID(ctx context.Context, projectID, requestID uuid.UUID) (Request, error)
	Update(ctx context.Context, projectID, requestID, actorID uuid.UUID, input UpdateRequestInput, now time.Time) (Request, error)
	Withdraw(ctx context.Context, projectID, requestID, actorID uuid.UUID, now time.Time) (Request, error)
	TransitionStatus(ctx context.Context, projectID, requestID, actorID uuid.UUID, input TransitionStatusInput, now time.Time) (TransitionStatusResult, error)
	ListComments(ctx context.Context, projectID, requestID uuid.UUID) ([]RequestComment, error)
	CreateComment(ctx context.Context, projectID, requestID, authorID uuid.UUID, body string, now time.Time) (CreateCommentResult, error)
	SoftDeleteComment(ctx context.Context, projectID, requestID, commentID, actorID uuid.UUID, now time.Time) (DeleteCommentResult, error)
}

// PostgresRepository implements Repository against Neon PostgreSQL using
// parameterized pgxpool queries and UUIDv7 primary keys.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository constructs a PostgreSQL-backed requests repository.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("requests database pool is required")
	}
	return &PostgresRepository{pool: pool}, nil
}

// Create locks the parent project row to verify active status, inserts a new
// UUIDv7 request row in 'submitted' status, and returns the hydrated Request.
func (r *PostgresRepository) Create(ctx context.Context, projectID, submittedBy uuid.UUID, input CreateRequestInput, now time.Time) (Request, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Request{}, fmt.Errorf("begin create request tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return Request{}, err
	}

	reqID, err := id.NewV7()
	if err != nil {
		return Request{}, fmt.Errorf("generate request id: %w", err)
	}

	ts := now.UTC()
	const insertQuery = `
INSERT INTO requests (
    id,
    project_id,
    submitted_by,
    title,
    description,
    request_type,
    reference_url,
    status,
    created_at,
    updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)`

	if _, err := tx.Exec(
		ctx,
		insertQuery,
		reqID,
		projectID,
		submittedBy,
		input.Title,
		input.Description,
		string(input.RequestType),
		input.ReferenceURL,
		string(StatusSubmitted),
		ts,
	); err != nil {
		return Request{}, fmt.Errorf("insert request: %w", err)
	}

	fullName, avatarURL, err := lookupUserProfileTx(ctx, tx, submittedBy)
	if err != nil {
		return Request{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Request{}, fmt.Errorf("commit create request tx: %w", err)
	}

	return Request{
		ID:                   reqID,
		ProjectID:            projectID,
		SubmittedBy:          submittedBy,
		SubmittedByName:      fullName,
		SubmittedByAvatarURL: avatarURL,
		Title:                input.Title,
		Description:          input.Description,
		RequestType:          input.RequestType,
		ReferenceURL:         input.ReferenceURL,
		Status:               StatusSubmitted,
		CommentCount:         0,
		CreatedAt:            ts,
		UpdatedAt:            ts,
	}, nil
}

// List returns all non-withdrawn requests belonging strictly to projectID,
// ordered automatically by updated_at DESC, id DESC, with optional validated
// status, request_type, and incremental updated_at > Since catch-up filters.
// When filter.Since is provided, WithdrawnIDs lists project requests withdrawn
// strictly after Since so reconnecting WebSocket clients can prune them cleanly.
func (r *PostgresRepository) List(ctx context.Context, projectID uuid.UUID, filter ListRequestsFilter) (ListRequestsResult, error) {
	var whereClauses []string
	args := []any{projectID}

	whereClauses = append(whereClauses, "r.project_id = $1", "r.withdrawn_at IS NULL")
	if filter.Status != nil {
		args = append(args, string(*filter.Status))
		whereClauses = append(whereClauses, fmt.Sprintf("r.status = $%d", len(args)))
	}
	if filter.Type != nil {
		args = append(args, string(*filter.Type))
		whereClauses = append(whereClauses, fmt.Sprintf("r.request_type = $%d", len(args)))
	}
	if filter.Since != nil {
		args = append(args, filter.Since.UTC())
		whereClauses = append(whereClauses, fmt.Sprintf("r.updated_at > $%d", len(args)))
	}

	query := `
SELECT
    r.id,
    r.project_id,
    r.submitted_by,
    u.full_name,
    u.avatar_url,
    r.title,
    r.description,
    r.request_type,
    r.reference_url,
    r.status,
    r.decline_reason,
    r.status_updated_by,
    su.full_name,
    r.status_updated_at,
    r.withdrawn_at,
    (
        SELECT COUNT(*)::int
        FROM request_comments c
        WHERE c.request_id = r.id
          AND c.project_id = r.project_id
          AND c.deleted_at IS NULL
    ) AS comment_count,
    r.created_at,
    r.updated_at
FROM requests r
JOIN users u ON u.id = r.submitted_by
LEFT JOIN users su ON su.id = r.status_updated_by
WHERE ` + strings.Join(whereClauses, " AND ") + `
ORDER BY r.updated_at DESC, r.id DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return ListRequestsResult{}, fmt.Errorf("list project requests: %w", err)
	}
	defer rows.Close()

	items := make([]Request, 0)
	for rows.Next() {
		req, err := scanRequestRow(rows)
		if err != nil {
			return ListRequestsResult{}, fmt.Errorf("scan project request row: %w", err)
		}
		items = append(items, req)
	}
	if err := rows.Err(); err != nil {
		return ListRequestsResult{}, fmt.Errorf("iterate project request rows: %w", err)
	}

	withdrawnIDs := make([]uuid.UUID, 0)
	if filter.Since != nil {
		const withdrawnQuery = `
SELECT id
FROM requests
WHERE project_id = $1
  AND withdrawn_at IS NOT NULL
  AND updated_at > $2
ORDER BY updated_at DESC, id DESC`
		wRows, err := r.pool.Query(ctx, withdrawnQuery, projectID, filter.Since.UTC())
		if err != nil {
			return ListRequestsResult{}, fmt.Errorf("list withdrawn request ids since: %w", err)
		}
		defer wRows.Close()
		for wRows.Next() {
			var wid uuid.UUID
			if err := wRows.Scan(&wid); err != nil {
				return ListRequestsResult{}, fmt.Errorf("scan withdrawn request id: %w", err)
			}
			withdrawnIDs = append(withdrawnIDs, wid)
		}
		if err := wRows.Err(); err != nil {
			return ListRequestsResult{}, fmt.Errorf("iterate withdrawn request ids: %w", err)
		}
	}

	return ListRequestsResult{
		Requests:     items,
		WithdrawnIDs: withdrawnIDs,
	}, nil
}

// GetByID fetches a single non-withdrawn request scoped strictly to projectID.
// Missing, cross-project, or withdrawn requests all return ErrRequestNotFound.
func (r *PostgresRepository) GetByID(ctx context.Context, projectID, requestID uuid.UUID) (Request, error) {
	const query = `
SELECT
    r.id,
    r.project_id,
    r.submitted_by,
    u.full_name,
    u.avatar_url,
    r.title,
    r.description,
    r.request_type,
    r.reference_url,
    r.status,
    r.decline_reason,
    r.status_updated_by,
    su.full_name,
    r.status_updated_at,
    r.withdrawn_at,
    (
        SELECT COUNT(*)::int
        FROM request_comments c
        WHERE c.request_id = r.id
          AND c.project_id = r.project_id
          AND c.deleted_at IS NULL
    ) AS comment_count,
    r.created_at,
    r.updated_at
FROM requests r
JOIN users u ON u.id = r.submitted_by
LEFT JOIN users su ON su.id = r.status_updated_by
WHERE r.id = $1
  AND r.project_id = $2
  AND r.withdrawn_at IS NULL`

	req, err := scanRequestRow(r.pool.QueryRow(ctx, query, requestID, projectID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Request{}, ErrRequestNotFound
		}
		return Request{}, fmt.Errorf("get project request: %w", err)
	}
	return req, nil
}

// Update locks the project and request rows inside a single transaction,
// verifying active project status, non-withdrawn state, submitter ownership,
// and Submitted status before applying partial edits.
func (r *PostgresRepository) Update(ctx context.Context, projectID, requestID, actorID uuid.UUID, input UpdateRequestInput, now time.Time) (Request, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Request{}, fmt.Errorf("begin update request tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return Request{}, err
	}

	req, err := lockRequestForUpdateTx(ctx, tx, projectID, requestID)
	if err != nil {
		return Request{}, err
	}
	if req.WithdrawnAt != nil {
		return Request{}, ErrRequestNotFound
	}
	if req.SubmittedBy != actorID {
		return Request{}, ErrNotSubmitter
	}
	if req.Status != StatusSubmitted {
		return Request{}, ErrRequestNotEditable
	}

	if input.Title != nil {
		req.Title = *input.Title
	}
	if input.Description != nil {
		req.Description = *input.Description
	}
	if input.RequestType != nil {
		req.RequestType = *input.RequestType
	}
	if input.ReferenceURLSet {
		req.ReferenceURL = input.ReferenceURL
	}

	ts := now.UTC()
	const updateQuery = `
UPDATE requests
SET title = $1,
    description = $2,
    request_type = $3,
    reference_url = $4,
    updated_at = $5
WHERE id = $6
  AND project_id = $7`

	if _, err := tx.Exec(
		ctx,
		updateQuery,
		req.Title,
		req.Description,
		string(req.RequestType),
		req.ReferenceURL,
		ts,
		requestID,
		projectID,
	); err != nil {
		return Request{}, fmt.Errorf("update request row: %w", err)
	}
	req.UpdatedAt = ts

	if err := hydrateRequestMetadataTx(ctx, tx, &req); err != nil {
		return Request{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Request{}, fmt.Errorf("commit update request tx: %w", err)
	}
	return req, nil
}

// Withdraw locks the project and request rows inside a single transaction,
// verifying active project status, non-withdrawn state, submitter ownership,
// and Submitted status before stamping withdrawn_at.
func (r *PostgresRepository) Withdraw(ctx context.Context, projectID, requestID, actorID uuid.UUID, now time.Time) (Request, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Request{}, fmt.Errorf("begin withdraw request tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return Request{}, err
	}

	req, err := lockRequestForUpdateTx(ctx, tx, projectID, requestID)
	if err != nil {
		return Request{}, err
	}
	if req.WithdrawnAt != nil {
		return Request{}, ErrRequestNotFound
	}
	if req.SubmittedBy != actorID {
		return Request{}, ErrNotSubmitter
	}
	if req.Status != StatusSubmitted {
		return Request{}, ErrRequestNotWithdrawable
	}

	ts := now.UTC()
	const withdrawQuery = `
UPDATE requests
SET withdrawn_at = $1,
    updated_at = $1
WHERE id = $2
  AND project_id = $3`

	if _, err := tx.Exec(ctx, withdrawQuery, ts, requestID, projectID); err != nil {
		return Request{}, fmt.Errorf("withdraw request row: %w", err)
	}
	req.WithdrawnAt = &ts
	req.UpdatedAt = ts

	if err := hydrateRequestMetadataTx(ctx, tx, &req); err != nil {
		return Request{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Request{}, fmt.Errorf("commit withdraw request tx: %w", err)
	}
	return req, nil
}

// TransitionStatus locks the project and request rows inside a single ACID
// transaction, verifying active project status and non-withdrawn state before
// updating status, decline_reason, status_updated_by, status_updated_at, and
// updated_at. Identical no-op transitions return Changed=false without writing.
func (r *PostgresRepository) TransitionStatus(ctx context.Context, projectID, requestID, actorID uuid.UUID, input TransitionStatusInput, now time.Time) (TransitionStatusResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return TransitionStatusResult{}, fmt.Errorf("begin transition request status tx: %w", err)
	}
	defer rollbackTx(ctx, tx)

	if err := ensureActiveProjectTx(ctx, tx, projectID); err != nil {
		return TransitionStatusResult{}, err
	}

	req, err := lockRequestForUpdateTx(ctx, tx, projectID, requestID)
	if err != nil {
		return TransitionStatusResult{}, err
	}
	if req.WithdrawnAt != nil {
		return TransitionStatusResult{}, ErrRequestNotFound
	}

	previousStatus := req.Status
	if req.Status == input.Status && (input.Status != StatusDeclined || equalStringPtr(req.DeclineReason, input.DeclineReason)) {
		if err := hydrateRequestMetadataTx(ctx, tx, &req); err != nil {
			return TransitionStatusResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return TransitionStatusResult{}, fmt.Errorf("commit noop transition status tx: %w", err)
		}
		return TransitionStatusResult{
			Request:        req,
			PreviousStatus: previousStatus,
			Changed:        false,
		}, nil
	}

	ts := now.UTC()
	const transitionQuery = `
UPDATE requests
SET status = $1,
    decline_reason = $2,
    status_updated_by = $3,
    status_updated_at = $4,
    updated_at = $4
WHERE id = $5
  AND project_id = $6`

	if _, err := tx.Exec(
		ctx,
		transitionQuery,
		string(input.Status),
		input.DeclineReason,
		actorID,
		ts,
		requestID,
		projectID,
	); err != nil {
		return TransitionStatusResult{}, fmt.Errorf("transition request status row: %w", err)
	}

	req.Status = input.Status
	req.DeclineReason = input.DeclineReason
	actorCopy := actorID
	req.StatusUpdatedBy = &actorCopy
	req.StatusUpdatedAt = &ts
	req.UpdatedAt = ts

	if err := hydrateRequestMetadataTx(ctx, tx, &req); err != nil {
		return TransitionStatusResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return TransitionStatusResult{}, fmt.Errorf("commit transition request status tx: %w", err)
	}
	return TransitionStatusResult{
		Request:        req,
		PreviousStatus: previousStatus,
		Changed:        true,
	}, nil
}

// equalStringPtr reports whether two optional string pointers carry equal values.
func equalStringPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// ensureActiveProjectTx locks the target project row and confirms it exists
// and is not archived.
func ensureActiveProjectTx(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	var archivedAt *time.Time
	err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProjectNotFound
		}
		return fmt.Errorf("lock project row: %w", err)
	}
	if archivedAt != nil {
		return ErrProjectArchived
	}
	return nil
}

const lockRequestForUpdateQuery = `
SELECT
    id,
    project_id,
    submitted_by,
    title,
    description,
    request_type,
    reference_url,
    status,
    decline_reason,
    status_updated_by,
    status_updated_at,
    withdrawn_at,
    created_at,
    updated_at
FROM requests
WHERE id = $1
  AND project_id = $2
FOR UPDATE`

// lockRequestForUpdateTx locks a project-scoped request row FOR UPDATE to
// prevent concurrent status transitions or duplicate withdrawals from racing.
func lockRequestForUpdateTx(ctx context.Context, tx pgx.Tx, projectID, requestID uuid.UUID) (Request, error) {
	req, err := scanLockedRequestRow(tx.QueryRow(ctx, lockRequestForUpdateQuery, requestID, projectID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Request{}, ErrRequestNotFound
		}
		return Request{}, fmt.Errorf("lock request row: %w", err)
	}
	return req, nil
}

// scanLockedRequestRow scans the 14 columns returned by lockRequestForUpdateQuery.
func scanLockedRequestRow(scanner requestScanner) (Request, error) {
	var req Request
	var reqType string
	var status string
	if err := scanner.Scan(
		&req.ID,
		&req.ProjectID,
		&req.SubmittedBy,
		&req.Title,
		&req.Description,
		&reqType,
		&req.ReferenceURL,
		&status,
		&req.DeclineReason,
		&req.StatusUpdatedBy,
		&req.StatusUpdatedAt,
		&req.WithdrawnAt,
		&req.CreatedAt,
		&req.UpdatedAt,
	); err != nil {
		return Request{}, err
	}
	req.RequestType = RequestType(reqType)
	req.Status = RequestStatus(status)
	return req, nil
}

// lookupUserProfileTx fetches read-only Google profile display metadata for
// userID within an active transaction.
func lookupUserProfileTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (string, string, error) {
	var fullName, avatarURL string
	if err := tx.QueryRow(ctx, `SELECT full_name, avatar_url FROM users WHERE id = $1`, userID).Scan(&fullName, &avatarURL); err != nil {
		return "", "", fmt.Errorf("lookup submitter profile: %w", err)
	}
	return fullName, avatarURL, nil
}

// hydrateRequestMetadataTx fills submitter display fields, status updater name,
// and the active comment count for a locked Request row inside tx.
func hydrateRequestMetadataTx(ctx context.Context, tx pgx.Tx, req *Request) error {
	fullName, avatarURL, err := lookupUserProfileTx(ctx, tx, req.SubmittedBy)
	if err != nil {
		return err
	}
	req.SubmittedByName = fullName
	req.SubmittedByAvatarURL = avatarURL

	if req.StatusUpdatedBy != nil {
		updaterName, _, err := lookupUserProfileTx(ctx, tx, *req.StatusUpdatedBy)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			req.StatusUpdatedByName = nil
		} else {
			req.StatusUpdatedByName = &updaterName
		}
	} else {
		req.StatusUpdatedByName = nil
	}

	var count int
	const countQuery = `
SELECT COUNT(*)::int
FROM request_comments
WHERE request_id = $1
  AND project_id = $2
  AND deleted_at IS NULL`
	if err := tx.QueryRow(ctx, countQuery, req.ID, req.ProjectID).Scan(&count); err != nil {
		return fmt.Errorf("count active request comments: %w", err)
	}
	req.CommentCount = count
	return nil
}

// requestScanner abstracts pgx.Row and pgx.Rows for shared Request scanning.
type requestScanner interface {
	Scan(dest ...any) error
}

// scanRequestRow scans a full joined Request projection row.
func scanRequestRow(scanner requestScanner) (Request, error) {
	var req Request
	var reqType string
	var status string
	if err := scanner.Scan(
		&req.ID,
		&req.ProjectID,
		&req.SubmittedBy,
		&req.SubmittedByName,
		&req.SubmittedByAvatarURL,
		&req.Title,
		&req.Description,
		&reqType,
		&req.ReferenceURL,
		&status,
		&req.DeclineReason,
		&req.StatusUpdatedBy,
		&req.StatusUpdatedByName,
		&req.StatusUpdatedAt,
		&req.WithdrawnAt,
		&req.CommentCount,
		&req.CreatedAt,
		&req.UpdatedAt,
	); err != nil {
		return Request{}, err
	}
	req.RequestType = RequestType(reqType)
	req.Status = RequestStatus(status)
	return req, nil
}

// rollbackTx safely rolls back an uncommitted transaction.
func rollbackTx(ctx context.Context, tx pgx.Tx) {
	if tx != nil {
		_ = tx.Rollback(ctx)
	}
}
