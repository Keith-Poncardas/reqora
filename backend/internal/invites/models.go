// Package invites implements Owner-managed shareable project invite links
// (256-bit tokens with atomic rotation and revocation), public minimal invite
// previews, server-side Cloudflare Turnstile anti-bot verification, and
// Owner/Developer approval-gated client onboarding for Reqora.
package invites

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// MinInviteTokenLength matches chk_project_invites_token lower bound.
	MinInviteTokenLength = 32
	// MaxInviteTokenLength matches chk_project_invites_token upper bound.
	MaxInviteTokenLength = 128
	// MaxAccessRequestsListLimit caps rows returned by access-request list endpoints.
	MaxAccessRequestsListLimit = 100
)

// InviteViewerState communicates the exact onboarding state of a visitor
// opening a shareable `/invite/{token}` link without leaking private project
// details to unauthenticated or unapproved users.
type InviteViewerState string

const (
	ViewerStateUnauthenticated InviteViewerState = "unauthenticated"
	ViewerStateEligible        InviteViewerState = "eligible"
	ViewerStatePending         InviteViewerState = "pending"
	ViewerStateDeclined        InviteViewerState = "declined"
	ViewerStateMember          InviteViewerState = "member"
	ViewerStateProjectArchived InviteViewerState = "project_archived"
)

// AccessRequestStatus matches chk_project_access_requests_status in PostgreSQL.
type AccessRequestStatus string

const (
	StatusPending  AccessRequestStatus = "pending"
	StatusApproved AccessRequestStatus = "approved"
	StatusDeclined AccessRequestStatus = "declined"
)

// ValidationError carries a client-safe validation error message while
// unwrapping to ErrValidation so handlers map it cleanly to HTTP 400.
type ValidationError struct {
	Message string
}

// Error returns the safe validation message.
func (e *ValidationError) Error() string {
	return e.Message
}

// Unwrap allows errors.Is(err, ErrValidation).
func (e *ValidationError) Unwrap() error {
	return ErrValidation
}

// Sentinel domain errors returned by invites repository, verifier, and service.
var (
	ErrValidation             = errors.New("validation failed")
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectArchived        = errors.New("project is archived and read-only")
	ErrInviteNotFound         = errors.New("invite link is invalid or revoked")
	ErrInviteAlreadyExists    = errors.New("an active invite link already exists for this project")
	ErrTurnstileFailed        = errors.New("cloudflare turnstile verification failed")
	ErrTurnstileUnavailable   = errors.New("cloudflare turnstile verifier unavailable")
	ErrAlreadyMember          = errors.New("user already has active access to this project")
	ErrRequestAlreadyPending  = errors.New("an access request is already pending approval")
	ErrAccessRequestNotFound  = errors.New("access request not found")
	ErrRequestAlreadyReviewed = errors.New("access request has already been reviewed")
)

// ProjectInvite represents an active shareable invite link row.
type ProjectInvite struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Token     string
	CreatedBy uuid.UUID
	RevokedAt *time.Time
	CreatedAt time.Time
}

// ActiveInviteLookup holds minimal invite and project status resolved from a
// raw invite token during access request validation.
type ActiveInviteLookup struct {
	InviteID        uuid.UUID
	ProjectID       uuid.UUID
	ProjectName     string
	ProjectArchived bool
}

// InvitePreview holds the minimal safe payload returned by GET /api/invites/{token}.
type InvitePreview struct {
	ProjectName      string
	ProjectArchived  bool
	TurnstileSiteKey string
	ViewerState      InviteViewerState
	ProjectID        *uuid.UUID
}

// AccessRequest represents a client's project access request joined with
// read-only Google profile and project display metadata.
type AccessRequest struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	ProjectName string
	UserID      uuid.UUID
	Email       string
	FullName    string
	AvatarURL   string
	InviteID    *uuid.UUID
	Status      AccessRequestStatus
	ReviewedBy  *uuid.UUID
	ReviewedAt  *time.Time
	CreatedAt   time.Time
}

// ProjectInviteDTO is the Owner-facing JSON wire format for an active invite.
type ProjectInviteDTO struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	Token     string    `json:"token"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

// ToDTO converts a domain ProjectInvite into its JSON representation.
func (i ProjectInvite) ToDTO() ProjectInviteDTO {
	return ProjectInviteDTO{
		ID:        i.ID.String(),
		ProjectID: i.ProjectID.String(),
		Token:     i.Token,
		CreatedBy: i.CreatedBy.String(),
		CreatedAt: i.CreatedAt.UTC(),
	}
}

// InvitePreviewDTO is the public/authenticated preview JSON response.
// ProjectID is populated exclusively when ViewerState is "member".
type InvitePreviewDTO struct {
	ProjectName      string            `json:"project_name"`
	ProjectArchived  bool              `json:"project_archived"`
	TurnstileSiteKey string            `json:"turnstile_site_key"`
	ViewerState      InviteViewerState `json:"viewer_state"`
	ProjectID        *string           `json:"project_id"`
}

// ToDTO converts a domain InvitePreview into its JSON representation.
func (p InvitePreview) ToDTO() InvitePreviewDTO {
	var pid *string
	if p.ProjectID != nil && p.ViewerState == ViewerStateMember {
		s := p.ProjectID.String()
		pid = &s
	}
	return InvitePreviewDTO{
		ProjectName:      p.ProjectName,
		ProjectArchived:  p.ProjectArchived,
		TurnstileSiteKey: p.TurnstileSiteKey,
		ViewerState:      p.ViewerState,
		ProjectID:        pid,
	}
}

// AccessRequestDTO is the client-safe JSON representation of a project access
// request surfaced in approval queues and submission responses.
type AccessRequestDTO struct {
	ID          string              `json:"id"`
	ProjectID   string              `json:"project_id"`
	ProjectName string              `json:"project_name"`
	UserID      string              `json:"user_id"`
	Email       string              `json:"email"`
	FullName    string              `json:"full_name"`
	AvatarURL   string              `json:"avatar_url"`
	Status      AccessRequestStatus `json:"status"`
	ReviewedBy  *string             `json:"reviewed_by"`
	ReviewedAt  *time.Time          `json:"reviewed_at"`
	CreatedAt   time.Time           `json:"created_at"`
}

// ToDTO converts a domain AccessRequest into its JSON representation.
func (r AccessRequest) ToDTO() AccessRequestDTO {
	var reviewedBy *string
	if r.ReviewedBy != nil {
		s := r.ReviewedBy.String()
		reviewedBy = &s
	}
	var reviewedAt *time.Time
	if r.ReviewedAt != nil {
		utc := r.ReviewedAt.UTC()
		reviewedAt = &utc
	}
	return AccessRequestDTO{
		ID:          r.ID.String(),
		ProjectID:   r.ProjectID.String(),
		ProjectName: r.ProjectName,
		UserID:      r.UserID.String(),
		Email:       r.Email,
		FullName:    r.FullName,
		AvatarURL:   r.AvatarURL,
		Status:      r.Status,
		ReviewedBy:  reviewedBy,
		ReviewedAt:  reviewedAt,
		CreatedAt:   r.CreatedAt.UTC(),
	}
}

// IsValidInviteTokenFormat checks that raw is a URL-safe high-entropy token
// within PostgreSQL's chk_project_invites_token bounds without hitting the DB.
func IsValidInviteTokenFormat(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < MinInviteTokenLength || len(trimmed) > MaxInviteTokenLength {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}
