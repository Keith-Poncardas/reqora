package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/chat"
	"reqora/backend/internal/config"
	"reqora/backend/internal/invites"
	"reqora/backend/internal/mailer"
	"reqora/backend/internal/requests"
	"reqora/backend/internal/security"
)

// --- Offline SQL / Scan Column-Count Parity Helpers ---

func countTopLevelSelectColumns(query string) int {
	upper := strings.ToUpper(query)
	// For CTE queries (`WITH ... SELECT ... FROM inserted|updated`), find the final top-level SELECT.
	depth := 0
	lastTopSelect := -1
	for i := 0; i < len(upper); i++ {
		switch upper[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && strings.HasPrefix(upper[i:], "SELECT") {
				prevOK := i == 0 || !isIdentChar(upper[i-1])
				nextIdx := i + len("SELECT")
				nextOK := nextIdx >= len(upper) || !isIdentChar(upper[nextIdx])
				if prevOK && nextOK {
					lastTopSelect = i + len("SELECT")
				}
			}
		}
	}
	if lastTopSelect < 0 {
		return 0
	}

	rest := query[lastTopSelect:]
	restUpper := upper[lastTopSelect:]
	// Trim optional DISTINCT keyword.
	trimmedUpper := strings.TrimLeft(restUpper, " \t\r\n")
	offset := len(restUpper) - len(trimmedUpper)
	if strings.HasPrefix(trimmedUpper, "DISTINCT") {
		rest = rest[offset+len("DISTINCT"):]
		restUpper = restUpper[offset+len("DISTINCT"):]
	}

	depth = 0
	fromIdx := -1
	for i := 0; i < len(restUpper); i++ {
		switch restUpper[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && strings.HasPrefix(restUpper[i:], "FROM") {
				prevOK := i == 0 || !isIdentChar(restUpper[i-1])
				nextIdx := i + len("FROM")
				nextOK := nextIdx >= len(restUpper) || !isIdentChar(restUpper[nextIdx])
				if prevOK && nextOK {
					fromIdx = i
					break
				}
			}
		}
		if fromIdx >= 0 {
			break
		}
	}
	if fromIdx < 0 {
		return 0
	}
	projection := strings.TrimSpace(rest[:fromIdx])
	if projection == "" {
		return 0
	}
	cols := 1
	depth = 0
	for i := 0; i < len(projection); i++ {
		switch projection[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				cols++
			}
		}
	}
	return cols
}

func isIdentChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
}

func TestNotificationsSQL_SelectScanColumnParity(t *testing.T) {
	notifQueries := map[string]string{
		"insertNotificationQuery":      insertNotificationQuery,
		"listNotificationsLatestQuery": listNotificationsLatestQuery,
		"listNotificationsBeforeQuery": listNotificationsBeforeQuery,
		"markNotificationReadQuery":    markNotificationReadQuery,
	}
	for name, q := range notifQueries {
		if got := countTopLevelSelectColumns(q); got != 14 {
			t.Errorf("%s selects %d columns, expected 14 to match scanNotification", name, got)
		}
	}

	recipientQueries := map[string]string{
		"listProjectDevelopersAndOwnersQuery": listProjectDevelopersAndOwnersQuery,
		"listProjectClientsAndSubmitterQuery": listProjectClientsAndSubmitterQuery,
		"listAllProjectParticipantsQuery":     listAllProjectParticipantsQuery,
		"getUserRecipientQuery":               getUserRecipientQuery,
		"listOwnerRecipientsQuery":            listOwnerRecipientsQuery,
	}
	for name, q := range recipientQueries {
		if got := countTopLevelSelectColumns(q); got != 4 {
			t.Errorf("%s selects %d columns, expected 4 to match scanRecipient", name, got)
		}
	}
}

// --- In-Memory Test Doubles ---

type memRepo struct {
	mu           sync.Mutex
	items        []Notification
	projectNames map[uuid.UUID]string
	devsOwners   map[uuid.UUID][]Recipient
	clientsSub   map[uuid.UUID][]Recipient
	allMembers   map[uuid.UUID][]Recipient
	owners       []Recipient
	users        map[uuid.UUID]Recipient
	debounce     map[string]time.Time
	claimCalls   int
	releaseCalls int
}

func newMemRepo() *memRepo {
	return &memRepo{
		projectNames: make(map[uuid.UUID]string),
		devsOwners:   make(map[uuid.UUID][]Recipient),
		clientsSub:   make(map[uuid.UUID][]Recipient),
		allMembers:   make(map[uuid.UUID][]Recipient),
		users:        make(map[uuid.UUID]Recipient),
		debounce:     make(map[string]time.Time),
	}
}

func (m *memRepo) Create(_ context.Context, in CreateInput, now time.Time) (Notification, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, err := uuid.NewV7()
	if err != nil {
		return Notification{}, 0, err
	}
	var projName *string
	if in.ProjectID != nil {
		if name, ok := m.projectNames[*in.ProjectID]; ok {
			cp := name
			projName = &cp
		}
	}
	n := Notification{
		ID:          id,
		RecipientID: in.RecipientID,
		ProjectID:   in.ProjectID,
		ProjectName: projName,
		ActorID:     in.ActorID,
		Type:        in.Type,
		Title:       in.Title,
		Body:        in.Body,
		EntityType:  in.EntityType,
		EntityID:    in.EntityID,
		CreatedAt:   now.UTC(),
	}
	m.items = append(m.items, n)
	return n, m.countUnreadLocked(in.RecipientID), nil
}

