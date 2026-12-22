package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/projects"
	"reqora/backend/internal/requests"
	"reqora/backend/internal/security"
)

// --- Offline SQL / Scan Column-Count Parity Test ---

type countingRow struct {
	count int
}

func (c *countingRow) Scan(dest ...any) error {
	c.count = len(dest)
	return nil
}

func TestConsumeWSTicketQuery_ScanColumnCountParity(t *testing.T) {
	idx := strings.Index(strings.ToUpper(consumeWSTicketQuery), "RETURNING ")
	if idx < 0 {
		t.Fatal("consumeWSTicketQuery missing RETURNING clause")
	}
	returningCols := strings.Split(strings.TrimSpace(consumeWSTicketQuery[idx+len("RETURNING "):]), ",")
	row := &countingRow{}
	if _, err := scanConsumedTicketRow(row); err != nil {
		t.Fatalf("scanConsumedTicketRow failed: %v", err)
	}
	if len(returningCols) != row.count {
		t.Fatalf("SQL RETURNING column count (%d) != Scan destination count (%d)", len(returningCols), row.count)
	}
}

// --- In-Memory Test Harness ---

type memAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (m *memAuditRecorder) Record(_ context.Context, ev audit.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev)
	return nil
}

func (m *memAuditRecorder) snapshot() []audit.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]audit.Event, len(m.events))
	copy(out, m.events)
	return out
}

type storedTicket struct {
	ticketID   uuid.UUID
	userID     uuid.UUID
	sessionID  uuid.UUID
	ticketHash string
	expiresAt  time.Time
	consumedAt *time.Time
}

type memSessionState struct {
	user       auth.User
	session    auth.Session
	rawToken   string
	rawCSRF    string
	revoked    bool
	lastSeenAt time.Time
}

type memTicketRepo struct {
	mu       sync.Mutex
	tickets  map[string]*storedTicket
	sessions map[uuid.UUID]*memSessionState
}

func newMemTicketRepo() *memTicketRepo {
	return &memTicketRepo{
		tickets:  make(map[string]*storedTicket),
		sessions: make(map[uuid.UUID]*memSessionState),
	}
}

func (r *memTicketRepo) registerSession(st *memSessionState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[st.session.ID] = st
}

func (r *memTicketRepo) revokeSession(sessionID uuid.UUID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st, ok := r.sessions[sessionID]; ok {
		st.revoked = true
	}
}

func (r *memTicketRepo) CreateTicket(_ context.Context, userID, sessionID uuid.UUID, ticketHash string, expiresAt, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tickets[ticketHash] = &storedTicket{
		ticketID:   uuid.New(),
		userID:     userID,
		sessionID:  sessionID,
		ticketHash: ticketHash,
		expiresAt:  expiresAt.UTC(),
	}
	return nil
}

func (r *memTicketRepo) ConsumeTicket(_ context.Context, ticketHash string, now time.Time, sessionIdleTTL time.Duration) (ConsumedTicket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	t, ok := r.tickets[ticketHash]
	if !ok || t.consumedAt != nil || !t.expiresAt.After(now.UTC()) {
		return ConsumedTicket{}, ErrInvalidTicket
	}
	sess, ok := r.sessions[t.sessionID]
	if !ok || sess.revoked || sess.user.ID != t.userID {
		return ConsumedTicket{}, ErrInvalidTicket
	}
	if !sess.session.ExpiresAt.After(now.UTC()) || !sess.lastSeenAt.Add(sessionIdleTTL).After(now.UTC()) {
		return ConsumedTicket{}, ErrInvalidTicket
	}
	consumedAt := now.UTC()
	t.consumedAt = &consumedAt

	return ConsumedTicket{
		TicketID:   t.ticketID,
		UserID:     sess.user.ID,
		SessionID:  sess.session.ID,
		GlobalRole: sess.user.GlobalRole,
		FullName:   sess.user.FullName,
		AvatarURL:  sess.user.AvatarURL,
	}, nil
}

type memAccessResolver struct {
	mu      sync.RWMutex
	members map[uuid.UUID]map[uuid.UUID]auth.GlobalRole
}

func newMemAccessResolver() *memAccessResolver {
	return &memAccessResolver{
		members: make(map[uuid.UUID]map[uuid.UUID]auth.GlobalRole),
	}
}

