//go:build !production

package securitysuite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgconn"

	"reqora/backend/internal/config"
	"reqora/backend/internal/id"
	"reqora/backend/internal/security"
)

// TestSecurity_BOLAAndCrossProjectIsolation exercises an authorization matrix
// across Owner, Developer (Project A), Client A (Project A), and Client B
// (Project B) to prove zero cross-project IDOR/BOLA leakage and strict RBAC.
func TestSecurity_BOLAAndCrossProjectIsolation(t *testing.T) {
	h := newSecurityHarness(t, defaultHarnessOptions())

	owner := h.loginStub("sub-owner", testOwnerEmail, "Platform Owner")
	dev := h.loginStub("sub-dev", "dev@sec.reqora.test", "Assigned Dev")
	clientA := h.loginStub("sub-client-a", "client-a@sec.reqora.test", "Client Alpha")
	clientB := h.loginStub("sub-client-b", "client-b@sec.reqora.test", "Client Beta")

	// Owner promotes Dev and creates isolated Project A and Project B.
	resp, raw := h.doJSON(owner, http.MethodPatch, "/api/admin/users/"+dev.UserID+"/role", map[string]string{"global_role": "developer"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("promote developer: got %d (%s)", resp.StatusCode, string(raw))
	}

	resp, raw = h.doJSON(owner, http.MethodPost, "/api/projects", map[string]string{"name": "Project Alpha", "description": "Isolated A"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project A: got %d (%s)", resp.StatusCode, string(raw))
	}
	projectA := mustDecodeMap(t, raw)["project"].(map[string]any)["id"].(string)

	resp, raw = h.doJSON(owner, http.MethodPost, "/api/projects", map[string]string{"name": "Project Beta", "description": "Isolated B"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project B: got %d (%s)", resp.StatusCode, string(raw))
	}
	projectB := mustDecodeMap(t, raw)["project"].(map[string]any)["id"].(string)

	// Assign Dev to Project A only.
	resp, raw = h.doJSON(owner, http.MethodPost, "/api/projects/"+projectA+"/members/developers", map[string]string{"user_id": dev.UserID})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("assign dev to project A: got %d (%s)", resp.StatusCode, string(raw))
	}

	// Onboard Client A to Project A and Client B to Project B via invite + Turnstile + approve.
	onboardClient := func(projectID string, client *testActor) {
		resp, raw := h.doJSON(owner, http.MethodPost, "/api/projects/"+projectID+"/invite", map[string]any{})
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			t.Fatalf("create invite for %s: got %d (%s)", projectID, resp.StatusCode, string(raw))
		}
		token := mustDecodeMap(t, raw)["invite"].(map[string]any)["token"].(string)

		// Invalid Turnstile token MUST be rejected before creating an access request.
		resp, _ = h.doJSON(client, http.MethodPost, "/api/invites/"+token+"/request", map[string]string{"turnstile_token": "bad-token"})
		if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 400/403 for invalid Turnstile token, got %d", resp.StatusCode)
		}

		// Valid Turnstile token submits pending access request.
		resp, raw = h.doJSON(client, http.MethodPost, "/api/invites/"+token+"/request", map[string]string{"turnstile_token": "valid-turnstile-token"})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("submit access request: got %d (%s)", resp.StatusCode, string(raw))
		}
		reqID := mustDecodeMap(t, raw)["access_request"].(map[string]any)["id"].(string)

		// Unapproved client MUST NOT access project board before approval.
		resp, _ = h.doJSON(client, http.MethodGet, "/api/projects/"+projectID+"/requests", nil)
		if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Fatalf("unapproved client accessed project requests: got %d", resp.StatusCode)
		}

		// Owner approves client.
		resp, raw = h.doJSON(owner, http.MethodPost, "/api/projects/"+projectID+"/access-requests/"+reqID+"/approve", map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("approve access request: got %d (%s)", resp.StatusCode, string(raw))
		}
	}
	onboardClient(projectA, clientA)
	onboardClient(projectB, clientB)

	// Client A creates a request, comment, and chat message in Project A.
	resp, raw = h.doJSON(clientA, http.MethodPost, "/api/projects/"+projectA+"/requests", map[string]any{
		"title":        "Alpha Bug",
		"description":  "Secret project alpha bug details",
		"request_type": "bug_report",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create request A1: got %d (%s)", resp.StatusCode, string(raw))
	}
	requestA1 := mustDecodeMap(t, raw)["request"].(map[string]any)["id"].(string)

	resp, raw = h.doJSON(clientA, http.MethodPost, "/api/projects/"+projectA+"/requests/"+requestA1+"/comments", map[string]string{
		"body": "Private clarification comment",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create comment: got %d (%s)", resp.StatusCode, string(raw))
	}
	commentA1 := mustDecodeMap(t, raw)["comment"].(map[string]any)["id"].(string)

	resp, raw = h.doJSON(clientA, http.MethodPost, "/api/projects/"+projectA+"/chat/messages", map[string]string{
		"body": "Private project alpha chat message",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat message: got %d (%s)", resp.StatusCode, string(raw))
	}
	msgA1 := mustDecodeMap(t, raw)["message"].(map[string]any)["id"].(string)

	// Trigger a notification for Client A by moving Request A1 status via Dev.
	resp, raw = h.doJSON(dev, http.MethodPatch, "/api/projects/"+projectA+"/requests/"+requestA1+"/status", map[string]string{
		"status": "under_review",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dev move status: got %d (%s)", resp.StatusCode, string(raw))
	}
	resp, raw = h.doJSON(clientA, http.MethodGet, "/api/notifications", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list client A notifications: got %d", resp.StatusCode)
	}
	notifsA := mustDecodeMap(t, raw)["notifications"].([]any)
	if len(notifsA) == 0 {
		t.Fatal("expected at least 1 notification for client A")
	}
	notifA1 := notifsA[0].(map[string]any)["id"].(string)

	// 1. Cross-project BOLA checks: Client B (only in Project B) MUST be blocked (404) on EVERY Project A resource.
	bolaChecks := []struct {
		name    string
		actor   *testActor
		method  string
		path    string
		payload any
		want    int
	}{
		{"Client B GET Project A", clientB, http.MethodGet, "/api/projects/" + projectA, nil, http.StatusNotFound},
		{"Client B GET Project A requests", clientB, http.MethodGet, "/api/projects/" + projectA + "/requests", nil, http.StatusNotFound},
		{"Client B POST Project A request", clientB, http.MethodPost, "/api/projects/" + projectA + "/requests", map[string]string{"title": "X", "description": "Y", "request_type": "other"}, http.StatusNotFound},
		{"Client B GET Project A request detail", clientB, http.MethodGet, "/api/projects/" + projectA + "/requests/" + requestA1, nil, http.StatusNotFound},
		{"Client B GET Project A comments", clientB, http.MethodGet, "/api/projects/" + projectA + "/requests/" + requestA1 + "/comments", nil, http.StatusNotFound},
		{"Client B DELETE Project A comment", clientB, http.MethodDelete, "/api/projects/" + projectA + "/requests/" + requestA1 + "/comments/" + commentA1, nil, http.StatusNotFound},
		{"Client B GET Project A chat", clientB, http.MethodGet, "/api/projects/" + projectA + "/chat/messages", nil, http.StatusNotFound},
		{"Client B POST Project A chat", clientB, http.MethodPost, "/api/projects/" + projectA + "/chat/messages", map[string]string{"body": "hijack"}, http.StatusNotFound},
		{"Client B PATCH Project A chat", clientB, http.MethodPatch, "/api/projects/" + projectA + "/chat/messages/" + msgA1, map[string]string{"body": "tamper"}, http.StatusNotFound},
		{"Client B PUT Project A read receipt", clientB, http.MethodPut, "/api/projects/" + projectA + "/chat/read-receipt", map[string]string{"last_read_message_id": msgA1}, http.StatusNotFound},
		{"Client B cross-user notification mark-read", clientB, http.MethodPatch, "/api/notifications/" + notifA1 + "/read", map[string]any{}, http.StatusNotFound},
		{"Cross-project comment BOLA (Project B URL with Project A requestId)", clientB, http.MethodGet, "/api/projects/" + projectB + "/requests/" + requestA1 + "/comments", nil, http.StatusNotFound},
		{"Dev unassigned Project B GET", dev, http.MethodGet, "/api/projects/" + projectB, nil, http.StatusNotFound},
		{"Dev unassigned Project B requests", dev, http.MethodGet, "/api/projects/" + projectB + "/requests", nil, http.StatusNotFound},
		// 2. Role escalation checks (403 forbidden).
		{"Client A status transition forbidden", clientA, http.MethodPatch, "/api/projects/" + projectA + "/requests/" + requestA1 + "/status", map[string]string{"status": "completed"}, http.StatusForbidden},
		{"Client A members list forbidden", clientA, http.MethodGet, "/api/projects/" + projectA + "/members", nil, http.StatusForbidden},
		{"Client A access requests forbidden", clientA, http.MethodGet, "/api/projects/" + projectA + "/access-requests", nil, http.StatusForbidden},
		{"Client A audit logs forbidden", clientA, http.MethodGet, "/api/admin/audit-logs", nil, http.StatusForbidden},
		{"Dev create top-level project forbidden", dev, http.MethodPost, "/api/projects", map[string]string{"name": "Rogue"}, http.StatusForbidden},
		{"Dev list platform users forbidden", dev, http.MethodGet, "/api/admin/users", nil, http.StatusForbidden},
		{"Dev audit logs forbidden", dev, http.MethodGet, "/api/admin/audit-logs", nil, http.StatusForbidden},
		{"Dev archive project forbidden", dev, http.MethodPost, "/api/projects/" + projectA + "/archive", map[string]any{}, http.StatusForbidden},
		{"Dev rotate invite forbidden", dev, http.MethodPost, "/api/projects/" + projectA + "/invite/rotate", map[string]any{}, http.StatusForbidden},
		{"Dev edit Client A chat message forbidden", dev, http.MethodPatch, "/api/projects/" + projectA + "/chat/messages/" + msgA1, map[string]string{"body": "tamper"}, http.StatusForbidden},
		{"Dev delete Client A comment forbidden", dev, http.MethodDelete, "/api/projects/" + projectA + "/requests/" + requestA1 + "/comments/" + commentA1, nil, http.StatusForbidden},
	}

	for _, tc := range bolaChecks {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := h.doJSON(tc.actor, tc.method, tc.path, tc.payload)
			if resp.StatusCode != tc.want {
				t.Fatalf("%s: got %d, want %d (body: %s)", tc.name, resp.StatusCode, tc.want, string(body))
			}
			// Never leak Project A secrets in denied responses.
			if strings.Contains(string(body), "Secret project alpha") || strings.Contains(string(body), "Private project alpha") {
				t.Fatalf("%s leaked restricted project data: %s", tc.name, string(body))
			}
		})
	}
}

// TestSecurity_CSRFOriginAndHeaders verifies Origin/CSRF enforcement on state-
// changing requests, audit logging of security rejections, and strict HTTP
// security and anti-crawling headers.
func TestSecurity_CSRFOriginAndHeaders(t *testing.T) {
	h := newSecurityHarness(t, defaultHarnessOptions())
	owner := h.loginStub("sub-owner-csrf", testOwnerEmail, "Owner")

	// Verify baseline security & anti-crawling headers on GET /api/auth/me.
	resp, _ := h.doJSON(owner, http.MethodGet, "/api/auth/me", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/auth/me: got %d", resp.StatusCode)
	}
	wantHeaders := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
		"X-Robots-Tag":           "noindex, nofollow, noarchive",
		"Cache-Control":          "no-store",
	}
	for k, want := range wantHeaders {
		if got := resp.Header.Get(k); got != want {
			t.Fatalf("header %s = %q, want %q", k, got, want)
		}
	}
	if resp.Header.Get("Content-Security-Policy") == "" || resp.Header.Get("Permissions-Policy") == "" {
		t.Fatal("expected Content-Security-Policy and Permissions-Policy headers on API responses")
	}

	// Helper sending raw request with custom Origin / CSRF headers.
	sendMutating := func(originHeader, csrfHeader string) int {
		req, err := http.NewRequest(http.MethodPost, h.server.URL+"/api/projects", bytes.NewBufferString(`{"name":"CSRF Test"}`))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if originHeader != "" {
			req.Header.Set("Origin", originHeader)
		}
		if csrfHeader != "" {
			req.Header.Set(security.CSRFHeaderName, csrfHeader)
		}
		res, err := owner.Client.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	if code := sendMutating("", owner.CSRFToken); code != http.StatusForbidden {
		t.Fatalf("missing Origin expected 403, got %d", code)
	}
	if code := sendMutating("https://evil.attacker.example", owner.CSRFToken); code != http.StatusForbidden {
		t.Fatalf("foreign Origin expected 403, got %d", code)
	}
	if code := sendMutating(h.origin, ""); code != http.StatusForbidden {
		t.Fatalf("missing CSRF token expected 403, got %d", code)
	}
	if code := sendMutating(h.origin, "forged-csrf-token-value"); code != http.StatusForbidden {
		t.Fatalf("wrong CSRF token expected 403, got %d", code)
	}

	// Verify both security.invalid_origin and security.csrf_failed were audited.
	var invalidOriginCount, csrfFailedCount int
	ctx := context.Background()
	if err := h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'security.invalid_origin'`).Scan(&invalidOriginCount); err != nil {
		t.Fatalf("count invalid_origin: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'security.csrf_failed'`).Scan(&csrfFailedCount); err != nil {
		t.Fatalf("count csrf_failed: %v", err)
	}
	if invalidOriginCount < 2 || csrfFailedCount < 2 {
		t.Fatalf("expected >=2 invalid_origin and >=2 csrf_failed audit rows, got %d and %d", invalidOriginCount, csrfFailedCount)
	}

	// Verify HSTS is emitted when APP_ENV=production.
	prodH := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	security.HeadersMiddleware(config.EnvProduction)(prodH).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/healthz", nil))
	if !strings.Contains(rec.Header().Get("Strict-Transport-Security"), "max-age=") {
		t.Fatalf("expected HSTS header in production, got %q", rec.Header().Get("Strict-Transport-Security"))
	}
}

