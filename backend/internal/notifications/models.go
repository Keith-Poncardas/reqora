// Package notifications implements Reqora's persistent real-time in-app
// notification inbox, multi-tab WebSocket push dispatch, recipient-isolated
// REST endpoints, atomic PostgreSQL 15-minute offline email debouncing, and
// provider-agnostic free SMTP transactional email notifications.
//
// Hard Domain Invariant: No priority, urgency, or severity fields or labels
// exist anywhere in notification titles, bodies, emails, or DTOs.
package notifications

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// DefaultPageLimit is the default page size for GET /api/notifications.
	DefaultPageLimit = 20
	// MaxPageLimit bounds keyset-paginated notification queries.
	MaxPageLimit = 50
	// MaxTitleRunes matches chk_notifications_title in PostgreSQL.
	MaxTitleRunes = 200
	// MaxBodyRunes matches chk_notifications_body in PostgreSQL.
	MaxBodyRunes = 1000
	// MaxScopeKeyRunes matches chk_email_debounce_scope_key in PostgreSQL.
	MaxScopeKeyRunes = 200
	// DefaultDebounceWindow is the 15-minute offline-only email debounce window
	// for chat messages and per-request comments.
	DefaultDebounceWindow = 15 * time.Minute
)

// NotificationType matches chk_notifications_type in PostgreSQL.
type NotificationType string

const (
	TypeRequestCreated       NotificationType = "request_created"
	TypeRequestStatusChanged NotificationType = "request_status_changed"
	TypeRequestCommented     NotificationType = "request_commented"
	TypeAccessRequested      NotificationType = "access_requested"
	TypeAccessApproved       NotificationType = "access_approved"
	TypeAccessDeclined       NotificationType = "access_declined"
	TypeChatMessage          NotificationType = "chat_message"
	TypeMemberRemoved        NotificationType = "member_removed"
	TypeSecurityAlert        NotificationType = "security_alert"
)

// EntityType matches chk_notifications_entity_type in PostgreSQL.
type EntityType string

const (
	EntityRequest       EntityType = "request"
	EntityChat          EntityType = "chat"
	EntityAccessRequest EntityType = "access_request"
	EntityProject       EntityType = "project"
)

// ValidationError carries a safe client-facing validation message while
// unwrapping to ErrValidation so handlers map it cleanly to HTTP 400.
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

// Sentinel domain errors returned by notifications repository and service methods.
var (
	ErrValidation           = errors.New("validation failed")
	ErrNotificationNotFound = errors.New("notification not found")
)

// Recipient holds the minimal user attributes required to persist an in-app
// notification and decide whether to dispatch a transactional SMTP email.
type Recipient struct {
	UserID                    uuid.UUID
	Email                     string
	FullName                  string
	EmailNotificationsEnabled bool
}

// Notification represents a persisted notification row joined with optional
// project name and actor display metadata.
type Notification struct {
	ID             uuid.UUID
	RecipientID    uuid.UUID
	ProjectID      *uuid.UUID
	ProjectName    *string
	ActorID        *uuid.UUID
	ActorName      *string
	ActorAvatarURL *string
	Type           NotificationType
	Title          string
	Body           string
	EntityType     *EntityType
	EntityID       *uuid.UUID
	ReadAt         *time.Time
	CreatedAt      time.Time
}

// CreateInput captures validated fields written to the notifications table.
type CreateInput struct {
	RecipientID uuid.UUID
	ProjectID   *uuid.UUID
	ActorID     *uuid.UUID
	Type        NotificationType
	Title       string
	Body        string
	EntityType  *EntityType
	EntityID    *uuid.UUID
}

// ListFilter carries validated UUIDv7 cursor pagination and unread filter
// parameters for GET /api/notifications.
type ListFilter struct {
	BeforeID   *uuid.UUID
	Limit      int
	UnreadOnly bool
}

// ListResult holds one page of notifications, keyset cursor state, and the
// recipient's authoritative unread badge count.
type ListResult struct {
	Notifications []Notification
	UnreadCount   int
	NextCursor    *uuid.UUID
	HasMore       bool
	ServerTime    time.Time
}

