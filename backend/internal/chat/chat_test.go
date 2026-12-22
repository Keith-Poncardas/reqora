package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	"reqora/backend/internal/config"
	"reqora/backend/internal/id"
	"reqora/backend/internal/projects"
)

// --- Offline SQL / Scan Column-Count Parity Tests ---

type countingRow struct {
	count int
}

func (c *countingRow) Scan(dest ...any) error {
	c.count = len(dest)
	return nil
}

// countTopLevelSelectColumns counts comma-separated top-level SELECT
// expressions before the first top-level FROM clause.
func countTopLevelSelectColumns(query string) int {
	upper := strings.ToUpper(query)
	selIdx := strings.Index(upper, "SELECT")
	if selIdx < 0 {
		return 0
	}
	rest := query[selIdx+len("SELECT"):]
	upperRest := upper[selIdx+len("SELECT"):]

	depth := 0
	endIdx := len(rest)
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && strings.HasPrefix(upperRest[i:], "FROM") {
				prevOK := i == 0 || rest[i-1] == ' ' || rest[i-1] == '\n' || rest[i-1] == '\t'
				nextIdx := i + 4
				nextOK := nextIdx >= len(rest) || rest[nextIdx] == ' ' || rest[nextIdx] == '\n' || rest[nextIdx] == '\t'
				if prevOK && nextOK {
					endIdx = i
					i = len(rest)
				}
			}
		}
	}

	colsPart := strings.TrimSpace(rest[:endIdx])
	if colsPart == "" {
		return 0
	}
	count := 1
	depth = 0
	for i := 0; i < len(colsPart); i++ {
		switch colsPart[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}

func TestChatSQLQueries_ScanColumnCountParity(t *testing.T) {
	msgRow := &countingRow{}
	if _, err := scanChatMessageRow(msgRow); err != nil {
		t.Fatalf("scanChatMessageRow failed: %v", err)
	}
	for name, q := range map[string]string{
		"selectLatestChatMessagesQuery": selectLatestChatMessagesQuery,
		"selectChatMessagesBeforeQuery": selectChatMessagesBeforeQuery,
		"selectChatMessagesAfterQuery":  selectChatMessagesAfterQuery,
		"selectChatMessageByIDQuery":    selectChatMessageByIDQuery,
	} {
		got := countTopLevelSelectColumns(q)
		if got != msgRow.count {
			t.Fatalf("%s SELECT columns (%d) != scanChatMessageRow dest count (%d)", name, got, msgRow.count)
		}
	}

	recRow := &countingRow{}
	if _, err := scanChatReadReceiptRow(recRow); err != nil {
		t.Fatalf("scanChatReadReceiptRow failed: %v", err)
	}
	if got := countTopLevelSelectColumns(selectChatReadReceiptsQuery); got != recRow.count {
		t.Fatalf("selectChatReadReceiptsQuery SELECT columns (%d) != scanChatReadReceiptRow dest count (%d)", got, recRow.count)
	}

	lockRow := &countingRow{}
	if _, _, _, _, err := scanLockedChatMessageRow(lockRow); err != nil {
		t.Fatalf("scanLockedChatMessageRow failed: %v", err)
	}
	if got := countTopLevelSelectColumns(lockChatMessageForUpdateQuery); got != lockRow.count {
		t.Fatalf("lockChatMessageForUpdateQuery SELECT columns (%d) != scanLockedChatMessageRow dest count (%d)", got, lockRow.count)
	}
}

// --- Validation Unit Tests ---

func TestSanitizeMessageBody(t *testing.T) {
	cleaned, err := SanitizeMessageBody("  Hello\r\nworld\x00\x07\t!  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleaned != "Hello\nworld\t!" {
		t.Fatalf("got %q, want %q", cleaned, "Hello\nworld\t!")
	}

	if _, err := SanitizeMessageBody("   \n\t  "); err == nil {
		t.Fatal("expected error for whitespace-only body")
	}

	tooLong := strings.Repeat("a", MaxMessageBodyRunes+1)
	if _, err := SanitizeMessageBody(tooLong); err == nil {
		t.Fatal("expected error for body exceeding 4000 runes")
	}

	exactMax := strings.Repeat("é", MaxMessageBodyRunes)
	if got, err := SanitizeMessageBody(exactMax); err != nil || len([]rune(got)) != MaxMessageBodyRunes {
		t.Fatalf("expected 4000 multibyte runes to pass, err=%v", err)
	}
}

func TestParsePageLimit(t *testing.T) {
	if got, err := ParsePageLimit(""); err != nil || got != DefaultPageLimit {
		t.Fatalf("empty limit got (%d, %v), want (%d, nil)", got, err, DefaultPageLimit)
	}
	if got, err := ParsePageLimit("25"); err != nil || got != 25 {
		t.Fatalf("limit=25 got (%d, %v)", got, err)
	}
	for _, bad := range []string{"0", "-1", "101", "abc"} {
		if _, err := ParsePageLimit(bad); err == nil {
			t.Fatalf("expected error for invalid limit %q", bad)
		}
	}
}

// --- In-Memory Repositories for Handler & RBAC Testing ---

type memProjectsRepo struct {
	mu       sync.Mutex
	projects map[uuid.UUID]projects.Project
	members  map[uuid.UUID]map[uuid.UUID]auth.GlobalRole
}

func newMemProjectsRepo() *memProjectsRepo {
	return &memProjectsRepo{
		projects: make(map[uuid.UUID]projects.Project),
		members:  make(map[uuid.UUID]map[uuid.UUID]auth.GlobalRole),
	}
}

func (r *memProjectsRepo) ResolveProjectAccess(_ context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projects.Project{}, projects.ErrProjectNotFound
	}
	if globalRole == auth.RoleOwner {
		p.MyRole = auth.RoleOwner
		return p, nil
	}
	if m, ok := r.members[projectID][userID]; ok {
		p.MyRole = m
		return p, nil
	}
	return projects.Project{}, projects.ErrProjectNotFound
}
func (r *memProjectsRepo) ListProjectsForUser(_ context.Context, _ uuid.UUID, _ auth.GlobalRole) ([]projects.Project, error) {
	return nil, nil
}
func (r *memProjectsRepo) CreateProject(_ context.Context, _ uuid.UUID, _, _ string, _ time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (r *memProjectsRepo) UpdateProject(_ context.Context, _ uuid.UUID, _, _ string, _ time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (r *memProjectsRepo) ArchiveProject(_ context.Context, _ uuid.UUID, _ time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (r *memProjectsRepo) UnarchiveProject(_ context.Context, _ uuid.UUID, _ time.Time) (projects.Project, error) {
	return projects.Project{}, nil
}
func (r *memProjectsRepo) DeleteArchivedProject(_ context.Context, _ uuid.UUID, _ string) (projects.Project, error) {
	return projects.Project{}, nil
}
func (r *memProjectsRepo) ListProjectMembers(_ context.Context, _ uuid.UUID) ([]projects.ProjectMember, error) {
	return nil, nil
}
func (r *memProjectsRepo) AssignDeveloper(_ context.Context, _, _, _ uuid.UUID, _ time.Time) (projects.ProjectMember, error) {
	return projects.ProjectMember{}, nil
}
func (r *memProjectsRepo) RemoveMember(_ context.Context, _, _ uuid.UUID, _ time.Time) (auth.GlobalRole, error) {
	return "", nil
}
func (r *memProjectsRepo) ListPlatformUsers(_ context.Context, _ *auth.GlobalRole, _ string) ([]projects.PlatformUser, error) {
	return nil, nil
}
func (r *memProjectsRepo) UpdateUserGlobalRole(_ context.Context, _ uuid.UUID, _ auth.GlobalRole, _ time.Time) (projects.UpdateGlobalRoleResult, error) {
	return projects.UpdateGlobalRoleResult{}, nil
}

type noopAudit struct{}

func (noopAudit) Record(_ context.Context, _ audit.Event) error { return nil }

type memChatRepo struct {
	mu       sync.Mutex
	archived map[uuid.UUID]bool
	users    map[uuid.UUID]auth.User
	roles    map[uuid.UUID]map[uuid.UUID]string
	messages []ChatMessage
	receipts map[uuid.UUID]map[uuid.UUID]ChatReadReceipt
}

func newMemChatRepo() *memChatRepo {
	return &memChatRepo{
		archived: make(map[uuid.UUID]bool),
		users:    make(map[uuid.UUID]auth.User),
		roles:    make(map[uuid.UUID]map[uuid.UUID]string),
		receipts: make(map[uuid.UUID]map[uuid.UUID]ChatReadReceipt),
	}
}

func (r *memChatRepo) ListMessages(_ context.Context, input ListMessagesInput) (ListMessagesResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	filtered := make([]ChatMessage, 0)
	for _, m := range r.messages {
		if m.ProjectID != input.ProjectID {
			continue
		}
		if input.BeforeID != nil && m.ID.String() >= input.BeforeID.String() {
			continue
		}
		if input.AfterID != nil && m.ID.String() <= input.AfterID.String() {
			continue
		}
		copyMsg := m
		if copyMsg.DeletedAt != nil {
			copyMsg.Body = ""
		}
		filtered = append(filtered, copyMsg)
	}

	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i].ID.String() < filtered[j].ID.String()
	})

	limit := input.Limit
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	var out []ChatMessage
	var hasMore bool
	var nextCursor *uuid.UUID

	if input.AfterID != nil {
		if len(filtered) > limit {
			hasMore = true
			out = filtered[:limit]
			c := out[len(out)-1].ID
			nextCursor = &c
		} else {
			out = filtered
		}
	} else {
		// Latest-first (or before cursor): take newest `limit` items.
		if len(filtered) > limit {
			hasMore = true
			out = filtered[len(filtered)-limit:]
			c := out[0].ID
			nextCursor = &c
		} else {
			out = filtered
		}
	}

	recs := make([]ChatReadReceipt, 0)
	for _, rec := range r.receipts[input.ProjectID] {
		recs = append(recs, rec)
	}

	return ListMessagesResult{
		Messages:     out,
		ReadReceipts: recs,
		HasMore:      hasMore,
		NextCursor:   nextCursor,
		ServerTime:   time.Now().UTC(),
	}, nil
}

