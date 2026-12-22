package realtime

import (
	"context"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/requests"
)

// BindRequestHooks attaches Hub live Kanban board and per-request comment
// broadcasts onto all 6 extension hooks of requestsSvc, chaining gracefully
// with any previously registered callbacks (such as P4-S3 notifications).
func BindRequestHooks(hub *Hub, svc *requests.Service) {
	if hub == nil || svc == nil {
		return
	}

	prevCreated := svc.OnRequestCreated
	svc.OnRequestCreated = func(ctx context.Context, req requests.Request) {
		if prevCreated != nil {
			prevCreated(ctx, req)
		}
		projectID := req.ProjectID
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestCreated,
			&projectID,
			RequestEventPayload{Request: ToRequestBroadcastDTO(req)},
		))
	}

	prevUpdated := svc.OnRequestUpdated
	svc.OnRequestUpdated = func(ctx context.Context, req requests.Request) {
		if prevUpdated != nil {
			prevUpdated(ctx, req)
		}
		projectID := req.ProjectID
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestUpdated,
			&projectID,
			RequestEventPayload{Request: ToRequestBroadcastDTO(req)},
		))
	}

	prevWithdrawn := svc.OnRequestWithdrawn
	svc.OnRequestWithdrawn = func(ctx context.Context, projectID, requestID, actorID uuid.UUID) {
		if prevWithdrawn != nil {
			prevWithdrawn(ctx, projectID, requestID, actorID)
		}
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestWithdrawn,
			&projectID,
			RequestWithdrawnPayload{
				RequestID: requestID.String(),
				ActorID:   actorID.String(),
			},
		))
	}

	prevStatusChanged := svc.OnRequestStatusChanged
	svc.OnRequestStatusChanged = func(ctx context.Context, req requests.Request, previousStatus requests.RequestStatus, actorID uuid.UUID) {
		if prevStatusChanged != nil {
			prevStatusChanged(ctx, req, previousStatus, actorID)
		}
		projectID := req.ProjectID
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestStatusChanged,
			&projectID,
			RequestStatusChangedPayload{
				Request:        ToRequestBroadcastDTO(req),
				PreviousStatus: previousStatus,
				ActorID:        actorID.String(),
			},
		))
	}

	prevCommentCreated := svc.OnCommentCreated
	svc.OnCommentCreated = func(ctx context.Context, comment requests.RequestComment, commentCount int) {
		if prevCommentCreated != nil {
			prevCommentCreated(ctx, comment, commentCount)
		}
		projectID := comment.ProjectID
		updatedAt := comment.UpdatedAt.UTC()
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestCommentCreated,
			&projectID,
			RequestCommentCreatedPayload{
				Comment:          ToCommentBroadcastDTO(comment),
				CommentCount:     commentCount,
				RequestUpdatedAt: updatedAt,
			},
		))
	}

	prevCommentDeleted := svc.OnCommentDeleted
	svc.OnCommentDeleted = func(ctx context.Context, projectID, requestID, commentID, actorID uuid.UUID, commentCount int) {
		if prevCommentDeleted != nil {
			prevCommentDeleted(ctx, projectID, requestID, commentID, actorID, commentCount)
		}
		hub.BroadcastProject(projectID, NewEvent(
			TypeRequestCommentDeleted,
			&projectID,
			RequestCommentDeletedPayload{
				RequestID:        requestID.String(),
				CommentID:        commentID.String(),
				ActorID:          actorID.String(),
				CommentCount:     commentCount,
				RequestUpdatedAt: time.Now().UTC(),
			},
		))
	}
}
