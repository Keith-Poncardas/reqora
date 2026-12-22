package invites

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/security"
)

// RequestMeta carries sanitized network metadata attached to audit log records.
type RequestMeta struct {
	IPAddress *netip.Addr
	UserAgent string
}

// AccessRequestedHook is invoked when a client submits a new pending project
// access request. P4-S3 wires developer/owner notifications and immediate
// transactional emails into this extension point.
type AccessRequestedHook func(ctx context.Context, req AccessRequest)

// AccessDecisionHook is invoked when an Owner or assigned Developer approves
// or declines a client's access request. P4-S3 wires client notifications and
// immediate emails into this extension point.
type AccessDecisionHook func(ctx context.Context, req AccessRequest)

// ServiceDeps bundles dependencies required to construct an invites Service.
type ServiceDeps struct {
	Repo              Repository
	Turnstile         TurnstileVerifier
	TurnstileSiteKey  string
	Audit             *audit.Service
	Logger            *slog.Logger
	Now               func() time.Time
	OnAccessRequested AccessRequestedHook
	OnAccessDecision  AccessDecisionHook
}

// Service orchestrates shareable invite link lifecycle operations, minimal
// public invite previews, Cloudflare Turnstile verification, approval/decline
// workflows, and append-only security auditing.
type Service struct {
	repo              Repository
	turnstile         TurnstileVerifier
	turnstileSiteKey  string
	audit             *audit.Service
	log               *slog.Logger
	now               func() time.Time
	onAccessRequested AccessRequestedHook
	onAccessDecision  AccessDecisionHook
}

// NewService constructs a validated invites Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("invites service requires a non-nil repository")
	}
	if deps.Turnstile == nil {
		return nil, errors.New("invites service requires a non-nil turnstile verifier")
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		repo:              deps.Repo,
		turnstile:         deps.Turnstile,
		turnstileSiteKey:  strings.TrimSpace(deps.TurnstileSiteKey),
		audit:             deps.Audit,
		log:               deps.Logger,
		now:               nowFn,
		onAccessRequested: deps.OnAccessRequested,
		onAccessDecision:  deps.OnAccessDecision,
	}, nil
}

// GetActiveInvite fetches the active invite for projectID, or nil if none exists.
func (s *Service) GetActiveInvite(ctx context.Context, projectID uuid.UUID) (*ProjectInvite, error) {
	return s.repo.GetActiveInvite(ctx, projectID)
}

// AddAccessRequestedHook chains hook onto OnAccessRequested so downstream
// modules (such as P4-S3 notifications) can subscribe without replacing
// previously registered callbacks.
func (s *Service) AddAccessRequestedHook(hook AccessRequestedHook) {
	if hook == nil {
		return
	}
	prev := s.onAccessRequested
	s.onAccessRequested = func(ctx context.Context, req AccessRequest) {
		if prev != nil {
			prev(ctx, req)
		}
		hook(ctx, req)
	}
}

// AddAccessDecisionHook chains hook onto OnAccessDecision so downstream
// modules (such as P4-S3 notifications) can subscribe cleanly.
func (s *Service) AddAccessDecisionHook(hook AccessDecisionHook) {
	if hook == nil {
		return
	}
	prev := s.onAccessDecision
	s.onAccessDecision = func(ctx context.Context, req AccessRequest) {
		if prev != nil {
			prev(ctx, req)
		}
		hook(ctx, req)
	}
}

// CreateInvite generates a new 256-bit shareable invite token for an active
// project when none exists and records invite.created without logging the raw token.
func (s *Service) CreateInvite(ctx context.Context, ownerID, projectID uuid.UUID, meta RequestMeta) (ProjectInvite, error) {
	token, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return ProjectInvite{}, fmt.Errorf("generate invite token: %w", err)
	}

	inv, err := s.repo.CreateInvite(ctx, projectID, ownerID, token, s.now())
	if err != nil {
		return ProjectInvite{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  audit.EventInviteCreated,
		TargetType: "project_invite",
		TargetID:   &inv.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"invite_id": inv.ID.String(),
		},
	})
	return inv, nil
}