func (m *memRepo) countUnreadLocked(recipientID uuid.UUID) int {
	c := 0
	for _, it := range m.items {
		if it.RecipientID == recipientID && it.ReadAt == nil {
			c++
		}
	}
	return c
}

func (m *memRepo) ListForRecipient(_ context.Context, recipientID uuid.UUID, filter ListFilter, now time.Time) (ListResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	filtered := make([]Notification, 0)
	for _, it := range m.items {
		if it.RecipientID != recipientID {
			continue
		}
		if filter.UnreadOnly && it.ReadAt != nil {
			continue
		}
		if filter.BeforeID != nil && it.ID.String() >= filter.BeforeID.String() {
			continue
		}
		filtered = append(filtered, it)
	}
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].ID.String() > filtered[j].ID.String()
	})

	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	hasMore := len(filtered) > limit
	if hasMore {
		filtered = filtered[:limit]
	}
	var nextCursor *uuid.UUID
	if hasMore && len(filtered) > 0 {
		id := filtered[len(filtered)-1].ID
		nextCursor = &id
	}
	return ListResult{
		Notifications: filtered,
		UnreadCount:   m.countUnreadLocked(recipientID),
		NextCursor:    nextCursor,
		HasMore:       hasMore,
		ServerTime:    now.UTC(),
	}, nil
}

func (m *memRepo) CountUnread(_ context.Context, recipientID uuid.UUID) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.countUnreadLocked(recipientID), nil
}

func (m *memRepo) MarkRead(_ context.Context, recipientID, notificationID uuid.UUID, now time.Time) (MarkReadResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.items {
		if m.items[i].ID == notificationID && m.items[i].RecipientID == recipientID {
			if m.items[i].ReadAt == nil {
				ts := now.UTC()
				m.items[i].ReadAt = &ts
			}
			return MarkReadResult{
				Notification: m.items[i],
				UnreadCount:  m.countUnreadLocked(recipientID),
			}, nil
		}
	}
	return MarkReadResult{}, ErrNotificationNotFound
}

func (m *memRepo) MarkAllRead(_ context.Context, recipientID uuid.UUID, now time.Time) (MarkAllReadResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ts := now.UTC()
	marked := 0
	for i := range m.items {
		if m.items[i].RecipientID == recipientID && m.items[i].ReadAt == nil {
			m.items[i].ReadAt = &ts
			marked++
		}
	}
	return MarkAllReadResult{MarkedCount: marked, UnreadCount: 0, ReadAt: ts}, nil
}

func (m *memRepo) ClaimEmailDebounce(_ context.Context, userID uuid.UUID, scopeKey string, window time.Duration, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.claimCalls++
	key := userID.String() + "|" + scopeKey
	if last, exists := m.debounce[key]; exists {
		if last.After(now.UTC().Add(-window)) {
			return false, nil
		}
	}
	m.debounce[key] = now.UTC()
	return true, nil
}

func (m *memRepo) ListProjectDevelopersAndOwners(_ context.Context, projectID uuid.UUID) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Recipient(nil), m.devsOwners[projectID]...), nil
}

func (m *memRepo) ListProjectClientsAndSubmitter(_ context.Context, projectID, _ uuid.UUID) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Recipient(nil), m.clientsSub[projectID]...), nil
}

func (m *memRepo) ListAllProjectParticipants(_ context.Context, projectID uuid.UUID) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Recipient(nil), m.allMembers[projectID]...), nil
}

func (m *memRepo) ListOwners(_ context.Context) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Recipient(nil), m.owners...), nil
}

func (m *memRepo) GetUserRecipient(_ context.Context, userID uuid.UUID) (Recipient, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.users[userID]
	return r, ok, nil
}

func (m *memRepo) GetProjectName(_ context.Context, projectID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name, ok := m.projectNames[projectID]; ok {
		return name, nil
	}
	return "Project", nil
}

func (m *memRepo) ReleaseEmailDebounce(_ context.Context, userID uuid.UUID, scopeKey string, claimedAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releaseCalls++
	key := userID.String() + "|" + scopeKey
	if existing, ok := m.debounce[key]; ok && existing.Equal(claimedAt.UTC()) {
		delete(m.debounce, key)
	}
	return nil
}

type fakeMailer struct {
	mu            sync.Mutex
	enabled       bool
	transportName string
	rejectEnqueue bool
	directErr     error
	msgs          []mailer.Message
	directMsgs    []mailer.Message
}

