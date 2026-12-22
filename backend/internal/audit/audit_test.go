package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"reqora/backend/internal/logger"
)

type stubRecorder struct {
	events []Event
	err    error
	ctxErr error
}

func (s *stubRecorder) Record(ctx context.Context, event Event) error {
	s.ctxErr = ctx.Err()
	if s.err != nil {
		return s.err
	}
	s.events = append(s.events, event)
	return nil
}

func TestValidateEventType(t *testing.T) {
	if _, err := ValidateEventType("   "); err == nil {
		t.Fatal("expected error for blank event_type")
	}
	if _, err := ValidateEventType(EventType(strings.Repeat("a", MaxEventTypeLength+1))); err == nil {
		t.Fatal("expected error for oversized event_type")
	}
	got, err := ValidateEventType("  security.csrf_failed  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "security.csrf_failed" {
		t.Fatalf("expected trimmed event_type, got %q", got)
	}
}

func TestTruncateUserAgent_UTF8Safe(t *testing.T) {
	// Multi-byte UTF-8 runes must never be split mid-sequence.
	raw := strings.Repeat("🚀", MaxUserAgentRunes+25)
	got := TruncateUserAgent(raw)
	if !utf8.ValidString(got) {
		t.Fatal("truncated user agent is not valid UTF-8")
	}
	if utf8.RuneCountInString(got) != MaxUserAgentRunes {
		t.Fatalf("expected %d runes, got %d", MaxUserAgentRunes, utf8.RuneCountInString(got))
	}
	if TruncateUserAgent("   ") != "" {
		t.Fatal("expected blank user agent to become empty string")
	}
}

func TestNormalizeIP(t *testing.T) {
	if NormalizeIP(nil) != nil {
		t.Fatal("expected nil for nil IP")
	}
	invalid := netip.Addr{}
	if NormalizeIP(&invalid) != nil {
		t.Fatal("expected nil for invalid IP")
	}
	mapped := netip.MustParseAddr("::ffff:203.0.113.42")
	got := NormalizeIP(&mapped)
	if got == nil || *got != "203.0.113.42" {
		t.Fatalf("expected unmapped IPv4 203.0.113.42, got %v", got)
	}
}

func TestSanitizeMetadata_RedactsSecretsDSNsAndSizeCaps(t *testing.T) {
	raw := map[string]any{
		"method":        "POST",
		"path":          "/api/projects",
		"csrf_token":    "raw-csrf-secret",
		"Authorization": "Bearer super-secret",
		"nested": map[string]any{
			"session_cookie": "sess-123",
			"safe_field":     "ok",
			"db_error":       "connect failed postgres://reqora_app:supersecret@ep-demo.neon.tech/db?sslmode=require",
		},
		"items": []any{
			map[string]any{"api_key": "k-999", "label": "visible"},
		},
	}

	encoded, err := SanitizeMetadata(raw)
	if err != nil {
		t.Fatalf("SanitizeMetadata failed: %v", err)
	}
	text := string(encoded)

	for _, forbidden := range []string{"raw-csrf-secret", "Bearer super-secret", "sess-123", "supersecret", "k-999"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("sanitized metadata leaked secret %q: %s", forbidden, text)
		}
	}

	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("failed to decode sanitized JSON: %v", err)
	}
	if decoded["csrf_token"] != redactedPlaceholder {
		t.Fatalf("expected csrf_token redacted, got %v", decoded["csrf_token"])
	}
	if decoded["method"] != "POST" {
		t.Fatalf("expected safe field preserved, got %v", decoded["method"])
	}

	// Oversized metadata must be replaced by a compact truncated sentinel.
	oversized := map[string]any{"blob": strings.Repeat("x", MaxMetadataBytes+1024)}
	capped, err := SanitizeMetadata(oversized)
	if err != nil {
		t.Fatalf("SanitizeMetadata oversized failed: %v", err)
	}
	if string(capped) != `{"_truncated":true}` {
		t.Fatalf("expected truncated sentinel, got %s", string(capped))
	}
}

