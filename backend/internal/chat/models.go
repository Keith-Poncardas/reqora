// Package chat implements Reqora's project-isolated real-time group chat
// domain models, plain-text validation, UUIDv7 keyset cursor pagination,
// author-only editing and soft-deletion, monotonic O(members) read-receipt
// watermarks, and HTTP handlers.
package chat

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxMessageBodyRunes matches chk_chat_messages_body in PostgreSQL.
	MaxMessageBodyRunes = 4000
	// DefaultPageLimit is the default number of messages returned per page.
	DefaultPageLimit = 50
	// MaxPageLimit caps per-request pagination size to protect Neon/Render budgets.
	MaxPageLimit = 100
)

var (
	// ErrMessageNotFound indicates the requested chat message does not exist in
	// the specified project.
	ErrMessageNotFound = errors.New("chat message not found")
	// ErrMessageForbidden indicates the caller is not the author of the message
	// and therefore cannot edit or soft-delete it.
	ErrMessageForbidden = errors.New("only the message author can modify or delete this message")
	// ErrMessageDeleted indicates the message has already been soft-deleted and
	// can no longer be edited or deleted again.
	ErrMessageDeleted = errors.New("chat message has already been deleted")
	// ErrProjectArchived indicates mutations are rejected because the project is archived.
	ErrProjectArchived = errors.New("project is archived and read-only")
	// ErrValidation wraps user-correctable input validation failures.
	ErrValidation = errors.New("validation error")
)

// ValidationError carries a safe, human-readable validation message returned as 400.
type ValidationError struct {
	Message string
}

// Error returns the safe validation failure reason.
func (e ValidationError) Error() string {
	return e.Message
}

// Unwrap lets callers match ValidationError via errors.Is(err, ErrValidation).
func (e ValidationError) Unwrap() error {
	return ErrValidation
}

// ChatMessage represents a persisted project group chat message hydrated with
// the sender's read-only Google profile metadata and effective project role.
type ChatMessage struct {
	ID              uuid.UUID
	ProjectID       uuid.UUID
	SenderID        uuid.UUID
	SenderName      string
	SenderAvatarURL string
	SenderRole      string
	Body            string
	EditedAt        *time.Time
	DeletedAt       *time.Time
	CreatedAt       time.Time
}

// IsDeleted reports whether this message has been soft-deleted by its author.
func (m ChatMessage) IsDeleted() bool {
	return m.DeletedAt != nil
}

// ChatReadReceipt represents one active project member's monotonic read
// watermark in chat_read_receipts (at most one row per project_id, user_id).
type ChatReadReceipt struct {
	ProjectID         uuid.UUID
	UserID            uuid.UUID
	FullName          string
	AvatarURL         string
	LastReadMessageID *uuid.UUID
	LastReadAt        time.Time
}

// ListMessagesInput specifies keyset cursor pagination parameters for a project.
type ListMessagesInput struct {
	ProjectID uuid.UUID
	BeforeID  *uuid.UUID
	AfterID   *uuid.UUID
	Limit     int
}

// ListMessagesResult bundles chronologically ordered messages, active project
// read receipts, and keyset pagination metadata.
type ListMessagesResult struct {
	Messages     []ChatMessage
	ReadReceipts []ChatReadReceipt
	HasMore      bool
	NextCursor   *uuid.UUID
	ServerTime   time.Time
}

// UpsertReadReceiptResult reports the resulting watermark and whether the
// caller's read position actually moved forward.
type UpsertReadReceiptResult struct {
	Receipt  ChatReadReceipt
	Advanced bool
}

// MessageDTO is the viewer-scoped JSON representation returned by chat REST
// endpoints. Whenever DeletedAt is non-nil, Body is strictly masked to "".
type MessageDTO struct {
	ID              string     `json:"id"`
	ProjectID       string     `json:"project_id"`
	SenderID        string     `json:"sender_id"`
	SenderName      string     `json:"sender_name"`
	SenderAvatarURL string     `json:"sender_avatar_url"`
	SenderRole      string     `json:"sender_role"`
	Body            string     `json:"body"`
	IsDeleted       bool       `json:"is_deleted"`
	EditedAt        *time.Time `json:"edited_at"`
	DeletedAt       *time.Time `json:"deleted_at"`
	CanEdit         bool       `json:"can_edit"`
	CanDelete       bool       `json:"can_delete"`
	CreatedAt       time.Time  `json:"created_at"`
}

// ToDTO converts m into a viewer-scoped REST DTO, enforcing soft-delete body
// masking and author-only edit/delete capability flags.
func (m ChatMessage) ToDTO(viewerID uuid.UUID, projectArchived bool) MessageDTO {
	isDeleted := m.DeletedAt != nil
	body := m.Body
	if isDeleted {
		body = ""
	}
	var editedAt *time.Time
	if m.EditedAt != nil {
		utc := m.EditedAt.UTC()
		editedAt = &utc
	}
	var deletedAt *time.Time
	if m.DeletedAt != nil {
		utc := m.DeletedAt.UTC()
		deletedAt = &utc
	}
	canMutate := !projectArchived && !isDeleted && viewerID != uuid.Nil && m.SenderID == viewerID

	return MessageDTO{
		ID:              m.ID.String(),
		ProjectID:       m.ProjectID.String(),
		SenderID:        m.SenderID.String(),
		SenderName:      m.SenderName,
		SenderAvatarURL: m.SenderAvatarURL,
		SenderRole:      m.SenderRole,
		Body:            body,
		IsDeleted:       isDeleted,
		EditedAt:        editedAt,
		DeletedAt:       deletedAt,
		CanEdit:         canMutate,
		CanDelete:       canMutate,
		CreatedAt:       m.CreatedAt.UTC(),
	}
}

// ReadReceiptDTO is the canonical JSON representation of a member's read watermark.
type ReadReceiptDTO struct {
	ProjectID         string    `json:"project_id"`
	UserID            string    `json:"user_id"`
	FullName          string    `json:"full_name"`
	AvatarURL         string    `json:"avatar_url"`
	LastReadMessageID *string   `json:"last_read_message_id"`
	LastReadAt        time.Time `json:"last_read_at"`
}

// ToDTO converts r into its JSON wire representation.
func (r ChatReadReceipt) ToDTO() ReadReceiptDTO {
	var msgID *string
	if r.LastReadMessageID != nil {
		s := r.LastReadMessageID.String()
		msgID = &s
	}
	return ReadReceiptDTO{
		ProjectID:         r.ProjectID.String(),
		UserID:            r.UserID.String(),
		FullName:          r.FullName,
		AvatarURL:         r.AvatarURL,
		LastReadMessageID: msgID,
		LastReadAt:        r.LastReadAt.UTC(),
	}
}

// CreateMessageRequest defines the strict JSON body for POST .../chat/messages.
type CreateMessageRequest struct {
	Body string `json:"body"`
}

// UpdateMessageRequest defines the strict JSON body for PATCH .../chat/messages/{messageId}.
type UpdateMessageRequest struct {
	Body string `json:"body"`
}

// UpsertReadReceiptRequest defines the strict JSON body for PUT .../chat/read-receipt.
type UpsertReadReceiptRequest struct {
	LastReadMessageID string `json:"last_read_message_id"`
}

// ListMessagesResponse defines the JSON envelope returned by GET .../chat/messages.
type ListMessagesResponse struct {
	Messages     []MessageDTO     `json:"messages"`
	ReadReceipts []ReadReceiptDTO `json:"read_receipts"`
	HasMore      bool             `json:"has_more"`
	NextCursor   *string          `json:"next_cursor"`
	ServerTime   time.Time        `json:"server_time"`
}
