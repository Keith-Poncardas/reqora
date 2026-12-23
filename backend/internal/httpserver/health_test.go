package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/logger"
	"reqora/backend/internal/security"
)

type stubChecker struct {
	err error
}

func (s stubChecker) Check(_ context.Context) error {
	return s.err
}

func TestHealthz_OK(t *testing.T) {
	var logBuf bytes.Buffer
	log, err := logger.New("info", &logBuf)
	if err != nil {
		t.Fatalf("logger.New() failed: %v", err)
	}

	handler := NewHandler(stubChecker{err: nil}, 2*time.Second, log)
	req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("expected Content-Type application/json, got %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", cc)
	}
	if pragma := rec.Header().Get("Pragma"); pragma != "no-cache" {
		t.Fatalf("expected Pragma no-cache, got %q", pragma)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}
	if body["status"] != "ok" || body["database"] != "ok" {
		t.Fatalf("unexpected healthy body: %v", body)
	}
	if !strings.Contains(logBuf.String(), `"/api/healthz"`) {
		t.Fatalf("expected structured request log for /api/healthz, got %q", logBuf.String())
	}
}

func TestHealthz_UnhealthySanitized(t *testing.T) {
	var logBuf bytes.Buffer
	log, err := logger.New("info", &logBuf)
	if err != nil {
		t.Fatalf("logger.New() failed: %v", err)
	}

	sensitiveErr := errors.New("dial tcp 10.0.0.1:5432: password authentication failed for ep-secret.neon.tech")
	handler := NewHandler(stubChecker{err: sensitiveErr}, 2*time.Second, log)
	req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control no-store on 503, got %q", cc)
	}
	if pragma := rec.Header().Get("Pragma"); pragma != "no-cache" {
		t.Fatalf("expected Pragma no-cache on 503, got %q", pragma)
	}

	rawBody := rec.Body.String()
	for _, forbidden := range []string{"10.0.0.1", "password", "ep-secret.neon.tech", "dial tcp"} {
		if strings.Contains(rawBody, forbidden) {
			t.Fatalf("healthz response leaked sensitive detail %q: %s", forbidden, rawBody)
		}
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode JSON response: %v", err)
	}
	if body["status"] != "degraded" || body["database"] != "unavailable" {
		t.Fatalf("unexpected degraded body: %v", body)
	}
}

func TestHealthz_HeadAndMethodNotAllowed(t *testing.T) {
	handler := NewHandler(stubChecker{err: nil}, 2*time.Second, nil)

	headReq := httptest.NewRequest(http.MethodHead, "/api/healthz", nil)
	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK {
		t.Fatalf("expected HEAD /api/healthz 200, got %d", headRec.Code)
	}
	if headRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control no-store on HEAD, got %q", headRec.Header().Get("Cache-Control"))
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("expected empty body for HEAD, got %q", headRec.Body.String())
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/healthz", nil)
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected POST /api/healthz 405, got %d", postRec.Code)
	}
	if postRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control no-store on 405, got %q", postRec.Header().Get("Cache-Control"))
	}
	if allow := postRec.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Fatalf("expected Allow header 'GET, HEAD', got %q", allow)
	}
}

type captureAuditRecorder struct {
	events []audit.Event
}

func (c *captureAuditRecorder) Record(_ context.Context, event audit.Event) error {
	c.events = append(c.events, event)
	return nil
}

