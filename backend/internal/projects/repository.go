package projects

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/id"
)

// Repository defines the persistence contract for Reqora's multi-project
// workspaces, active project memberships, and Owner user role management.
type Repository interface {
	ResolveProjectAccess(ctx context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (Project, error)
	ListProjectsForUser(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]Project, error)
	CreateProject(ctx context.Context, ownerID uuid.UUID, name, description string, now time.Time) (Project, error)
	UpdateProject(ctx context.Context, projectID uuid.UUID, name, description string, now time.Time) (Project, error)
	ArchiveProject(ctx context.Context, projectID uuid.UUID, now time.Time) (Project, error)
	UnarchiveProject(ctx context.Context, projectID uuid.UUID, now time.Time) (Project, error)
	DeleteArchivedProject(ctx context.Context, projectID uuid.UUID, confirmName string) (Project, error)
	ListProjectMembers(ctx context.Context, projectID uuid.UUID) ([]ProjectMember, error)
	AssignDeveloper(ctx context.Context, projectID, targetUserID, ownerID uuid.UUID, now time.Time) (ProjectMember, error)
	RemoveMember(ctx context.Context, projectID, targetUserID uuid.UUID, now time.Time) (auth.GlobalRole, error)
	ListPlatformUsers(ctx context.Context, roleFilter *auth.GlobalRole, searchQuery string) ([]PlatformUser, error)
	UpdateUserGlobalRole(ctx context.Context, targetUserID uuid.UUID, newRole auth.GlobalRole, now time.Time) (UpdateGlobalRoleResult, error)
}

// PostgresRepository implements Repository over Neon PostgreSQL using
// strictly parameterized pgxpool queries and ACID transactions.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository constructs a PostgresRepository backed by pool.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("projects repository requires a non-nil pgxpool")
	}
	return &PostgresRepository{pool: pool}, nil
}

// ResolveProjectAccess loads projectID and verifies that the caller is either
// the platform Owner or an active project member (removed_at IS NULL).
// Returns ErrProjectNotFound both when the project does not exist and when the
// caller is not authorized to view it, preventing UUID enumeration.
func (r *PostgresRepository) ResolveProjectAccess(ctx context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (Project, error) {
	const query = `
		SELECT
			p.id,
			p.name,
			p.description,
			p.created_by,
			p.archived_at,
			p.created_at,
			p.updated_at,
			pm.role,
			(SELECT COUNT(*) FROM project_members m WHERE m.project_id = p.id AND m.removed_at IS NULL) AS member_count
		FROM projects p
		LEFT JOIN project_members pm
			ON pm.project_id = p.id
			AND pm.user_id = $2
			AND pm.removed_at IS NULL
		WHERE p.id = $1
	`

	var (
		proj       Project
		memberRole *string
	)
	err := r.pool.QueryRow(ctx, query, projectID, userID).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
		&memberRole,
		&proj.MemberCount,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, ErrProjectNotFound
		}
		return Project{}, fmt.Errorf("resolve project access: %w", err)
	}

	if globalRole == auth.RoleOwner {
		proj.MyRole = auth.RoleOwner
		return proj, nil
	}
	if memberRole == nil {
		return Project{}, ErrProjectNotFound
	}
	proj.MyRole = auth.GlobalRole(*memberRole)
	return proj, nil
}