func (m *memAccessResolver) grant(projectID, userID uuid.UUID, role auth.GlobalRole) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.members[projectID] == nil {
		m.members[projectID] = make(map[uuid.UUID]auth.GlobalRole)
	}
	m.members[projectID][userID] = role
}

func (m *memAccessResolver) revoke(projectID, userID uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if proj := m.members[projectID]; proj != nil {
		delete(proj, userID)
	}
}

func (m *memAccessResolver) ResolveProjectAccess(_ context.Context, projectID, userID uuid.UUID, globalRole auth.GlobalRole) (projects.Project, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if globalRole == auth.RoleOwner {
		return projects.Project{ID: projectID, MyRole: auth.RoleOwner}, nil
	}
	if proj := m.members[projectID]; proj != nil {
		if role, ok := proj[userID]; ok {
			return projects.Project{ID: projectID, MyRole: role}, nil
		}
	}
	return projects.Project{}, projects.ErrProjectNotFound
}

// noopRequestsRepo satisfies requests.Repository minimally so tests can create
// a real requests.Service and verify BindRequestHooks.
type noopRequestsRepo struct{}

func (noopRequestsRepo) Create(context.Context, uuid.UUID, uuid.UUID, requests.CreateRequestInput, time.Time) (requests.Request, error) {
	return requests.Request{}, errors.New("unused")
}
func (noopRequestsRepo) List(context.Context, uuid.UUID, requests.ListRequestsFilter) (requests.ListRequestsResult, error) {
	return requests.ListRequestsResult{}, nil
}
func (noopRequestsRepo) GetByID(context.Context, uuid.UUID, uuid.UUID) (requests.Request, error) {
	return requests.Request{}, errors.New("unused")
}
func (noopRequestsRepo) Update(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, requests.UpdateRequestInput, time.Time) (requests.Request, error) {
	return requests.Request{}, errors.New("unused")
}
func (noopRequestsRepo) Withdraw(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, time.Time) (requests.Request, error) {
	return requests.Request{}, errors.New("unused")
}
func (noopRequestsRepo) TransitionStatus(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, requests.TransitionStatusInput, time.Time) (requests.TransitionStatusResult, error) {
	return requests.TransitionStatusResult{}, errors.New("unused")
}
func (noopRequestsRepo) ListComments(context.Context, uuid.UUID, uuid.UUID) ([]requests.RequestComment, error) {
	return nil, nil
}
func (noopRequestsRepo) CreateComment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, time.Time) (requests.CreateCommentResult, error) {
	return requests.CreateCommentResult{}, errors.New("unused")
}
func (noopRequestsRepo) SoftDeleteComment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID, time.Time) (requests.DeleteCommentResult, error) {
	return requests.DeleteCommentResult{}, errors.New("unused")
}

type wsTestHarness struct {
	t         *testing.T
	server    *httptest.Server
	hub       *Hub
	repo      *memTicketRepo
	access    *memAccessResolver
	auditRec  *memAuditRecorder
	nowMu     sync.Mutex
	now       time.Time
	origin    string
	sessions  map[string]*memSessionState
	sessByTok map[string]*memSessionState
}