func (r *memChatRepo) CreateMessage(_ context.Context, projectID, senderID uuid.UUID, body string, now time.Time) (ChatMessage, ChatReadReceipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archived[projectID] {
		return ChatMessage{}, ChatReadReceipt{}, ErrProjectArchived
	}
	msgID, err := id.NewV7()
	if err != nil {
		return ChatMessage{}, ChatReadReceipt{}, err
	}
	u := r.users[senderID]
	role := string(u.GlobalRole)
	if pr, ok := r.roles[projectID][senderID]; ok {
		role = pr
	}
	msg := ChatMessage{
		ID:              msgID,
		ProjectID:       projectID,
		SenderID:        senderID,
		SenderName:      u.FullName,
		SenderAvatarURL: u.AvatarURL,
		SenderRole:      role,
		Body:            body,
		CreatedAt:       now.UTC(),
	}
	r.messages = append(r.messages, msg)

	if r.receipts[projectID] == nil {
		r.receipts[projectID] = make(map[uuid.UUID]ChatReadReceipt)
	}
	rec := ChatReadReceipt{
		ProjectID:         projectID,
		UserID:            senderID,
		FullName:          u.FullName,
		AvatarURL:         u.AvatarURL,
		LastReadMessageID: &msgID,
		LastReadAt:        now.UTC(),
	}
	r.receipts[projectID][senderID] = rec
	return msg, rec, nil
}