// ListProjectsForUser lists all projects for Owners, or only active-membership
// projects for Developers and Clients, ordered active-first then updated_at DESC.
func (r *PostgresRepository) ListProjectsForUser(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]Project, error) {
	var (
		rows pgx.Rows
		err  error
	)

	if globalRole == auth.RoleOwner {
		const ownerQuery = `
			SELECT
				p.id,
				p.name,
				p.description,
				p.created_by,
				p.archived_at,
				p.created_at,
				p.updated_at,
				'owner'::text AS my_role,
				(SELECT COUNT(*) FROM project_members m WHERE m.project_id = p.id AND m.removed_at IS NULL) AS member_count
			FROM projects p
			ORDER BY (p.archived_at IS NOT NULL) ASC, p.updated_at DESC, p.id DESC
		`
		rows, err = r.pool.Query(ctx, ownerQuery)
	} else {
		const memberQuery = `
			SELECT
				p.id,
				p.name,
				p.description,
				p.created_by,
				p.archived_at,
				p.created_at,
				p.updated_at,
				pm.role AS my_role,
				(SELECT COUNT(*) FROM project_members m WHERE m.project_id = p.id AND m.removed_at IS NULL) AS member_count
			FROM projects p
			INNER JOIN project_members pm
				ON pm.project_id = p.id
				AND pm.user_id = $1
				AND pm.removed_at IS NULL
			ORDER BY (p.archived_at IS NOT NULL) ASC, p.updated_at DESC, p.id DESC
		`
		rows, err = r.pool.Query(ctx, memberQuery, userID)
	}
	if err != nil {
		return nil, fmt.Errorf("list projects for user: %w", err)
	}
	defer rows.Close()

	projects := make([]Project, 0)
	for rows.Next() {
		var (
			proj   Project
			myRole string
		)
		if err := rows.Scan(
			&proj.ID,
			&proj.Name,
			&proj.Description,
			&proj.CreatedBy,
			&proj.ArchivedAt,
			&proj.CreatedAt,
			&proj.UpdatedAt,
			&myRole,
			&proj.MemberCount,
		); err != nil {
			return nil, fmt.Errorf("scan project row: %w", err)
		}
		proj.MyRole = auth.GlobalRole(myRole)
		projects = append(projects, proj)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate projects rows: %w", err)
	}
	return projects, nil
}

// CreateProject atomically inserts a new UUIDv7 project and adds the creating
// Owner as an active 'owner' member in project_members.
func (r *PostgresRepository) CreateProject(ctx context.Context, ownerID uuid.UUID, name, description string, now time.Time) (Project, error) {
	projectID, err := id.NewV7()
	if err != nil {
		return Project{}, fmt.Errorf("generate project uuid: %w", err)
	}
	memberID, err := id.NewV7()
	if err != nil {
		return Project{}, fmt.Errorf("generate owner member uuid: %w", err)
	}
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("begin create project tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var proj Project
	const insertProject = `
		INSERT INTO projects (id, name, description, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		RETURNING id, name, description, created_by, archived_at, created_at, updated_at
	`
	if err := tx.QueryRow(ctx, insertProject, projectID, name, description, ownerID, ts).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
	); err != nil {
		return Project{}, fmt.Errorf("insert project: %w", err)
	}

	const insertOwnerMember = `
		INSERT INTO project_members (id, project_id, user_id, role, added_by, created_at)
		VALUES ($1, $2, $3, 'owner', $3, $4)
	`
	if _, err := tx.Exec(ctx, insertOwnerMember, memberID, projectID, ownerID, ts); err != nil {
		return Project{}, fmt.Errorf("insert owner project member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("commit create project tx: %w", err)
	}

	proj.MyRole = auth.RoleOwner
	proj.MemberCount = 1
	return proj, nil
}

// UpdateProject updates name and description on an active project inside a
// transaction guarding against concurrent archive transitions.
func (r *PostgresRepository) UpdateProject(ctx context.Context, projectID uuid.UUID, name, description string, now time.Time) (Project, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("begin update project tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, ErrProjectNotFound
		}
		return Project{}, fmt.Errorf("lock project for update: %w", err)
	}
	if archivedAt != nil {
		return Project{}, ErrProjectArchived
	}

	var proj Project
	const updateSQL = `
		UPDATE projects
		SET name = $2, description = $3, updated_at = $4
		WHERE id = $1 AND archived_at IS NULL
		RETURNING id, name, description, created_by, archived_at, created_at, updated_at,
			(SELECT COUNT(*) FROM project_members m WHERE m.project_id = projects.id AND m.removed_at IS NULL) AS member_count
	`
	if err := tx.QueryRow(ctx, updateSQL, projectID, name, description, ts).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
		&proj.MemberCount,
	); err != nil {
		return Project{}, fmt.Errorf("update project row: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("commit update project tx: %w", err)
	}

	proj.MyRole = auth.RoleOwner
	return proj, nil
}