// RotateInvite atomically revokes any existing active invite for projectID and
// generates a fresh 256-bit invite token while preserving all approved members.
func (s *Service) RotateInvite(ctx context.Context, ownerID, projectID uuid.UUID, meta RequestMeta) (ProjectInvite, error) {
	token, err := security.GenerateOpaqueToken(32)
	if err != nil {
		return ProjectInvite{}, fmt.Errorf("generate rotated invite token: %w", err)
	}

	inv, rotated, err := s.repo.RotateInvite(ctx, projectID, ownerID, token, s.now())
	if err != nil {
		return ProjectInvite{}, err
	}

	evType := audit.EventInviteCreated
	if rotated {
		evType = audit.EventInviteRotated
	}
	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  evType,
		TargetType: "project_invite",
		TargetID:   &inv.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"invite_id": inv.ID.String(),
		},
	})
	return inv, nil
}

// RevokeInvite revokes the active invite for projectID immediately without
// affecting existing approved members.
func (s *Service) RevokeInvite(ctx context.Context, ownerID, projectID uuid.UUID, meta RequestMeta) error {
	revokedID, err := s.repo.RevokeInvite(ctx, projectID, s.now())
	if err != nil {
		return err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &ownerID,
		ProjectID:  &projectID,
		EventType:  audit.EventInviteRevoked,
		TargetType: "project_invite",
		TargetID:   &revokedID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"invite_id": revokedID.String(),
		},
	})
	return nil
}

// GetInvitePreview validates token syntax and returns minimal preview metadata
// plus the public Turnstile site key.
func (s *Service) GetInvitePreview(ctx context.Context, rawToken string, viewerUserID *uuid.UUID, viewerRole *auth.GlobalRole) (InvitePreview, error) {
	token := strings.TrimSpace(rawToken)
	if !IsValidInviteTokenFormat(token) {
		return InvitePreview{}, ErrInviteNotFound
	}

	preview, err := s.repo.GetInvitePreview(ctx, token, viewerUserID, viewerRole)
	if err != nil {
		return InvitePreview{}, err
	}
	preview.TurnstileSiteKey = s.turnstileSiteKey
	return preview, nil
}

// SubmitAccessRequest validates the active invite token, verifies the
// Cloudflare Turnstile challenge server-side (logging security.turnstile_failed
// on any missing/invalid challenge), creates a pending project_access_requests
// row, emits access.requested, and triggers OnAccessRequested hooks.
func (s *Service) SubmitAccessRequest(
	ctx context.Context,
	rawToken string,
	userID uuid.UUID,
	globalRole auth.GlobalRole,
	turnstileToken string,
	meta RequestMeta,
) (AccessRequest, error) {
	token := strings.TrimSpace(rawToken)
	if !IsValidInviteTokenFormat(token) {
		return AccessRequest{}, ErrInviteNotFound
	}

	lookup, err := s.repo.LookupActiveInviteByToken(ctx, token)
	if err != nil {
		return AccessRequest{}, err
	}
	if lookup.ProjectArchived {
		return AccessRequest{}, ErrProjectArchived
	}

	trimmedChallenge := strings.TrimSpace(turnstileToken)
	if trimmedChallenge == "" {
		s.recordTurnstileFailure(ctx, userID, lookup.ProjectID, meta, "missing_token", []string{"missing-input-response"})
		return AccessRequest{}, ErrTurnstileFailed
	}

	remoteIP := ""
	if meta.IPAddress != nil && meta.IPAddress.IsValid() {
		remoteIP = meta.IPAddress.Unmap().String()
	}

	verifyRes, err := s.turnstile.Verify(ctx, trimmedChallenge, remoteIP)
	if err != nil {
		if s.log != nil {
			s.log.Warn("turnstile siteverify call failed", "project_id", lookup.ProjectID.String(), "error", err.Error())
		}
		s.recordTurnstileFailure(ctx, userID, lookup.ProjectID, meta, "verifier_unavailable", nil)
		return AccessRequest{}, ErrTurnstileUnavailable
	}
	if !verifyRes.Success {
		s.recordTurnstileFailure(ctx, userID, lookup.ProjectID, meta, "verification_failed", verifyRes.ErrorCodes)
		return AccessRequest{}, ErrTurnstileFailed
	}

	created, err := s.repo.CreateAccessRequest(ctx, token, userID, globalRole, s.now())
	if err != nil {
		return AccessRequest{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &userID,
		ProjectID:  &created.ProjectID,
		EventType:  audit.EventAccessRequested,
		TargetType: "access_request",
		TargetID:   &created.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"invite_id": lookup.InviteID.String(),
		},
	})
	if s.onAccessRequested != nil {
		s.onAccessRequested(ctx, created)
	}
	return created, nil
}