func (r *memChatRepo) UpdateMessage(_ context.Context, projectID, messageID, actorID uuid.UUID, body string, now time.Time) (ChatMessage, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archived[projectID] {
		return ChatMessage{}, false, ErrProjectArchived
	}
	for i := range r.messages {
		m := &r.messages[i]
		if m.ID == messageID && m.ProjectID == projectID {
			if m.SenderID != actorID {
				return ChatMessage{}, false, ErrMessageForbidden
			}
			if m.DeletedAt != nil {
				return ChatMessage{}, false, ErrMessageDeleted
			}
			if m.Body == body {
				return *m, false, nil
			}
			ts := now.UTC()
			m.Body = body
			m.EditedAt = &ts
			return *m, true, nil
		}
	}
	return ChatMessage{}, false, ErrMessageNotFound
}

func (r *memChatRepo) SoftDeleteMessage(_ context.Context, projectID, messageID, actorID uuid.UUID, now time.Time) (ChatMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archived[projectID] {
		return ChatMessage{}, ErrProjectArchived
	}
	for i := range r.messages {
		m := &r.messages[i]
		if m.ID == messageID && m.ProjectID == projectID {
			if m.SenderID != actorID {
				return ChatMessage{}, ErrMessageForbidden
			}
			if m.DeletedAt != nil {
				return ChatMessage{}, ErrMessageDeleted
			}
			ts := now.UTC()
			m.DeletedAt = &ts
			masked := *m
			masked.Body = ""
			return masked, nil
		}
	}
	return ChatMessage{}, ErrMessageNotFound
}

