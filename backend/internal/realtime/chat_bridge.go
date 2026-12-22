package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/chat"
)

const (
	// chatTypingThrottleInterval limits repeated is_typing=true broadcasts per
	// (user, project) to prevent fan-out amplification while keeping stop-typing
	// (is_typing=false) instantaneous.
	chatTypingThrottleInterval = 1500 * time.Millisecond
	// chatTypingThrottleTTL bounds in-memory throttle map entries.
	chatTypingThrottleTTL = 30 * time.Second
	// chatTypingMaxEntries caps the in-memory throttle map before pruning.
	chatTypingMaxEntries = 4096
)

// typingThrottleKey uniquely scopes ephemeral typing rate limiting per member and project.
type typingThrottleKey struct {
	projectID uuid.UUID
	userID    uuid.UUID
}

// chatTypingThrottle coordinates thread-safe in-memory throttling for ephemeral
// chat.typing frames with zero database reads or writes.
type chatTypingThrottle struct {
	mu       sync.Mutex
	lastSent map[typingThrottleKey]time.Time
}

// newChatTypingThrottle initializes an empty in-memory typing throttle table.
func newChatTypingThrottle() *chatTypingThrottle {
	return &chatTypingThrottle{
		lastSent: make(map[typingThrottleKey]time.Time),
	}
}

// allow reports whether a typing broadcast for (projectID, userID) should be
// fanned out at now. Stop-typing frames (isTyping=false) always pass and reset
// the entry so restarting typing feels responsive.
func (t *chatTypingThrottle) allow(projectID, userID uuid.UUID, isTyping bool, now time.Time) bool {
	key := typingThrottleKey{projectID: projectID, userID: userID}

	t.mu.Lock()
	defer t.mu.Unlock()

	if !isTyping {
		delete(t.lastSent, key)
		return true
	}

	if prev, ok := t.lastSent[key]; ok && now.Sub(prev) < chatTypingThrottleInterval {
		return false
	}

	if len(t.lastSent) >= chatTypingMaxEntries {
		cutoff := now.Add(-chatTypingThrottleTTL)
		for k, ts := range t.lastSent {
			if ts.Before(cutoff) {
				delete(t.lastSent, k)
			}
		}
		if len(t.lastSent) >= chatTypingMaxEntries {
			clear(t.lastSent)
		}
	}

	t.lastSent[key] = now
	return true
}

// BindChatHooks attaches Hub live group chat broadcasts onto all 4 extension
// hooks of chatSvc (chaining gracefully with downstream P4-S3 listeners) and
// registers the ephemeral, zero-database-write "chat.typing" WebSocket handler.
func BindChatHooks(hub *Hub, svc *chat.Service) {
	if hub == nil {
		return
	}

	if svc != nil {
		prevCreated := svc.OnChatMessageCreated
		svc.OnChatMessageCreated = func(ctx context.Context, msg chat.ChatMessage) {
			if prevCreated != nil {
				prevCreated(ctx, msg)
			}
			projectID := msg.ProjectID
			hub.BroadcastProject(projectID, NewEvent(
				TypeChatMessageCreated,
				&projectID,
				ChatMessageEventPayload{Message: ToChatMessageBroadcastDTO(msg)},
			))
		}

		prevUpdated := svc.OnChatMessageUpdated
		svc.OnChatMessageUpdated = func(ctx context.Context, msg chat.ChatMessage) {
			if prevUpdated != nil {
				prevUpdated(ctx, msg)
			}
			projectID := msg.ProjectID
			hub.BroadcastProject(projectID, NewEvent(
				TypeChatMessageUpdated,
				&projectID,
				ChatMessageEventPayload{Message: ToChatMessageBroadcastDTO(msg)},
			))
		}

		prevDeleted := svc.OnChatMessageDeleted
		svc.OnChatMessageDeleted = func(ctx context.Context, msg chat.ChatMessage) {
			if prevDeleted != nil {
				prevDeleted(ctx, msg)
			}
			projectID := msg.ProjectID
			hub.BroadcastProject(projectID, NewEvent(
				TypeChatMessageDeleted,
				&projectID,
				ChatMessageEventPayload{Message: ToChatMessageBroadcastDTO(msg)},
			))
		}

		prevReceipt := svc.OnReadReceiptUpdated
		svc.OnReadReceiptUpdated = func(ctx context.Context, receipt chat.ChatReadReceipt) {
			if prevReceipt != nil {
				prevReceipt(ctx, receipt)
			}
			projectID := receipt.ProjectID
			hub.BroadcastProject(projectID, NewEvent(
				TypeChatReadReceipt,
				&projectID,
				ChatReadReceiptEventPayload{ReadReceipt: ToChatReadReceiptBroadcastDTO(receipt)},
			))
		}
	}

	throttle := newChatTypingThrottle()
	hub.RegisterMessageHandler(TypeChatTyping, func(_ context.Context, c *Client, msg ClientMessage) {
		projectID, err := uuid.Parse(strings.TrimSpace(msg.ProjectID))
		if err != nil || projectID == uuid.Nil {
			c.sendError(nil, "bad_request", "Valid project_id is required for typing updates.")
			return
		}
		if !hub.IsSubscribed(c, projectID) {
			c.sendError(&projectID, "forbidden", "Access denied for this project.")
			return
		}

		var payload ChatTypingClientPayload
		if len(bytes.TrimSpace(msg.Payload)) == 0 {
			c.sendError(&projectID, "bad_request", "Typing payload is required.")
			return
		}
		dec := json.NewDecoder(bytes.NewReader(msg.Payload))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&payload); err != nil {
			c.sendError(&projectID, "bad_request", "Invalid typing payload.")
			return
		}

		now := hub.now().UTC()
		if !throttle.allow(projectID, c.UserID(), payload.IsTyping, now) {
			return
		}

		hub.BroadcastProject(projectID, Event{
			Type:      TypeChatTyping,
			ProjectID: projectID.String(),
			Timestamp: now,
			Payload: ChatTypingBroadcastPayload{
				UserID:    c.UserID().String(),
				UserName:  c.FullName(),
				AvatarURL: c.AvatarURL(),
				IsTyping:  payload.IsTyping,
			},
		})
	})
}
