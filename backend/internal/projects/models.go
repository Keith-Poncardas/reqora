// Package projects implements Reqora's multi-project workspaces, reusable
// project-level RBAC and archived-state authorization middleware, Owner
// project lifecycle management (create, edit, archive/unarchive, gated
// hard-delete), global Developer role management, and project membership
// assignment and soft-removal.
package projects

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
)

const (
	// MaxProjectNameRunes matches chk_projects_name in PostgreSQL.
	MaxProjectNameRunes = 120
	// MaxProjectDescriptionRunes matches chk_projects_description in PostgreSQL.
	MaxProjectDescriptionRunes = 2000
	// MaxAdminUserSearchRunes bounds platform user search input length.
	MaxAdminUserSearchRunes = 100
	// MaxAdminUserListLimit caps rows returned by GET /api/admin/users.
	MaxAdminUserListLimit = 100
)

// ProjectAccessLevel defines the minimum project-scoped role required by
// AuthorizeProject middleware.
type ProjectAccessLevel int

const (
	// AccessAnyMember allows global Owner or any active project member
	// (owner, developer, or client).
	AccessAnyMember ProjectAccessLevel = iota
	// AccessDeveloperOrOwner allows global Owner or an active project
	// developer/owner; approved clients receive 403 forbidden.
	AccessDeveloperOrOwner
	// AccessOwnerOnly allows global Owner only; assigned developers and
	// clients receive 403 forbidden.
	AccessOwnerOnly
)

// ValidationError carries a client-safe validation error message while
// unwrapping to ErrValidation so handlers map it cleanly to HTTP 400.
type ValidationError struct {
	Message string
}

// Error returns the client-safe validation failure message.
func (e *ValidationError) Error() string {
	return e.Message
}

// Unwrap allows errors.Is(err, ErrValidation) checks.
func (e *ValidationError) Unwrap() error {
	return ErrValidation
}

// Sentinel domain errors returned by project repository and service operations.
var (
	ErrValidation             = errors.New("validation failed")
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectArchived        = errors.New("project is archived and read-only")
	ErrProjectAlreadyArchived = errors.New("project is already archived")
	ErrProjectNotArchived     = errors.New("project is not archived")
	ErrProjectMustBeArchived  = errors.New("project must be archived before permanent deletion")
	ErrConfirmationMismatch   = errors.New("confirmation project name does not match")
	ErrUserNotFound           = errors.New("user not found")
	ErrUserNotDeveloper       = errors.New("user must have global developer role")
	ErrAlreadyMember          = errors.New("user is already an active developer on this project")
	ErrMemberNotFound         = errors.New("active project member not found")
	ErrCannotRemoveOwner      = errors.New("owner cannot be removed from a project")
	ErrCannotModifyOwnerRole  = errors.New("owner global role cannot be modified")
)

// Project represents an isolated Reqora workspace row enriched with the
// caller's effective project role and active member count.
type Project struct {
	ID          uuid.UUID
	Name        string
	Description string
	CreatedBy   uuid.UUID
	ArchivedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	MyRole      auth.GlobalRole
	MemberCount int
}

// IsArchived reports whether the project is currently in read-only archived mode.
func (p Project) IsArchived() bool {
	return p.ArchivedAt != nil
}

// ProjectMember represents an active member row joined with the user's
// read-only Google profile metadata.
type ProjectMember struct {
	ID         uuid.UUID
	ProjectID  uuid.UUID
	UserID     uuid.UUID
	Email      string
	FullName   string
	AvatarURL  string
	Role       auth.GlobalRole
	GlobalRole auth.GlobalRole
	AddedBy    *uuid.UUID
	JoinedAt   time.Time
}

// PlatformUser represents a registered Google OAuth user returned to the Owner
// for Developer promotion/demotion and project assignment selection.
type PlatformUser struct {
	ID                   uuid.UUID
	Email                string
	FullName             string
	AvatarURL            string
	GlobalRole           auth.GlobalRole
	AssignedProjectCount int
	LastLoginAt          *time.Time
	CreatedAt            time.Time
}

// UpdateGlobalRoleResult summarizes an atomic global role change along with
// any developer project memberships revoked during demotion.
type UpdateGlobalRoleResult struct {
	User              PlatformUser
	PreviousRole      auth.GlobalRole
	Changed           bool
	RevokedProjectIDs []uuid.UUID
}

// ProjectContext binds the resolved project and caller's effective role onto a
// request context after passing AuthorizeProject middleware.
type ProjectContext struct {
	Project       Project
	EffectiveRole auth.GlobalRole
}

type projectContextKey struct{}

// WithProjectContext returns a child context carrying projectCtx.
func WithProjectContext(ctx context.Context, projectCtx ProjectContext) context.Context {
	return context.WithValue(ctx, projectContextKey{}, projectCtx)
}

// ProjectFromContext extracts the resolved ProjectContext attached by
// AuthorizeProject middleware.
func ProjectFromContext(ctx context.Context) (ProjectContext, bool) {
	if ctx == nil {
		return ProjectContext{}, false
	}
	v, ok := ctx.Value(projectContextKey{}).(ProjectContext)
	return v, ok
}

