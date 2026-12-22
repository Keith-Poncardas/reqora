package audit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// DefaultListLimit is the default page size for Owner audit log queries.
	DefaultListLimit = 25
	// MaxListLimit caps a single keyset-paginated audit log response.
	MaxListLimit = 100
)

// ErrValidation is the sentinel error wrapped by ValidationError so HTTP
// handlers can map query parameter validation failures to HTTP 400.
var ErrValidation = errors.New("audit query validation failed")

// ValidationError carries a safe, client-facing validation message while
// unwrapping to ErrValidation.
type ValidationError struct {
	Message string
}

// Error returns the client-safe validation failure message.
func (e ValidationError) Error() string {
	return e.Message
}

// Unwrap supports errors.Is(err, ErrValidation).
func (e ValidationError) Unwrap() error {
	return ErrValidation
}

// ListFilter carries validated filter and UUIDv7 keyset cursor pagination
// parameters for querying the append-only audit_logs table.
type ListFilter struct {
	BeforeID  *uuid.UUID
	Limit     int
	EventType string
	ProjectID *uuid.UUID
	ActorID   *uuid.UUID
	From      *time.Time
	To        *time.Time
}

// Entry represents a single persisted audit_logs row enriched with optional
// joined actor and project display metadata for the Owner Audit Log viewer.
type Entry struct {
	ID             uuid.UUID
	EventType      EventType
	ActorID        *uuid.UUID
	ActorName      *string
	ActorEmail     *string
	ActorAvatarURL *string
	ActorRole      *string
	ProjectID      *uuid.UUID
	ProjectName    *string
	TargetType     *string
	TargetID       *uuid.UUID
	IPAddress      *string
	UserAgent      *string
	Metadata       map[string]any
	CreatedAt      time.Time
}

// ListResult holds one keyset-paginated page of audit log entries.
type ListResult struct {
	Entries    []Entry
	NextCursor *uuid.UUID
	HasMore    bool
	ServerTime time.Time
}

// Reader defines the read-only query contract for Owner audit log inspection.
type Reader interface {
	List(ctx context.Context, filter ListFilter) (ListResult, error)
}

// CanonicalEventTypes returns the ordered list of structured dot-code event
// types emitted across Reqora.
func CanonicalEventTypes() []EventType {
	return []EventType{
		EventAuthLoginSuccess,
		EventAuthLoginFailure,
		EventAuthLogout,
		EventRoleChanged,
		EventProjectCreated,
		EventProjectUpdated,
		EventProjectArchived,
		EventProjectUnarchived,
		EventProjectDeleted,
		EventInviteCreated,
		EventInviteRotated,
		EventInviteRevoked,
		EventAccessRequested,
		EventAccessApproved,
		EventAccessDeclined,
		EventMemberAdded,
		EventMemberRemoved,
		EventRequestCreated,
		EventRequestUpdated,
		EventRequestWithdrawn,
		EventRequestStatusChanged,
		EventRequestCommentCreated,
		EventRequestCommentDeleted,
		EventSecurityRateLimitExceeded,
		EventSecurityCSRFFailed,
		EventSecurityInvalidOrigin,
		EventSecurityTurnstileFailed,
		EventSecurityWSTicketInvalid,
		EventSecurityAlertSent,
	}
}

// ValidateEventTypeFilter validates an optional event_type query filter,
// permitting structured lowercase dot-codes (letters, digits, '.', '_', '-').
func ValidateEventTypeFilter(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > MaxEventTypeLength {
		return "", ValidationError{
			Message: fmt.Sprintf("event_type must be at most %d characters.", MaxEventTypeLength),
		}
	}
	for i, r := range trimmed {
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		isSep := r == '.' || r == '_' || r == '-'
		if i == 0 && !(isLower || isDigit) {
			return "", ValidationError{
				Message: "event_type must be a valid lowercase dot-code (e.g. auth.login_failure).",
			}
		}
		if !(isLower || isDigit || isSep) {
			return "", ValidationError{
				Message: "event_type must be a valid lowercase dot-code (e.g. auth.login_failure).",
			}
		}
	}
	return trimmed, nil
}

// ValidateListFilter validates and normalizes a ListFilter, applying default
// page sizing and verifying date range order and UUID/event_type invariants.
func ValidateListFilter(filter ListFilter) (ListFilter, error) {
	out := filter
	if out.Limit == 0 {
		out.Limit = DefaultListLimit
	}
	if out.Limit < 1 || out.Limit > MaxListLimit {
		return ListFilter{}, ValidationError{
			Message: fmt.Sprintf("limit must be between 1 and %d.", MaxListLimit),
		}
	}

	cleanEventType, err := ValidateEventTypeFilter(out.EventType)
	if err != nil {
		return ListFilter{}, err
	}
	out.EventType = cleanEventType

	if out.BeforeID != nil && *out.BeforeID == uuid.Nil {
		return ListFilter{}, ValidationError{Message: "before must be a valid UUID."}
	}
	if out.ProjectID != nil && *out.ProjectID == uuid.Nil {
		return ListFilter{}, ValidationError{Message: "project_id must be a valid UUID."}
	}
	if out.ActorID != nil && *out.ActorID == uuid.Nil {
		return ListFilter{}, ValidationError{Message: "actor_id must be a valid UUID."}
	}

	if out.From != nil {
		utc := out.From.UTC()
		out.From = &utc
	}
	if out.To != nil {
		utc := out.To.UTC()
		out.To = &utc
	}
	if out.From != nil && out.To != nil && out.From.After(*out.To) {
		return ListFilter{}, ValidationError{
			Message: "from must be earlier than or equal to to.",
		}
	}

	return out, nil
}