func (f *fakeMailer) Enabled() bool { return f.enabled }
func (f *fakeMailer) TransportName() string {
	if !f.enabled {
		return "noop"
	}
	if f.transportName != "" {
		return f.transportName
	}
	return "gmail_api"
}
func (f *fakeMailer) Enqueue(msg mailer.Message) bool {
	if !f.enabled || f.rejectEnqueue {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, msg)
	return true
}
func (f *fakeMailer) SendDirect(_ context.Context, msg mailer.Message) (mailer.DeliveryResult, error) {
	if !f.enabled {
		return mailer.DeliveryResult{Transport: "noop"}, mailer.ErrMailerDisabled
	}
	f.mu.Lock()
	f.directMsgs = append(f.directMsgs, msg)
	err := f.directErr
	f.mu.Unlock()
	return mailer.DeliveryResult{
		Transport: f.TransportName(),
		Duration:  42 * time.Millisecond,
		Attempts:  1,
	}, err
}

type wsCreatedPush struct {
	recipientID uuid.UUID
	dto         NotificationDTO
	unreadCount int
}

type fakeRealtime struct {
	mu      sync.Mutex
	online  map[uuid.UUID]bool
	created []wsCreatedPush
	readIDs []uuid.UUID
	readAll []uuid.UUID
}

func newFakeRealtime() *fakeRealtime {
	return &fakeRealtime{online: make(map[uuid.UUID]bool)}
}

func (r *fakeRealtime) IsUserOnline(userID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.online[userID]
}

func (r *fakeRealtime) PushNotificationCreated(recipientID uuid.UUID, _ *uuid.UUID, dto NotificationDTO, unreadCount int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, wsCreatedPush{recipientID: recipientID, dto: dto, unreadCount: unreadCount})
}

func (r *fakeRealtime) PushNotificationRead(recipientID uuid.UUID, notificationID uuid.UUID, _ time.Time, _ int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readIDs = append(r.readIDs, notificationID)
}

func (r *fakeRealtime) PushNotificationReadAll(recipientID uuid.UUID, _ time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readAll = append(r.readAll, recipientID)
}

// --- Domain Dispatch, Debouncing, Mute & Template Tests ---

