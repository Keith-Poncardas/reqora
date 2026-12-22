package projects

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
)

// RequestMeta carries sanitized caller network metadata attached to audit log
// events emitted by project and RBAC service operations.
type RequestMeta struct {
	IPAddress *netip.Addr
	UserAgent string
}

// MemberRemovedHook is invoked whenever a user loses active membership in a
// project (via direct removal or global developer demotion). Later specs wire
// WebSocket room eviction (P4-S1) and member_removed notifications (P4-S3)
// into this extension point.
type MemberRemovedHook func(ctx context.Context, projectID, userID uuid.UUID)

// ServiceDeps bundles runtime dependencies for constructing a Service.
type ServiceDeps struct {
	Repo            Repository
	Audit           *audit.Service
	Logger          *slog.Logger
	Now             func() time.Time
	OnMemberRemoved MemberRemovedHook
}

// Service orchestrates multi-project lifecycle rules, developer RBAC
// management, member access revocation, and append-only audit logging.
type Service struct {
	repo            Repository
	audit           *audit.Service
	log             *slog.Logger
	now             func() time.Time
	onMemberRemoved MemberRemovedHook
}

// NewService constructs a validated projects Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("projects service requires a non-nil repository")
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		repo:            deps.Repo,
		audit:           deps.Audit,
		log:             deps.Logger,
		now:             nowFn,
		onMemberRemoved: deps.OnMemberRemoved,
	}, nil
}

// UpdateProjectInput carries optional fields for PATCH /api/projects/{projectId}.
type UpdateProjectInput struct {
	Name        *string
	Description *string
}

// AddMemberRemovedHook chains hook onto OnMemberRemoved so multiple
// downstream listeners (such as P4-S1 WebSocket room eviction and P4-S3
// member_removed notifications) execute cleanly after membership revocation.
func (s *Service) AddMemberRemovedHook(hook MemberRemovedHook) {
	if hook == nil {
		return
	}
	prev := s.onMemberRemoved
	s.onMemberRemoved = func(ctx context.Context, projectID, userID uuid.UUID) {
		if prev != nil {
			prev(ctx, projectID, userID)
		}
		hook(ctx, projectID, userID)
	}
}

// ResolveProjectAccess verifies whether caller userID (with globalRole) can
// access projectID and returns the project enriched with their effective role.
func (s *Service) ResolveProjectAccess(ctx context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (Project, error) {
	return s.repo.ResolveProjectAccess(ctx, projectID, userID, globalRole)
}

// ListProjects returns all projects visible to userID based on globalRole.
func (s *Service) ListProjects(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]Project, error) {
	return s.repo.ListProjectsForUser(ctx, userID, globalRole)
}

// CreateProject validates name/description, creates a new project with the
// creating Owner enrolled in project_members, and records project.created.
func (s *Service) CreateProject(ctx context.Context, ownerID uuid.UUID, rawName, rawDescription string, meta RequestMeta) (Project, error) {
	name, err := NormalizeProjectName(rawName)
	if err != nil {
		return Project{}, err
	}
	description, err := NormalizeProjectDescription(rawDescription)
	if err != nil {
		return Project{}, err
	}

	proj, err := s.repo.CreateProject(ctx, ownerID, name, description, s.now())
	if err != nil {
		return Project{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &proj.ID,
		EventType:  audit.EventProjectCreated,
		TargetType: "project",
		TargetID:   &proj.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"name": proj.Name,
		},
	})
	return proj, nil
}

// UpdateProject validates partial updates against current, saves changes on an
// active project, and records project.updated in audit_logs.
func (s *Service) UpdateProject(ctx context.Context, ownerID uuid.UUID, current Project, in UpdateProjectInput, meta RequestMeta) (Project, error) {
	if in.Name == nil && in.Description == nil {
		return Project{}, &ValidationError{Message: "At least one field (name or description) must be provided."}
	}

	nextName := current.Name
	nextDesc := current.Description
	changedFields := make([]string, 0, 2)

	if in.Name != nil {
		normName, err := NormalizeProjectName(*in.Name)
		if err != nil {
			return Project{}, err
		}
		if normName != current.Name {
			changedFields = append(changedFields, "name")
		}
		nextName = normName
	}

	if in.Description != nil {
		normDesc, err := NormalizeProjectDescription(*in.Description)
		if err != nil {
			return Project{}, err
		}
		if normDesc != current.Description {
			changedFields = append(changedFields, "description")
		}
		nextDesc = normDesc
	}

	updated, err := s.repo.UpdateProject(ctx, current.ID, nextName, nextDesc, s.now())
	if err != nil {
		return Project{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &updated.ID,
		EventType:  audit.EventProjectUpdated,
		TargetType: "project",
		TargetID:   &updated.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"changed_fields": changedFields,
		},
	})
	return updated, nil
}

// ArchiveProject transitions an active project to read-only archived mode and
// records project.archived.
func (s *Service) ArchiveProject(ctx context.Context, ownerID, projectID uuid.UUID, meta RequestMeta) (Project, error) {
	proj, err := s.repo.ArchiveProject(ctx, projectID, s.now())
	if err != nil {
		return Project{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &proj.ID,
		EventType:  audit.EventProjectArchived,
		TargetType: "project",
		TargetID:   &proj.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"name": proj.Name,
		},
	})
	return proj, nil
}

// UnarchiveProject restores an archived project to active mode and records
// project.unarchived.
func (s *Service) UnarchiveProject(ctx context.Context, ownerID, projectID uuid.UUID, meta RequestMeta) (Project, error) {
	proj, err := s.repo.UnarchiveProject(ctx, projectID, s.now())
	if err != nil {
		return Project{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &proj.ID,
		EventType:  audit.EventProjectUnarchived,
		TargetType: "project",
		TargetID:   &proj.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"name": proj.Name,
		},
	})
	return proj, nil
}

