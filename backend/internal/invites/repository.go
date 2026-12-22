package invites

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

// Repository defines the persistence contract for shareable project invite
// links and approval-gated client access requests.
type Repository interface {
	GetActiveInvite(ctx context.Context, projectID uuid.UUID) (*ProjectInvite, error)
	CreateInvite(ctx context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (ProjectInvite, error)
	RotateInvite(ctx context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (ProjectInvite, bool, error)
	RevokeInvite(ctx context.Context, projectID uuid.UUID, now time.Time) (uuid.UUID, error)
	GetInvitePreview(ctx context.Context, token string, viewerUserID *uuid.UUID, viewerRole *auth.GlobalRole) (InvitePreview, error)
	LookupActiveInviteByToken(ctx context.Context, token string) (ActiveInviteLookup, error)
	CreateAccessRequest(ctx context.Context, token string, userID uuid.UUID, globalRole auth.GlobalRole, now time.Time) (AccessRequest, error)
	ListProjectAccessRequests(ctx context.Context, projectID uuid.UUID, statusFilter *AccessRequestStatus) ([]AccessRequest, error)
	ListPendingAccessRequestsForUser(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]AccessRequest, error)
	ApproveAccessRequest(ctx context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (AccessRequest, error)
	DeclineAccessRequest(ctx context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (AccessRequest, error)
}

// PostgresRepository implements Repository over Neon PostgreSQL using
// parameterized pgxpool queries and ACID transactions.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository constructs a PostgresRepository backed by pool.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("invites repository requires a non-nil pgxpool")
	}
	return &PostgresRepository{pool: pool}, nil
}

// GetActiveInvite returns the single active (non-revoked) invite for projectID,
// or nil when none exists.
func (r *PostgresRepository) GetActiveInvite(ctx context.Context, projectID uuid.UUID) (*ProjectInvite, error) {
	const query = `
		SELECT id, project_id, token, created_by, revoked_at, created_at
		FROM project_invites
		WHERE project_id = $1 AND revoked_at IS NULL
	`
	var inv ProjectInvite
	err := r.pool.QueryRow(ctx, query, projectID).Scan(
		&inv.ID,
		&inv.ProjectID,
		&inv.Token,
		&inv.CreatedBy,
		&inv.RevokedAt,
		&inv.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get active project invite: %w", err)
	}
	return &inv, nil
}

// CreateInvite generates the initial active invite for an active project.
// Returns ErrInviteAlreadyExists if an active invite already exists.
func (r *PostgresRepository) CreateInvite(ctx context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (ProjectInvite, error) {
	inviteID, err := id.NewV7()
	if err != nil {
		return ProjectInvite{}, fmt.Errorf("generate invite uuid: %w", err)
	}
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ProjectInvite{}, fmt.Errorf("begin create invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectInvite{}, ErrProjectNotFound
		}
		return ProjectInvite{}, fmt.Errorf("lock project for invite create: %w", err)
	}
	if archivedAt != nil {
		return ProjectInvite{}, ErrProjectArchived
	}

	var existing uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM project_invites WHERE project_id = $1 AND revoked_at IS NULL`, projectID).Scan(&existing)
	if err == nil {
		return ProjectInvite{}, ErrInviteAlreadyExists
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return ProjectInvite{}, fmt.Errorf("check existing invite: %w", err)
	}

	var inv ProjectInvite
	const insertSQL = `
		INSERT INTO project_invites (id, project_id, token, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, project_id, token, created_by, revoked_at, created_at
	`
	if err := tx.QueryRow(ctx, insertSQL, inviteID, projectID, token, ownerID, ts).Scan(
		&inv.ID,
		&inv.ProjectID,
		&inv.Token,
		&inv.CreatedBy,
		&inv.RevokedAt,
		&inv.CreatedAt,
	); err != nil {
		return ProjectInvite{}, fmt.Errorf("insert project invite: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ProjectInvite{}, fmt.Errorf("commit create invite tx: %w", err)
	}
	return inv, nil
}

// RotateInvite atomically revokes any active invite for projectID and inserts
// a fresh 256-bit invite inside one transaction. Returns rotated=true when an
// existing active invite was replaced.
func (r *PostgresRepository) RotateInvite(ctx context.Context, projectID, ownerID uuid.UUID, token string, now time.Time) (ProjectInvite, bool, error) {
	inviteID, err := id.NewV7()
	if err != nil {
		return ProjectInvite{}, false, fmt.Errorf("generate invite uuid: %w", err)
	}
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ProjectInvite{}, false, fmt.Errorf("begin rotate invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectInvite{}, false, ErrProjectNotFound
		}
		return ProjectInvite{}, false, fmt.Errorf("lock project for invite rotate: %w", err)
	}
	if archivedAt != nil {
		return ProjectInvite{}, false, ErrProjectArchived
	}

	revokeCmd, err := tx.Exec(ctx, `UPDATE project_invites SET revoked_at = $2 WHERE project_id = $1 AND revoked_at IS NULL`, projectID, ts)
	if err != nil {
		return ProjectInvite{}, false, fmt.Errorf("revoke previous invite: %w", err)
	}
	rotated := revokeCmd.RowsAffected() > 0

	var inv ProjectInvite
	const insertSQL = `
		INSERT INTO project_invites (id, project_id, token, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, project_id, token, created_by, revoked_at, created_at
	`
	if err := tx.QueryRow(ctx, insertSQL, inviteID, projectID, token, ownerID, ts).Scan(
		&inv.ID,
		&inv.ProjectID,
		&inv.Token,
		&inv.CreatedBy,
		&inv.RevokedAt,
		&inv.CreatedAt,
	); err != nil {
		return ProjectInvite{}, false, fmt.Errorf("insert rotated project invite: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ProjectInvite{}, false, fmt.Errorf("commit rotate invite tx: %w", err)
	}
	return inv, rotated, nil
}

// RevokeInvite stamps revoked_at on the active invite for an active project.
func (r *PostgresRepository) RevokeInvite(ctx context.Context, projectID uuid.UUID, now time.Time) (uuid.UUID, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("begin revoke invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrProjectNotFound
		}
		return uuid.Nil, fmt.Errorf("lock project for invite revoke: %w", err)
	}
	if archivedAt != nil {
		return uuid.Nil, ErrProjectArchived
	}

	var revokedID uuid.UUID
	if err := tx.QueryRow(ctx, `
		UPDATE project_invites
		SET revoked_at = $2
		WHERE project_id = $1 AND revoked_at IS NULL
		RETURNING id
	`, projectID, ts).Scan(&revokedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrInviteNotFound
		}
		return uuid.Nil, fmt.Errorf("revoke active invite: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("commit revoke invite tx: %w", err)
	}
	return revokedID, nil
}

// GetInvitePreview resolves minimal public preview data for token and computes
// the caller's exact viewer_state when authenticated.
func (r *PostgresRepository) GetInvitePreview(ctx context.Context, token string, viewerUserID *uuid.UUID, viewerRole *auth.GlobalRole) (InvitePreview, error) {
	const lookupSQL = `
		SELECT p.id, p.name, p.archived_at
		FROM project_invites pi
		INNER JOIN projects p ON p.id = pi.project_id
		WHERE pi.token = $1 AND pi.revoked_at IS NULL
	`
	var (
		projectID   uuid.UUID
		projectName string
		archivedAt  *time.Time
	)
	if err := r.pool.QueryRow(ctx, lookupSQL, token).Scan(&projectID, &projectName, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return InvitePreview{}, ErrInviteNotFound
		}
		return InvitePreview{}, fmt.Errorf("lookup invite preview: %w", err)
	}

	isArchived := archivedAt != nil
	if viewerUserID == nil || viewerRole == nil {
		state := ViewerStateUnauthenticated
		if isArchived {
			state = ViewerStateProjectArchived
		}
		return InvitePreview{
			ProjectName:     projectName,
			ProjectArchived: isArchived,
			ViewerState:     state,
		}, nil
	}

	// Owner or active project member immediately resolves to member state.
	if *viewerRole == auth.RoleOwner {
		pid := projectID
		return InvitePreview{
			ProjectName:     projectName,
			ProjectArchived: isArchived,
			ViewerState:     ViewerStateMember,
			ProjectID:       &pid,
		}, nil
	}

	var memberCheck int
	err := r.pool.QueryRow(ctx, `
		SELECT 1
		FROM project_members
		WHERE project_id = $1 AND user_id = $2 AND removed_at IS NULL
	`, projectID, *viewerUserID).Scan(&memberCheck)
	if err == nil {
		pid := projectID
		return InvitePreview{
			ProjectName:     projectName,
			ProjectArchived: isArchived,
			ViewerState:     ViewerStateMember,
			ProjectID:       &pid,
		}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return InvitePreview{}, fmt.Errorf("check invite viewer membership: %w", err)
	}

	if isArchived {
		return InvitePreview{
			ProjectName:     projectName,
			ProjectArchived: true,
			ViewerState:     ViewerStateProjectArchived,
		}, nil
	}

	// Inspect the viewer's most relevant access request for this project.
	var latestStatus string
	err = r.pool.QueryRow(ctx, `
		SELECT status
		FROM project_access_requests
		WHERE project_id = $1 AND user_id = $2
		ORDER BY (status = 'pending') DESC, created_at DESC, id DESC
		LIMIT 1
	`, projectID, *viewerUserID).Scan(&latestStatus)
	if err == nil {
		switch AccessRequestStatus(latestStatus) {
		case StatusPending:
			return InvitePreview{
				ProjectName:     projectName,
				ProjectArchived: false,
				ViewerState:     ViewerStatePending,
			}, nil
		case StatusDeclined:
			return InvitePreview{
				ProjectName:     projectName,
				ProjectArchived: false,
				ViewerState:     ViewerStateDeclined,
			}, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return InvitePreview{}, fmt.Errorf("check invite viewer access request: %w", err)
	}

	return InvitePreview{
		ProjectName:     projectName,
		ProjectArchived: false,
		ViewerState:     ViewerStateEligible,
	}, nil
}

// LookupActiveInviteByToken resolves an active invite and its project state
// prior to running external Cloudflare Turnstile verification.
func (r *PostgresRepository) LookupActiveInviteByToken(ctx context.Context, token string) (ActiveInviteLookup, error) {
	const query = `
		SELECT pi.id, p.id, p.name, p.archived_at
		FROM project_invites pi
		INNER JOIN projects p ON p.id = pi.project_id
		WHERE pi.token = $1 AND pi.revoked_at IS NULL
	`
	var (
		out        ActiveInviteLookup
		archivedAt *time.Time
	)
	if err := r.pool.QueryRow(ctx, query, token).Scan(&out.InviteID, &out.ProjectID, &out.ProjectName, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ActiveInviteLookup{}, ErrInviteNotFound
		}
		return ActiveInviteLookup{}, fmt.Errorf("lookup active invite by token: %w", err)
	}
	out.ProjectArchived = archivedAt != nil
	return out, nil
}

// CreateAccessRequest atomically inserts a new pending client access request
// after confirming the invite is still active, the project is not archived,
// and the caller is neither an active member nor already pending.
func (r *PostgresRepository) CreateAccessRequest(ctx context.Context, token string, userID uuid.UUID, globalRole auth.GlobalRole, now time.Time) (AccessRequest, error) {
	reqID, err := id.NewV7()
	if err != nil {
		return AccessRequest{}, fmt.Errorf("generate access request uuid: %w", err)
	}
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return AccessRequest{}, fmt.Errorf("begin create access request tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		inviteID  uuid.UUID
		projectID uuid.UUID
	)
	if err := tx.QueryRow(ctx, `
		SELECT id, project_id
		FROM project_invites
		WHERE token = $1 AND revoked_at IS NULL
	`, token).Scan(&inviteID, &projectID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccessRequest{}, ErrInviteNotFound
		}
		return AccessRequest{}, fmt.Errorf("lookup invite for request: %w", err)
	}

	var (
		projectName string
		archivedAt  *time.Time
	)
	if err := tx.QueryRow(ctx, `SELECT name, archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&projectName, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccessRequest{}, ErrInviteNotFound
		}
		return AccessRequest{}, fmt.Errorf("lock project for access request: %w", err)
	}
	if archivedAt != nil {
		return AccessRequest{}, ErrProjectArchived
	}

	// Re-check invite under lock in case rotation/revocation raced concurrently.
	var stillActive int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM project_invites WHERE id = $1 AND revoked_at IS NULL FOR UPDATE`, inviteID).Scan(&stillActive); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccessRequest{}, ErrInviteNotFound
		}
		return AccessRequest{}, fmt.Errorf("recheck invite active: %w", err)
	}

	if globalRole == auth.RoleOwner {
		return AccessRequest{}, ErrAlreadyMember
	}
	var memberCheck int
	err = tx.QueryRow(ctx, `SELECT 1 FROM project_members WHERE project_id = $1 AND user_id = $2 AND removed_at IS NULL`, projectID, userID).Scan(&memberCheck)
	if err == nil {
		return AccessRequest{}, ErrAlreadyMember
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return AccessRequest{}, fmt.Errorf("check existing membership: %w", err)
	}

	var pendingCheck int
	err = tx.QueryRow(ctx, `SELECT 1 FROM project_access_requests WHERE project_id = $1 AND user_id = $2 AND status = 'pending'`, projectID, userID).Scan(&pendingCheck)
	if err == nil {
		return AccessRequest{}, ErrRequestAlreadyPending
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return AccessRequest{}, fmt.Errorf("check pending access request: %w", err)
	}

	const insertSQL = `
		INSERT INTO project_access_requests (id, project_id, user_id, invite_id, status, created_at)
		VALUES ($1, $2, $3, $4, 'pending', $5)
	`
	if _, err := tx.Exec(ctx, insertSQL, reqID, projectID, userID, inviteID, ts); err != nil {
		return AccessRequest{}, fmt.Errorf("insert access request: %w", err)
	}

	var (
		email     string
		fullName  string
		avatarURL string
	)
	if err := tx.QueryRow(ctx, `SELECT email, full_name, avatar_url FROM users WHERE id = $1`, userID).Scan(&email, &fullName, &avatarURL); err != nil {
		return AccessRequest{}, fmt.Errorf("load requester profile: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return AccessRequest{}, fmt.Errorf("commit create access request tx: %w", err)
	}

	invPtr := inviteID
	return AccessRequest{
		ID:          reqID,
		ProjectID:   projectID,
		ProjectName: projectName,
		UserID:      userID,
		Email:       email,
		FullName:    fullName,
		AvatarURL:   avatarURL,
		InviteID:    &invPtr,
		Status:      StatusPending,
		CreatedAt:   ts,
	}, nil
}

// ListProjectAccessRequests lists access requests for projectID optionally
// filtered by status (nil means all statuses), ordered newest first.
func (r *PostgresRepository) ListProjectAccessRequests(ctx context.Context, projectID uuid.UUID, statusFilter *AccessRequestStatus) ([]AccessRequest, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if statusFilter != nil {
		const query = `
			SELECT
				ar.id, ar.project_id, p.name, ar.user_id,
				u.email, u.full_name, u.avatar_url,
				ar.invite_id, ar.status, ar.reviewed_by, ar.reviewed_at, ar.created_at
			FROM project_access_requests ar
			INNER JOIN projects p ON p.id = ar.project_id
			INNER JOIN users u ON u.id = ar.user_id
			WHERE ar.project_id = $1 AND ar.status = $2
			ORDER BY ar.created_at DESC, ar.id DESC
			LIMIT $3
		`
		rows, err = r.pool.Query(ctx, query, projectID, string(*statusFilter), MaxAccessRequestsListLimit)
	} else {
		const query = `
			SELECT
				ar.id, ar.project_id, p.name, ar.user_id,
				u.email, u.full_name, u.avatar_url,
				ar.invite_id, ar.status, ar.reviewed_by, ar.reviewed_at, ar.created_at
			FROM project_access_requests ar
			INNER JOIN projects p ON p.id = ar.project_id
			INNER JOIN users u ON u.id = ar.user_id
			WHERE ar.project_id = $1
			ORDER BY ar.created_at DESC, ar.id DESC
			LIMIT $2
		`
		rows, err = r.pool.Query(ctx, query, projectID, MaxAccessRequestsListLimit)
	}
	if err != nil {
		return nil, fmt.Errorf("list project access requests: %w", err)
	}
	defer rows.Close()
	return scanAccessRequests(rows)
}

// ListPendingAccessRequestsForUser lists pending access requests across all
// projects managed by userID: all projects for Owner, assigned developer
// projects for Developer, and an empty slice for Clients.
func (r *PostgresRepository) ListPendingAccessRequestsForUser(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]AccessRequest, error) {
	if globalRole == auth.RoleClient {
		return []AccessRequest{}, nil
	}

	var (
		rows pgx.Rows
		err  error
	)
	if globalRole == auth.RoleOwner {
		const ownerQuery = `
			SELECT
				ar.id, ar.project_id, p.name, ar.user_id,
				u.email, u.full_name, u.avatar_url,
				ar.invite_id, ar.status, ar.reviewed_by, ar.reviewed_at, ar.created_at
			FROM project_access_requests ar
			INNER JOIN projects p ON p.id = ar.project_id
			INNER JOIN users u ON u.id = ar.user_id
			WHERE ar.status = 'pending' AND p.archived_at IS NULL
			ORDER BY ar.created_at DESC, ar.id DESC
			LIMIT $1
		`
		rows, err = r.pool.Query(ctx, ownerQuery, MaxAccessRequestsListLimit)
	} else {
		const devQuery = `
			SELECT
				ar.id, ar.project_id, p.name, ar.user_id,
				u.email, u.full_name, u.avatar_url,
				ar.invite_id, ar.status, ar.reviewed_by, ar.reviewed_at, ar.created_at
			FROM project_access_requests ar
			INNER JOIN projects p ON p.id = ar.project_id
			INNER JOIN project_members pm
				ON pm.project_id = ar.project_id
				AND pm.user_id = $1
				AND pm.role IN ('owner', 'developer')
				AND pm.removed_at IS NULL
			INNER JOIN users u ON u.id = ar.user_id
			WHERE ar.status = 'pending' AND p.archived_at IS NULL
			ORDER BY ar.created_at DESC, ar.id DESC
			LIMIT $2
		`
		rows, err = r.pool.Query(ctx, devQuery, userID, MaxAccessRequestsListLimit)
	}
	if err != nil {
		return nil, fmt.Errorf("list pending access requests for user: %w", err)
	}
	defer rows.Close()
	return scanAccessRequests(rows)
}

// ApproveAccessRequest atomically approves a pending request scoped strictly
// to projectID and creates an active client row in project_members.
func (r *PostgresRepository) ApproveAccessRequest(ctx context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (AccessRequest, error) {
	return r.reviewAccessRequest(ctx, projectID, requestID, reviewerID, StatusApproved, now)
}

// DeclineAccessRequest atomically declines a pending request scoped strictly
// to projectID without creating any project_members row.
func (r *PostgresRepository) DeclineAccessRequest(ctx context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (AccessRequest, error) {
	return r.reviewAccessRequest(ctx, projectID, requestID, reviewerID, StatusDeclined, now)
}

func (r *PostgresRepository) reviewAccessRequest(
	ctx context.Context,
	projectID, requestID, reviewerID uuid.UUID,
	decision AccessRequestStatus,
	now time.Time,
) (AccessRequest, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return AccessRequest{}, fmt.Errorf("begin review access request tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		projectName string
		archivedAt  *time.Time
	)
	if err := tx.QueryRow(ctx, `SELECT name, archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&projectName, &archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccessRequest{}, ErrProjectNotFound
		}
		return AccessRequest{}, fmt.Errorf("lock project for access review: %w", err)
	}
	if archivedAt != nil {
		return AccessRequest{}, ErrProjectArchived
	}

	var (
		req       AccessRequest
		statusStr string
	)
	const loadSQL = `
		SELECT
			ar.id, ar.project_id, ar.user_id, ar.invite_id, ar.status,
			ar.reviewed_by, ar.reviewed_at, ar.created_at,
			u.email, u.full_name, u.avatar_url
		FROM project_access_requests ar
		INNER JOIN users u ON u.id = ar.user_id
		WHERE ar.id = $1 AND ar.project_id = $2
		FOR UPDATE OF ar
	`
	if err := tx.QueryRow(ctx, loadSQL, requestID, projectID).Scan(
		&req.ID,
		&req.ProjectID,
		&req.UserID,
		&req.InviteID,
		&statusStr,
		&req.ReviewedBy,
		&req.ReviewedAt,
		&req.CreatedAt,
		&req.Email,
		&req.FullName,
		&req.AvatarURL,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AccessRequest{}, ErrAccessRequestNotFound
		}
		return AccessRequest{}, fmt.Errorf("lock access request: %w", err)
	}

	if AccessRequestStatus(statusStr) != StatusPending {
		return AccessRequest{}, ErrRequestAlreadyReviewed
	}

	if _, err := tx.Exec(ctx, `
		UPDATE project_access_requests
		SET status = $2, reviewed_by = $3, reviewed_at = $4
		WHERE id = $1
	`, requestID, string(decision), reviewerID, ts); err != nil {
		return AccessRequest{}, fmt.Errorf("update access request status: %w", err)
	}

	if decision == StatusApproved {
		var memberCheck int
		err := tx.QueryRow(ctx, `
			SELECT 1
			FROM project_members
			WHERE project_id = $1 AND user_id = $2 AND removed_at IS NULL
		`, projectID, req.UserID).Scan(&memberCheck)
		if errors.Is(err, pgx.ErrNoRows) {
			memberID, err := id.NewV7()
			if err != nil {
				return AccessRequest{}, fmt.Errorf("generate client member uuid: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO project_members (id, project_id, user_id, role, added_by, created_at)
				VALUES ($1, $2, $3, 'client', $4, $5)
			`, memberID, projectID, req.UserID, reviewerID, ts); err != nil {
				return AccessRequest{}, fmt.Errorf("insert approved client member: %w", err)
			}
		} else if err != nil {
			return AccessRequest{}, fmt.Errorf("check active membership on approve: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return AccessRequest{}, fmt.Errorf("commit review access request tx: %w", err)
	}

	revID := reviewerID
	revTime := ts
	req.ProjectName = projectName
	req.Status = decision
	req.ReviewedBy = &revID
	req.ReviewedAt = &revTime
	return req, nil
}

func scanAccessRequests(rows pgx.Rows) ([]AccessRequest, error) {
	list := make([]AccessRequest, 0)
	for rows.Next() {
		var (
			ar        AccessRequest
			statusStr string
		)
		if err := rows.Scan(
			&ar.ID,
			&ar.ProjectID,
			&ar.ProjectName,
			&ar.UserID,
			&ar.Email,
			&ar.FullName,
			&ar.AvatarURL,
			&ar.InviteID,
			&statusStr,
			&ar.ReviewedBy,
			&ar.ReviewedAt,
			&ar.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan access request row: %w", err)
		}
		ar.Status = AccessRequestStatus(statusStr)
		list = append(list, ar)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate access request rows: %w", err)
	}
	return list, nil
}