func TestService_AllTriggersRecipientIsolationDeclineReasonAndMute(t *testing.T) {
	repo := newMemRepo()
	fm := &fakeMailer{enabled: true}
	rt := newFakeRealtime()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	projectID := uuid.Must(uuid.NewV7())
	owner := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "owner@example.com", FullName: "Owner", EmailNotificationsEnabled: true}
	dev := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "dev@example.com", FullName: "Dev Maya", EmailNotificationsEnabled: false} // Muted!
	clientA := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "clienta@example.com", FullName: "Client A", EmailNotificationsEnabled: true}
	clientB := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "clientb@example.com", FullName: "Client B", EmailNotificationsEnabled: false}

	repo.projectNames[projectID] = "Inventory System"
	repo.devsOwners[projectID] = []Recipient{owner, dev}
	repo.clientsSub[projectID] = []Recipient{clientA, clientB}
	repo.allMembers[projectID] = []Recipient{owner, dev, clientA, clientB}
	repo.users[clientA.UserID] = clientA
	repo.users[clientB.UserID] = clientB

	svc, err := NewService(ServiceDeps{
		Repo:           repo,
		Mailer:         fm,
		Realtime:       rt,
		AppPublicURL:   "https://reqora.example.com",
		DebounceWindow: 15 * time.Minute,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	// 1. Client A submits request -> Owner & Dev receive in-app+WS; ONLY Owner gets immediate email (Dev muted).
	reqID := uuid.Must(uuid.NewV7())
	svc.NotifyRequestCreated(context.Background(), requests.Request{
		ID:              reqID,
		ProjectID:       projectID,
		SubmittedBy:     clientA.UserID,
		SubmittedByName: clientA.FullName,
		Title:           "Export CSV fails",
		RequestType:     requests.TypeBugReport,
	})
	if len(rt.created) != 2 {
		t.Fatalf("expected 2 WS pushes for request_created, got %d", len(rt.created))
	}
	if len(fm.msgs) != 1 || fm.msgs[0].To != owner.Email {
		t.Fatalf("expected 1 email to owner (dev muted), got %+v", fm.msgs)
	}
	if !strings.Contains(fm.msgs[0].TextBody, "https://reqora.example.com/projects/"+projectID.String()) {
		t.Fatalf("expected deep link in email body, got %q", fm.msgs[0].TextBody)
	}

	// 2. Dev declines request with mandatory reason -> Clients notified with decline_reason in both in-app and email.
	reason := "Duplicate of existing bulk import tool."
	devName := dev.FullName
	svc.NotifyRequestStatusChanged(context.Background(), requests.Request{
		ID:                  reqID,
		ProjectID:           projectID,
		SubmittedBy:         clientA.UserID,
		Title:               "Export CSV fails",
		Status:              requests.StatusDeclined,
		DeclineReason:       &reason,
		StatusUpdatedBy:     &dev.UserID,
		StatusUpdatedByName: &devName,
	}, requests.StatusUnderReview, dev.UserID)

	if len(rt.created) != 4 {
		t.Fatalf("expected 4 total WS pushes after decline, got %d", len(rt.created))
	}
	lastPush := rt.created[2].dto
	if !strings.Contains(lastPush.Body, reason) {
		t.Fatalf("expected decline reason in notification body, got %q", lastPush.Body)
	}
	if len(fm.msgs) != 2 || fm.msgs[1].To != clientA.Email || !strings.Contains(fm.msgs[1].HTMLBody, reason) {
		t.Fatalf("expected immediate decline email to clientA containing reason, got %+v", fm.msgs)
	}

	// 3. Access requested, approved, declined, and member removed.
	accessReqID := uuid.Must(uuid.NewV7())
	svc.NotifyAccessRequested(context.Background(), invites.AccessRequest{
		ID:          accessReqID,
		ProjectID:   projectID,
		ProjectName: "Inventory System",
		UserID:      clientA.UserID,
		Email:       clientA.Email,
		FullName:    clientA.FullName,
		Status:      invites.StatusPending,
	})
	svc.NotifyAccessDecision(context.Background(), invites.AccessRequest{
		ID:          accessReqID,
		ProjectID:   projectID,
		ProjectName: "Inventory System",
		UserID:      clientA.UserID,
		Status:      invites.StatusApproved,
		ReviewedBy:  &owner.UserID,
	})
	svc.NotifyAccessDecision(context.Background(), invites.AccessRequest{
		ID:          accessReqID,
		ProjectID:   projectID,
		ProjectName: "Inventory System",
		UserID:      clientA.UserID,
		Status:      invites.StatusDeclined,
		ReviewedBy:  &owner.UserID,
	})
	svc.NotifyMemberRemoved(context.Background(), projectID, clientA.UserID)

	// Verify zero priority/urgency terminology across all created notifications and emails.
	for _, n := range repo.items {
		combined := strings.ToLower(n.Title + " " + n.Body)
		for _, forbidden := range []string{"priority", "urgency", "asap", "severity"} {
			if strings.Contains(combined, forbidden) {
				t.Fatalf("notification leaked forbidden word %q: %+v", forbidden, n)
			}
		}
	}
}

func TestService_Offline15MinuteDebouncingForChatAndComments(t *testing.T) {
	repo := newMemRepo()
	fm := &fakeMailer{enabled: true}
	rt := newFakeRealtime()
	currentTime := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	projectID := uuid.Must(uuid.NewV7())
	sender := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "sender@example.com", FullName: "Sender", EmailNotificationsEnabled: true}
	onlineUser := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "online@example.com", FullName: "Online User", EmailNotificationsEnabled: true}
	offlineUser := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "offline@example.com", FullName: "Offline User", EmailNotificationsEnabled: true}
	mutedOffline := Recipient{UserID: uuid.Must(uuid.NewV7()), Email: "muted@example.com", FullName: "Muted User", EmailNotificationsEnabled: false}

	rt.online[onlineUser.UserID] = true

	repo.projectNames[projectID] = "POS App"
	repo.allMembers[projectID] = []Recipient{sender, onlineUser, offlineUser, mutedOffline}

	svc, err := NewService(ServiceDeps{
		Repo:           repo,
		Mailer:         fm,
		Realtime:       rt,
		AppPublicURL:   "https://reqora.example.com",
		DebounceWindow: 15 * time.Minute,
		Now:            func() time.Time { return currentTime },
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	// Send a burst of 3 chat messages at T+0, T+1m, T+2m.
	for i := 0; i < 3; i++ {
		svc.NotifyChatMessage(context.Background(), chat.ChatMessage{
			ID:         uuid.Must(uuid.NewV7()),
			ProjectID:  projectID,
			SenderID:   sender.UserID,
			SenderName: sender.FullName,
			Body:       "Hello team!",
		})
		currentTime = currentTime.Add(1 * time.Minute)
	}

	// Only 1 chat email should be sent (strictly to offlineUser; onlineUser & mutedOffline skipped).
	if len(fm.msgs) != 1 || fm.msgs[0].To != offlineUser.Email || fm.msgs[0].Category != string(TypeChatMessage) {
		t.Fatalf("expected exactly 1 debounced chat email to offlineUser, got %+v", fm.msgs)
	}
	// Muted and online users must NOT have triggered debounce claims (only 3 calls for offlineUser).
	if repo.claimCalls != 3 {
		t.Fatalf("expected 3 debounce claims strictly for offlineUser, got %d", repo.claimCalls)
	}

	// Comment in the same project uses distinct scope_key ("comment:<project>") -> sends 1 email to offlineUser.
	svc.NotifyRequestCommented(context.Background(), requests.RequestComment{
		ID:         uuid.Must(uuid.NewV7()),
		RequestID:  uuid.Must(uuid.NewV7()),
		ProjectID:  projectID,
		AuthorID:   sender.UserID,
		AuthorName: sender.FullName,
		Body:       "Can you clarify the screenshot?",
	})
	if len(fm.msgs) != 2 || fm.msgs[1].Category != string(TypeRequestCommented) {
		t.Fatalf("expected 1 comment email to offlineUser, got %+v", fm.msgs)
	}

	// Advance past the 15-minute window -> next chat message sends a 2nd chat email.
	currentTime = currentTime.Add(16 * time.Minute)
	svc.NotifyChatMessage(context.Background(), chat.ChatMessage{
		ID:         uuid.Must(uuid.NewV7()),
		ProjectID:  projectID,
		SenderID:   sender.UserID,
		SenderName: sender.FullName,
		Body:       "Following up after 15m",
	})
	if len(fm.msgs) != 3 {
		t.Fatalf("expected 2nd chat email after 15m debounce expiry, got %d total emails", len(fm.msgs))
	}
}

func TestRenderTransactionalEmail_EscapesHTMLAndSanitizesSubject(t *testing.T) {
	msg := RenderTransactionalEmail(
		"client@example.com",
		"Alert\r\nBcc:evil@example.com",
		string(TypeRequestStatusChanged),
		emailTemplateData{
			ProjectName: `<script>alert("xss")</script>`,
			Heading:     `Declined <b>Title</b>`,
			Summary:     `Payload <img src=x onerror=alert(1)>`,
			DetailLabel: "Decline Reason",
			DetailText:  `<script>evil()</script>`,
			ActionLabel: "View Request",
			ActionURL:   "https://reqora.example.com/projects/123?tab=board&request=456",
		},
	)

	if strings.ContainsAny(msg.Subject, "\r\n") {
		t.Fatalf("expected CR/LF removed from subject, got %q", msg.Subject)
	}
	if strings.Contains(msg.HTMLBody, "<script>") || strings.Contains(msg.HTMLBody, "<img src=x") {
		t.Fatalf("expected HTML tags to be escaped in HTMLBody: %s", msg.HTMLBody)
	}
	if !strings.Contains(msg.HTMLBody, "&lt;script&gt;") {
		t.Fatalf("expected escaped script tag in HTMLBody: %s", msg.HTMLBody)
	}
	if !strings.Contains(msg.TextBody, "mute email notifications") {
		t.Fatalf("expected settings mute hint in plain-text body")
	}
}

// --- REST Handler, Keyset Pagination & BOLA Isolation Tests ---

func withAuthSession(r *http.Request, userID uuid.UUID) *http.Request {
	sess := auth.AuthenticatedSession{
		Session: auth.Session{
			ID:     uuid.Must(uuid.NewV7()),
			UserID: userID,
		},
		User: auth.User{
			ID:         userID,
			Email:      "user@example.com",
			FullName:   "Test User",
			GlobalRole: auth.RoleClient,
		},
	}
	return r.WithContext(auth.WithSessionContext(r.Context(), sess))
}

func TestHandlers_ListPaginationUnreadCountAndBOLAIsolation(t *testing.T) {
	repo := newMemRepo()
	rt := newFakeRealtime()
	now := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)

	svc, err := NewService(ServiceDeps{
		Repo:     repo,
		Realtime: rt,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	h := NewHandler(HandlerDeps{Env: config.EnvTest, Service: svc})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Must(uuid.NewV7())

	// Seed 3 notifications for userA and 1 for userB.
	var createdA []Notification
	for i := 0; i < 3; i++ {
		n, _, err := repo.Create(context.Background(), CreateInput{
			RecipientID: userA,
			Type:        TypeChatMessage,
			Title:       "Msg",
			Body:        "Body",
		}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("seed userA failed: %v", err)
		}
		createdA = append(createdA, n)
		time.Sleep(2 * time.Millisecond) // Guarantee distinct UUIDv7 timestamps.
	}
	notifB, _, err := repo.Create(context.Background(), CreateInput{
		RecipientID: userB,
		Type:        TypeChatMessage,
		Title:       "Private B",
		Body:        "Secret",
	}, now)
	if err != nil {
		t.Fatalf("seed userB failed: %v", err)
	}

	// 1. Unauthenticated request returns 401.
	recUnauth := httptest.NewRecorder()
	mux.ServeHTTP(recUnauth, httptest.NewRequest(http.MethodGet, "/api/notifications", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", recUnauth.Code)
	}

	// 2. Keyset page 1 (limit=2) returns newest 2 with has_more=true and next_cursor.
	reqP1 := withAuthSession(httptest.NewRequest(http.MethodGet, "/api/notifications?limit=2", nil), userA)
	recP1 := httptest.NewRecorder()
	mux.ServeHTTP(recP1, reqP1)
	if recP1.Code != http.StatusOK {
		t.Fatalf("expected 200 page 1, got %d: %s", recP1.Code, recP1.Body.String())
	}
	var page1 ListResponse
	if err := json.Unmarshal(recP1.Body.Bytes(), &page1); err != nil {
		t.Fatalf("decode page1: %v", err)
	}
	if len(page1.Notifications) != 2 || !page1.HasMore || page1.NextCursor == nil || page1.UnreadCount != 3 {
		t.Fatalf("unexpected page1 payload: %+v", page1)
	}

	// 3. Keyset page 2 using before=next_cursor returns the 3rd item and has_more=false.
	reqP2 := withAuthSession(httptest.NewRequest(http.MethodGet, "/api/notifications?limit=2&before="+*page1.NextCursor, nil), userA)
	recP2 := httptest.NewRecorder()
	mux.ServeHTTP(recP2, reqP2)
	if recP2.Code != http.StatusOK {
		t.Fatalf("expected 200 page 2, got %d", recP2.Code)
	}
	var page2 ListResponse
	_ = json.Unmarshal(recP2.Body.Bytes(), &page2)
	if len(page2.Notifications) != 1 || page2.HasMore {
		t.Fatalf("unexpected page2 payload: %+v", page2)
	}

	// 4. BOLA: userA cannot mark userB's notification read (returns 404 not_found).
	reqBOLA := withAuthSession(httptest.NewRequest(http.MethodPatch, "/api/notifications/"+notifB.ID.String()+"/read", nil), userA)
	recBOLA := httptest.NewRecorder()
	mux.ServeHTTP(recBOLA, reqBOLA)
	if recBOLA.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-user mark-read (BOLA), got %d", recBOLA.Code)
	}

	// 5. Mark one of userA's own notifications read -> unread_count drops to 2 and pushes notification.read.
	reqRead := withAuthSession(httptest.NewRequest(http.MethodPatch, "/api/notifications/"+createdA[0].ID.String()+"/read", nil), userA)
	recRead := httptest.NewRecorder()
	mux.ServeHTTP(recRead, reqRead)
	if recRead.Code != http.StatusOK {
		t.Fatalf("expected 200 mark-read, got %d: %s", recRead.Code, recRead.Body.String())
	}
	var readResp MarkReadResponse
	_ = json.Unmarshal(recRead.Body.Bytes(), &readResp)
	if readResp.UnreadCount != 2 || readResp.Notification.ReadAt == nil {
		t.Fatalf("unexpected mark-read response: %+v", readResp)
	}
	if len(rt.readIDs) != 1 || rt.readIDs[0] != createdA[0].ID {
		t.Fatalf("expected notification.read WS sync, got %+v", rt.readIDs)
	}

	// 6. GET /api/notifications/unread-count returns 2.
	reqCount := withAuthSession(httptest.NewRequest(http.MethodGet, "/api/notifications/unread-count", nil), userA)
	recCount := httptest.NewRecorder()
	mux.ServeHTTP(recCount, reqCount)
	var countResp UnreadCountResponse
	_ = json.Unmarshal(recCount.Body.Bytes(), &countResp)
	if countResp.UnreadCount != 2 {
		t.Fatalf("expected unread_count=2, got %d", countResp.UnreadCount)
	}

	// 7. POST /api/notifications/read-all marks remaining 2 unread and broadcasts notification.read_all.
	reqAll := withAuthSession(httptest.NewRequest(http.MethodPost, "/api/notifications/read-all", nil), userA)
	recAll := httptest.NewRecorder()
	mux.ServeHTTP(recAll, reqAll)
	if recAll.Code != http.StatusOK {
		t.Fatalf("expected 200 read-all, got %d", recAll.Code)
	}
	var allResp MarkAllReadResponse
	_ = json.Unmarshal(recAll.Body.Bytes(), &allResp)
	if allResp.MarkedCount != 2 || allResp.UnreadCount != 0 {
		t.Fatalf("unexpected read-all response: %+v", allResp)
	}
	if len(rt.readAll) != 1 || rt.readAll[0] != userA {
		t.Fatalf("expected notification.read_all WS sync, got %+v", rt.readAll)
	}

	// 8. Invalid query params return 400 validation_error.
	reqBad := withAuthSession(httptest.NewRequest(http.MethodGet, "/api/notifications?limit=999", nil), userA)
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for limit=999, got %d", recBad.Code)
	}
}

func TestService_NotifySecurityAlert_CooldownBypassMuteEscapingAndNoOwners(t *testing.T) {
	repo := newMemRepo()
	mail := &fakeMailer{enabled: true}
	rt := newFakeRealtime()
	now := time.Date(2026, 12, 22, 11, 0, 0, 0, time.UTC)

	svc, err := NewService(ServiceDeps{
		Repo:         repo,
		Mailer:       mail,
		Realtime:     rt,
		AppPublicURL: "https://reqora.example.com",
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// 1. No owner bootstrapped yet -> graceful (0, nil) no-op.
	n0, err := svc.NotifySecurityAlert(context.Background(), SecurityAlertInput{
		Category:         "auth_failures",
		PrimaryEventType: "auth.login_failure",
		ObservedCount:    10,
		Threshold:        10,
		Window:           5 * time.Minute,
		Cooldown:         15 * time.Minute,
		SampleIPs:        []string{"203.0.113.5"},
		TriggeredAt:      now,
	})
	if err != nil || n0 != 0 {
		t.Fatalf("expected (0, nil) when no owners exist, got (%d, %v)", n0, err)
	}

	// 2. Owner with routine email mute enabled still receives critical rate-limited security alert.
	ownerID := uuid.Must(uuid.NewV7())
	repo.owners = []Recipient{{
		UserID:                    ownerID,
		Email:                     "owner@example.com",
		FullName:                  "Owner <Admin>",
		EmailNotificationsEnabled: false,
	}}
	rt.online[ownerID] = true

	n1, err := svc.NotifySecurityAlert(context.Background(), SecurityAlertInput{
		Category:         "auth_failures",
		PrimaryEventType: "auth.login_failure",
		ObservedCount:    12,
		Threshold:        10,
		Window:           5 * time.Minute,
		Cooldown:         15 * time.Minute,
		SampleIPs:        []string{"203.0.113.5", "198.51.100.8"},
		TriggeredAt:      now,
	})
	if err != nil || n1 != 1 {
		t.Fatalf("expected 1 owner notified, got (%d, %v)", n1, err)
	}
	if len(mail.msgs) != 1 {
		t.Fatalf("expected 1 SMTP alert email, got %d", len(mail.msgs))
	}
	if !strings.Contains(mail.msgs[0].TextBody, "https://reqora.example.com/admin/audit-logs?event_type=auth.login_failure") {
		t.Fatalf("expected audit logs deep-link in alert email, got:\n%s", mail.msgs[0].TextBody)
	}
	if strings.Contains(mail.msgs[0].HTMLBody, "<Admin>") {
		t.Fatalf("expected HTML escaping in alert email, got:\n%s", mail.msgs[0].HTMLBody)
	}
	if len(rt.created) != 1 || rt.created[0].dto.Type != TypeSecurityAlert || rt.created[0].dto.EntityType != nil || rt.created[0].dto.ProjectID != nil {
		t.Fatalf("expected security_alert in-app notification with nil entity_type/project_id, got %+v", rt.created)
	}

	// 3. Repeat spike within 15m cooldown is suppressed atomically by email_debounce_state.
	n2, err := svc.NotifySecurityAlert(context.Background(), SecurityAlertInput{
		Category:         "auth_failures",
		PrimaryEventType: "auth.login_failure",
		ObservedCount:    18,
		Threshold:        10,
		Window:           5 * time.Minute,
		Cooldown:         15 * time.Minute,
		SampleIPs:        []string{"203.0.113.5"},
		TriggeredAt:      now.Add(4 * time.Minute),
	})
	if err != nil || n2 != 0 {
		t.Fatalf("expected 0 owners notified during cooldown, got (%d, %v)", n2, err)
	}
	if len(mail.msgs) != 1 {
		t.Fatalf("expected zero duplicate SMTP alert emails during cooldown, got %d", len(mail.msgs))
	}

	// 4. Different category ("rate_limit_burst") triggers independently.
	n3, err := svc.NotifySecurityAlert(context.Background(), SecurityAlertInput{
		Category:         "rate_limit_burst",
		PrimaryEventType: "security.rate_limit_exceeded",
		ObservedCount:    15,
		Threshold:        15,
		Window:           5 * time.Minute,
		Cooldown:         15 * time.Minute,
		TriggeredAt:      now.Add(5 * time.Minute),
	})
	if err != nil || n3 != 1 || len(mail.msgs) != 2 {
		t.Fatalf("expected independent category alert to send, got n3=%d err=%v emails=%d", n3, err, len(mail.msgs))
	}

	// 5. Same category after cooldown expires notifies again.
	n4, err := svc.NotifySecurityAlert(context.Background(), SecurityAlertInput{
		Category:         "auth_failures",
		PrimaryEventType: "auth.login_failure",
		ObservedCount:    11,
		Threshold:        10,
		Window:           5 * time.Minute,
		Cooldown:         15 * time.Minute,
		TriggeredAt:      now.Add(16 * time.Minute),
	})
	if err != nil || n4 != 1 || len(mail.msgs) != 3 {
		t.Fatalf("expected post-cooldown alert to send, got n4=%d err=%v emails=%d", n4, err, len(mail.msgs))
	}
}

type memAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *memAuditRecorder) Record(_ context.Context, ev audit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func TestNotificationsService_RejectedEnqueueLogsAndReleasesDebounce(t *testing.T) {
	repo := newMemRepo()
	rt := newFakeRealtime()
	mail := &fakeMailer{enabled: true, rejectEnqueue: true}

	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	projectID := uuid.New()
	senderID := uuid.New()
	offlineClientID := uuid.New()
	repo.projectNames[projectID] = "Inventory System"
	repo.allMembers[projectID] = []Recipient{
		{UserID: senderID, Email: "dev@example.com", FullName: "Maya Dev", EmailNotificationsEnabled: true},
		{UserID: offlineClientID, Email: "client@example.com", FullName: "Sam Client", EmailNotificationsEnabled: true},
	}

	now := time.Date(2026, 12, 23, 5, 30, 0, 0, time.UTC)
	svc, err := NewService(ServiceDeps{
		Repo:           repo,
		Mailer:         mail,
		Realtime:       rt,
		AppPublicURL:   "https://reqora.example.com",
		DebounceWindow: 15 * time.Minute,
		Logger:         log,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	// First offline chat message hits saturated queue -> enqueue rejected, debounce rolled back.
	svc.NotifyChatMessage(context.Background(), chat.ChatMessage{
		ID:         uuid.New(),
		ProjectID:  projectID,
		SenderID:   senderID,
		SenderName: "Maya Dev",
		Body:       "First message while queue full",
	})
	if repo.releaseCalls != 1 {
		t.Fatalf("expected ReleaseEmailDebounce to be called once on rejected enqueue, got %d", repo.releaseCalls)
	}
	if !strings.Contains(logBuf.String(), "notification email enqueue rejected") {
		t.Fatalf("expected warning log for rejected enqueue, got:\n%s", logBuf.String())
	}

	// Once queue recovers 1 minute later (still inside 15m window), next message MUST claim and enqueue cleanly.
	mail.rejectEnqueue = false
	now = now.Add(1 * time.Minute)
	svc.NotifyChatMessage(context.Background(), chat.ChatMessage{
		ID:         uuid.New(),
		ProjectID:  projectID,
		SenderID:   senderID,
		SenderName: "Maya Dev",
		Body:       "Second message after queue recovers",
	})
	if len(mail.msgs) != 1 {
		t.Fatalf("expected recovered email to enqueue because debounce was released, got %d emails", len(mail.msgs))
	}
}

func TestNotificationsHandler_AdminEmailTestRBACRateLimitAuditAndResponses(t *testing.T) {
	repo := newMemRepo()
	mail := &fakeMailer{enabled: true, transportName: "gmail_api"}
	auditRec := &memAuditRecorder{}
	auditSvc := audit.NewService(auditRec, nil)
	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 100})

	svc, err := NewService(ServiceDeps{
		Repo:         repo,
		Mailer:       mail,
		AppPublicURL: "https://reqora.example.com",
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	h := NewHandler(HandlerDeps{
		Env:         config.EnvTest,
		Service:     svc,
		Audit:       auditSvc,
		RateLimiter: limiter,
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	withRole := func(req *http.Request, userID uuid.UUID, role auth.GlobalRole, email string) *http.Request {
		ctx := auth.WithSessionContext(req.Context(), auth.AuthenticatedSession{
			Session: auth.Session{
				ID:     uuid.New(),
				UserID: userID,
			},
			User: auth.User{
				ID:         userID,
				Email:      email,
				FullName:   "Test User",
				GlobalRole: role,
			},
		})
		ctx = security.WithActorID(ctx, userID)
		return req.WithContext(ctx)
	}

	// 1. Unauthenticated -> 401.
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", w.Code)
	}

	// 2. Client & Developer -> 403.
	for _, role := range []auth.GlobalRole{auth.RoleClient, auth.RoleDeveloper} {
		req := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil), uuid.New(), role, "nonowner@example.com")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for role %s, got %d", role, rec.Code)
		}
	}

	ownerID := uuid.New()

	// 3. Unknown JSON field rejected -> 400 (consumes 1 burst token? Only valid auth+owner reaches handler).
	reqBad := withRole(
		httptest.NewRequest(http.MethodPost, "/api/admin/email/test", strings.NewReader(`{"to":"owner@example.com","priority":"urgent"}`)),
		uuid.New(),
		auth.RoleOwner,
		"owner@example.com",
	)
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown JSON field, got %d", recBad.Code)
	}

	// 4. Disabled mailer -> 503.
	mail.enabled = false
	reqDisabled := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil), uuid.New(), auth.RoleOwner, "owner@example.com")
	recDisabled := httptest.NewRecorder()
	mux.ServeHTTP(recDisabled, reqDisabled)
	if recDisabled.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when mailer disabled, got %d", recDisabled.Code)
	}
	mail.enabled = true

	// 5. Transport failure -> 502 + audit recorded.
	mail.directErr = errors.New("gmail api send failed (http 503)")
	reqFail := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil), uuid.New(), auth.RoleOwner, "owner@example.com")
	recFail := httptest.NewRecorder()
	mux.ServeHTTP(recFail, reqFail)
	if recFail.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on transport failure, got %d", recFail.Code)
	}
	mail.directErr = nil

	// 6. Owner empty body succeeds (defaults to Owner's email) + records admin.email_test audit.
	reqOK1 := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil), ownerID, auth.RoleOwner, "owner@example.com")
	recOK1 := httptest.NewRecorder()
	mux.ServeHTTP(recOK1, reqOK1)
	if recOK1.Code != http.StatusOK {
		t.Fatalf("expected 200 for Owner test email, got %d: %s", recOK1.Code, recOK1.Body.String())
	}
	var res1 TestEmailResult
	if err := json.Unmarshal(recOK1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("decode test email response: %v", err)
	}
	if !res1.Delivered || res1.Transport != "gmail_api" || res1.Recipient != "owner@example.com" {
		t.Fatalf("unexpected test email result: %+v", res1)
	}

	// 7. Second call with explicit recipient uses burst #2 -> 200; third immediate call -> 429 rate limited.
	reqOK2 := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", strings.NewReader(`{"to":"other@example.com"}`)), ownerID, auth.RoleOwner, "owner@example.com")
	recOK2 := httptest.NewRecorder()
	mux.ServeHTTP(recOK2, reqOK2)
	if recOK2.Code != http.StatusOK {
		t.Fatalf("expected 200 on second burst call, got %d", recOK2.Code)
	}

	reqLimited := withRole(httptest.NewRequest(http.MethodPost, "/api/admin/email/test", nil), ownerID, auth.RoleOwner, "owner@example.com")
	recLimited := httptest.NewRecorder()
	mux.ServeHTTP(recLimited, reqLimited)
	if recLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after burst exhausted, got %d", recLimited.Code)
	}

	// Verify admin.email_test audit entries were recorded.
	foundAudit := false
	for _, ev := range auditRec.events {
		if ev.EventType == audit.EventAdminEmailTest && ev.Metadata["delivered"] == true {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected admin.email_test audit entry with delivered=true, got %+v", auditRec.events)
	}
}
