package security

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/logger"
)

type memoryAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (m *memoryAuditRecorder) Record(_ context.Context, event audit.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, event)
	return nil
}

func (m *memoryAuditRecorder) snapshot() []audit.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]audit.Event, len(m.events))
	copy(out, m.events)
	return out
}

func TestHeadersMiddleware_DevVsProd(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	assertBaseHeaders := func(t *testing.T, h http.Header) {
		t.Helper()
		checks := map[string]string{
			"Content-Security-Policy": apiCSP,
			"X-Content-Type-Options":  "nosniff",
			"X-Frame-Options":         "DENY",
			"Referrer-Policy":         "strict-origin-when-cross-origin",
			"Permissions-Policy":      apiPermissionsPolicy,
			"X-Robots-Tag":            "noindex, nofollow, noarchive",
			"Cache-Control":           "no-store",
		}
		for k, want := range checks {
			if got := h.Get(k); got != want {
				t.Fatalf("header %s: want %q, got %q", k, want, got)
			}
		}
	}

	// Development must omit HSTS.
	devRec := httptest.NewRecorder()
	HeadersMiddleware(config.EnvDevelopment)(okHandler).ServeHTTP(devRec, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	assertBaseHeaders(t, devRec.Header())
	if got := devRec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("expected HSTS omitted in development, got %q", got)
	}

	// Production must emit HSTS.
	prodRec := httptest.NewRecorder()
	HeadersMiddleware(config.EnvProduction)(okHandler).ServeHTTP(prodRec, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	assertBaseHeaders(t, prodRec.Header())
	if got := prodRec.Header().Get("Strict-Transport-Security"); got != apiHSTS {
		t.Fatalf("expected HSTS %q in production, got %q", apiHSTS, got)
	}
}

func TestRecoverAndHandleInternalError_Sanitized(t *testing.T) {
	var logBuf bytes.Buffer
	log, err := logger.New("error", &logBuf)
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	// RecoverMiddleware catches panics and retains outer security headers.
	panicHandler := Chain(
		http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			panic("sql error postgres://reqora_app:supersecret@db.internal/reqora relation users failed")
		}),
		HeadersMiddleware(config.EnvProduction),
		RecoverMiddleware(log),
	)

	rec := httptest.NewRecorder()
	panicHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/boom", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Strict-Transport-Security") != apiHSTS {
		t.Fatal("expected security headers preserved on panic-recovered 500 response")
	}
	body := rec.Body.String()
	for _, secret := range []string{"supersecret", "postgres://", "relation users", "db.internal", "goroutine"} {
		if strings.Contains(body, secret) {
			t.Fatalf("panic HTTP response leaked %q: %s", secret, body)
		}
	}
	if strings.Contains(logBuf.String(), "supersecret") {
		t.Fatalf("panic server log leaked DSN password: %s", logBuf.String())
	}

	// HandleInternalError redacts server-side logs and sends generic 500 JSON.
	logBuf.Reset()
	errRec := httptest.NewRecorder()
	HandleInternalError(errRec, httptest.NewRequest(http.MethodPost, "/api/fail", nil), log, errors.New("pq: duplicate key on postgres://u:topsecret@host/db"))
	if errRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", errRec.Code)
	}
	if strings.Contains(errRec.Body.String(), "duplicate key") || strings.Contains(errRec.Body.String(), "topsecret") {
		t.Fatalf("HandleInternalError leaked internal error: %s", errRec.Body.String())
	}
	if strings.Contains(logBuf.String(), "topsecret") {
		t.Fatalf("HandleInternalError log leaked DSN password: %s", logBuf.String())
	}
}

