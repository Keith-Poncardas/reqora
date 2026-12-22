package realtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/chat"
	"reqora/backend/internal/config"
)

type stubChatRepo struct {
	msg     chat.ChatMessage
	receipt chat.ChatReadReceipt
}

func (s *stubChatRepo) ListMessages(_ context.Context, _ chat.ListMessagesInput) (chat.ListMessagesResult, error) {
	return chat.ListMessagesResult{}, nil
}
func (s *stubChatRepo) CreateMessage(_ context.Context, projectID, senderID uuid.UUID, body string, now time.Time) (chat.ChatMessage, chat.ChatReadReceipt, error) {
	m := s.msg
	m.ProjectID = projectID
	m.SenderID = senderID
	m.Body = body
	m.CreatedAt = now
	r := s.receipt
	r.ProjectID = projectID
	r.UserID = senderID
	r.LastReadMessageID = &m.ID
	r.LastReadAt = now
	return m, r, nil
}
func (s *stubChatRepo) UpdateMessage(_ context.Context, projectID, messageID, actorID uuid.UUID, body string, now time.Time) (chat.ChatMessage, bool, error) {
	m := s.msg
	m.ID = messageID
	m.ProjectID = projectID
	m.SenderID = actorID
	m.Body = body
	ts := now
	m.EditedAt = &ts
	return m, true, nil
}
func (s *stubChatRepo) SoftDeleteMessage(_ context.Context, projectID, messageID, actorID uuid.UUID, now time.Time) (chat.ChatMessage, error) {
	m := s.msg
	m.ID = messageID
	m.ProjectID = projectID
	m.SenderID = actorID
	m.Body = "should never leak over ws"
	ts := now
	m.DeletedAt = &ts
	return m, nil
}
func (s *stubChatRepo) UpsertReadReceipt(_ context.Context, projectID, userID, lastReadID uuid.UUID, now time.Time) (chat.UpsertReadReceiptResult, error) {
	r := s.receipt
	r.ProjectID = projectID
	r.UserID = userID
	r.LastReadMessageID = &lastReadID
	r.LastReadAt = now
	return chat.UpsertReadReceiptResult{Receipt: r, Advanced: true}, nil
}

func dialAuthedWS(t *testing.T, h *wsTestHarness, st *memSessionState) *websocket.Conn {
	t.Helper()
	tok := h.issueTicket(st)
	conn, _, err := h.dialWS(tok.Ticket, h.origin)
	if err != nil {
		t.Fatalf("dialWS failed: %v", err)
	}
	ev := readEvent(t, conn)
	if ev.Type != TypeConnected {
		t.Fatalf("expected connected event, got %q", ev.Type)
	}
	return conn
}

func writeClientMsg(t *testing.T, conn *websocket.Conn, msg ClientMessage) {
	t.Helper()
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal client msg: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("write ws message: %v", err)
	}
}

func readEventMatching(t *testing.T, conn *websocket.Conn, wantType string) Event {
	t.Helper()
	for range 6 {
		ev := readEvent(t, conn)
		if ev.Type == wantType {
			return ev
		}
	}
	t.Fatalf("did not receive event type %q", wantType)
	return Event{}
}

