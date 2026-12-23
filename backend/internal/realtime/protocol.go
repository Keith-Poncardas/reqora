package realtime

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/chat"
	"reqora/backend/internal/requests"
)

// Canonical server-to-client and client-to-server WebSocket event/message types.
const (
	// Client -> Server commands.
	TypeProjectSubscribe   = "project.subscribe"
	TypeProjectUnsubscribe = "project.unsubscribe"
	TypePing               = "ping"
	TypeChatTyping         = "chat.typing"

	// Server -> Client lifecycle & control events.
	TypeConnected            = "connected"
	TypePong                 = "pong"
	TypeProjectSubscribed    = "project.subscribed"
	TypeProjectUnsubscribed  = "project.unsubscribed"
	TypeProjectAccessGranted = "project.access_granted"
	TypeProjectAccessRevoked = "project.access_revoked"
	TypeAccessRequestCreated = "access_request.created"
	TypeAccessRequestUpdated = "access_request.updated"
	TypeError                = "error"

	// Server -> Client live Kanban & per-request comment events (P4-S1).
	TypeRequestCreated        = "request.created"
	TypeRequestUpdated        = "request.updated"
	TypeRequestWithdrawn      = "request.withdrawn"
	TypeRequestStatusChanged  = "request.status_changed"
	TypeRequestCommentCreated = "request.comment_created"
	TypeRequestCommentDeleted = "request.comment_deleted"

	// Server -> Client live project group chat events (P4-S2).
	TypeChatMessageCreated = "chat.message_created"
	TypeChatMessageUpdated = "chat.message_updated"
	TypeChatMessageDeleted = "chat.message_deleted"
	TypeChatReadReceipt    = "chat.read_receipt"

	// Server -> Client user-scoped real-time notification events (P4-S3).
	TypeNotificationCreated = "notification.created"
	TypeNotificationRead    = "notification.read"
	TypeNotificationReadAll = "notification.read_all"
)

