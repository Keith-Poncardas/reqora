package realtime

import (
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/notifications"
)

// NotificationsBridge adapts *Hub to notifications.RealtimePusher so the
// notifications package can check online presence and push user-scoped real-time
// notification events without creating an import cycle.
type NotificationsBridge struct {
	hub *Hub
}

// NewNotificationsBridge constructs a NotificationsBridge backed by hub.
func NewNotificationsBridge(hub *Hub) *NotificationsBridge {
	return &NotificationsBridge{hub: hub}
}

// IsUserOnline reports whether userID currently has at least one active
// multiplexed WebSocket connection.
func (b *NotificationsBridge) IsUserOnline(userID uuid.UUID) bool {
	if b == nil || b.hub == nil {
		return false
	}
	return b.hub.IsUserOnline(userID)
}

// PushNotificationCreated delivers a live notification.created frame to all
// active WebSocket connections belonging to recipientID.
func (b *NotificationsBridge) PushNotificationCreated(recipientID uuid.UUID, projectID *uuid.UUID, dto notifications.NotificationDTO, unreadCount int) {
	if b == nil || b.hub == nil || recipientID == uuid.Nil {
		return
	}
	b.hub.SendToUser(recipientID, NewEvent(
		TypeNotificationCreated,
		projectID,
		NotificationCreatedPayload{
			Notification: dto,
			UnreadCount:  unreadCount,
		},
	))
}

// PushNotificationRead synchronizes a single read notification across all
// open browser tabs belonging to recipientID.
func (b *NotificationsBridge) PushNotificationRead(recipientID uuid.UUID, notificationID uuid.UUID, readAt time.Time, unreadCount int) {
	if b == nil || b.hub == nil || recipientID == uuid.Nil {
		return
	}
	b.hub.SendToUser(recipientID, NewEvent(
		TypeNotificationRead,
		nil,
		NotificationReadPayload{
			NotificationID: notificationID.String(),
			ReadAt:         readAt.UTC(),
			UnreadCount:    unreadCount,
		},
	))
}

// PushNotificationReadAll synchronizes mark-all-as-read across all open
// browser tabs belonging to recipientID.
func (b *NotificationsBridge) PushNotificationReadAll(recipientID uuid.UUID, readAt time.Time) {
	if b == nil || b.hub == nil || recipientID == uuid.Nil {
		return
	}
	b.hub.SendToUser(recipientID, NewEvent(
		TypeNotificationReadAll,
		nil,
		NotificationReadAllPayload{
			ReadAt:      readAt.UTC(),
			UnreadCount: 0,
		},
	))
}