func newWSTestHarness(t *testing.T, wsCfg config.WSConfig) *wsTestHarness {
	t.Helper()
	origin := "http://localhost:5173"
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditRec := &memAuditRecorder{}
	auditSvc := audit.NewService(auditRec, log)
	repo := newMemTicketRepo()
	access := newMemAccessResolver()

	h := &wsTestHarness{
		t:         t,
		repo:      repo,
		access:    access,
		auditRec:  auditRec,
		now:       time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC),
		origin:    origin,
		sessions:  make(map[string]*memSessionState),
		sessByTok: make(map[string]*memSessionState),
	}
	nowFn := func() time.Time {
		h.nowMu.Lock()
		defer h.nowMu.Unlock()
		return h.now
	}

	hub, err := NewHub(HubDeps{
		Config:         wsCfg,
		AccessResolver: access,
		Logger:         log,
		Now:            nowFn,
	})
	if err != nil {
		t.Fatalf("NewHub failed: %v", err)
	}
	h.hub = hub

	wsHandler := NewHandler(HandlerDeps{
		Env:              config.EnvTest,
		WSConfig:         wsCfg,
		AllowedOrigins:   []string{origin},
		SessionIdleTTL:   24 * time.Hour,
		TrustedProxyHops: 1,
		Repo:             repo,
		Hub:              hub,
		Audit:            auditSvc,
		Logger:           log,
		Now:              nowFn,
	})

	limiter := security.NewRateLimiter(security.RateLimiterConfig{
		MaxEntries: 1000,
		Now:        nowFn,
	})

	sessionMiddleware := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(security.SessionCookieName)
			if err == nil {
				if st, ok := h.sessByTok[cookie.Value]; ok && !st.revoked {
					ctx := auth.WithSessionContext(r.Context(), auth.AuthenticatedSession{
						User:    st.user,
						Session: st.session,
					})
					ctx = security.WithActorID(ctx, st.user.ID)
					ctx = security.WithCSRFHash(ctx, st.session.CSRFSecretHash)
					r = r.WithContext(ctx)
				}
			}
			next.ServeHTTP(w, r)
		})
	}

	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{origin},
			TrustedProxyHops:    1,
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   6000,
			RateLimitIPBurst:    200,
			RateLimitUserPerMin: 6000,
			RateLimitUserBurst:  200,
		},
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: sessionMiddleware,
		ExtraRoutes: func(mux *http.ServeMux) {
			wsHandler.RegisterRoutes(mux, limiter)
		},
	})

	srv := httptest.NewServer(app)
	h.server = srv
	t.Cleanup(func() {
		hub.Shutdown(context.Background())
		srv.Close()
	})
	return h
}

func (h *wsTestHarness) advance(d time.Duration) {
	h.nowMu.Lock()
	h.now = h.now.Add(d)
	h.nowMu.Unlock()
}

func (h *wsTestHarness) addUser(name string, role auth.GlobalRole) *memSessionState {
	userID := uuid.New()
	sessionID := uuid.New()
	rawTok := "sess-" + uuid.NewString()
	rawCSRF := "csrf-" + uuid.NewString()
	now := h.now
	st := &memSessionState{
		user: auth.User{
			ID:         userID,
			Email:      strings.ToLower(name) + "@example.com",
			FullName:   name,
			AvatarURL:  "https://lh3.googleusercontent.com/a/" + strings.ToLower(name),
			GlobalRole: role,
		},
		session: auth.Session{
			ID:             sessionID,
			UserID:         userID,
			TokenHash:      security.HashToken(rawTok),
			CSRFSecretHash: security.HashToken(rawCSRF),
			ExpiresAt:      now.Add(168 * time.Hour),
			LastSeenAt:     now,
		},
		rawToken:   rawTok,
		rawCSRF:    rawCSRF,
		lastSeenAt: now,
	}
	h.sessions[name] = st
	h.sessByTok[rawTok] = st
	h.repo.registerSession(st)
	return st
}

func (h *wsTestHarness) issueTicket(st *memSessionState) wsTicketResponse {
	h.t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.server.URL+WSTicketPath, nil)
	if err != nil {
		h.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Origin", h.origin)
	req.Header.Set(security.CSRFHeaderName, st.rawCSRF)
	req.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: st.rawToken})

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatalf("POST ws-ticket failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		h.t.Fatalf("expected 201 from POST ws-ticket, got %d: %s", resp.StatusCode, string(body))
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		h.t.Fatalf("expected Cache-Control: no-store, got %q", resp.Header.Get("Cache-Control"))
	}
	var out wsTicketResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		h.t.Fatalf("decode wsTicketResponse: %v", err)
	}
	return out
}

func (h *wsTestHarness) dialWS(ticket, origin string) (*websocket.Conn, *http.Response, error) {
	wsURL := "ws" + strings.TrimPrefix(h.server.URL, "http") + WSPath
	if ticket != "" {
		wsURL += "?ticket=" + url.QueryEscape(ticket)
	}
	headers := http.Header{}
	if origin != "" {
		headers.Set("Origin", origin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers})
}

func readEvent(t *testing.T, conn *websocket.Conn) Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("expected ws event, read error: %v", err)
	}
	var ev Event
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("unmarshal event %q: %v", string(data), err)
	}
	return ev
}

func sendClientMsg(t *testing.T, conn *websocket.Conn, msg ClientMessage) {
	t.Helper()
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal client msg: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("write client msg: %v", err)
	}
}

func assertNoEvent(t *testing.T, conn *websocket.Conn, wait time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err == nil {
		t.Fatalf("expected no event, but received: %s", string(data))
	}
}

// --- Tests ---