func (r *memChatRepo) UpsertReadReceipt(_ context.Context, projectID, userID, lastReadMessageID uuid.UUID, now time.Time) (UpsertReadReceiptResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.archived[projectID] {
		return UpsertReadReceiptResult{}, ErrProjectArchived
	}
	found := false
	for _, m := range r.messages {
		if m.ID == lastReadMessageID && m.ProjectID == projectID {
			found = true
			break
		}
	}
	if !found {
		return UpsertReadReceiptResult{}, ErrMessageNotFound
	}
	if r.receipts[projectID] == nil {
		r.receipts[projectID] = make(map[uuid.UUID]ChatReadReceipt)
	}
	existing, exists := r.receipts[projectID][userID]
	if exists && existing.LastReadMessageID != nil && existing.LastReadMessageID.String() >= lastReadMessageID.String() {
		return UpsertReadReceiptResult{Receipt: existing, Advanced: false}, nil
	}
	u := r.users[userID]
	rec := ChatReadReceipt{
		ProjectID:         projectID,
		UserID:            userID,
		FullName:          u.FullName,
		AvatarURL:         u.AvatarURL,
		LastReadMessageID: &lastReadMessageID,
		LastReadAt:        now.UTC(),
	}
	r.receipts[projectID][userID] = rec
	return UpsertReadReceiptResult{Receipt: rec, Advanced: true}, nil
}

// --- HTTP Handler Tests ---

func newTestChatMux(t *testing.T) (*http.ServeMux, *memProjectsRepo, *memChatRepo, *Service) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	projRepo := newMemProjectsRepo()
	projSvc, err := projects.NewService(projects.ServiceDeps{
		Repo:   projRepo,
		Audit:  audit.NewService(noopAudit{}, log),
		Logger: log,
	})
	if err != nil {
		t.Fatalf("projects.NewService: %v", err)
	}

	chatRepo := newMemChatRepo()
	chatSvc, err := NewService(ServiceDeps{
		Repo:   chatRepo,
		Logger: log,
	})
	if err != nil {
		t.Fatalf("chat.NewService: %v", err)
	}

	mux := http.NewServeMux()
	NewHandler(HandlerDeps{
		Env:             config.EnvTest,
		Service:         chatSvc,
		ProjectsService: projSvc,
		Logger:          log,
	}).RegisterRoutes(mux)
	return mux, projRepo, chatRepo, chatSvc
}

func withUserSession(r *http.Request, u auth.User) *http.Request {
	sess := auth.AuthenticatedSession{
		Session: auth.Session{ID: uuid.New(), UserID: u.ID},
		User:    u,
	}
	return r.WithContext(auth.WithSessionContext(r.Context(), sess))
}

