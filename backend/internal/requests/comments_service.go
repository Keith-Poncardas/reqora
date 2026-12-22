package requests

import (
	"context"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
)

// ListComments returns all active (non-deleted) clarification comments for a
// non-withdrawn request scoped strictly to projectID in chronological order.
func (s *Service) ListComments(ctx context.Context, projectID, requestID uuid.UUID) ([]RequestComment, error) {
	items, err := s.repo.ListComments(ctx, projectID, requestID)
	if err != nil {
		return nil, err
	}
	if items == nil {
		return make([]RequestComment, 0), nil
	}
	return items, nil
}

// CreateComment validates and sanitizes rawBody, persists a new per-request
// comment inside an active-project transaction, appends a request.comment_created
// audit record (without storing raw 4000-rune bodies in metadata), and invokes
// OnCommentCreated for Phase 4 real-time sync and offline debounced emails.
func (s *Service) CreateComment(ctx context.Context, actorID, projectID, requestID uuid.UUID, rawBody string, meta RequestMeta) (CreateCommentResult, error) {
	body, err := SanitizeCommentBody(rawBody)
	if err != nil {
		return CreateCommentResult{}, err
	}

	res, err := s.repo.CreateComment(ctx, projectID, requestID, actorID, body, s.now())
	if err != nil {
		return CreateCommentResult{}, err
	}

	s.recordCommentAudit(ctx, actorID, projectID, audit.EventRequestCommentCreated, res.Comment.ID, requestID, meta)

	if s.OnCommentCreated != nil {
		s.OnCommentCreated(ctx, res.Comment, res.CommentCount)
	}
	return res, nil
}

// DeleteComment enforces author-only soft-deletion of a per-request comment on
// an active project, appends a request.comment_deleted audit record, and
// invokes OnCommentDeleted for Phase 4 live WebSocket synchronization.
func (s *Service) DeleteComment(ctx context.Context, actorID, projectID, requestID, commentID uuid.UUID, meta RequestMeta) (DeleteCommentResult, error) {
	res, err := s.repo.SoftDeleteComment(ctx, projectID, requestID, commentID, actorID, s.now())
	if err != nil {
		return DeleteCommentResult{}, err
	}

	s.recordCommentAudit(ctx, actorID, projectID, audit.EventRequestCommentDeleted, res.DeletedCommentID, requestID, meta)

	if s.OnCommentDeleted != nil {
		s.OnCommentDeleted(ctx, projectID, requestID, res.DeletedCommentID, actorID, res.CommentCount)
	}
	return res, nil
}

// recordCommentAudit writes a best-effort append-only audit_logs record for
// comment creation or author soft-deletion without persisting raw comment text.
func (s *Service) recordCommentAudit(ctx context.Context, actorID, projectID uuid.UUID, eventType audit.EventType, commentID, requestID uuid.UUID, meta RequestMeta) {
	if s.audit == nil {
		return
	}
	s.audit.RecordBestEffort(ctx, audit.Event{
		ActorID:    &actorID,
		ProjectID:  &projectID,
		EventType:  eventType,
		TargetType: "request_comment",
		TargetID:   &commentID,
		IPAddress:  meta.IPAddress,
		UserAgent:  meta.UserAgent,
		Metadata: map[string]any{
			"request_id": requestID.String(),
		},
		CreatedAt: s.now(),
	})
}
