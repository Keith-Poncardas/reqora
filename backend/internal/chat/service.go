package chat

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// ServiceDeps bundles dependencies required to construct a chat Service.
type ServiceDeps struct {
	Repo   Repository
	Logger *slog.Logger
	Now    func() time.Time
}

// Service implements Reqora's project group chat business logic and exposes
// chainable lifecycle callbacks consumed by realtime.BindChatHooks (P4-S2) and
// the notification/SMTP dispatcher (P4-S3).
type Service struct {
	repo   Repository
	logger *slog.Logger
	now    func() time.Time

	// Extension hooks fired after durable PostgreSQL commits.
	OnChatMessageCreated func(ctx context.Context, msg ChatMessage)
	OnChatMessageUpdated func(ctx context.Context, msg ChatMessage)
	OnChatMessageDeleted func(ctx context.Context, msg ChatMessage)
	OnReadReceiptUpdated func(ctx context.Context, receipt ChatReadReceipt)
}

// NewService constructs a validated chat Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("chat service requires a non-nil Repository")
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		repo:   deps.Repo,
		logger: deps.Logger,
		now:    nowFn,
	}, nil
}

// ListMessages validates cursor inputs and returns chronologically ordered
// project chat messages paired with active-member read-receipt watermarks.
func (s *Service) ListMessages(ctx context.Context, input ListMessagesInput) (ListMessagesResult, error) {
	if input.BeforeID != nil && input.AfterID != nil {
		return ListMessagesResult{}, ValidationError{
			Message: "before and after cursors cannot be used together.",
		}
	}
	if input.Limit <= 0 {
		input.Limit = DefaultPageLimit
	}
	if input.Limit > MaxPageLimit {
		return ListMessagesResult{}, ValidationError{
			Message: "limit exceeds maximum page size.",
		}
	}
	res, err := s.repo.ListMessages(ctx, input)
	if err != nil {
		return ListMessagesResult{}, err
	}
	if res.ServerTime.IsZero() {
		res.ServerTime = s.now().UTC()
	}
	return res, nil
}

// CreateMessage validates and persists a new plain-text chat message, advances
// the sender's read-receipt watermark, and invokes downstream realtime/P4-S3 hooks.
func (s *Service) CreateMessage(ctx context.Context, projectID, senderID uuid.UUID, rawBody string) (ChatMessage, error) {
	cleaned, err := SanitizeMessageBody(rawBody)
	if err != nil {
		return ChatMessage{}, err
	}

	msg, receipt, err := s.repo.CreateMessage(ctx, projectID, senderID, cleaned, s.now().UTC())
	if err != nil {
		return ChatMessage{}, err
	}

	if s.OnChatMessageCreated != nil {
		s.OnChatMessageCreated(ctx, msg)
	}
	if s.OnReadReceiptUpdated != nil && receipt.LastReadMessageID != nil {
		s.OnReadReceiptUpdated(ctx, receipt)
	}
	return msg, nil
}

// UpdateMessage validates and updates an author's own non-deleted chat message,
// broadcasting chat.message_updated only when content actually changed.
func (s *Service) UpdateMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID, rawBody string) (ChatMessage, error) {
	cleaned, err := SanitizeMessageBody(rawBody)
	if err != nil {
		return ChatMessage{}, err
	}

	msg, changed, err := s.repo.UpdateMessage(ctx, projectID, messageID, actorID, cleaned, s.now().UTC())
	if err != nil {
		return ChatMessage{}, err
	}

	if changed && s.OnChatMessageUpdated != nil {
		s.OnChatMessageUpdated(ctx, msg)
	}
	return msg, nil
}

// DeleteMessage soft-deletes an author's own active chat message, masks its
// body, and fires OnChatMessageDeleted for real-time project fan-out.
func (s *Service) DeleteMessage(ctx context.Context, projectID, messageID, actorID uuid.UUID) (ChatMessage, error) {
	msg, err := s.repo.SoftDeleteMessage(ctx, projectID, messageID, actorID, s.now().UTC())
	if err != nil {
		return ChatMessage{}, err
	}

	if s.OnChatMessageDeleted != nil {
		s.OnChatMessageDeleted(ctx, msg)
	}
	return msg, nil
}

// UpsertReadReceipt monotonically advances the caller's read watermark for
// projectID and invokes OnReadReceiptUpdated when the watermark moved forward.
func (s *Service) UpsertReadReceipt(ctx context.Context, projectID, userID, lastReadMessageID uuid.UUID) (UpsertReadReceiptResult, error) {
	if lastReadMessageID == uuid.Nil {
		return UpsertReadReceiptResult{}, ValidationError{Message: "last_read_message_id is required."}
	}

	res, err := s.repo.UpsertReadReceipt(ctx, projectID, userID, lastReadMessageID, s.now().UTC())
	if err != nil {
		return UpsertReadReceiptResult{}, err
	}

	if res.Advanced && s.OnReadReceiptUpdated != nil {
		s.OnReadReceiptUpdated(ctx, res.Receipt)
	}
	return res, nil
}