// ListProjectAccessRequests parses optional status filter (defaulting to
// pending) and lists access requests for projectID.
func (s *Service) ListProjectAccessRequests(ctx context.Context, projectID uuid.UUID, rawStatus string) ([]AccessRequest, error) {
	trimmed := strings.ToLower(strings.TrimSpace(rawStatus))
	var filter *AccessRequestStatus
	switch trimmed {
	case "", "pending":
		st := StatusPending
		filter = &st
	case "approved":
		st := StatusApproved
		filter = &st
	case "declined":
		st := StatusDeclined
		filter = &st
	case "all":
		filter = nil
	default:
		return nil, &ValidationError{Message: "Status filter must be one of pending, approved, declined, or all."}
	}
	return s.repo.ListProjectAccessRequests(ctx, projectID, filter)
}

// ListPendingAccessRequestsForUser lists pending access requests across all
// active projects managed by userID (Owner or assigned Developer).
func (s *Service) ListPendingAccessRequestsForUser(ctx context.Context, userID uuid.UUID, globalRole auth.GlobalRole) ([]AccessRequest, error) {
	return s.repo.ListPendingAccessRequestsForUser(ctx, userID, globalRole)
}

// ApproveAccessRequest approves a pending client access request, atomically
// enrolling the requester as an active client member, auditing access.approved,
// and invoking OnAccessDecision hooks.
func (s *Service) ApproveAccessRequest(ctx context.Context, reviewerID, projectID, requestID uuid.UUID, meta RequestMeta) (AccessRequest, error) {
	req, err := s.repo.ApproveAccessRequest(ctx, projectID, requestID, reviewerID, s.now())
	if err != nil {
		return AccessRequest{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &reviewerID,
		ProjectID:  &projectID,
		EventType:  audit.EventAccessApproved,
		TargetType: "access_request",
		TargetID:   &req.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"requester_id": req.UserID.String(),
		},
	})
	if s.onAccessDecision != nil {
		s.onAccessDecision(ctx, req)
	}
	return req, nil
}

// DeclineAccessRequest declines a pending client access request without
// creating membership, audits access.declined, and invokes OnAccessDecision hooks.
func (s *Service) DeclineAccessRequest(ctx context.Context, reviewerID, projectID, requestID uuid.UUID, meta RequestMeta) (AccessRequest, error) {
	req, err := s.repo.DeclineAccessRequest(ctx, projectID, requestID, reviewerID, s.now())
	if err != nil {
		return AccessRequest{}, err
	}

	s.recordAudit(ctx, audit.Event{
		ActorID:    &reviewerID,
		ProjectID:  &projectID,
		EventType:  audit.EventAccessDeclined,
		TargetType: "access_request",
		TargetID:   &req.ID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"requester_id": req.UserID.String(),
		},
	})
	if s.onAccessDecision != nil {
		s.onAccessDecision(ctx, req)
	}
	return req, nil
}

func (s *Service) recordTurnstileFailure(
	ctx context.Context,
	userID, projectID uuid.UUID,
	meta RequestMeta,
	reason string,
	errorCodes []string,
) {
	metadata := map[string]any{
		"reason": reason,
	}
	if len(errorCodes) > 0 {
		metadata["error_codes"] = errorCodes
	}
	s.recordAudit(ctx, audit.Event{
		ActorID:    &userID,
		ProjectID:  &projectID,
		EventType:  audit.EventSecurityTurnstileFailed,
		TargetType: "project",
		TargetID:   &projectID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata:   metadata,
	})
}

func (s *Service) recordAudit(ctx context.Context, ev audit.Event) {
	if s.audit == nil {
		return
	}
	s.audit.RecordBestEffort(ctx, ev)
}