func TestAppHandler_FullSecurityMiddlewareChain(t *testing.T) {
	recAudit := &captureAuditRecorder{}
	auditSvc := audit.NewService(recAudit, nil)
	log, err := logger.New("info", &bytes.Buffer{})
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	csrfToken, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		t.Fatalf("GenerateOpaqueToken failed: %v", err)
	}
	csrfHash := security.HashToken(csrfToken)

	handler := NewAppHandler(AppDeps{
		Env: config.EnvProduction,
		Security: config.SecurityConfig{
			AllowedOrigins:         []string{"https://reqora.app"},
			TrustedProxyHops:       1,
			MaxBodyBytes:           64,
			RateLimitIPPerMin:      60,
			RateLimitIPBurst:       3,
			RateLimitUserPerMin:    60,
			RateLimitUserBurst:     3,
			RateLimitMaxBuckets:    100,
			RateLimitAuditCooldown: 0,
		},
		HealthChecker: stubChecker{err: nil},
		HealthTimeout: 2 * time.Second,
		Audit:         auditSvc,
		Logger:        log,
		ExtraRoutes: func(mux *http.ServeMux) {
			mux.HandleFunc("/api/test-panic", func(_ http.ResponseWriter, _ *http.Request) {
				panic("internal postgres://u:secret@host/db failure")
			})
			mux.HandleFunc("/api/test-mutate", func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				if err := security.DecodeJSON(w, r, &body); err != nil {
					return
				}
				w.WriteHeader(http.StatusCreated)
			})
		},
	})

	// 1. GET /api/healthz keeps exact P1-S1 JSON payload + production security headers.
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	reqHealth.Header.Set("X-Forwarded-For", "198.51.100.10")
	recHealth := httptest.NewRecorder()
	handler.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/healthz, got %d", recHealth.Code)
	}
	if recHealth.Header().Get("X-Robots-Tag") != "noindex, nofollow, noarchive" || recHealth.Header().Get("Strict-Transport-Security") == "" {
		t.Fatalf("expected production security headers on /api/healthz, got %v", recHealth.Header())
	}

	// 2. Panic returns sanitized 500 with security headers intact.
	reqPanic := httptest.NewRequest(http.MethodGet, "/api/test-panic", nil)
	reqPanic.Header.Set("X-Forwarded-For", "198.51.100.11")
	recPanic := httptest.NewRecorder()
	handler.ServeHTTP(recPanic, reqPanic)
	if recPanic.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic route, got %d", recPanic.Code)
	}
	if strings.Contains(recPanic.Body.String(), "secret") || recPanic.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("panic response unsanitized or missing headers: %s", recPanic.Body.String())
	}

	// 3. Invalid Origin on POST -> 403 + security.invalid_origin audit.
	reqBadOrigin := httptest.NewRequest(http.MethodPost, "/api/test-mutate", strings.NewReader(`{"a":"b"}`))
	reqBadOrigin.Header.Set("X-Forwarded-For", "198.51.100.12")
	reqBadOrigin.Header.Set("Origin", "https://evil.example")
	reqBadOrigin.Header.Set("Content-Type", "application/json")
	recBadOrigin := httptest.NewRecorder()
	handler.ServeHTTP(recBadOrigin, reqBadOrigin)
	if recBadOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid origin, got %d", recBadOrigin.Code)
	}

	// 4. Valid Origin + session cookie without valid CSRF -> 403 + security.csrf_failed audit.
	reqBadCSRF := httptest.NewRequest(http.MethodPost, "/api/test-mutate", strings.NewReader(`{"a":"b"}`))
	reqBadCSRF = reqBadCSRF.WithContext(security.WithCSRFHash(reqBadCSRF.Context(), csrfHash))
	reqBadCSRF.Header.Set("X-Forwarded-For", "198.51.100.13")
	reqBadCSRF.Header.Set("Origin", "https://reqora.app")
	reqBadCSRF.Header.Set("Content-Type", "application/json")
	reqBadCSRF.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: "sess"})
	recBadCSRF := httptest.NewRecorder()
	handler.ServeHTTP(recBadCSRF, reqBadCSRF)
	if recBadCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for missing CSRF token, got %d", recBadCSRF.Code)
	}

	// 5. Valid Origin + valid CSRF + oversized body -> 413.
	reqBig := httptest.NewRequest(http.MethodPost, "/api/test-mutate", strings.NewReader(`{"a":"`+strings.Repeat("x", 100)+`"}`))
	reqBig = reqBig.WithContext(security.WithCSRFHash(reqBig.Context(), csrfHash))
	reqBig.Header.Set("X-Forwarded-For", "198.51.100.14")
	reqBig.Header.Set("Origin", "https://reqora.app")
	reqBig.Header.Set("Content-Type", "application/json")
	reqBig.Header.Set(security.CSRFHeaderName, csrfToken)
	reqBig.AddCookie(&http.Cookie{Name: security.SessionCookieName, Value: "sess"})
	recBig := httptest.NewRecorder()
	handler.ServeHTTP(recBig, reqBig)
	if recBig.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", recBig.Code)
	}

	// 6. Exhausting IP burst (3) triggers 429 with Retry-After and security.rate_limit_exceeded audit.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
		req.Header.Set("X-Forwarded-For", "198.51.100.99")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("burst request %d expected 200, got %d", i+1, rec.Code)
		}
	}
	req429 := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	req429.Header.Set("X-Forwarded-For", "198.51.100.99")
	rec429 := httptest.NewRecorder()
	handler.ServeHTTP(rec429, req429)
	if rec429.Code != http.StatusTooManyRequests || rec429.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got status %d header %q", rec429.Code, rec429.Header().Get("Retry-After"))
	}

	// Confirm all three security audit event types were recorded.
	seen := map[audit.EventType]bool{}
	for _, ev := range recAudit.events {
		seen[ev.EventType] = true
	}
	for _, want := range []audit.EventType{
		audit.EventSecurityInvalidOrigin,
		audit.EventSecurityCSRFFailed,
		audit.EventSecurityRateLimitExceeded,
	} {
		if !seen[want] {
			t.Fatalf("expected audit event %q to be recorded, saw %v", want, seen)
		}
	}
}