func TestWSTicketIssuance_AuthCSRFHashAndRateLimit(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{
		PublicURL:             "wss://reqora-api.onrender.com/api/ws",
		TicketTTL:             30 * time.Second,
		RateLimitTicketPerMin: 60,
		RateLimitTicketBurst:  2,
	})
	client := h.addUser("Client", auth.RoleClient)

	// 1. Unauthenticated request returns 401.
	unauthReq, _ := http.NewRequest(http.MethodPost, h.server.URL+WSTicketPath, nil)
	unauthReq.Header.Set("Origin", h.origin)
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatalf("unauth request error: %v", err)
	}
	unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauthResp.StatusCode)
	}

	// 2. Missing CSRF token returns 403.
	noCSRFReq, _ := http.NewRequest(http.MethodPost, h.server.URL+WSTicketPath, nil)
	noCSRFReq.Header.Set("Origin", h.origin)
	noCSRFReq.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: client.rawToken})
	noCSRFResp, err := http.DefaultClient.Do(noCSRFReq)
	if err != nil {
		t.Fatalf("no-csrf request error: %v", err)
	}
	noCSRFResp.Body.Close()
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 missing CSRF, got %d", noCSRFResp.StatusCode)
	}

	// 3. Unknown JSON fields rejected with 400.
	badBodyReq, _ := http.NewRequest(http.MethodPost, h.server.URL+WSTicketPath, bytes.NewBufferString(`{"priority":"urgent"}`))
	badBodyReq.Header.Set("Origin", h.origin)
	badBodyReq.Header.Set("Content-Type", "application/json")
	badBodyReq.Header.Set(security.CSRFHeaderName, client.rawCSRF)
	badBodyReq.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: client.rawToken})
	badBodyResp, err := http.DefaultClient.Do(badBodyReq)
	if err != nil {
		t.Fatalf("bad-body request error: %v", err)
	}
	badBodyResp.Body.Close()
	if badBodyResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 unknown body field, got %d", badBodyResp.StatusCode)
	}

	// 4. Valid issuance returns 201, stores SHA-256 hash only (never plaintext), includes ws_url.
	tok1 := h.issueTicket(client)
	if tok1.Ticket == "" || tok1.WSPath != WSPath || tok1.WSURL != "wss://reqora-api.onrender.com/api/ws" {
		t.Fatalf("unexpected ticket response: %+v", tok1)
	}
	if _, rawStored := h.repo.tickets[tok1.Ticket]; rawStored {
		t.Fatal("raw ticket must never be stored in repository")
	}
	if _, hashStored := h.repo.tickets[security.HashToken(tok1.Ticket)]; !hashStored {
		t.Fatal("expected SHA-256 ticket hash in repository")
	}

	// 5. Burst=2 exhausted -> 3rd rapid call receives 429 rate_limit_exceeded with Retry-After.
	// Note: badBodyReq above already consumed 1 token from ws_ticket_user bucket, tok1 consumed 2nd.
	rateReq, _ := http.NewRequest(http.MethodPost, h.server.URL+WSTicketPath, nil)
	rateReq.Header.Set("Origin", h.origin)
	rateReq.Header.Set(security.CSRFHeaderName, client.rawCSRF)
	rateReq.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: client.rawToken})
	rateResp, err := http.DefaultClient.Do(rateReq)
	if err != nil {
		t.Fatalf("rate-limit request error: %v", err)
	}
	rateResp.Body.Close()
	if rateResp.StatusCode != http.StatusTooManyRequests || rateResp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got status=%d Retry-After=%q", rateResp.StatusCode, rateResp.Header.Get("Retry-After"))
	}
}

