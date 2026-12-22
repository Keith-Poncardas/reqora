// Package requests implements project-scoped client request submission,
// listing, single-request retrieval, submitter-only Submitted-status editing
// and withdrawal, defense-in-depth Markdown/URL sanitization, and lifecycle
// hooks for Reqora.
//
// Hard Domain Invariant: No priority, urgency, or severity fields exist
// anywhere in this package, its JSON contracts, or the underlying database.
package requests

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxTitleRunes matches chk_requests_title in PostgreSQL.
	MaxTitleRunes = 200
	// MaxDescriptionRunes matches chk_requests_description in PostgreSQL.
	MaxDescriptionRunes = 10000
	// MaxReferenceURLRunes matches chk_requests_reference_url in PostgreSQL.
	MaxReferenceURLRunes = 2048
	// MaxDeclineReasonRunes matches chk_requests_decline_reason in PostgreSQL.
	MaxDeclineReasonRunes = 2000
)

// RequestType matches the 6 canonical client request categories enforced by
// chk_requests_type in PostgreSQL.
type RequestType string

const (
	TypeBugReport      RequestType = "bug_report"
	TypeFeatureRequest RequestType = "feature_request"
	TypeQuickFix       RequestType = "quick_fix"
	TypeImprovement    RequestType = "improvement"
	TypeGeneralConcern RequestType = "general_concern"
	TypeOther          RequestType = "other"
)

// RequestStatus matches the 6 finalized Kanban workflow columns enforced by
// chk_requests_status in PostgreSQL.
type RequestStatus string

const (
	StatusSubmitted       RequestStatus = "submitted"
	StatusUnderReview     RequestStatus = "under_review"
	StatusInProgress      RequestStatus = "in_progress"
	StatusReadyForTesting RequestStatus = "ready_for_testing"
	StatusCompleted       RequestStatus = "completed"
	StatusDeclined        RequestStatus = "declined"
)

// ValidationError carries a client-safe validation failure message while
// unwrapping to ErrValidation so HTTP handlers map it cleanly to HTTP 400.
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

// Sentinel domain errors returned by requests repository and service methods.
var (
	ErrValidation             = errors.New("validation failed")
	ErrProjectNotFound        = errors.New("project not found")
	ErrProjectArchived        = errors.New("project is archived and read-only")
	ErrRequestNotFound        = errors.New("request not found")
	ErrNotSubmitter           = errors.New("only the original submitter can modify or withdraw this request")
	ErrRequestNotEditable     = errors.New("requests can only be edited while in Submitted status")
	ErrRequestNotWithdrawable = errors.New("requests can only be withdrawn while in Submitted status")
)