// ArchiveProject transitions an active project into read-only archived mode.
func (r *PostgresRepository) ArchiveProject(ctx context.Context, projectID uuid.UUID, now time.Time) (Project, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("begin archive project tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, ErrProjectNotFound
		}
		return Project{}, fmt.Errorf("lock project for archive: %w", err)
	}
	if archivedAt != nil {
		return Project{}, ErrProjectAlreadyArchived
	}

	var proj Project
	const archiveSQL = `
		UPDATE projects
		SET archived_at = $2, updated_at = $2
		WHERE id = $1 AND archived_at IS NULL
		RETURNING id, name, description, created_by, archived_at, created_at, updated_at,
			(SELECT COUNT(*) FROM project_members m WHERE m.project_id = projects.id AND m.removed_at IS NULL) AS member_count
	`
	if err := tx.QueryRow(ctx, archiveSQL, projectID, ts).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
		&proj.MemberCount,
	); err != nil {
		return Project{}, fmt.Errorf("archive project row: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("commit archive project tx: %w", err)
	}

	proj.MyRole = auth.RoleOwner
	return proj, nil
}

// UnarchiveProject restores an archived project back to active status.
func (r *PostgresRepository) UnarchiveProject(ctx context.Context, projectID uuid.UUID, now time.Time) (Project, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("begin unarchive project tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, ErrProjectNotFound
		}
		return Project{}, fmt.Errorf("lock project for unarchive: %w", err)
	}
	if archivedAt == nil {
		return Project{}, ErrProjectNotArchived
	}

	var proj Project
	const unarchiveSQL = `
		UPDATE projects
		SET archived_at = NULL, updated_at = $2
		WHERE id = $1 AND archived_at IS NOT NULL
		RETURNING id, name, description, created_by, archived_at, created_at, updated_at,
			(SELECT COUNT(*) FROM project_members m WHERE m.project_id = projects.id AND m.removed_at IS NULL) AS member_count
	`
	if err := tx.QueryRow(ctx, unarchiveSQL, projectID, ts).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
		&proj.MemberCount,
	); err != nil {
		return Project{}, fmt.Errorf("unarchive project row: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("commit unarchive project tx: %w", err)
	}

	proj.MyRole = auth.RoleOwner
	return proj, nil
}

// DeleteArchivedProject permanently removes an already-archived project after
// verifying archived_at IS NOT NULL and exact confirmName match inside a row
// lock. Child project rows cascade cleanly while audit_logs preserve history
// via ON DELETE SET NULL.
func (r *PostgresRepository) DeleteArchivedProject(ctx context.Context, projectID uuid.UUID, confirmName string) (Project, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("begin delete project tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var proj Project
	const lockSQL = `
		SELECT id, name, description, created_by, archived_at, created_at, updated_at
		FROM projects
		WHERE id = $1
		FOR UPDATE
	`
	if err := tx.QueryRow(ctx, lockSQL, projectID).Scan(
		&proj.ID,
		&proj.Name,
		&proj.Description,
		&proj.CreatedBy,
		&proj.ArchivedAt,
		&proj.CreatedAt,
		&proj.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, ErrProjectNotFound
		}
		return Project{}, fmt.Errorf("lock project for delete: %w", err)
	}
	if proj.ArchivedAt == nil {
		return Project{}, ErrProjectMustBeArchived
	}
	if strings.TrimSpace(confirmName) != proj.Name {
		return Project{}, ErrConfirmationMismatch
	}

	cmd, err := tx.Exec(ctx, `DELETE FROM projects WHERE id = $1 AND archived_at IS NOT NULL`, projectID)
	if err != nil {
		return Project{}, fmt.Errorf("delete archived project: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		return Project{}, ErrProjectMustBeArchived
	}

	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("commit delete project tx: %w", err)
	}
	return proj, nil
}