func TestWSUpgrade_OriginReplayExpiryAndRevokedSession(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{TicketTTL: 30 * time.Second})
	client := h.addUser("Alice", auth.RoleClient)
	ticket1 := h.issueTicket(client)

	// 1. Disallowed or missing Origin rejected with 403 prior to upgrade.
	if conn, resp, err := h.dialWS(ticket1.Ticket, "https://evil.example.com"); err == nil {
		_ = conn.CloseNow()
		t.Fatal("expected evil origin dial to fail")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for evil origin, got resp=%v err=%v", resp, err)
	}
	if conn, resp, err := h.dialWS(ticket1.Ticket, ""); err == nil {
		_ = conn.CloseNow()
		t.Fatal("expected missing origin dial to fail")
	} else if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for missing origin, got resp=%v err=%v", resp, err)
	}

	// 2. Valid ticket upgrades cleanly and receives initial "connected" event.
	conn, _, err := h.dialWS(ticket1.Ticket, h.origin)
	if err != nil {
		t.Fatalf("expected valid ws dial to succeed, got %v", err)
	}
	defer conn.CloseNow()
	ev := readEvent(t, conn)
	if ev.Type != TypeConnected {
		t.Fatalf("expected initial event %q, got %q", TypeConnected, ev.Type)
	}
	if !h.hub.IsUserOnline(client.user.ID) {
		t.Fatal("expected hub.IsUserOnline to be true while connected")
	}

	// 3. Replaying the already-consumed ticket fails with 401.
	if replayConn, resp, err := h.dialWS(ticket1.Ticket, h.origin); err == nil {
		_ = replayConn.CloseNow()
		t.Fatal("expected ticket replay to fail")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on ticket replay, got resp=%v err=%v", resp, err)
	}

	// 4. Expired ticket fails with 401.
	ticket2 := h.issueTicket(client)
	h.advance(31 * time.Second)
	if expConn, resp, err := h.dialWS(ticket2.Ticket, h.origin); err == nil {
		_ = expConn.CloseNow()
		t.Fatal("expected expired ticket to fail")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on expired ticket, got resp=%v err=%v", resp, err)
	}

	// 5. Ticket belonging to a revoked session fails with 401.
	ticket3 := h.issueTicket(client)
	h.repo.revokeSession(client.session.ID)
	if revConn, resp, err := h.dialWS(ticket3.Ticket, h.origin); err == nil {
		_ = revConn.CloseNow()
		t.Fatal("expected revoked-session ticket to fail")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on revoked-session ticket, got resp=%v err=%v", resp, err)
	}

	// 6. Verify audit trail recorded invalid origin and invalid ticket without leaking raw ticket strings.
	events := h.auditRec.snapshot()
	var sawOrigin, sawTicket bool
	for _, ae := range events {
		if ae.EventType == audit.EventSecurityInvalidOrigin {
			sawOrigin = true
		}
		if ae.EventType == audit.EventSecurityWSTicketInvalid {
			sawTicket = true
		}
		rawMeta, _ := json.Marshal(ae.Metadata)
		if strings.Contains(string(rawMeta), ticket1.Ticket) || strings.Contains(string(rawMeta), ticket2.Ticket) {
			t.Fatal("audit metadata leaked raw WS ticket")
		}
	}
	if !sawOrigin || !sawTicket {
		t.Fatalf("expected invalid_origin (%v) and ws_ticket_invalid (%v) audit events", sawOrigin, sawTicket)
	}
}

