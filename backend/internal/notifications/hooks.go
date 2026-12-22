package notifications

import (
	"context"

	"github.com/google/uuid"

	"reqora/backend/internal/chat"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/requests"
)

// BindDomainHooks chains Reqora's notification and transactional SMTP email
// dispatchers onto requests, invites, projects, and chat services while
// preserving any previously attached callbacks (such as P4-S1/P4-S2 WebSocket
// broadcast hooks and member room eviction).
func BindDomainHooks(
	svc *Service,
	requestsSvc *requests.Service,
	invitesSvc *invites.Service,
	projectsSvc *projects.Service,
	chatSvc *chat.Service,
) {
	if svc == nil {
		return
	}

	if requestsSvc != nil {
		prevCreated := requestsSvc.OnRequestCreated
		requestsSvc.OnRequestCreated = func(ctx context.Context, req requests.Request) {
			if prevCreated != nil {
				prevCreated(ctx, req)
			}
			svc.NotifyRequestCreated(ctx, req)
		}

		prevStatusChanged := requestsSvc.OnRequestStatusChanged
		requestsSvc.OnRequestStatusChanged = func(ctx context.Context, req requests.Request, previousStatus requests.RequestStatus, actorID uuid.UUID) {
			if prevStatusChanged != nil {
				prevStatusChanged(ctx, req, previousStatus, actorID)
			}
			svc.NotifyRequestStatusChanged(ctx, req, previousStatus, actorID)
		}

		prevCommentCreated := requestsSvc.OnCommentCreated
		requestsSvc.OnCommentCreated = func(ctx context.Context, comment requests.RequestComment, commentCount int) {
			if prevCommentCreated != nil {
				prevCommentCreated(ctx, comment, commentCount)
			}
			svc.NotifyRequestCommented(ctx, comment)
		}
	}

	if invitesSvc != nil {
		invitesSvc.AddAccessRequestedHook(func(ctx context.Context, req invites.AccessRequest) {
			svc.NotifyAccessRequested(ctx, req)
		})
		invitesSvc.AddAccessDecisionHook(func(ctx context.Context, req invites.AccessRequest) {
			svc.NotifyAccessDecision(ctx, req)
		})
	}

	if projectsSvc != nil {
		projectsSvc.AddMemberRemovedHook(func(ctx context.Context, projectID, userID uuid.UUID) {
			svc.NotifyMemberRemoved(ctx, projectID, userID)
		})
	}

	if chatSvc != nil {
		prevChatCreated := chatSvc.OnChatMessageCreated
		chatSvc.OnChatMessageCreated = func(ctx context.Context, msg chat.ChatMessage) {
			if prevChatCreated != nil {
				prevChatCreated(ctx, msg)
			}
			svc.NotifyChatMessage(ctx, msg)
		}
	}
}