// ListProjectMembers returns all active members (removed_at IS NULL) for
// projectID ordered by role priority (owner, developer, client) then name.
func (r *PostgresRepository) ListProjectMembers(ctx context.Context, projectID uuid.UUID) ([]ProjectMember, error) {
	const query = `
		SELECT
			pm.id,
			pm.project_id,
			pm.user_id,
			u.email,
			u.full_name,
			u.avatar_url,
			pm.role,
			u.global_role,
			pm.added_by,
			pm.created_at
		FROM project_members pm
		INNER JOIN users u ON u.id = pm.user_id
		WHERE pm.project_id = $1 AND pm.removed_at IS NULL
		ORDER BY
			CASE pm.role
				WHEN 'owner' THEN 0
				WHEN 'developer' THEN 1
				ELSE 2
			END ASC,
			lower(u.full_name) ASC,
			pm.id ASC
	`

	rows, err := r.pool.Query(ctx, query, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project members: %w", err)
	}
	defer rows.Close()

	members := make([]ProjectMember, 0)
	for rows.Next() {
		var (
			m          ProjectMember
			role       string
			globalRole string
		)
		if err := rows.Scan(
			&m.ID,
			&m.ProjectID,
			&m.UserID,
			&m.Email,
			&m.FullName,
			&m.AvatarURL,
			&role,
			&globalRole,
			&m.AddedBy,
			&m.JoinedAt,
		); err != nil {
			return nil, fmt.Errorf("scan project member: %w", err)
		}
		m.Role = auth.GlobalRole(role)
		m.GlobalRole = auth.GlobalRole(globalRole)
		members = append(members, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project members: %w", err)
	}
	return members, nil
}

// AssignDeveloper assigns a registered global developer to an active project.
// If the user previously held an active client membership on the same project,
// that row is soft-removed atomically before inserting the developer row.
func (r *PostgresRepository) AssignDeveloper(ctx context.Context, projectID, targetUserID, ownerID uuid.UUID, now time.Time) (ProjectMember, error) {
	memberID, err := id.NewV7()
	if err != nil {
		return ProjectMember{}, fmt.Errorf("generate project member uuid: %w", err)
	}
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ProjectMember{}, fmt.Errorf("begin assign developer tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectMember{}, ErrProjectNotFound
		}
		return ProjectMember{}, fmt.Errorf("lock project for developer assignment: %w", err)
	}
	if archivedAt != nil {
		return ProjectMember{}, ErrProjectArchived
	}

	var (
		targetEmail      string
		targetName       string
		targetAvatarURL  string
		targetGlobalRole string
	)
	const loadUser = `SELECT email, full_name, avatar_url, global_role FROM users WHERE id = $1`
	if err := tx.QueryRow(ctx, loadUser, targetUserID).Scan(
		&targetEmail,
		&targetName,
		&targetAvatarURL,
		&targetGlobalRole,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectMember{}, ErrUserNotFound
		}
		return ProjectMember{}, fmt.Errorf("load target user: %w", err)
	}
	if auth.GlobalRole(targetGlobalRole) != auth.RoleDeveloper {
		return ProjectMember{}, ErrUserNotDeveloper
	}

	var (
		existingID   uuid.UUID
		existingRole string
	)
	const checkActive = `
		SELECT id, role
		FROM project_members
		WHERE project_id = $1 AND user_id = $2 AND removed_at IS NULL
		FOR UPDATE
	`
	err = tx.QueryRow(ctx, checkActive, projectID, targetUserID).Scan(&existingID, &existingRole)
	if err == nil {
		if auth.GlobalRole(existingRole) == auth.RoleDeveloper || auth.GlobalRole(existingRole) == auth.RoleOwner {
			return ProjectMember{}, ErrAlreadyMember
		}
		// Upgrade an existing active client membership on this project cleanly
		// while preserving the historical client membership row.
		if _, err := tx.Exec(ctx, `UPDATE project_members SET removed_at = $2 WHERE id = $1 AND removed_at IS NULL`, existingID, ts); err != nil {
			return ProjectMember{}, fmt.Errorf("soft-remove prior client membership: %w", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return ProjectMember{}, fmt.Errorf("check active membership: %w", err)
	}

	const insertMember = `
		INSERT INTO project_members (id, project_id, user_id, role, added_by, created_at)
		VALUES ($1, $2, $3, 'developer', $4, $5)
	`
	if _, err := tx.Exec(ctx, insertMember, memberID, projectID, targetUserID, ownerID, ts); err != nil {
		return ProjectMember{}, fmt.Errorf("insert developer member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ProjectMember{}, fmt.Errorf("commit assign developer tx: %w", err)
	}

	addedBy := ownerID
	return ProjectMember{
		ID:         memberID,
		ProjectID:  projectID,
		UserID:     targetUserID,
		Email:      targetEmail,
		FullName:   targetName,
		AvatarURL:  targetAvatarURL,
		Role:       auth.RoleDeveloper,
		GlobalRole: auth.RoleDeveloper,
		AddedBy:    &addedBy,
		JoinedAt:   ts,
	}, nil
}

// RemoveMember soft-removes an active non-owner member from an active project,
// immediately revoking project API access while keeping all historical rows.
func (r *PostgresRepository) RemoveMember(ctx context.Context, projectID, targetUserID uuid.UUID, now time.Time) (auth.GlobalRole, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin remove member tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var archivedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT archived_at FROM projects WHERE id = $1 FOR UPDATE`, projectID).Scan(&archivedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrProjectNotFound
		}
		return "", fmt.Errorf("lock project for member removal: %w", err)
	}
	if archivedAt != nil {
		return "", ErrProjectArchived
	}

	var (
		memberID         uuid.UUID
		memberRole       string
		targetGlobalRole string
	)
	const loadMember = `
		SELECT pm.id, pm.role, u.global_role
		FROM project_members pm
		INNER JOIN users u ON u.id = pm.user_id
		WHERE pm.project_id = $1 AND pm.user_id = $2 AND pm.removed_at IS NULL
		FOR UPDATE OF pm
	`
	if err := tx.QueryRow(ctx, loadMember, projectID, targetUserID).Scan(&memberID, &memberRole, &targetGlobalRole); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrMemberNotFound
		}
		return "", fmt.Errorf("load active project member: %w", err)
	}
	if auth.GlobalRole(memberRole) == auth.RoleOwner || auth.GlobalRole(targetGlobalRole) == auth.RoleOwner {
		return "", ErrCannotRemoveOwner
	}

	if _, err := tx.Exec(ctx, `UPDATE project_members SET removed_at = $2 WHERE id = $1 AND removed_at IS NULL`, memberID, ts); err != nil {
		return "", fmt.Errorf("soft-remove project member: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit remove member tx: %w", err)
	}
	return auth.GlobalRole(memberRole), nil
}

// ListPlatformUsers lists registered Google OAuth users for Owner management
// with optional role filtering and safe escaped substring search on name/email.
func (r *PostgresRepository) ListPlatformUsers(ctx context.Context, roleFilter *auth.GlobalRole, searchQuery string) ([]PlatformUser, error) {
	var (
		conditions []string
		args       []any
		argIdx     = 1
	)

	if roleFilter != nil {
		conditions = append(conditions, fmt.Sprintf("u.global_role = $%d", argIdx))
		args = append(args, string(*roleFilter))
		argIdx++
	}

	trimmedSearch := strings.TrimSpace(searchQuery)
	if trimmedSearch != "" {
		pattern := "%" + EscapeLikePattern(trimmedSearch) + "%"
		conditions = append(conditions, fmt.Sprintf(`(u.full_name ILIKE $%d ESCAPE '\' OR u.email ILIKE $%d ESCAPE '\')`, argIdx, argIdx))
		args = append(args, pattern)
		argIdx++
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	query := fmt.Sprintf(`
		SELECT
			u.id,
			u.email,
			u.full_name,
			u.avatar_url,
			u.global_role,
			(SELECT COUNT(*) FROM project_members pm WHERE pm.user_id = u.id AND pm.removed_at IS NULL) AS assigned_project_count,
			u.last_login_at,
			u.created_at
		FROM users u
		%s
		ORDER BY
			CASE u.global_role
				WHEN 'owner' THEN 0
				WHEN 'developer' THEN 1
				ELSE 2
			END ASC,
			lower(u.full_name) ASC,
			u.id ASC
		LIMIT $%d
	`, whereClause, argIdx)
	args = append(args, MaxAdminUserListLimit)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list platform users: %w", err)
	}
	defer rows.Close()

	users := make([]PlatformUser, 0)
	for rows.Next() {
		var (
			u    PlatformUser
			role string
		)
		if err := rows.Scan(
			&u.ID,
			&u.Email,
			&u.FullName,
			&u.AvatarURL,
			&role,
			&u.AssignedProjectCount,
			&u.LastLoginAt,
			&u.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan platform user: %w", err)
		}
		u.GlobalRole = auth.GlobalRole(role)
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate platform users: %w", err)
	}
	return users, nil
}

// UpdateUserGlobalRole promotes a client to developer or demotes a developer
// to client atomically. Owner accounts cannot be modified. Demoting from
// developer to client soft-removes all active developer project memberships in
// the same transaction so stale developer permissions never persist.
func (r *PostgresRepository) UpdateUserGlobalRole(ctx context.Context, targetUserID uuid.UUID, newRole auth.GlobalRole, now time.Time) (UpdateGlobalRoleResult, error) {
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return UpdateGlobalRoleResult{}, fmt.Errorf("begin update user role tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		u           PlatformUser
		currentRole string
	)
	const lockUser = `
		SELECT id, email, full_name, avatar_url, global_role, last_login_at, created_at
		FROM users
		WHERE id = $1
		FOR UPDATE
	`
	if err := tx.QueryRow(ctx, lockUser, targetUserID).Scan(
		&u.ID,
		&u.Email,
		&u.FullName,
		&u.AvatarURL,
		&currentRole,
		&u.LastLoginAt,
		&u.CreatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UpdateGlobalRoleResult{}, ErrUserNotFound
		}
		return UpdateGlobalRoleResult{}, fmt.Errorf("lock user for role update: %w", err)
	}

	prevRole := auth.GlobalRole(currentRole)
	if prevRole == auth.RoleOwner {
		return UpdateGlobalRoleResult{}, ErrCannotModifyOwnerRole
	}

	var revokedProjectIDs []uuid.UUID
	changed := prevRole != newRole
	if changed {
		if _, err := tx.Exec(ctx, `UPDATE users SET global_role = $2, updated_at = $3 WHERE id = $1`, targetUserID, string(newRole), ts); err != nil {
			return UpdateGlobalRoleResult{}, fmt.Errorf("update user global role: %w", err)
		}

		if prevRole == auth.RoleDeveloper && newRole == auth.RoleClient {
			rows, err := tx.Query(ctx, `
				UPDATE project_members
				SET removed_at = $2
				WHERE user_id = $1 AND role = 'developer' AND removed_at IS NULL
				RETURNING project_id
			`, targetUserID, ts)
			if err != nil {
				return UpdateGlobalRoleResult{}, fmt.Errorf("revoke developer memberships on demotion: %w", err)
			}
			for rows.Next() {
				var pid uuid.UUID
				if err := rows.Scan(&pid); err != nil {
					rows.Close()
					return UpdateGlobalRoleResult{}, fmt.Errorf("scan revoked project id: %w", err)
				}
				revokedProjectIDs = append(revokedProjectIDs, pid)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return UpdateGlobalRoleResult{}, fmt.Errorf("iterate revoked project ids: %w", err)
			}
			rows.Close()
		}
	}

	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM project_members WHERE user_id = $1 AND removed_at IS NULL`, targetUserID).Scan(&u.AssignedProjectCount); err != nil {
		return UpdateGlobalRoleResult{}, fmt.Errorf("count active user projects: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return UpdateGlobalRoleResult{}, fmt.Errorf("commit update user role tx: %w", err)
	}

	u.GlobalRole = newRole
	return UpdateGlobalRoleResult{
		User:              u,
		PreviousRole:      prevRole,
		Changed:           changed,
		RevokedProjectIDs: revokedProjectIDs,
	}, nil
}
