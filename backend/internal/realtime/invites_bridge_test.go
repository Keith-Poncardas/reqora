package realtime

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/invites"
)

type stubInvitesRepo struct {
	projectID   uuid.UUID
	projectName string
	inviteID    uuid.UUID
	pendingReq  invites.AccessRequest
}

func (s *stubInvitesRepo) GetActiveInvite(context.Context, uuid.UUID) (*invites.ProjectInvite, error) {
	return nil, nil
}
func (s *stubInvitesRepo) CreateInvite(context.Context, uuid.UUID, uuid.UUID, string, time.Time) (invites.ProjectInvite, error) {
	return invites.ProjectInvite{}, nil
}
func (s *stubInvitesRepo) RotateInvite(context.Context, uuid.UUID, uuid.UUID, string, time.Time) (invites.ProjectInvite, bool, error) {
	return invites.ProjectInvite{}, false, nil
}
func (s *stubInvitesRepo) RevokeInvite(context.Context, uuid.UUID, time.Time) (uuid.UUID, error) {
	return uuid.Nil, nil
}
func (s *stubInvitesRepo) GetInvitePreview(context.Context, string, *uuid.UUID, *auth.GlobalRole) (invites.InvitePreview, error) {
	return invites.InvitePreview{}, nil
}
func (s *stubInvitesRepo) LookupActiveInviteByToken(context.Context, string) (invites.ActiveInviteLookup, error) {
	return invites.ActiveInviteLookup{
		InviteID:        s.inviteID,
		ProjectID:       s.projectID,
		ProjectName:     s.projectName,
		ProjectArchived: false,
	}, nil
}
func (s *stubInvitesRepo) CreateAccessRequest(_ context.Context, _ string, userID uuid.UUID, _ auth.GlobalRole, now time.Time) (invites.AccessRequest, error) {
	req := s.pendingReq
	req.ProjectID = s.projectID
	req.ProjectName = s.projectName
	req.UserID = userID
	req.Status = invites.StatusPending
	req.CreatedAt = now
	return req, nil
}
func (s *stubInvitesRepo) ListProjectAccessRequests(context.Context, uuid.UUID, *invites.AccessRequestStatus) ([]invites.AccessRequest, error) {
	return nil, nil
}
func (s *stubInvitesRepo) ListPendingAccessRequestsForUser(context.Context, uuid.UUID, auth.GlobalRole) ([]invites.AccessRequest, error) {
	return nil, nil
}
func (s *stubInvitesRepo) ApproveAccessRequest(_ context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (invites.AccessRequest, error) {
	req := s.pendingReq
	req.ID = requestID
	req.ProjectID = projectID
	req.ProjectName = s.projectName
	req.Status = invites.StatusApproved
	rev := reviewerID
	ts := now
	req.ReviewedBy = &rev
	req.ReviewedAt = &ts
	return req, nil
}
func (s *stubInvitesRepo) DeclineAccessRequest(_ context.Context, projectID, requestID, reviewerID uuid.UUID, now time.Time) (invites.AccessRequest, error) {
	req := s.pendingReq
	req.ID = requestID
	req.ProjectID = projectID
	req.ProjectName = s.projectName
	req.Status = invites.StatusDeclined
	rev := reviewerID
	ts := now
	req.ReviewedBy = &rev
	req.ReviewedAt = &ts
	return req, nil
}

type alwaysPassTurnstile struct{}

func (alwaysPassTurnstile) Verify(context.Context, string, string) (invites.TurnstileResult, error) {
	return invites.TurnstileResult{Success: true}, nil
}

func decodePayload[T any](t *testing.T, raw any) T {
	t.Helper()
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var out T
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	return out
}

func TestInviteBridge_AccessRequestedApprovedDeclinedAndHookChaining(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{})

	owner := h.addUser("Owner", auth.RoleOwner)
	dev := h.addUser("Dev", auth.RoleDeveloper)
	client := h.addUser("Client", auth.RoleClient)
	outsider := h.addUser("Outsider", auth.RoleClient)

	projID := uuid.New()
	reqID := uuid.New()

	repo := &stubInvitesRepo{
		projectID:   projID,
		projectName: "Inventory System",
		inviteID:    uuid.New(),
		pendingReq: invites.AccessRequest{
			ID:       reqID,
			UserID:   client.user.ID,
			Email:    client.user.Email,
			FullName: client.user.FullName,
		},
	}

	var (
		prevRequestedCalled bool
		prevDecisionCalls   int
	)
	invitesSvc, err := invites.NewService(invites.ServiceDeps{
		Repo:      repo,
		Turnstile: alwaysPassTurnstile{},
		OnAccessRequested: func(context.Context, invites.AccessRequest) {
			prevRequestedCalled = true
		},
		OnAccessDecision: func(context.Context, invites.AccessRequest) {
			prevDecisionCalls++
		},
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	BindInviteHooks(h.hub, invitesSvc, func(_ context.Context, pid uuid.UUID) ([]uuid.UUID, error) {
		if pid != projID {
			return nil, nil
		}
		// Include duplicate owner ID to verify deduplication.
		return []uuid.UUID{owner.user.ID, dev.user.ID, owner.user.ID}, nil
	})

	ownerConn := dialAuthedWS(t, h, owner)
	defer func() { _ = ownerConn.CloseNow() }()
	devConn := dialAuthedWS(t, h, dev)
	defer func() { _ = devConn.CloseNow() }()
	clientConn := dialAuthedWS(t, h, client)
	defer func() { _ = clientConn.CloseNow() }()
	outsiderConn := dialAuthedWS(t, h, outsider)
	defer func() { _ = outsiderConn.CloseNow() }()

	// 1. Access request submission -> access_request.created to owner & dev only.
	validToken := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"[:43]
	if _, err := invitesSvc.SubmitAccessRequest(context.Background(), validToken, client.user.ID, auth.RoleClient, "turnstile-ok", invites.RequestMeta{}); err != nil {
		t.Fatalf("SubmitAccessRequest failed: %v", err)
	}
	if !prevRequestedCalled {
		t.Fatalf("expected previously registered OnAccessRequested hook to remain chained")
	}

	ownerCreated := readEventMatching(t, ownerConn, TypeAccessRequestCreated)
	devCreated := readEventMatching(t, devConn, TypeAccessRequestCreated)
	for _, ev := range []Event{ownerCreated, devCreated} {
		p := decodePayload[AccessRequestSyncPayload](t, ev.Payload)
		if p.ProjectID != projID.String() || p.RequestID != reqID.String() || p.Status != string(invites.StatusPending) {
			t.Fatalf("unexpected access_request.created payload: %+v", p)
		}
	}
	assertNoEvent(t, outsiderConn, 120*time.Millisecond)

	// 2. Approval -> project.access_granted to approved client + access_request.updated to owner & dev.
	if _, err := invitesSvc.ApproveAccessRequest(context.Background(), owner.user.ID, projID, reqID, invites.RequestMeta{}); err != nil {
		t.Fatalf("ApproveAccessRequest failed: %v", err)
	}
	if prevDecisionCalls != 1 {
		t.Fatalf("expected previously registered OnAccessDecision hook count 1, got %d", prevDecisionCalls)
	}

	grantedEv := readEventMatching(t, clientConn, TypeProjectAccessGranted)
	grantedPayload := decodePayload[ProjectAccessGrantedPayload](t, grantedEv.Payload)
	if grantedPayload.ProjectID != projID.String() || grantedPayload.ProjectName != "Inventory System" || grantedPayload.RequestID != reqID.String() {
		t.Fatalf("unexpected project.access_granted payload: %+v", grantedPayload)
	}

	for _, conn := range []*struct{ ev Event }{
		{ev: readEventMatching(t, ownerConn, TypeAccessRequestUpdated)},
		{ev: readEventMatching(t, devConn, TypeAccessRequestUpdated)},
	} {
		p := decodePayload[AccessRequestSyncPayload](t, conn.ev.Payload)
		if p.Status != string(invites.StatusApproved) || p.ReviewedBy == nil || *p.ReviewedBy != owner.user.ID.String() {
			t.Fatalf("unexpected access_request.updated (approved) payload: %+v", p)
		}
	}
	assertNoEvent(t, outsiderConn, 120*time.Millisecond)

	// 3. Decline -> access_request.updated (declined) to client, owner, and dev (zero project.access_granted).
	declinedReqID := uuid.New()
	if _, err := invitesSvc.DeclineAccessRequest(context.Background(), dev.user.ID, projID, declinedReqID, invites.RequestMeta{}); err != nil {
		t.Fatalf("DeclineAccessRequest failed: %v", err)
	}
	if prevDecisionCalls != 2 {
		t.Fatalf("expected OnAccessDecision hook count 2, got %d", prevDecisionCalls)
	}

	clientDeclined := readEventMatching(t, clientConn, TypeAccessRequestUpdated)
	declinedPayload := decodePayload[AccessRequestSyncPayload](t, clientDeclined.Payload)
	if declinedPayload.RequestID != declinedReqID.String() || declinedPayload.Status != string(invites.StatusDeclined) {
		t.Fatalf("unexpected client declined payload: %+v", declinedPayload)
	}
	_ = readEventMatching(t, ownerConn, TypeAccessRequestUpdated)
	_ = readEventMatching(t, devConn, TypeAccessRequestUpdated)
	assertNoEvent(t, clientConn, 120*time.Millisecond)
	assertNoEvent(t, outsiderConn, 120*time.Millisecond)
}