// MarkReadResult bundles the updated Notification and refreshed unread count.
type MarkReadResult struct {
	Notification Notification
	UnreadCount  int
}

// MarkAllReadResult reports how many unread notifications were marked read.
type MarkAllReadResult struct {
	MarkedCount int
	UnreadCount int
	ReadAt      time.Time
}

// NotificationDTO is the canonical JSON wire representation returned by REST
// endpoints and pushed inside notification.created WebSocket frames.
type NotificationDTO struct {
	ID             string           `json:"id"`
	ProjectID      *string          `json:"project_id"`
	ProjectName    *string          `json:"project_name"`
	ActorID        *string          `json:"actor_id"`
	ActorName      *string          `json:"actor_name"`
	ActorAvatarURL *string          `json:"actor_avatar_url"`
	Type           NotificationType `json:"type"`
	Title          string           `json:"title"`
	Body           string           `json:"body"`
	EntityType     *EntityType      `json:"entity_type"`
	EntityID       *string          `json:"entity_id"`
	ReadAt         *time.Time       `json:"read_at"`
	CreatedAt      time.Time        `json:"created_at"`
}

// ToDTO converts a domain Notification into its canonical UTC JSON DTO.
func (n Notification) ToDTO() NotificationDTO {
	var projectID *string
	if n.ProjectID != nil && *n.ProjectID != uuid.Nil {
		s := n.ProjectID.String()
		projectID = &s
	}
	var actorID *string
	if n.ActorID != nil && *n.ActorID != uuid.Nil {
		s := n.ActorID.String()
		actorID = &s
	}
	var entityID *string
	if n.EntityID != nil && *n.EntityID != uuid.Nil {
		s := n.EntityID.String()
		entityID = &s
	}
	var readAt *time.Time
	if n.ReadAt != nil {
		utc := n.ReadAt.UTC()
		readAt = &utc
	}
	return NotificationDTO{
		ID:             n.ID.String(),
		ProjectID:      projectID,
		ProjectName:    n.ProjectName,
		ActorID:        actorID,
		ActorName:      n.ActorName,
		ActorAvatarURL: n.ActorAvatarURL,
		Type:           n.Type,
		Title:          n.Title,
		Body:           n.Body,
		EntityType:     n.EntityType,
		EntityID:       entityID,
		ReadAt:         readAt,
		CreatedAt:      n.CreatedAt.UTC(),
	}
}

// ListResponse is the JSON envelope returned by GET /api/notifications.
type ListResponse struct {
	Notifications []NotificationDTO `json:"notifications"`
	UnreadCount   int               `json:"unread_count"`
	NextCursor    *string           `json:"next_cursor"`
	HasMore       bool              `json:"has_more"`
	ServerTime    time.Time         `json:"server_time"`
}

// UnreadCountResponse is the JSON envelope returned by GET /api/notifications/unread-count.
type UnreadCountResponse struct {
	UnreadCount int       `json:"unread_count"`
	ServerTime  time.Time `json:"server_time"`
}

// MarkReadResponse is the JSON envelope returned by PATCH /api/notifications/{notificationId}/read.
type MarkReadResponse struct {
	Notification NotificationDTO `json:"notification"`
	UnreadCount  int             `json:"unread_count"`
}

// MarkAllReadResponse is the JSON envelope returned by POST /api/notifications/read-all.
type MarkAllReadResponse struct {
	MarkedCount int `json:"marked_count"`
	UnreadCount int `json:"unread_count"`
}

// ClampSingleLine strips control characters, collapses whitespace into single
// spaces, and truncates safely to maxRunes (adding an ellipsis when shortened)
// so PostgreSQL CHECK constraints are always satisfied.
func ClampSingleLine(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == '\t' || r == 0 || (r > 0 && r < 0x20) || r == 0x7f {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(cleaned) <= maxRunes {
		return cleaned
	}
	if maxRunes <= 1 {
		runes := []rune(cleaned)
		return string(runes[:maxRunes])
	}
	runes := []rune(cleaned)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// ClampBody normalizes whitespace/control characters while preserving readable
// preview text clamped cleanly to maxRunes.
func ClampBody(raw string, maxRunes int) string {
	return ClampSingleLine(raw, maxRunes)
}