// Request represents a project-scoped client request enriched with read-only
// Google profile attribution for the submitter and the active comment count.
type Request struct {
	ID                   uuid.UUID
	ProjectID            uuid.UUID
	SubmittedBy          uuid.UUID
	SubmittedByName      string
	SubmittedByAvatarURL string
	Title                string
	Description          string
	RequestType          RequestType
	ReferenceURL         *string
	Status               RequestStatus
	DeclineReason        *string
	StatusUpdatedBy      *uuid.UUID
	StatusUpdatedByName  *string
	StatusUpdatedAt      *time.Time
	WithdrawnAt          *time.Time
	CommentCount         int
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ListRequestsFilter carries optional validated filters for listing a project's
// non-withdrawn requests, including incremental reconnect catch-up via Since.
type ListRequestsFilter struct {
	Status *RequestStatus
	Type   *RequestType
	Since  *time.Time
}

// ListRequestsResult bundles active requests returned by List alongside any
// request IDs withdrawn after Since (when Since is set) and the UTC server time.
type ListRequestsResult struct {
	Requests     []Request
	WithdrawnIDs []uuid.UUID
	ServerTime   time.Time
}

// TransitionStatusInput holds validated fields for a Developer/Owner status
// transition across Reqora's 6 Kanban workflow statuses.
type TransitionStatusInput struct {
	Status        RequestStatus
	DeclineReason *string
}

// TransitionStatusResult reports the resulting Request, its prior workflow
// status, and whether the transition mutated persisted state (false on no-op).
type TransitionStatusResult struct {
	Request        Request
	PreviousStatus RequestStatus
	Changed        bool
}

// CreateRequestInput holds validated and sanitized fields for creating a new
// project request.
type CreateRequestInput struct {
	Title        string
	Description  string
	RequestType  RequestType
	ReferenceURL *string
}

// UpdateRequestInput holds optional validated fields for a partial PATCH update
// on a Submitted request owned by the caller.
type UpdateRequestInput struct {
	Title           *string
	Description     *string
	RequestType     *RequestType
	ReferenceURLSet bool
	ReferenceURL    *string
}

// HasChanges reports whether at least one editable field was provided.
func (u UpdateRequestInput) HasChanges() bool {
	return u.Title != nil || u.Description != nil || u.RequestType != nil || u.ReferenceURLSet
}

// RequestDTO is the client-safe JSON wire representation of a project request.
// Intentionally omits any priority, urgency, or severity fields.
type RequestDTO struct {
	ID                   string        `json:"id"`
	ProjectID            string        `json:"project_id"`
	SubmittedBy          string        `json:"submitted_by"`
	SubmittedByName      string        `json:"submitted_by_name"`
	SubmittedByAvatarURL string        `json:"submitted_by_avatar_url"`
	Title                string        `json:"title"`
	Description          string        `json:"description"`
	RequestType          RequestType   `json:"request_type"`
	ReferenceURL         *string       `json:"reference_url"`
	Status               RequestStatus `json:"status"`
	DeclineReason        *string       `json:"decline_reason"`
	StatusUpdatedBy      *string       `json:"status_updated_by"`
	StatusUpdatedByName  *string       `json:"status_updated_by_name"`
	StatusUpdatedAt      *time.Time    `json:"status_updated_at"`
	WithdrawnAt          *time.Time    `json:"withdrawn_at"`
	CommentCount         int           `json:"comment_count"`
	CanEdit              bool          `json:"can_edit"`
	CanWithdraw          bool          `json:"can_withdraw"`
	CreatedAt            time.Time     `json:"created_at"`
	UpdatedAt            time.Time     `json:"updated_at"`
}

// ToDTO converts a domain Request into its viewer-scoped JSON representation,
// computing CanEdit and CanWithdraw strictly from submitter identity, Submitted
// status, active (non-withdrawn) state, and active (non-archived) project state.
func (r Request) ToDTO(viewerID uuid.UUID, projectArchived bool) RequestDTO {
	var statusUpdatedBy *string
	if r.StatusUpdatedBy != nil {
		s := r.StatusUpdatedBy.String()
		statusUpdatedBy = &s
	}

	var statusUpdatedAt *time.Time
	if r.StatusUpdatedAt != nil {
		utc := r.StatusUpdatedAt.UTC()
		statusUpdatedAt = &utc
	}

	var withdrawnAt *time.Time
	if r.WithdrawnAt != nil {
		utc := r.WithdrawnAt.UTC()
		withdrawnAt = &utc
	}

	canModify := !projectArchived &&
		r.WithdrawnAt == nil &&
		r.Status == StatusSubmitted &&
		r.SubmittedBy == viewerID

	return RequestDTO{
		ID:                   r.ID.String(),
		ProjectID:            r.ProjectID.String(),
		SubmittedBy:          r.SubmittedBy.String(),
		SubmittedByName:      r.SubmittedByName,
		SubmittedByAvatarURL: r.SubmittedByAvatarURL,
		Title:                r.Title,
		Description:          r.Description,
		RequestType:          r.RequestType,
		ReferenceURL:         r.ReferenceURL,
		Status:               r.Status,
		DeclineReason:        r.DeclineReason,
		StatusUpdatedBy:      statusUpdatedBy,
		StatusUpdatedByName:  r.StatusUpdatedByName,
		StatusUpdatedAt:      statusUpdatedAt,
		WithdrawnAt:          withdrawnAt,
		CommentCount:         r.CommentCount,
		CanEdit:              canModify,
		CanWithdraw:          canModify,
		CreatedAt:            r.CreatedAt.UTC(),
		UpdatedAt:            r.UpdatedAt.UTC(),
	}
}