// ProjectDTO is the client-safe JSON representation of a Project.
type ProjectDTO struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	CreatedBy   string          `json:"created_by"`
	ArchivedAt  *time.Time      `json:"archived_at"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	MyRole      auth.GlobalRole `json:"my_role"`
	MemberCount int             `json:"member_count"`
}

// ToDTO converts a domain Project into its JSON wire representation.
func (p Project) ToDTO() ProjectDTO {
	var archivedAt *time.Time
	if p.ArchivedAt != nil {
		utc := p.ArchivedAt.UTC()
		archivedAt = &utc
	}
	return ProjectDTO{
		ID:          p.ID.String(),
		Name:        p.Name,
		Description: p.Description,
		CreatedBy:   p.CreatedBy.String(),
		ArchivedAt:  archivedAt,
		CreatedAt:   p.CreatedAt.UTC(),
		UpdatedAt:   p.UpdatedAt.UTC(),
		MyRole:      p.MyRole,
		MemberCount: p.MemberCount,
	}
}

// ProjectMemberDTO is the client-safe JSON representation of an active project
// member. It intentionally omits google_sub and any session or token secrets.
type ProjectMemberDTO struct {
	ID         string          `json:"id"`
	ProjectID  string          `json:"project_id"`
	UserID     string          `json:"user_id"`
	Email      string          `json:"email"`
	FullName   string          `json:"full_name"`
	AvatarURL  string          `json:"avatar_url"`
	Role       auth.GlobalRole `json:"role"`
	GlobalRole auth.GlobalRole `json:"global_role"`
	AddedBy    *string         `json:"added_by,omitempty"`
	JoinedAt   time.Time       `json:"joined_at"`
}

// ToDTO converts a domain ProjectMember into its JSON wire representation.
func (m ProjectMember) ToDTO() ProjectMemberDTO {
	var addedBy *string
	if m.AddedBy != nil {
		s := m.AddedBy.String()
		addedBy = &s
	}
	return ProjectMemberDTO{
		ID:         m.ID.String(),
		ProjectID:  m.ProjectID.String(),
		UserID:     m.UserID.String(),
		Email:      m.Email,
		FullName:   m.FullName,
		AvatarURL:  m.AvatarURL,
		Role:       m.Role,
		GlobalRole: m.GlobalRole,
		AddedBy:    addedBy,
		JoinedAt:   m.JoinedAt.UTC(),
	}
}

// PlatformUserDTO is the client-safe JSON representation of a registered
// platform user returned by GET /api/admin/users and role update responses.
type PlatformUserDTO struct {
	ID                   string          `json:"id"`
	Email                string          `json:"email"`
	FullName             string          `json:"full_name"`
	AvatarURL            string          `json:"avatar_url"`
	GlobalRole           auth.GlobalRole `json:"global_role"`
	AssignedProjectCount int             `json:"assigned_project_count"`
	LastLoginAt          *time.Time      `json:"last_login_at,omitempty"`
	CreatedAt            time.Time       `json:"created_at"`
}

// ToDTO converts a domain PlatformUser into its JSON wire representation.
func (u PlatformUser) ToDTO() PlatformUserDTO {
	var lastLogin *time.Time
	if u.LastLoginAt != nil {
		utc := u.LastLoginAt.UTC()
		lastLogin = &utc
	}
	return PlatformUserDTO{
		ID:                   u.ID.String(),
		Email:                u.Email,
		FullName:             u.FullName,
		AvatarURL:            u.AvatarURL,
		GlobalRole:           u.GlobalRole,
		AssignedProjectCount: u.AssignedProjectCount,
		LastLoginAt:          lastLogin,
		CreatedAt:            u.CreatedAt.UTC(),
	}
}

// TitleCaseProjectName formats raw into strict every-word Title Case across
// whitespace and hyphen boundaries while preserving spacing, digits, and
// punctuation cleanly (for example, "InVentory sYsTEM" -> "Inventory System",
// "direct-selling" -> "Direct-Selling", "client's portal" -> "Client's Portal").
func TitleCaseProjectName(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	atWordStart := true
	for _, r := range raw {
		switch {
		case unicode.IsSpace(r) || r == '-':
			b.WriteRune(r)
			atWordStart = true
		case unicode.IsLetter(r):
			if atWordStart {
				b.WriteRune(unicode.ToUpper(r))
				atWordStart = false
			} else {
				b.WriteRune(unicode.ToLower(r))
			}
		case unicode.IsNumber(r):
			b.WriteRune(r)
			atWordStart = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NormalizeProjectName trims surrounding whitespace, applies strict every-word
// Title Case formatting, and enforces PostgreSQL's chk_projects_name bounds
// (1..120 Unicode runes).
func NormalizeProjectName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) == 0 {
		return "", &ValidationError{Message: "Project name is required."}
	}
	normalized := TitleCaseProjectName(trimmed)
	if utf8.RuneCountInString(normalized) > MaxProjectNameRunes {
		return "", &ValidationError{Message: "Project name must be 120 characters or fewer."}
	}
	return normalized, nil
}

// NormalizeProjectDescription trims surrounding whitespace and enforces
// PostgreSQL's chk_projects_description bound (<= 2000 Unicode runes).
func NormalizeProjectDescription(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > MaxProjectDescriptionRunes {
		return "", &ValidationError{Message: "Project description must be 2000 characters or fewer."}
	}
	return trimmed, nil
}

// EscapeLikePattern escapes PostgreSQL LIKE/ILIKE wildcard metacharacters
// ('\', '%', '_') so substring searches match literal user input safely.
func EscapeLikePattern(raw string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`%`, `\%`,
		`_`, `\_`,
	)
	return replacer.Replace(raw)
}