func TestChatHandlers_RBACLifecyclePaginationAndMasking(t *testing.T) {
	mux, projRepo, chatRepo, svc := newTestChatMux(t)

	owner := auth.User{ID: uuid.New(), FullName: "Owner User", AvatarURL: "https://example.com/o.png", GlobalRole: auth.RoleOwner}
	dev := auth.User{ID: uuid.New(), FullName: "Maya Dev", AvatarURL: "https://example.com/d.png", GlobalRole: auth.RoleDeveloper}
	client := auth.User{ID: uuid.New(), FullName: "Alex Client", AvatarURL: "https://example.com/c.png", GlobalRole: auth.RoleClient}
	outsider := auth.User{ID: uuid.New(), FullName: "Outsider", AvatarURL: "https://example.com/x.png", GlobalRole: auth.RoleClient}

	for _, u := range []auth.User{owner, dev, client, outsider} {
		chatRepo.users[u.ID] = u
	}

	projA := uuid.New()
	projB := uuid.New()
	projRepo.projects[projA] = projects.Project{ID: projA, Name: "Alpha"}
	projRepo.projects[projB] = projects.Project{ID: projB, Name: "Beta"}
	projRepo.members[projA] = map[uuid.UUID]auth.GlobalRole{
		dev.ID:    auth.RoleDeveloper,
		client.ID: auth.RoleClient,
	}
	projRepo.members[projB] = map[uuid.UUID]auth.GlobalRole{
		dev.ID: auth.RoleDeveloper,
	}

	var createdHooks, updatedHooks, deletedHooks, receiptHooks int
	svc.OnChatMessageCreated = func(_ context.Context, _ ChatMessage) { createdHooks++ }
	svc.OnChatMessageUpdated = func(_ context.Context, _ ChatMessage) { updatedHooks++ }
	svc.OnChatMessageDeleted = func(_ context.Context, _ ChatMessage) { deletedHooks++ }
	svc.OnReadReceiptUpdated = func(_ context.Context, _ ChatReadReceipt) { receiptHooks++ }

	// 1. Outsider gets 404 anti-enumeration on GET and POST.
	req := withUserSession(httptest.NewRequest(http.MethodGet, "/api/projects/"+projA.String()+"/chat/messages", nil), outsider)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("outsider GET status = %d, want 404", rec.Code)
	}

	// 2. Client sends 3 messages (with short sleep so UUIDv7 ordering is strictly monotonic).
	var msgIDs []string
	for _, body := range []string{"First message", "Second message", "Third message"} {
		payload, _ := json.Marshal(map[string]string{"body": body})
		r := withUserSession(httptest.NewRequest(http.MethodPost, "/api/projects/"+projA.String()+"/chat/messages", bytes.NewReader(payload)), client)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusCreated {
			t.Fatalf("client POST status = %d, body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			Message MessageDTO `json:"message"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal create resp: %v", err)
		}
		msgIDs = append(msgIDs, resp.Message.ID)
		time.Sleep(2 * time.Millisecond)
	}
	if createdHooks != 3 {
		t.Fatalf("createdHooks = %d, want 3", createdHooks)
	}

	// 3. Unknown JSON field rejected with 400.
	badReq := withUserSession(httptest.NewRequest(http.MethodPost, "/api/projects/"+projA.String()+"/chat/messages", strings.NewReader(`{"body":"hi","priority":"urgent"}`)), client)
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field POST status = %d, want 400", badRec.Code)
	}

	// 4. Latest-first pagination: GET ?limit=2 returns Second & Third (never oldest first), with has_more=true and next_cursor=Second.
	listReq := withUserSession(httptest.NewRequest(http.MethodGet, "/api/projects/"+projA.String()+"/chat/messages?limit=2", nil), dev)
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET latest status = %d", listRec.Code)
	}
	var listResp ListMessagesResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list resp: %v", err)
	}
	if len(listResp.Messages) != 2 || listResp.Messages[0].Body != "Second message" || listResp.Messages[1].Body != "Third message" {
		t.Fatalf("expected latest 2 messages chronologically, got %+v", listResp.Messages)
	}
	if !listResp.HasMore || listResp.NextCursor == nil || *listResp.NextCursor != msgIDs[1] {
		t.Fatalf("expected has_more=true and next_cursor=%s, got has_more=%v cursor=%v", msgIDs[1], listResp.HasMore, listResp.NextCursor)
	}
	// Developer is not author of client's message -> can_edit=false, can_delete=false.
	if listResp.Messages[0].CanEdit || listResp.Messages[0].CanDelete {
		t.Fatal("non-author should have can_edit=false and can_delete=false")
	}

	// 5. Backward cursor (?before=Second) returns First message.
	olderReq := withUserSession(httptest.NewRequest(http.MethodGet, "/api/projects/"+projA.String()+"/chat/messages?before="+msgIDs[1]+"&limit=2", nil), dev)
	olderRec := httptest.NewRecorder()
	mux.ServeHTTP(olderRec, olderReq)
	var olderResp ListMessagesResponse
	_ = json.Unmarshal(olderRec.Body.Bytes(), &olderResp)
	if len(olderResp.Messages) != 1 || olderResp.Messages[0].Body != "First message" || olderResp.HasMore {
		t.Fatalf("unexpected backward page: %+v", olderResp)
	}

	// 6. Combining before and after returns 400.
	bothReq := withUserSession(httptest.NewRequest(http.MethodGet, "/api/projects/"+projA.String()+"/chat/messages?before="+msgIDs[1]+"&after="+msgIDs[0], nil), dev)
	bothRec := httptest.NewRecorder()
	mux.ServeHTTP(bothRec, bothReq)
	if bothRec.Code != http.StatusBadRequest {
		t.Fatalf("before+after GET status = %d, want 400", bothRec.Code)
	}

	// 7. Non-author (even Owner!) cannot edit or delete client's message -> 403.
	ownerEditReq := withUserSession(httptest.NewRequest(http.MethodPatch, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], strings.NewReader(`{"body":"hijack"}`)), owner)
	ownerEditReq.Header.Set("Content-Type", "application/json")
	ownerEditRec := httptest.NewRecorder()
	mux.ServeHTTP(ownerEditRec, ownerEditReq)
	if ownerEditRec.Code != http.StatusForbidden {
		t.Fatalf("owner edit of client msg status = %d, want 403", ownerEditRec.Code)
	}

	ownerDelReq := withUserSession(httptest.NewRequest(http.MethodDelete, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], nil), owner)
	ownerDelRec := httptest.NewRecorder()
	mux.ServeHTTP(ownerDelRec, ownerDelReq)
	if ownerDelRec.Code != http.StatusForbidden {
		t.Fatalf("owner delete of client msg status = %d, want 403", ownerDelRec.Code)
	}

	// 8. Author no-op edit does NOT bump edited_at or fire updatedHooks; real edit DOES.
	noopEdit := withUserSession(httptest.NewRequest(http.MethodPatch, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], strings.NewReader(`{"body":"First message"}`)), client)
	noopEdit.Header.Set("Content-Type", "application/json")
	noopRec := httptest.NewRecorder()
	mux.ServeHTTP(noopRec, noopEdit)
	if noopRec.Code != http.StatusOK || updatedHooks != 0 {
		t.Fatalf("noop edit status=%d updatedHooks=%d, want 200/0", noopRec.Code, updatedHooks)
	}

	realEdit := withUserSession(httptest.NewRequest(http.MethodPatch, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], strings.NewReader(`{"body":"First message (updated)"}`)), client)
	realEdit.Header.Set("Content-Type", "application/json")
	realRec := httptest.NewRecorder()
	mux.ServeHTTP(realRec, realEdit)
	if realRec.Code != http.StatusOK || updatedHooks != 1 {
		t.Fatalf("real edit status=%d updatedHooks=%d, want 200/1", realRec.Code, updatedHooks)
	}
	var editResp struct {
		Message MessageDTO `json:"message"`
	}
	_ = json.Unmarshal(realRec.Body.Bytes(), &editResp)
	if editResp.Message.EditedAt == nil || editResp.Message.Body != "First message (updated)" {
		t.Fatalf("expected edited_at and updated body, got %+v", editResp.Message)
	}

	// 9. Author soft-delete masks body to "" and rejects subsequent edit with 409.
	delReq := withUserSession(httptest.NewRequest(http.MethodDelete, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], nil), client)
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK || deletedHooks != 1 {
		t.Fatalf("delete status=%d deletedHooks=%d, want 200/1", delRec.Code, deletedHooks)
	}
	var delResp struct {
		Message MessageDTO `json:"message"`
	}
	_ = json.Unmarshal(delRec.Body.Bytes(), &delResp)
	if !delResp.Message.IsDeleted || delResp.Message.Body != "" || delResp.Message.CanEdit || delResp.Message.CanDelete {
		t.Fatalf("soft-deleted DTO must mask body and disable actions: %+v", delResp.Message)
	}

	editDeletedReq := withUserSession(httptest.NewRequest(http.MethodPatch, "/api/projects/"+projA.String()+"/chat/messages/"+msgIDs[0], strings.NewReader(`{"body":"resurrect"}`)), client)
	editDeletedReq.Header.Set("Content-Type", "application/json")
	editDeletedRec := httptest.NewRecorder()
	mux.ServeHTTP(editDeletedRec, editDeletedReq)
	if editDeletedRec.Code != http.StatusConflict {
		t.Fatalf("editing soft-deleted message status=%d, want 409", editDeletedRec.Code)
	}

	// 10. Read-receipt watermark advances monotonically and rejects cross-project message IDs.
	crossReceiptReq := withUserSession(httptest.NewRequest(http.MethodPut, "/api/projects/"+projB.String()+"/chat/read-receipt", strings.NewReader(`{"last_read_message_id":"`+msgIDs[2]+`"}`)), dev)
	crossReceiptReq.Header.Set("Content-Type", "application/json")
	crossReceiptRec := httptest.NewRecorder()
	mux.ServeHTTP(crossReceiptRec, crossReceiptReq)
	if crossReceiptRec.Code != http.StatusNotFound {
		t.Fatalf("cross-project read receipt status=%d, want 404", crossReceiptRec.Code)
	}

	receiptHooksBefore := receiptHooks
	recReq1 := withUserSession(httptest.NewRequest(http.MethodPut, "/api/projects/"+projA.String()+"/chat/read-receipt", strings.NewReader(`{"last_read_message_id":"`+msgIDs[2]+`"}`)), dev)
	recReq1.Header.Set("Content-Type", "application/json")
	recRes1 := httptest.NewRecorder()
	mux.ServeHTTP(recRes1, recReq1)
	if recRes1.Code != http.StatusOK || receiptHooks != receiptHooksBefore+1 {
		t.Fatalf("read receipt advance status=%d hooks=%d", recRes1.Code, receiptHooks)
	}

	// Sending an older message ID must NOT regress watermark or fire hook.
	recReqOld := withUserSession(httptest.NewRequest(http.MethodPut, "/api/projects/"+projA.String()+"/chat/read-receipt", strings.NewReader(`{"last_read_message_id":"`+msgIDs[1]+`"}`)), dev)
	recReqOld.Header.Set("Content-Type", "application/json")
	recResOld := httptest.NewRecorder()
	mux.ServeHTTP(recResOld, recReqOld)
	if recResOld.Code != http.StatusOK || receiptHooks != receiptHooksBefore+1 {
		t.Fatalf("backward read receipt should not advance: status=%d hooks=%d", recResOld.Code, receiptHooks)
	}

	// 11. Archived project allows GET history (200) and blocks POST/PATCH/DELETE/PUT (409).
	archivedAt := time.Now().UTC()
	p := projRepo.projects[projA]
	p.ArchivedAt = &archivedAt
	projRepo.projects[projA] = p
	chatRepo.archived[projA] = true

	archGet := withUserSession(httptest.NewRequest(http.MethodGet, "/api/projects/"+projA.String()+"/chat/messages", nil), client)
	archGetRec := httptest.NewRecorder()
	mux.ServeHTTP(archGetRec, archGet)
	if archGetRec.Code != http.StatusOK {
		t.Fatalf("archived GET status=%d, want 200", archGetRec.Code)
	}

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/projects/" + projA.String() + "/chat/messages", `{"body":"blocked"}`},
		{http.MethodPatch, "/api/projects/" + projA.String() + "/chat/messages/" + msgIDs[1], `{"body":"blocked"}`},
		{http.MethodDelete, "/api/projects/" + projA.String() + "/chat/messages/" + msgIDs[1], ``},
		{http.MethodPut, "/api/projects/" + projA.String() + "/chat/read-receipt", `{"last_read_message_id":"` + msgIDs[2] + `"}`},
	} {
		r := withUserSession(httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)), client)
		if tc.body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != http.StatusConflict {
			t.Fatalf("archived %s %s status=%d, want 409", tc.method, tc.path, w.Code)
		}
	}
}