// DeleteArchivedProject permanently deletes an already-archived project after
// verifying exact confirmName match, and records project.deleted with
// project_id = NULL so audit history persists cleanly.
func (s *Service) DeleteArchivedProject(ctx context.Context, ownerID, projectID uuid.UUID, confirmName string, meta RequestMeta) error {
	if strings.TrimSpace(confirmName) == "" {
		return ErrConfirmationMismatch
	}

	deleted, err := s.repo.DeleteArchivedProject(ctx, projectID, confirmName)
	if err != nil {
		return err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  nil,
		EventType:  audit.EventProjectDeleted,
		TargetType: "project",
		TargetID:   &deleted.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"project_name": deleted.Name,
		},
	})
	return nil
}

// ListProjectMembers returns all active members of projectID.
func (s *Service) ListProjectMembers(ctx context.Context, projectID uuid.UUID) ([]ProjectMember, error) {
	return s.repo.ListProjectMembers(ctx, projectID)
}

// AssignDeveloper adds a registered global developer to an active project and
// records member.added in audit_logs.
func (s *Service) AssignDeveloper(ctx context.Context, ownerID, projectID, targetUserID uuid.UUID, meta RequestMeta) (ProjectMember, error) {
	member, err := s.repo.AssignDeveloper(ctx, projectID, targetUserID, ownerID, s.now())
	if err != nil {
		return ProjectMember{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  audit.EventMemberAdded,
		TargetType: "user",
		TargetID:   &targetUserID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"role": string(auth.RoleDeveloper),
		},
	})
	return member, nil
}

// RemoveMember soft-removes an active non-owner member from an active project,
// records member.removed, and fires the optional OnMemberRemoved hook.
func (s *Service) RemoveMember(ctx context.Context, ownerID, projectID, targetUserID uuid.UUID, meta RequestMeta) error {
	removedRole, err := s.repo.RemoveMember(ctx, projectID, targetUserID, s.now())
	if err != nil {
		return err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  audit.EventMemberRemoved,
		TargetType: "user",
		TargetID:   &targetUserID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"removed_role": string(removedRole),
		},
	})
	if s.onMemberRemoved != nil {
		s.onMemberRemoved(ctx, projectID, targetUserID)
	}
	return nil
}

// ListPlatformUsers validates optional role and search query filters and lists
// registered platform users for Owner team management.
func (s *Service) ListPlatformUsers(ctx context.Context, rawRole, rawSearch string) ([]PlatformUser, error) {
	var roleFilter *auth.GlobalRole
	trimmedRole := strings.TrimSpace(strings.ToLower(rawRole))
	if trimmedRole != "" {
		r := auth.GlobalRole(trimmedRole)
		switch r {
		case auth.RoleOwner, auth.RoleDeveloper, auth.RoleClient:
			roleFilter = &r
		default:
			return nil, &ValidationError{Message: "Role filter must be one of owner, developer, or client."}
		}
	}

	search := strings.TrimSpace(rawSearch)
	if utf8.RuneCountInString(search) > MaxAdminUserSearchRunes {
		return nil, &ValidationError{Message: "Search query must be 100 characters or fewer."}
	}

	return s.repo.ListPlatformUsers(ctx, roleFilter, search)
}

// UpdateUserGlobalRole promotes a client to developer or demotes a developer
// to client. Owner accounts and self-modifications are forbidden. On demotion,
// revoked developer project memberships are audited and passed to
// OnMemberRemoved hooks.
func (s *Service) UpdateUserGlobalRole(ctx context.Context, ownerID, targetUserID uuid.UUID, newRole auth.GlobalRole, meta RequestMeta) (UpdateGlobalRoleResult, error) {
	if newRole != auth.RoleDeveloper && newRole != auth.RoleClient {
		return UpdateGlobalRoleResult{}, &ValidationError{Message: "Global role must be developer or client."}
	}
	if ownerID == targetUserID {
		return UpdateGlobalRoleResult{}, ErrCannotModifyOwnerRole
	}

	res, err := s.repo.UpdateUserGlobalRole(ctx, targetUserID, newRole, s.now())
	if err != nil {
		return UpdateGlobalRoleResult{}, err
	}

	if res.Changed {
		s.recordAudit(ctx, audit.Event{
			ActorID:    &ownerID,
			ProjectID:  nil,
			EventType:  audit.EventRoleChanged,
			TargetType: "user",
			TargetID:   &targetUserID,
			IPAddress:  meta.IPAddress,
			UserAgent:  meta.UserAgent,
			Metadata: map[string]any{
				"previous_role":                   string(res.PreviousRole),
				"new_role":                        string(newRole),
				"revoked_developer_project_count": len(res.RevokedProjectIDs),
			},
		})
		for _, pid := range res.RevokedProjectIDs {
			projectID := pid
			s.recordAudit(ctx, audit.Event{
				ActorID:    &ownerID,
				ProjectID:  &projectID,
				EventType:  audit.EventMemberRemoved,
				TargetType: "user",
				TargetID:   &targetUserID,
				IPAddress:  meta.IPAddress,
				UserAgent:  meta.UserAgent,
				Metadata: map[string]any{
					"removed_role": string(auth.RoleDeveloper),
					"reason":       "global_role_demoted",
				},
			})
			if s.onMemberRemoved != nil {
				s.onMemberRemoved(ctx, projectID, targetUserID)
			}
		}
	}

	return res, nil
}

// recordAudit safely writes an append-only audit event when an audit service
// is configured.
func (s *Service) recordAudit(ctx context.Context, ev audit.Event) {
	if s.audit == nil {
		return
	}
	s.audit.RecordBestEffort(ctx, ev)
}