func TestService_RecordBestEffort_DetachesCancellationAndRedactsErrors(t *testing.T) {
	var logBuf bytes.Buffer
	log, err := logger.New("error", &logBuf)
	if err != nil {
		t.Fatalf("logger.New failed: %v", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	rec := &stubRecorder{
		err: errors.New("postgres://reqora_app:mysecretpass@localhost:5432/reqora connection refused"),
	}
	svc := NewService(rec, log)

	req := httptest.NewRequest("POST", "/api/test", nil)
	req.Header.Set("User-Agent", "ReqoraTest/1.0")
	ip := netip.MustParseAddr("198.51.100.5")
	actor := uuid.New()

	event := EventFromRequest(req, &ip, &actor, EventSecurityCSRFFailed, map[string]any{"reason": "invalid"})
	svc.RecordBestEffort(canceledCtx, event)

	if rec.ctxErr != nil {
		t.Fatalf("expected detached context without cancellation error, got %v", rec.ctxErr)
	}
	logOutput := logBuf.String()
	if strings.Contains(logOutput, "mysecretpass") {
		t.Fatalf("audit failure log leaked DSN password: %s", logOutput)
	}
	if !strings.Contains(logOutput, "security.csrf_failed") {
		t.Fatalf("expected event_type in error log, got: %s", logOutput)
	}
}

func TestValidateListFilter_DefaultsAndErrors(t *testing.T) {
	got, err := ValidateListFilter(ListFilter{})
	if err != nil {
		t.Fatalf("expected empty filter valid, got %v", err)
	}
	if got.Limit != DefaultListLimit {
		t.Fatalf("expected default limit %d, got %d", DefaultListLimit, got.Limit)
	}

	now := time.Now().UTC()
	earlier := now.Add(-1 * time.Hour)
	nilID := uuid.Nil

	invalidCases := []struct {
		name   string
		filter ListFilter
	}{
		{name: "negative limit", filter: ListFilter{Limit: -1}},
		{name: "limit above max", filter: ListFilter{Limit: MaxListLimit + 1}},
		{name: "uppercase event_type", filter: ListFilter{EventType: "AUTH.LOGIN"}},
		{name: "sql chars in event_type", filter: ListFilter{EventType: "auth.login; DROP TABLE audit_logs"}},
		{name: "oversized event_type", filter: ListFilter{EventType: strings.Repeat("a", MaxEventTypeLength+1)}},
		{name: "nil before uuid", filter: ListFilter{BeforeID: &nilID}},
		{name: "nil project uuid", filter: ListFilter{ProjectID: &nilID}},
		{name: "nil actor uuid", filter: ListFilter{ActorID: &nilID}},
		{name: "from after to", filter: ListFilter{From: &now, To: &earlier}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateListFilter(tc.filter); !errors.Is(err, ErrValidation) {
				t.Fatalf("expected ErrValidation for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestBuildListQuery_ParameterizedZeroOffsetAndScanParity(t *testing.T) {
	// Verify exact SQL-to-Scan column-count parity (15 columns).
	cols := strings.Split(strings.TrimSpace(auditLogSelectColumns), ",")
	if len(cols) != 15 {
		t.Fatalf("expected 15 SELECT columns matching scanAuditLogEntry, got %d", len(cols))
	}

	projectID := uuid.New()
	actorID := uuid.New()
	beforeID := uuid.New()
	from := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

	query, args := buildListQuery(ListFilter{
		BeforeID:  &beforeID,
		Limit:     25,
		EventType: string(EventAuthLoginFailure),
		ProjectID: &projectID,
		ActorID:   &actorID,
		From:      &from,
		To:        &to,
	})

	upper := strings.ToUpper(query)
	if strings.Contains(upper, "OFFSET") {
		t.Fatalf("audit list query must never use OFFSET: %s", query)
	}
	if !strings.Contains(query, "ORDER BY a.id DESC") {
		t.Fatalf("expected deterministic UUIDv7 ordering ORDER BY a.id DESC, got: %s", query)
	}
	if !strings.Contains(query, "host(a.ip_address)") {
		t.Fatalf("expected clean IP formatting via host(a.ip_address), got: %s", query)
	}
	if len(args) != 7 {
		t.Fatalf("expected 7 positional SQL args (6 filters + limit+1), got %d", len(args))
	}
	if args[6] != 26 {
		t.Fatalf("expected limit+1 (26) as final arg, got %v", args[6])
	}
	if strings.Contains(query, string(EventAuthLoginFailure)) || strings.Contains(query, projectID.String()) {
		t.Fatalf("filter values must be parameterized, never interpolated into SQL: %s", query)
	}
}

func TestService_AddOnRecordedHook_FiresOnlyOnSuccess(t *testing.T) {
	rec := &stubRecorder{}
	svc := NewService(rec, nil)

	var observed []EventType
	svc.AddOnRecordedHook(func(_ context.Context, event Event) {
		observed = append(observed, event.EventType)
	})

	if err := svc.Record(context.Background(), Event{EventType: EventAuthLoginFailure}); err != nil {
		t.Fatalf("Record failed: %v", err)
	}
	svc.RecordBestEffort(context.Background(), Event{EventType: EventSecurityRateLimitExceeded})

	rec.err = errors.New("db write failed")
	if err := svc.Record(context.Background(), Event{EventType: EventSecurityTurnstileFailed}); err == nil {
		t.Fatal("expected error from failing recorder")
	}
	svc.RecordBestEffort(context.Background(), Event{EventType: EventSecurityCSRFFailed})

	if len(observed) != 2 || observed[0] != EventAuthLoginFailure || observed[1] != EventSecurityRateLimitExceeded {
		t.Fatalf("expected hooks to fire strictly on successful writes, got %v", observed)
	}
}