func TestHub_ProjectAuthorizationEvictionAndLiveKanbanBroadcasts(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{})
	dev := h.addUser("Dev", auth.RoleDeveloper)
	client := h.addUser("Client", auth.RoleClient)
	outsider := h.addUser("Outsider", auth.RoleClient)

	projectID := uuid.New()
	h.access.grant(projectID, dev.user.ID, auth.RoleDeveloper)
	h.access.grant(projectID, client.user.ID, auth.RoleClient)

	devConn, _, err := h.dialWS(h.issueTicket(dev).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial dev: %v", err)
	}
	defer devConn.CloseNow()
	_ = readEvent(t, devConn) // connected

	clientConn, _, err := h.dialWS(h.issueTicket(client).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer clientConn.CloseNow()
	_ = readEvent(t, clientConn) // connected

	outsiderConn, _, err := h.dialWS(h.issueTicket(outsider).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial outsider: %v", err)
	}
	defer outsiderConn.CloseNow()
	_ = readEvent(t, outsiderConn) // connected

	// Ping/pong works over multiplexed socket.
	sendClientMsg(t, devConn, ClientMessage{Type: TypePing})
	if pong := readEvent(t, devConn); pong.Type != TypePong {
		t.Fatalf("expected pong, got %q", pong.Type)
	}

	// Dev & Client subscribe to authorized project.
	sendClientMsg(t, devConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: projectID.String()})
	if ev := readEvent(t, devConn); ev.Type != TypeProjectSubscribed || ev.ProjectID != projectID.String() {
		t.Fatalf("expected dev project.subscribed, got %+v", ev)
	}
	sendClientMsg(t, clientConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: projectID.String()})
	if ev := readEvent(t, clientConn); ev.Type != TypeProjectSubscribed || ev.ProjectID != projectID.String() {
		t.Fatalf("expected client project.subscribed, got %+v", ev)
	}

	// Outsider subscribing to unauthorized project is rejected with error:forbidden.
	sendClientMsg(t, outsiderConn, ClientMessage{Type: TypeProjectSubscribe, ProjectID: projectID.String()})
	errEv := readEvent(t, outsiderConn)
	if errEv.Type != TypeError {
		t.Fatalf("expected error event for outsider, got %+v", errEv)
	}
	rawErrPayload, _ := json.Marshal(errEv.Payload)
	if !strings.Contains(string(rawErrPayload), `"code":"forbidden"`) {
		t.Fatalf("expected forbidden error payload, got %s", string(rawErrPayload))
	}

	// Wire requests.Service hooks via BindRequestHooks and verify live Kanban & comment broadcasts.
	reqSvc, err := requests.NewService(requests.ServiceDeps{Repo: noopRequestsRepo{}})
	if err != nil {
		t.Fatalf("requests.NewService: %v", err)
	}
	BindRequestHooks(h.hub, reqSvc)

	reqID := uuid.New()
	now := h.now
	sampleReq := requests.Request{
		ID:                   reqID,
		ProjectID:            projectID,
		SubmittedBy:          client.user.ID,
		SubmittedByName:      client.user.FullName,
		SubmittedByAvatarURL: client.user.AvatarURL,
		Title:                "Fix invoice total rounding",
		Description:          "Rounding is off by 1 cent.",
		RequestType:          requests.TypeBugReport,
		Status:               requests.StatusInProgress,
		CommentCount:         0,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	// Trigger status change broadcast.
	reqSvc.OnRequestStatusChanged(context.Background(), sampleReq, requests.StatusSubmitted, dev.user.ID)

	devMoveEv := readEvent(t, devConn)
	clientMoveEv := readEvent(t, clientConn)
	if devMoveEv.Type != TypeRequestStatusChanged || clientMoveEv.Type != TypeRequestStatusChanged {
		t.Fatalf("expected request.status_changed on dev & client, got %q / %q", devMoveEv.Type, clientMoveEv.Type)
	}
	rawClientMove, _ := json.Marshal(clientMoveEv)
	if strings.Contains(string(rawClientMove), `"can_edit"`) || strings.Contains(string(rawClientMove), `"priority"`) {
		t.Fatalf("broadcast payload must be viewer-neutral and omit priority: %s", string(rawClientMove))
	}
	// Outsider must receive zero events.
	assertNoEvent(t, outsiderConn, 120*time.Millisecond)

	// Trigger comment created broadcast.
	commentID := uuid.New()
	reqSvc.OnCommentCreated(context.Background(), requests.RequestComment{
		ID:              commentID,
		RequestID:       reqID,
		ProjectID:       projectID,
		AuthorID:        dev.user.ID,
		AuthorName:      dev.user.FullName,
		AuthorAvatarURL: dev.user.AvatarURL,
		AuthorRole:      string(auth.RoleDeveloper),
		Body:            "Investigating now.",
		CreatedAt:       now,
		UpdatedAt:       now,
	}, 1)
	if ev := readEvent(t, clientConn); ev.Type != TypeRequestCommentCreated {
		t.Fatalf("expected request.comment_created on client, got %q", ev.Type)
	}
	_ = readEvent(t, devConn)

	// Removing client from project immediately evicts live event delivery and sends project.access_revoked.
	h.access.revoke(projectID, client.user.ID)
	h.hub.EvictUserFromProject(context.Background(), projectID, client.user.ID)

	revokedEv := readEvent(t, clientConn)
	if revokedEv.Type != TypeProjectAccessRevoked || revokedEv.ProjectID != projectID.String() {
		t.Fatalf("expected project.access_revoked on evicted client, got %+v", revokedEv)
	}

	// Subsequent project event reaches dev, NOT the evicted client.
	reqSvc.OnRequestWithdrawn(context.Background(), projectID, reqID, dev.user.ID)
	if ev := readEvent(t, devConn); ev.Type != TypeRequestWithdrawn {
		t.Fatalf("expected request.withdrawn on remaining dev, got %q", ev.Type)
	}
	assertNoEvent(t, clientConn, 120*time.Millisecond)

	// Logging out dev immediately disconnects dev's socket with CloseCodeSessionRevoked (4001).
	h.hub.DisconnectSession(context.Background(), dev.session.ID, dev.user.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, readErr := devConn.Read(ctx)
	if websocket.CloseStatus(readErr) != CloseCodeSessionRevoked {
		t.Fatalf("expected close code %d on logout disconnect, got %d (err=%v)", CloseCodeSessionRevoked, websocket.CloseStatus(readErr), readErr)
	}
}

func TestHub_LimitsSlowClientAndGracefulShutdown(t *testing.T) {
	h := newWSTestHarness(t, config.WSConfig{
		MaxConnsPerUser:         2,
		MaxTotalConns:           3,
		MaxMessageBytes:         1024,
		SendQueueSize:           4,
		InboundRatePerSec:       1,
		InboundBurst:            2,
		MaxSubscriptionsPerConn: 1,
		PingInterval:            5 * time.Second,
		PongTimeout:             15 * time.Second,
	})
	userA := h.addUser("UserA", auth.RoleOwner)
	userB := h.addUser("UserB", auth.RoleOwner)

	// 1. Per-user cap (2): 3rd connection supersedes oldest with CloseCodeSuperseded (4008).
	c1, _, err := h.dialWS(h.issueTicket(userA).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial c1: %v", err)
	}
	defer c1.CloseNow()
	_ = readEvent(t, c1)

	h.advance(time.Second)
	c2, _, err := h.dialWS(h.issueTicket(userA).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial c2: %v", err)
	}
	defer c2.CloseNow()
	_ = readEvent(t, c2)

	h.advance(time.Second)
	c3, _, err := h.dialWS(h.issueTicket(userA).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial c3: %v", err)
	}
	defer c3.CloseNow()
	_ = readEvent(t, c3)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _, c1Err := c1.Read(ctx)
	cancel()
	if websocket.CloseStatus(c1Err) != CloseCodeSuperseded {
		t.Fatalf("expected oldest socket close code %d, got %d (err=%v)", CloseCodeSuperseded, websocket.CloseStatus(c1Err), c1Err)
	}

	// 2. Global capacity cap (3): userB connects (3/3), then 2nd socket for userB returns 503.
	b1, _, err := h.dialWS(h.issueTicket(userB).Ticket, h.origin)
	if err != nil {
		t.Fatalf("dial b1: %v", err)
	}
	defer b1.CloseNow()
	_ = readEvent(t, b1)

	if b2, resp, err := h.dialWS(h.issueTicket(userB).Ticket, h.origin); err == nil {
		_ = b2.CloseNow()
		t.Fatal("expected 503 capacity error for 4th global socket")
	} else if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 ws_capacity_exceeded, got resp=%v err=%v", resp, err)
	}

	// 3. Inbound rate limit flood closes abusive socket with 1008 Policy Violation.
	// Burst=2 allows 2 messages; 3 more consecutive violations trigger close(1008).
	for i := 0; i < 6; i++ {
		_ = b1.Write(context.Background(), websocket.MessageText, []byte(`{"type":"ping"}`))
	}
	var gotPolicyClose bool
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rctx, rcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_, _, rerr := b1.Read(rctx)
		rcancel()
		if rerr != nil {
			if websocket.CloseStatus(rerr) == websocket.StatusPolicyViolation {
				gotPolicyClose = true
			}
			break
		}
	}
	if !gotPolicyClose {
		t.Fatal("expected abusive client to be closed with 1008 StatusPolicyViolation")
	}

	// 4. Oversized frame (>1024 bytes) closes socket cleanly.
	oversized := `{"type":"ping","project_id":"` + strings.Repeat("a", 1200) + `"}`
	_ = c2.Write(context.Background(), websocket.MessageText, []byte(oversized))
	octx, ocancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _, oerr := c2.Read(octx)
	ocancel()
	if oerr == nil {
		t.Fatal("expected oversized frame to terminate connection")
	}

	// 5. Graceful Hub.Shutdown closes remaining active socket (c3) with 1001 Going Away.
	h.hub.Shutdown(context.Background())
	sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _, serr := c3.Read(sctx)
	scancel()
	if websocket.CloseStatus(serr) != websocket.StatusGoingAway {
		t.Fatalf("expected close code 1001 Going Away on shutdown, got %d (err=%v)", websocket.CloseStatus(serr), serr)
	}
}