func TestChatBridge_LiveChatEventsMaskingAndZeroDBTyping(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{})

	dev := h.addUser("Maya", auth.RoleDeveloper)
	client := h.addUser("Alex", auth.RoleClient)
	outsider := h.addUser("Outsider", auth.RoleClient)

	projID := uuid.New()
	otherProjID := uuid.New()
	h.access.grant(projID, dev.user.ID, auth.RoleDeveloper)
	h.access.grant(projID, client.user.ID, auth.RoleClient)
	h.access.grant(otherProjID, outsider.user.ID, auth.RoleClient)

	msgID := uuid.New()
	chatRepo := &stubChatRepo{
		msg: chat.ChatMessage{
			ID:              msgID,
			SenderName:      dev.user.FullName,
			SenderAvatarURL: dev.user.AvatarURL,
			SenderRole:      "developer",
		},
		receipt: chat.ChatReadReceipt{
			FullName:  dev.user.FullName,
			AvatarURL: dev.user.AvatarURL,
		},
	}
	chatSvc, err := chat.NewService(chat.ServiceDeps{Repo: chatRepo})
	if err != nil {
		t.Fatalf("chat.NewService: %v", err)
	}
	BindChatHooks(h.hub, chatSvc)

	devConn := dialAuthedWS(t, h, dev)
	defer devConn.Close(websocket.StatusNormalClosure, "done")
	clientConn := dialAuthedWS(t, h, client)
	defer clientConn.Close(websocket.StatusNormalClosure, "done")
	outsiderConn := dialAuthedWS(t, h, outsider)
	defer outsiderConn.Close(websocket.StatusNormalClosure, "done")

	// Subscribe dev and client to projID; outsider to otherProjID.
	writeClientMsg(t, devConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: projID.String()})
	_ = readEventMatching(t, devConn, TypeProjectSubscribed)
	writeClientMsg(t, clientConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: projID.String()})
	_ = readEventMatching(t, clientConn, TypeProjectSubscribed)
	writeClientMsg(t, outsiderConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: otherProjID.String()})
	_ = readEventMatching(t, outsiderConn, TypeProjectSubscribed)

	// 1. Create message -> client receives chat.message_created and chat.read_receipt.
	if _, err := chatSvc.CreateMessage(context.Background(), projID, dev.user.ID, "Hello team!"); err != nil {
		t.Fatalf("CreateMessage: %v", err)
	}
	evCreated := readEventMatching(t, clientConn, TypeChatMessageCreated)
	rawCreated, _ := json.Marshal(evCreated.Payload)
	if !strings.Contains(string(rawCreated), "Hello team!") || !strings.Contains(string(rawCreated), "Maya") {
		t.Fatalf("unexpected chat.message_created payload: %s", string(rawCreated))
	}
	_ = readEventMatching(t, clientConn, TypeChatReadReceipt)

	// 2. Edit message -> client receives chat.message_updated.
	if _, err := chatSvc.UpdateMessage(context.Background(), projID, msgID, dev.user.ID, "Hello updated!"); err != nil {
		t.Fatalf("UpdateMessage: %v", err)
	}
	evUpdated := readEventMatching(t, clientConn, TypeChatMessageUpdated)
	rawUpdated, _ := json.Marshal(evUpdated.Payload)
	if !strings.Contains(string(rawUpdated), "Hello updated!") || !strings.Contains(string(rawUpdated), "edited_at") {
		t.Fatalf("unexpected chat.message_updated payload: %s", string(rawUpdated))
	}

	// 3. Soft-delete -> client receives chat.message_deleted with body strictly masked to "".
	if _, err := chatSvc.DeleteMessage(context.Background(), projID, msgID, dev.user.ID); err != nil {
		t.Fatalf("DeleteMessage: %v", err)
	}
	evDeleted := readEventMatching(t, clientConn, TypeChatMessageDeleted)
	rawDeleted, _ := json.Marshal(evDeleted.Payload)
	var delPayload ChatMessageEventPayload
	if err := json.Unmarshal(rawDeleted, &delPayload); err != nil {
		t.Fatalf("unmarshal deleted payload: %v", err)
	}
	if !delPayload.Message.IsDeleted || delPayload.Message.Body != "" {
		t.Fatalf("deleted WS broadcast leaked body: %+v", delPayload.Message)
	}

	// 4. Read receipt update broadcasts chat.read_receipt.
	if _, err := chatSvc.UpsertReadReceipt(context.Background(), projID, client.user.ID, msgID); err != nil {
		t.Fatalf("UpsertReadReceipt: %v", err)
	}
	evReceipt := readEventMatching(t, devConn, TypeChatReadReceipt)
	rawReceipt, _ := json.Marshal(evReceipt.Payload)
	if !strings.Contains(string(rawReceipt), msgID.String()) {
		t.Fatalf("unexpected chat.read_receipt payload: %s", string(rawReceipt))
	}

	// 5. Ephemeral chat.typing: unsubscribed outsider targeting projID receives forbidden error.
	writeClientMsg(t, outsiderConn, ClientMessage{
		Type:      TypeChatTyping,
		ProjectID: projID.String(),
		Payload:   json.RawMessage(`{"is_typing":true}`),
	})
	errEv := readEventMatching(t, outsiderConn, TypeError)
	rawErr, _ := json.Marshal(errEv.Payload)
	if !strings.Contains(string(rawErr), "forbidden") {
		t.Fatalf("expected forbidden error for unsubscribed typing, got %s", string(rawErr))
	}

	// 6. Subscribed dev sends chat.typing=true -> client receives it; immediate duplicate is throttled; is_typing=false passes immediately.
	writeClientMsg(t, devConn, ClientMessage{
		Type:      TypeChatTyping,
		ProjectID: projID.String(),
		Payload:   json.RawMessage(`{"is_typing":true}`),
	})
	typingEv := readEventMatching(t, clientConn, TypeChatTyping)
	rawTyping, _ := json.Marshal(typingEv.Payload)
	var typingPayload ChatTypingBroadcastPayload
	if err := json.Unmarshal(rawTyping, &typingPayload); err != nil {
		t.Fatalf("unmarshal typing payload: %v", err)
	}
	if !typingPayload.IsTyping || typingPayload.UserName != "Maya" {
		t.Fatalf("unexpected typing payload: %+v", typingPayload)
	}

	writeClientMsg(t, devConn, ClientMessage{
		Type:      TypeChatTyping,
		ProjectID: projID.String(),
		Payload:   json.RawMessage(`{"is_typing":true}`),
	})
	writeClientMsg(t, devConn, ClientMessage{
		Type:      TypeChatTyping,
		ProjectID: projID.String(),
		Payload:   json.RawMessage(`{"is_typing":false}`),
	})
	stopEv := readEventMatching(t, clientConn, TypeChatTyping)
	rawStop, _ := json.Marshal(stopEv.Payload)
	var stopPayload ChatTypingBroadcastPayload
	_ = json.Unmarshal(rawStop, &stopPayload)
	if stopPayload.IsTyping {
		t.Fatalf("expected throttled second true to be skipped and false delivered next, got %+v", stopPayload)
	}
}