func TestMaxBodyBytesAndDecodeJSON(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	handler := MaxBodyBytesMiddleware(32)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p payload
		if err := DecodeJSON(w, r, &p); err != nil {
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))

	// 1. Oversized declared Content-Length -> immediate 413.
	oversized := strings.Repeat("a", 64)
	reqBig := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"`+oversized+`"}`))
	reqBig.Header.Set("Content-Type", "application/json")
	recBig := httptest.NewRecorder()
	handler.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized Content-Length, got %d", recBig.Code)
	}

	// 2. Oversized chunked/unknown Content-Length (-1) -> MaxBytesReader 413.
	reqChunked := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"`+oversized+`"}`))
	reqChunked.ContentLength = -1
	reqChunked.Header.Set("Content-Type", "application/json")
	recChunked := httptest.NewRecorder()
	handler.ServeHTTP(recChunked, reqChunked)
	if recChunked.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for streaming oversized body, got %d", recChunked.Code)
	}

	// 3. Non-JSON Content-Type -> 415.
	reqPlain := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"ok"}`))
	reqPlain.Header.Set("Content-Type", "text/plain")
	recPlain := httptest.NewRecorder()
	handler.ServeHTTP(recPlain, reqPlain)
	if recPlain.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain, got %d", recPlain.Code)
	}

	// 4. Unknown field rejected with sanitized 400 (no Go struct name leaked).
	reqUnknown := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"ok","priority":"high"}`))
	reqUnknown.Header.Set("Content-Type", "application/json; charset=utf-8")
	recUnknown := httptest.NewRecorder()
	handler.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field, got %d", recUnknown.Code)
	}
	if strings.Contains(recUnknown.Body.String(), "payload") || strings.Contains(recUnknown.Body.String(), "priority") {
		t.Fatalf("DecodeJSON error leaked internal field/struct info: %s", recUnknown.Body.String())
	}

	// 5. Trailing extra JSON object rejected with 400.
	reqTrail := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"a"}{"name":"b"}`))
	reqTrail.Header.Set("Content-Type", "application/json")
	recTrail := httptest.NewRecorder()
	handler.ServeHTTP(recTrail, reqTrail)
	if recTrail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for trailing JSON value, got %d", recTrail.Code)
	}

	// 6. Valid compact JSON succeeds.
	reqOK := httptest.NewRequest(http.MethodPost, "/api/items", strings.NewReader(`{"name":"ok"}`))
	reqOK.Header.Set("Content-Type", "application/json")
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid JSON, got %d", recOK.Code)
	}
}

func TestClientIP_TrustedProxyHopsAndSpoofingResistance(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.RemoteAddr = "10.0.0.5:43210"
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.9, 203.0.113.10")

	// Hops=0 ignores X-Forwarded-For completely.
	ip0, ok := ClientIP(req, 0)
	if !ok || ip0.String() != "10.0.0.5" {
		t.Fatalf("hops=0: expected 10.0.0.5, got %v (ok=%v)", ip0, ok)
	}

	// Hops=1 picks right-most proxy-appended IP (203.0.113.10), ignoring spoofed left-most 1.1.1.1.
	ip1, ok := ClientIP(req, 1)
	if !ok || ip1.String() != "203.0.113.10" {
		t.Fatalf("hops=1: expected 203.0.113.10, got %v (ok=%v)", ip1, ok)
	}

	// Hops=2 picks 198.51.100.9.
	ip2, ok := ClientIP(req, 2)
	if !ok || ip2.String() != "198.51.100.9" {
		t.Fatalf("hops=2: expected 198.51.100.9, got %v (ok=%v)", ip2, ok)
	}

	// Malformed X-Forwarded-For falls back cleanly to RemoteAddr.
	reqBad := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	reqBad.RemoteAddr = "[::ffff:192.0.2.8]:9999"
	reqBad.Header.Set("X-Forwarded-For", "not-an-ip; DROP TABLE users")
	ipBad, ok := ClientIP(reqBad, 1)
	if !ok || ipBad.String() != "192.0.2.8" {
		t.Fatalf("malformed XFF: expected fallback 192.0.2.8, got %v (ok=%v)", ipBad, ok)
	}
}

func TestTokenHelpers_ConstantTimeVerification(t *testing.T) {
	if _, err := GenerateOpaqueToken(8); err == nil {
		t.Fatal("expected error for entropy < 16 bytes")
	}

	tok1, err := GenerateOpaqueToken(DefaultTokenBytes)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken failed: %v", err)
	}
	tok2, err := GenerateOpaqueToken(DefaultTokenBytes)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken failed: %v", err)
	}
	if tok1 == tok2 {
		t.Fatal("expected distinct random opaque tokens")
	}

	hash1 := HashToken(tok1)
	if len(hash1) != 64 {
		t.Fatalf("expected 64-char hex SHA-256 digest, got len %d", len(hash1))
	}
	if !VerifyTokenHash(tok1, hash1) {
		t.Fatal("expected VerifyTokenHash to succeed for matching token")
	}
	if !VerifyTokenHash(tok1, strings.ToUpper(hash1)) {
		t.Fatal("expected VerifyTokenHash to accept uppercase hex hash")
	}
	if VerifyTokenHash(tok2, hash1) {
		t.Fatal("expected VerifyTokenHash to reject mismatched token")
	}
	if VerifyTokenHash("", hash1) || VerifyTokenHash(tok1, "") || VerifyTokenHash(tok1, "not-a-hash") {
		t.Fatal("expected VerifyTokenHash to reject empty/malformed inputs")
	}
}

func TestOriginMiddleware_AllowlistAndSpoofing(t *testing.T) {
	memAudit := &memoryAuditRecorder{}
	auditSvc := audit.NewService(memAudit, nil)
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mw := OriginMiddleware([]string{"https://reqora.app", "http://localhost:5173"}, 1, auditSvc, nil)(okHandler)

	// Safe methods bypass origin requirement.
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, httptest.NewRequest(method, "/api/projects", nil))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("expected safe method %s to pass, got %d", method, rec.Code)
		}
	}

	// Valid Origin (with default port normalized) succeeds.
	reqAllowed := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
	reqAllowed.Header.Set("Origin", "https://reqora.app:443")
	recAllowed := httptest.NewRecorder()
	mw.ServeHTTP(recAllowed, reqAllowed)
	if recAllowed.Code != http.StatusNoContent {
		t.Fatalf("expected allowed origin 204, got %d", recAllowed.Code)
	}

	// Valid Referer fallback succeeds when Origin absent.
	reqReferer := httptest.NewRequest(http.MethodPatch, "/api/projects/1", nil)
	reqReferer.Header.Set("Referer", "https://reqora.app/projects/123?tab=board")
	recReferer := httptest.NewRecorder()
	mw.ServeHTTP(recReferer, reqReferer)
	if recReferer.Code != http.StatusNoContent {
		t.Fatalf("expected allowed referer fallback 204, got %d", recReferer.Code)
	}

	// Rejected origins and spoofing attempts must return 403 and emit audit events.
	badCases := []struct {
		name    string
		origin  string
		referer string
	}{
		{name: "missing origin and referer"},
		{name: "null origin", origin: "null"},
		{name: "prefix spoofing subdomain", origin: "https://reqora.app.evil.com"},
		{name: "http downgrade", origin: "http://reqora.app"},
		{name: "evil referer fallback", referer: "https://evil.com/https://reqora.app"},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodDelete, "/api/projects/1", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 for %s, got %d", tc.name, rec.Code)
			}
			var env errorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("failed to decode 403 JSON: %v", err)
			}
			if env.Error.Code != "invalid_origin" {
				t.Fatalf("expected invalid_origin code, got %q", env.Error.Code)
			}
		})
	}

	events := memAudit.snapshot()
	if len(events) != len(badCases) {
		t.Fatalf("expected %d security.invalid_origin audit events, got %d", len(badCases), len(events))
	}
	for _, ev := range events {
		if ev.EventType != audit.EventSecurityInvalidOrigin {
			t.Fatalf("unexpected audit event type %q", ev.EventType)
		}
	}
}

func TestCSRFMiddleware_RequireAndIfSessionPresent(t *testing.T) {
	memAudit := &memoryAuditRecorder{}
	auditSvc := audit.NewService(memAudit, nil)
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	csrfToken, err := GenerateOpaqueToken(DefaultTokenBytes)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken failed: %v", err)
	}
	csrfHash := HashToken(csrfToken)

	// 1. Strict RequireCSRF rejects missing/mismatched token and passes matching token.
	strictHandler := RequireCSRF(nil, 1, auditSvc, nil)(okHandler)

	// Missing X-CSRF-Token -> 403 + audit (no token leaked).
	reqMissing := httptest.NewRequest(http.MethodPost, "/api/requests", nil)
	reqMissing = reqMissing.WithContext(WithCSRFHash(reqMissing.Context(), csrfHash))
	recMissing := httptest.NewRecorder()
	strictHandler.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing CSRF token, got %d", recMissing.Code)
	}

	// Wrong X-CSRF-Token -> 403 + audit (no token leaked).
	reqWrong := httptest.NewRequest(http.MethodPost, "/api/requests", nil)
	reqWrong = reqWrong.WithContext(WithCSRFHash(reqWrong.Context(), csrfHash))
	reqWrong.Header.Set(CSRFHeaderName, "wrong-secret-token")
	recWrong := httptest.NewRecorder()
	strictHandler.ServeHTTP(recWrong, reqWrong)
	if recWrong.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid CSRF token, got %d", recWrong.Code)
	}

	// Valid X-CSRF-Token -> 200.
	reqValid := httptest.NewRequest(http.MethodPost, "/api/requests", nil)
	reqValid = reqValid.WithContext(WithCSRFHash(reqValid.Context(), csrfHash))
	reqValid.Header.Set(CSRFHeaderName, csrfToken)
	recValid := httptest.NewRecorder()
	strictHandler.ServeHTTP(recValid, reqValid)
	if recValid.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid CSRF token, got %d", recValid.Code)
	}

	// 2. EnforceCSRFIfSessionPresent allows cookie-less public POSTs, but blocks
	//    session-cookie-bearing POSTs lacking valid CSRF.
	conditionalHandler := EnforceCSRFIfSessionPresent(SessionCookieName, nil, 1, auditSvc, nil)(okHandler)

	reqPublic := httptest.NewRequest(http.MethodPost, "/api/invites/tok/access-requests", nil)
	recPublic := httptest.NewRecorder()
	conditionalHandler.ServeHTTP(recPublic, reqPublic)
	if recPublic.Code != http.StatusOK {
		t.Fatalf("expected unauthenticated public POST to pass conditional CSRF, got %d", recPublic.Code)
	}

	reqWithCookie := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
	reqWithCookie.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "opaque-session"})
	recWithCookie := httptest.NewRecorder()
	conditionalHandler.ServeHTTP(recWithCookie, reqWithCookie)
	if recWithCookie.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when session cookie present without valid CSRF, got %d", recWithCookie.Code)
	}

	events := memAudit.snapshot()
	if len(events) != 3 {
		t.Fatalf("expected 3 security.csrf_failed audit events, got %d", len(events))
	}
	for _, ev := range events {
		if ev.EventType != audit.EventSecurityCSRFFailed {
			t.Fatalf("expected security.csrf_failed, got %q", ev.EventType)
		}
		metaBytes, _ := json.Marshal(ev.Metadata)
		if strings.Contains(string(metaBytes), csrfToken) || strings.Contains(string(metaBytes), csrfHash) || strings.Contains(string(metaBytes), "wrong-secret-token") {
			t.Fatalf("CSRF audit event leaked token or hash: %s", string(metaBytes))
		}
	}
}

func TestRateLimiter_PerIPPerUserRefillEvictionAndAuditCoalescing(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	memAudit := &memoryAuditRecorder{}
	auditSvc := audit.NewService(memAudit, nil)
	limiter := NewRateLimiter(RateLimiterConfig{
		MaxEntries:    3,
		StaleTTL:      5 * time.Minute,
		AuditCooldown: 30 * time.Second,
		Now:           clock,
	})

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	ipPolicy := RateLimitPolicy{
		Name:       "test_ip",
		RatePerSec: 1.0,
		Burst:      2,
		KeyFunc:    KeyByIP(1),
	}
	mw := RateLimitMiddleware(limiter, ipPolicy, 1, auditSvc, nil)(okHandler)

	doReq := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
		req.Header.Set("X-Forwarded-For", ip)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		return rec
	}

	// First 2 requests consume burst=2 cleanly.
	if rec := doReq("198.51.100.1"); rec.Code != http.StatusOK {
		t.Fatalf("req 1 expected 200, got %d", rec.Code)
	}
	if rec := doReq("198.51.100.1"); rec.Code != http.StatusOK {
		t.Fatalf("req 2 expected 200, got %d", rec.Code)
	}

	// 3rd request hits 429 with Retry-After >= 1 and records 1 audit entry.
	rec3 := doReq("198.51.100.1")
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("req 3 expected 429, got %d", rec3.Code)
	}
	retryAfter, err := strconv.Atoi(rec3.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("expected Retry-After >= 1, got %q", rec3.Header().Get("Retry-After"))
	}
	if len(memAudit.snapshot()) != 1 {
		t.Fatalf("expected 1 audit event on first 429, got %d", len(memAudit.snapshot()))
	}

	// 4th immediate request still returns 429, but audit is coalesced within 30s cooldown.
	if rec4 := doReq("198.51.100.1"); rec4.Code != http.StatusTooManyRequests {
		t.Fatalf("req 4 expected 429, got %d", rec4.Code)
	}
	if len(memAudit.snapshot()) != 1 {
		t.Fatalf("expected coalesced audit count=1 during cooldown, got %d", len(memAudit.snapshot()))
	}

	// Advance clock by 1s -> 1 token refills and succeeds.
	now = now.Add(1 * time.Second)
	if rec5 := doReq("198.51.100.1"); rec5.Code != http.StatusOK {
		t.Fatalf("req 5 after refill expected 200, got %d", rec5.Code)
	}

	// Advance clock by 31s past cooldown, exhaust burst again -> emits a 2nd audit event.
	now = now.Add(31 * time.Second)
	_ = doReq("198.51.100.1")
	_ = doReq("198.51.100.1")
	if rec6 := doReq("198.51.100.1"); rec6.Code != http.StatusTooManyRequests {
		t.Fatalf("req 6 expected 429, got %d", rec6.Code)
	}
	if len(memAudit.snapshot()) != 2 {
		t.Fatalf("expected 2nd audit event after cooldown elapsed, got %d", len(memAudit.snapshot()))
	}

	// Verify MaxEntries=3 eviction under IP spray.
	for _, ip := range []string{"198.51.100.2", "198.51.100.3", "198.51.100.4", "198.51.100.5"} {
		now = now.Add(10 * time.Millisecond)
		_ = doReq(ip)
	}
	if count := limiter.BucketCount(); count > 3 {
		t.Fatalf("expected BucketCount <= 3, got %d", count)
	}

	// Verify per-user rate limit keying isolates distinct authenticated actors.
	userPolicy := RateLimitPolicy{
		Name:       "test_user",
		RatePerSec: 1.0,
		Burst:      1,
		KeyFunc:    KeyByUserOnly(),
	}
	userMW := RateLimitMiddleware(limiter, userPolicy, 1, auditSvc, nil)(okHandler)
	u1, u2 := uuid.New(), uuid.New()

	reqU1 := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	reqU1 = reqU1.WithContext(WithActorID(reqU1.Context(), u1))
	recU1First := httptest.NewRecorder()
	userMW.ServeHTTP(recU1First, reqU1)
	if recU1First.Code != http.StatusOK {
		t.Fatalf("user1 first request expected 200, got %d", recU1First.Code)
	}

	recU1Second := httptest.NewRecorder()
	userMW.ServeHTTP(recU1Second, reqU1)
	if recU1Second.Code != http.StatusTooManyRequests {
		t.Fatalf("user1 second request expected 429, got %d", recU1Second.Code)
	}

	reqU2 := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	reqU2 = reqU2.WithContext(WithActorID(reqU2.Context(), u2))
	recU2 := httptest.NewRecorder()
	userMW.ServeHTTP(recU2, reqU2)
	if recU2.Code != http.StatusOK {
		t.Fatalf("user2 independent bucket expected 200, got %d", recU2.Code)
	}
}
