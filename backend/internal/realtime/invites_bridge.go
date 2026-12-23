package realtime

import (
	"context"

	"github.com/google/uuid"

	"reqora/backend/internal/invites"
)

// ProjectManagersResolver resolves the deduplicated user IDs of all global
// Owners and active project Developers who manage access approvals for
// projectID.
type ProjectManagersResolver func(ctx context.Context, projectID uuid.UUID) ([]uuid.UUID, error)

// BindInviteHooks chains user-scoped real-time invite and approval
// synchronization onto invitesSvc while preserving previously attached hooks
// (such as P4-S3 notifications).
//
// Events emitted:
//   - access_request.created -> all global Owners and active project Developers
//   - project.access_granted -> newly approved client (symmetric with project.access_revoked)
//   - access_request.updated -> all global Owners and active project Developers
//     (and also the requesting client when declined, enabling live updates on
//     the /invite/[token] pending screen)
func BindInviteHooks(hub *Hub, svc *invites.Service, resolveManagers ProjectManagersResolver) {
	if hub == nil || svc == nil {
		return
	}

	svc.AddAccessRequestedHook(func(ctx context.Context, req invites.AccessRequest) {
		if resolveManagers == nil || req.ProjectID == uuid.Nil {
			return
		}
		managers, err := resolveManagers(ctx, req.ProjectID)
		if err != nil {
			if hub.logger != nil {
				hub.logger.Warn("failed to resolve project managers for access_request.created",
					"project_id", req.ProjectID.String(),
					"error", err.Error(),
				)
			}
			return
		}

		projectID := req.ProjectID
		ev := NewEvent(
			TypeAccessRequestCreated,
			&projectID,
			AccessRequestSyncPayload{
				RequestID:   req.ID.String(),
				ProjectID:   req.ProjectID.String(),
				ProjectName: req.ProjectName,
				UserID:      req.UserID.String(),
				Status:      string(req.Status),
			},
		)
		sendToUniqueUsers(hub, managers, ev)
	})

	svc.AddAccessDecisionHook(func(ctx context.Context, req invites.AccessRequest) {
		if req.ProjectID == uuid.Nil {
			return
		}
		projectID := req.ProjectID

		var reviewedBy *string
		if req.ReviewedBy != nil && *req.ReviewedBy != uuid.Nil {
			s := req.ReviewedBy.String()
			reviewedBy = &s
		}

		if req.Status == invites.StatusApproved && req.UserID != uuid.Nil {
			hub.SendToUser(req.UserID, NewEvent(
				TypeProjectAccessGranted,
				&projectID,
				ProjectAccessGrantedPayload{
					ProjectID:   req.ProjectID.String(),
					ProjectName: req.ProjectName,
					RequestID:   req.ID.String(),
				},
			))
		}

		syncEvent := NewEvent(
			TypeAccessRequestUpdated,
			&projectID,
			AccessRequestSyncPayload{
				RequestID:   req.ID.String(),
				ProjectID:   req.ProjectID.String(),
				ProjectName: req.ProjectName,
				UserID:      req.UserID.String(),
				Status:      string(req.Status),
				ReviewedBy:  reviewedBy,
			},
		)

		recipients := make([]uuid.UUID, 0, 4)
		if req.Status == invites.StatusDeclined && req.UserID != uuid.Nil {
			recipients = append(recipients, req.UserID)
		}

		if resolveManagers != nil {
			managers, err := resolveManagers(ctx, req.ProjectID)
			if err != nil {
				if hub.logger != nil {
					hub.logger.Warn("failed to resolve project managers for access_request.updated",
						"project_id", req.ProjectID.String(),
						"error", err.Error(),
					)
				}
			} else {
				recipients = append(recipients, managers...)
			}
		}

		sendToUniqueUsers(hub, recipients, syncEvent)
	})
}

// sendToUniqueUsers delivers ev at most once per valid user UUID.
func sendToUniqueUsers(hub *Hub, userIDs []uuid.UUID, ev Event) {
	if hub == nil || len(userIDs) == 0 {
		return
	}
	seen := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, uid := range userIDs {
		if uid == uuid.Nil {
			continue
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		hub.SendToUser(uid, ev)
	}
}