// TestSecurity_XSSSQLiMassAssignmentAndSSRF verifies unknown-field mass-
// assignment rejection, Markdown XSS neutralization, SSRF immunity via a local
// canary server, and SQL injection resilience.
func TestSecurity_XSSSQLiMassAssignmentAndSSRF(t *testing.T) {
	h := newSecurityHarness(t, defaultHarnessOptions())
	owner := h.loginStub("sub-owner-inj", testOwnerEmail, "Owner")

	resp, raw := h.doJSON(owner, http.MethodPost, "/api/projects", map[string]string{"name": "Injection Lab"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project: %d (%s)", resp.StatusCode, string(raw))
	}
	projectID := mustDecodeMap(t, raw)["project"].(map[string]any)["id"].(string)

	// 1. Mass-assignment rejection (priority/urgency/severity/status/global_role).
	for _, field := range []string{"priority", "urgency", "severity", "status"} {
		payload := map[string]any{
			"title":        "Injected Field",
			"description":  "Attempting forbidden field",
			"request_type": "bug_report",
			field:          "urgent",
		}
		resp, _ = h.doJSON(owner, http.MethodPost, "/api/projects/"+projectID+"/requests", payload)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 rejecting unknown field %q, got %d", field, resp.StatusCode)
		}
	}
	resp, _ = h.doJSON(owner, http.MethodPatch, "/api/users/me/settings", map[string]any{
		"email_notifications_enabled": false,
		"global_role":                 "owner",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting global_role mass assignment on settings, got %d", resp.StatusCode)
	}

	// 2. Non-http(s) and credential-bearing reference_url rejection.
	for _, badURL := range []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"file:///etc/passwd",
		"http://admin:secret@127.0.0.1/internal",
	} {
		resp, _ = h.doJSON(owner, http.MethodPost, "/api/projects/"+projectID+"/requests", map[string]any{
			"title":         "Bad URL",
			"description":   "Testing URL guard",
			"request_type":  "bug_report",
			"reference_url": badURL,
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad reference_url %q, got %d", badURL, resp.StatusCode)
		}
	}

	// 3. SSRF canary + XSS Markdown sanitization check.
	var canaryHits atomic.Int32
	canary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		canaryHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer canary.Close()

	resp, raw = h.doJSON(owner, http.MethodPost, "/api/projects/"+projectID+"/requests", map[string]any{
		"title":         "XSS and SSRF Probe",
		"description":   "Hello <script>alert(1)</script> and [bad](javascript:alert(2)) and ![img](https://evil.example/p.png)",
		"request_type":  "bug_report",
		"reference_url": canary.URL + "/internal-metadata",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for valid http reference_url, got %d (%s)", resp.StatusCode, string(raw))
	}
	createdDesc := mustDecodeMap(t, raw)["request"].(map[string]any)["description"].(string)
	if strings.Contains(strings.ToLower(createdDesc), "<script") || strings.Contains(strings.ToLower(createdDesc), "javascript:") {
		t.Fatalf("expected sanitized Markdown without <script> or javascript:, got %q", createdDesc)
	}
	if canaryHits.Load() != 0 {
		t.Fatalf("SSRF violation: backend made %d outbound requests to reference_url", canaryHits.Load())
	}

	// 4. SQL injection probes in query params & path parameters must never 500 or leak SQL.
	sqliPaths := []struct {
		path      string
		wantCodes []int
	}{
		{"/api/admin/audit-logs?event_type=%27%3BDROP%20TABLE%20audit_logs%3B--", []int{http.StatusBadRequest}},
		{"/api/admin/audit-logs?before=not-a-uuid", []int{http.StatusBadRequest}},
		{"/api/admin/users?q=%27%20OR%20%271%27=%271", []int{http.StatusOK}},
		{"/api/projects/%27%20OR%201=1--/requests", []int{http.StatusNotFound}},
	}
	for _, probe := range sqliPaths {
		resp, body := h.doJSON(owner, http.MethodGet, probe.path, nil)
		matched := false
		for _, want := range probe.wantCodes {
			if resp.StatusCode == want {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("SQLi probe %s returned unexpected %d (body: %s)", probe.path, resp.StatusCode, string(body))
		}
		lower := strings.ToLower(string(body))
		if strings.Contains(lower, "sqlstate") || strings.Contains(lower, "syntax error") || strings.Contains(lower, "pgx") {
			t.Fatalf("SQLi probe %s leaked internal DB details: %s", probe.path, string(body))
		}
	}
}

// TestSecurity_RateLimitingAndAuditLog verifies that exceeding IP rate limits
// returns 429 with Retry-After and persists security.rate_limit_exceeded.
func TestSecurity_RateLimitingAndAuditLog(t *testing.T) {
	opts := defaultHarnessOptions()
	opts.rateLimitIPPerMin = 6
	opts.rateLimitIPBurst = 3
	h := newSecurityHarness(t, opts)

	hit429 := false
	for i := 0; i < 10; i++ {
		resp, _ := h.doJSON(nil, http.MethodGet, "/api/healthz", nil)
		if resp.StatusCode == http.StatusTooManyRequests {
			if resp.Header.Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on 429 response")
			}
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatal("expected 429 Too Many Requests when exceeding IP rate limit burst")
	}

	var count int
	if err := h.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE event_type = 'security.rate_limit_exceeded'`).Scan(&count); err != nil {
		t.Fatalf("query rate_limit_exceeded audit count: %v", err)
	}
	if count == 0 {
		t.Fatal("expected security.rate_limit_exceeded audit row after 429 burst")
	}
}

// TestSecurity_SessionAndWebSocketTicketHardening verifies SHA-256-only DB
// token storage, WS ticket single-use replay rejection, CSWSH Origin checks,
// unauthorized room subscription rejection, and immediate logout revocation.
func TestSecurity_SessionAndWebSocketTicketHardening(t *testing.T) {
	h := newSecurityHarness(t, defaultHarnessOptions())
	owner := h.loginStub("sub-owner-ws", testOwnerEmail, "Owner")
	client := h.loginStub("sub-client-ws", "client-ws@sec.reqora.test", "Client WS")

	// Owner creates a private project that Client is NOT a member of.
	resp, raw := h.doJSON(owner, http.MethodPost, "/api/projects", map[string]string{"name": "Private WS Project"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project: %d", resp.StatusCode)
	}
	privateProjectID := mustDecodeMap(t, raw)["project"].(map[string]any)["id"].(string)

	// Verify session token is stored strictly as SHA-256 hash in PostgreSQL.
	var storedHash string
	if err := h.pool.QueryRow(context.Background(), `SELECT token_hash FROM sessions WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, client.UserID).Scan(&storedHash); err != nil {
		t.Fatalf("query sessions.token_hash: %v", err)
	}
	if storedHash == client.SessionToken {
		t.Fatal("plaintext session token was stored in sessions.token_hash")
	}
	if storedHash != security.HashToken(client.SessionToken) {
		t.Fatalf("expected SHA-256 hash in sessions.token_hash")
	}

	// Issue single-use WS ticket.
	resp, raw = h.doJSON(client, http.MethodPost, "/api/auth/ws-ticket", map[string]any{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("issue ws-ticket: got %d (%s)", resp.StatusCode, string(raw))
	}
	ticket := mustDecodeMap(t, raw)["ticket"].(string)

	// Verify ticket is stored strictly as SHA-256 hash in ws_tickets.
	var ticketHash string
	if err := h.pool.QueryRow(context.Background(), `SELECT ticket_hash FROM ws_tickets WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, client.UserID).Scan(&ticketHash); err != nil {
		t.Fatalf("query ws_tickets.ticket_hash: %v", err)
	}
	if ticketHash == ticket || ticketHash != security.HashToken(ticket) {
		t.Fatal("expected SHA-256 hash only in ws_tickets.ticket_hash")
	}

	wsURL := "ws" + strings.TrimPrefix(h.server.URL, "http") + "/api/ws?ticket=" + ticket

	// Foreign Origin CSWSH attempt MUST be rejected before consuming ticket.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, badOriginResp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || badOriginResp == nil || badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign WS Origin, got err=%v resp=%v", err, badOriginResp)
	}

	// Valid Origin consumes ticket and connects.
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{h.origin}},
	})
	if err != nil {
		t.Fatalf("expected valid WS dial to succeed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	// Consume initial connected handshake frame.
	_, helloBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read initial WS connected frame: %v", err)
	}
	if hello := mustDecodeMap(t, helloBytes); hello["type"] != "connected" {
		t.Fatalf("expected initial WS connected frame, got %v", hello)
	}

	// Replaying the consumed single-use ticket MUST fail with 401.
	_, replayResp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{h.origin}},
	})
	if err == nil || replayResp == nil || replayResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 replaying single-use WS ticket, got err=%v resp=%v", err, replayResp)
	}

	// Unauthorized project subscription MUST be rejected with an error frame.
	subMsg, _ := json.Marshal(map[string]any{"type": "project.subscribe", "project_id": privateProjectID})
	if err := conn.Write(ctx, websocket.MessageText, subMsg); err != nil {
		t.Fatalf("write unauthorized subscribe: %v", err)
	}
	_, replyBytes, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read subscribe rejection: %v", err)
	}
	reply := mustDecodeMap(t, replyBytes)
	if reply["type"] != "error" {
		t.Fatalf("expected WS error frame for unauthorized project subscription, got %v", reply)
	}

	// Logout MUST immediately revoke REST session (401) and close active WS with 4001.
	resp, _ = h.doJSON(client, http.MethodPost, "/api/auth/logout", map[string]any{})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout failed: got %d", resp.StatusCode)
	}

	resp, _ = h.doJSON(client, http.MethodGet, "/api/auth/me", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", resp.StatusCode)
	}

	closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer closeCancel()
	_, _, readErr := conn.Read(closeCtx)
	if status := websocket.CloseStatus(readErr); status != websocket.StatusCode(4001) {
		t.Fatalf("expected WS close code 4001 on logout, got %v (err=%v)", status, readErr)
	}
}

// TestSecurity_ReqoraAppAppendOnlyAuditAndLeastPrivilege confirms that the
// runtime database role reqora_app has SELECT/INSERT only on audit_logs and
// receives PostgreSQL 42501 on UPDATE, DELETE, TRUNCATE, DDL, and goose_db_version.
func TestSecurity_ReqoraAppAppendOnlyAuditAndLeastPrivilege(t *testing.T) {
	h := newSecurityHarness(t, defaultHarnessOptions())
	ctx := context.Background()

	tx, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "SET LOCAL ROLE reqora_app"); err != nil {
		t.Fatalf("SET LOCAL ROLE reqora_app: %v", err)
	}

	auditID, err := id.NewV7()
	if err != nil {
		t.Fatalf("NewV7: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs (id, event_type, metadata) VALUES ($1, 'security.audit_check', '{}'::jsonb)`, auditID); err != nil {
		t.Fatalf("reqora_app INSERT audit_logs failed: %v", err)
	}
	var found int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE id = $1`, auditID).Scan(&found); err != nil || found != 1 {
		t.Fatalf("reqora_app SELECT audit_logs failed: count=%d err=%v", found, err)
	}

	forbidden := []struct {
		name string
		sql  string
		args []any
	}{
		{"UPDATE audit_logs", `UPDATE audit_logs SET event_type = 'tampered' WHERE id = $1`, []any{auditID}},
		{"DELETE audit_logs", `DELETE FROM audit_logs WHERE id = $1`, []any{auditID}},
		{"TRUNCATE audit_logs", `TRUNCATE TABLE audit_logs`, nil},
		{"CREATE TABLE in public", `CREATE TABLE securitysuite_forbidden (id int)`, nil},
		{"SELECT goose_db_version", `SELECT COUNT(*) FROM goose_db_version`, nil},
	}

	for _, tc := range forbidden {
		if _, err := tx.Exec(ctx, "SAVEPOINT sp_sec_priv"); err != nil {
			t.Fatalf("savepoint: %v", err)
		}
		_, execErr := tx.Exec(ctx, tc.sql, tc.args...)
		if execErr == nil {
			t.Fatalf("expected PostgreSQL 42501 for %s, got nil", tc.name)
		}
		var pgErr *pgconn.PgError
		if !errors.As(execErr, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected SQLSTATE 42501 for %s, got %v", tc.name, execErr)
		}
		if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT sp_sec_priv"); err != nil {
			t.Fatalf("rollback savepoint: %v", err)
		}
	}
}