// ClientMessage represents a single JSON command frame sent from a browser
// client over the multiplexed WebSocket connection.
type ClientMessage struct {
	Type      string          `json:"type"`
	ProjectID string          `json:"project_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// Event is the canonical JSON envelope broadcast from the server to connected
// WebSocket clients across P4-S1 (Kanban/comments), P4-S2 (chat), and P4-S3 (notifications).
type Event struct {
	Type      string    `json:"type"`
	ProjectID string    `json:"project_id,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload,omitempty"`
}

// NewEvent constructs a UTC-timestamped Event envelope with an optional
// project scope.
func NewEvent(eventType string, projectID *uuid.UUID, payload any) Event {
	ev := Event{
		Type:      eventType,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
	if projectID != nil && *projectID != uuid.Nil {
		ev.ProjectID = projectID.String()
	}
	return ev
}

// ErrorPayload carries a sanitized non-technical error code and message sent
// inside a TypeError WebSocket frame.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ConnectedPayload is delivered immediately after a WebSocket upgrade succeeds.
type ConnectedPayload struct {
	UserID     string    `json:"user_id"`
	ServerTime time.Time `json:"server_time"`
}

// PongPayload responds to an application-level "ping" frame with server UTC time.
type PongPayload struct {
	ServerTime time.Time `json:"server_time"`
}

// ProjectRoomPayload identifies a project room for subscribed/unsubscribed/revoked frames.
type ProjectRoomPayload struct {
	ProjectID string `json:"project_id"`
}

// ProjectAccessGrantedPayload notifies a newly approved client over WebSocket
// that they now have active membership in project_id so their dashboard and
// sidebar refresh immediately without a full-page reload.
type ProjectAccessGrantedPayload struct {
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
	RequestID   string `json:"request_id"`
}

// AccessRequestSyncPayload notifies Owners, assigned Developers, and (on
// decline) the requesting client when a project access request is created or
// reviewed so pending queues, badges, and member rosters stay synchronized.
type AccessRequestSyncPayload struct {
	RequestID   string  `json:"request_id"`
	ProjectID   string  `json:"project_id"`
	ProjectName string  `json:"project_name"`
	UserID      string  `json:"user_id"`
	Status      string  `json:"status"`
	ReviewedBy  *string `json:"reviewed_by,omitempty"`
}

// RequestBroadcastDTO is the viewer-neutral JSON representation of a client
// request broadcast to all subscribed project members. It intentionally omits
// viewer-specific booleans (can_edit, can_withdraw) so one actor's permissions
// are never leaked to other viewers, and strictly omits any priority/urgency fields.
type RequestBroadcastDTO struct {
	ID                   string                 `json:"id"`
	ProjectID            string                 `json:"project_id"`
	SubmittedBy          string                 `json:"submitted_by"`
	SubmittedByName      string                 `json:"submitted_by_name"`
	SubmittedByAvatarURL string                 `json:"submitted_by_avatar_url"`
	Title                string                 `json:"title"`
	Description          string                 `json:"description"`
	RequestType          requests.RequestType   `json:"request_type"`
	ReferenceURL         *string                `json:"reference_url"`
	Status               requests.RequestStatus `json:"status"`
	DeclineReason        *string                `json:"decline_reason"`
	StatusUpdatedBy      *string                `json:"status_updated_by"`
	StatusUpdatedByName  *string                `json:"status_updated_by_name"`
	StatusUpdatedAt      *time.Time             `json:"status_updated_at"`
	CommentCount         int                    `json:"comment_count"`
	CreatedAt            time.Time              `json:"created_at"`
	UpdatedAt            time.Time              `json:"updated_at"`
}

// ToRequestBroadcastDTO converts a domain requests.Request into a viewer-neutral
// broadcast payload matching REST RequestDTO field names.
func ToRequestBroadcastDTO(r requests.Request) RequestBroadcastDTO {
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

	return RequestBroadcastDTO{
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
		CommentCount:         r.CommentCount,
		CreatedAt:            r.CreatedAt.UTC(),
		UpdatedAt:            r.UpdatedAt.UTC(),
	}
}

// CommentBroadcastDTO is the viewer-neutral JSON representation of a
// per-request comment broadcast to all subscribed project members.
type CommentBroadcastDTO struct {
	ID              string    `json:"id"`
	RequestID       string    `json:"request_id"`
	ProjectID       string    `json:"project_id"`
	AuthorID        string    `json:"author_id"`
	AuthorName      string    `json:"author_name"`
	AuthorAvatarURL string    `json:"author_avatar_url"`
	AuthorRole      string    `json:"author_role"`
	Body            string    `json:"body"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// ToCommentBroadcastDTO converts a domain requests.RequestComment into a
// viewer-neutral broadcast payload matching REST RequestCommentDTO field names.
func ToCommentBroadcastDTO(c requests.RequestComment) CommentBroadcastDTO {
	return CommentBroadcastDTO{
		ID:              c.ID.String(),
		RequestID:       c.RequestID.String(),
		ProjectID:       c.ProjectID.String(),
		AuthorID:        c.AuthorID.String(),
		AuthorName:      c.AuthorName,
		AuthorAvatarURL: c.AuthorAvatarURL,
		AuthorRole:      c.AuthorRole,
		Body:            c.Body,
		CreatedAt:       c.CreatedAt.UTC(),
		UpdatedAt:       c.UpdatedAt.UTC(),
	}
}

// RequestEventPayload wraps a RequestBroadcastDTO for request.created and request.updated.
type RequestEventPayload struct {
	Request RequestBroadcastDTO `json:"request"`
}

// RequestWithdrawnPayload identifies a withdrawn request removed from the board.
type RequestWithdrawnPayload struct {
	RequestID string `json:"request_id"`
	ActorID   string `json:"actor_id"`
}

// RequestStatusChangedPayload carries the transitioned request plus prior status and actor.
type RequestStatusChangedPayload struct {
	Request        RequestBroadcastDTO    `json:"request"`
	PreviousStatus requests.RequestStatus `json:"previous_status"`
	ActorID        string                 `json:"actor_id"`
}

// RequestCommentCreatedPayload carries a newly created comment and authoritative parent summary.
type RequestCommentCreatedPayload struct {
	Comment          CommentBroadcastDTO `json:"comment"`
	CommentCount     int                 `json:"comment_count"`
	RequestUpdatedAt time.Time           `json:"request_updated_at"`
}

// RequestCommentDeletedPayload carries a soft-deleted comment ID and authoritative parent summary.
type RequestCommentDeletedPayload struct {
	RequestID        string    `json:"request_id"`
	CommentID        string    `json:"comment_id"`
	ActorID          string    `json:"actor_id"`
	CommentCount     int       `json:"comment_count"`
	RequestUpdatedAt time.Time `json:"request_updated_at"`
}

// ChatMessageBroadcastDTO is the viewer-neutral JSON representation of a
// project group chat message broadcast over WebSocket. Viewer-specific
// permissions (can_edit, can_delete) are derived locally on the frontend, and
// soft-deleted bodies are strictly masked to "".
type ChatMessageBroadcastDTO struct {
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
	CreatedAt       time.Time  `json:"created_at"`
}

// ToChatMessageBroadcastDTO converts a domain chat.ChatMessage into a
// viewer-neutral broadcast payload with guaranteed soft-delete body masking.
func ToChatMessageBroadcastDTO(m chat.ChatMessage) ChatMessageBroadcastDTO {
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
	return ChatMessageBroadcastDTO{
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
		CreatedAt:       m.CreatedAt.UTC(),
	}
}

// ChatReadReceiptBroadcastDTO represents a member's updated read watermark.
type ChatReadReceiptBroadcastDTO struct {
	ProjectID         string    `json:"project_id"`
	UserID            string    `json:"user_id"`
	FullName          string    `json:"full_name"`
	AvatarURL         string    `json:"avatar_url"`
	LastReadMessageID *string   `json:"last_read_message_id"`
	LastReadAt        time.Time `json:"last_read_at"`
}

// ToChatReadReceiptBroadcastDTO converts a domain chat.ChatReadReceipt into
// its WebSocket broadcast representation.
func ToChatReadReceiptBroadcastDTO(r chat.ChatReadReceipt) ChatReadReceiptBroadcastDTO {
	var msgID *string
	if r.LastReadMessageID != nil {
		s := r.LastReadMessageID.String()
		msgID = &s
	}
	return ChatReadReceiptBroadcastDTO{
		ProjectID:         r.ProjectID.String(),
		UserID:            r.UserID.String(),
		FullName:          r.FullName,
		AvatarURL:         r.AvatarURL,
		LastReadMessageID: msgID,
		LastReadAt:        r.LastReadAt.UTC(),
	}
}

// ChatMessageEventPayload wraps a ChatMessageBroadcastDTO for chat.message_created,
// chat.message_updated, and chat.message_deleted events.
type ChatMessageEventPayload struct {
	Message ChatMessageBroadcastDTO `json:"message"`
}

// ChatReadReceiptEventPayload wraps a ChatReadReceiptBroadcastDTO for chat.read_receipt events.
type ChatReadReceiptEventPayload struct {
	ReadReceipt ChatReadReceiptBroadcastDTO `json:"read_receipt"`
}

// ChatTypingClientPayload defines the strict client-to-server payload for chat.typing.
type ChatTypingClientPayload struct {
	IsTyping bool `json:"is_typing"`
}

// ChatTypingBroadcastPayload carries ephemeral typing status to subscribed project members.
type ChatTypingBroadcastPayload struct {
	UserID    string `json:"user_id"`
	UserName  string `json:"user_name"`
	AvatarURL string `json:"avatar_url"`
	IsTyping  bool   `json:"is_typing"`
}

// NotificationCreatedPayload wraps a newly persisted notification and the
// recipient's updated unread count for notification.created WS frames.
type NotificationCreatedPayload struct {
	Notification any `json:"notification"`
	UnreadCount  int `json:"unread_count"`
}

// NotificationReadPayload synchronizes single-item read state across open tabs.
type NotificationReadPayload struct {
	NotificationID string    `json:"notification_id"`
	ReadAt         time.Time `json:"read_at"`
	UnreadCount    int       `json:"unread_count"`
}

// NotificationReadAllPayload synchronizes bulk mark-all-read across open tabs.
type NotificationReadAllPayload struct {
	ReadAt      time.Time `json:"read_at"`
	UnreadCount int       `json:"unread_count"`
}
