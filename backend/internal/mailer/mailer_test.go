package mailer

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"reqora/backend/internal/config"
)

type stubTransport struct {
	mu      sync.Mutex
	sent    []Message
	err     error
	errs    []error
	blockCh chan struct{}
}

func (s *stubTransport) Name() string {
	return "stub"
}

func (s *stubTransport) Send(ctx context.Context, msg Message) error {
	if s.blockCh != nil {
		select {
		case <-s.blockCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, msg)
	if len(s.errs) > 0 {
		next := s.errs[0]
		s.errs = s.errs[1:]
		return next
	}
	return s.err
}

func (s *stubTransport) Sent() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Message, len(s.sent))
	copy(out, s.sent)
	return out
}

func TestSanitizeHeaderValue_StripsCRLFInjection(t *testing.T) {
	got := SanitizeHeaderValue("New request\r\nBcc: attacker@evil.example\nTitle")
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("expected CR/LF stripped, got %q", got)
	}
	if got != "New request Bcc: attacker@evil.example Title" {
		t.Fatalf("unexpected sanitized subject: %q", got)
	}
}

func TestGoMailTransport_BuildMailMessage(t *testing.T) {
	tr, err := NewGoMailTransport(config.SMTPConfig{
		Host:        "smtp.example.com",
		Port:        587,
		Username:    "smtp-user",
		Password:    "smtp-secret",
		FromAddress: "no-reply@reqora.example.com",
		FromName:    "Reqora",
		TLSMode:     config.SMTPTLSModeStartTLS,
		Timeout:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("expected valid GoMailTransport, got %v", err)
	}

	msg, err := tr.BuildMailMessage(Message{
		To:       "client@example.com",
		Subject:  "Request updated\r\nInjected: nope",
		TextBody: "Plain text body",
		HTMLBody: "<p>HTML body</p>",
	})
	if err != nil {
		t.Fatalf("BuildMailMessage failed: %v", err)
	}

	var raw bytes.Buffer
	if _, err := msg.WriteTo(&raw); err != nil {
		t.Fatalf("WriteTo failed: %v", err)
	}
	wire := raw.String()
	if !strings.Contains(wire, "client@example.com") {
		t.Fatalf("expected recipient in wire message: %s", wire)
	}
	if !strings.Contains(wire, "Plain text body") || !strings.Contains(wire, "<p>HTML body</p>") {
		t.Fatalf("expected multipart text and HTML bodies in wire message: %s", wire)
	}
	if strings.Contains(wire, "\r\nInjected:") {
		t.Fatalf("expected header injection stripped: %s", wire)
	}

	if _, err := tr.BuildMailMessage(Message{To: "bad\r\n@example.com", Subject: "Hi"}); err == nil {
		t.Fatal("expected error for CRLF in recipient address")
	}
}

func TestAsyncMailer_DisabledNoopMode(t *testing.T) {
	m, err := NewAsyncMailer(config.SMTPConfig{}, nil)
	if err != nil {
		t.Fatalf("expected disabled mailer without error, got %v", err)
	}
	if m.Enabled() {
		t.Fatal("expected Enabled()=false when SMTP_HOST is empty")
	}
	if m.Enqueue(Message{To: "a@example.com", Subject: "Hi", TextBody: "Body"}) {
		t.Fatal("expected Enqueue to return false when disabled")
	}
	m.Shutdown(context.Background())
}

func TestAsyncMailer_DeliversAndDrainsOnShutdown(t *testing.T) {
	tr := &stubTransport{}
	m := NewAsyncMailerWithTransport(true, tr, config.SMTPConfig{
		Timeout:           2 * time.Second,
		WorkerConcurrency: 2,
		QueueSize:         16,
	}, nil)

	for i := 0; i < 5; i++ {
		if !m.Enqueue(Message{
			To:       "user@example.com",
			Subject:  "Update",
			TextBody: "Hello",
			Category: "request_created",
		}) {
			t.Fatalf("expected Enqueue %d to succeed", i)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m.Shutdown(ctx)

	if got := len(tr.Sent()); got != 5 {
		t.Fatalf("expected 5 drained emails, got %d", got)
	}
	if m.Enqueue(Message{To: "user@example.com", Subject: "After shutdown", TextBody: "No"}) {
		t.Fatal("expected Enqueue after Shutdown to return false")
	}
}

func TestAsyncMailer_DropsNonBlockinglyWhenQueueFull(t *testing.T) {
	block := make(chan struct{})
	tr := &stubTransport{blockCh: block, err: errors.New("simulated transient failure")}
	m := NewAsyncMailerWithTransport(true, tr, config.SMTPConfig{
		Timeout:           2 * time.Second,
		WorkerConcurrency: 1,
		QueueSize:         1,
	}, nil)

	// Enqueue enough items that at least one hits a saturated queue without blocking.
	dropped := false
	for i := 0; i < 10; i++ {
		if !m.Enqueue(Message{
			To:       "user@example.com",
			Subject:  "Burst",
			TextBody: "Burst body",
			Category: "chat_message",
		}) {
			dropped = true
			break
		}
	}
	if !dropped {
		t.Fatal("expected bounded queue to drop excess messages non-blockingly")
	}

	close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.Shutdown(ctx)
}

func TestAsyncMailer_RetriesTransientFailuresAndLogsDelivery(t *testing.T) {
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	tr := &stubTransport{
		errs: []error{
			errors.New("temporary 503"),
			errors.New("temporary 429"),
			nil,
		},
	}
	m := NewAsyncMailerWithTransport(true, tr, config.SMTPConfig{
		Timeout:           2 * time.Second,
		WorkerConcurrency: 1,
		QueueSize:         8,
		MaxRetries:        3,
	}, log)
	m.SetRetryBaseDelayForTests(5 * time.Millisecond)

	if !m.Enqueue(Message{
		To:       "client@example.com",
		Subject:  "Approved",
		TextBody: "Welcome",
		Category: "access_approved",
	}) {
		t.Fatal("expected Enqueue to succeed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.Shutdown(ctx)

	if got := len(tr.Sent()); got != 3 {
		t.Fatalf("expected 3 attempts (2 transient failures + 1 success), got %d", got)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "email delivery attempt failed; retrying") {
		t.Fatalf("expected retry warning log, got:\n%s", logs)
	}
	if !strings.Contains(logs, `"msg":"email delivered"`) || !strings.Contains(logs, `"attempt":3`) {
		t.Fatalf("expected structured delivery success log on attempt 3, got:\n%s", logs)
	}
}

func TestAsyncMailer_FailsFastOnPermanentErrorAndSupportsSendDirect(t *testing.T) {
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	tr := &stubTransport{
		errs: []error{
			NewPermanentError(errors.New("invalid_grant: token revoked")),
			nil,
		},
	}
	m := NewAsyncMailerWithTransport(true, tr, config.SMTPConfig{
		Timeout:           2 * time.Second,
		WorkerConcurrency: 1,
		QueueSize:         8,
		MaxRetries:        3,
	}, log)
	m.SetRetryBaseDelayForTests(5 * time.Millisecond)

	// Synchronous SendDirect returns permanent error immediately on attempt 1.
	res, err := m.SendDirect(context.Background(), Message{
		To:       "owner@example.com",
		Subject:  "Test",
		TextBody: "Check",
		Category: "admin_email_test",
	})
	if err == nil || res.Transport != "stub" {
		t.Fatalf("expected SendDirect error with transport=stub, got res=%+v err=%v", res, err)
	}

	// Next SendDirect succeeds.
	res, err = m.SendDirect(context.Background(), Message{
		To:       "owner@example.com",
		Subject:  "Test 2",
		TextBody: "Check 2",
		Category: "admin_email_test",
	})
	if err != nil || res.Attempts != 1 {
		t.Fatalf("expected second SendDirect to succeed, got res=%+v err=%v", res, err)
	}

	// Enqueue with permanent error must NOT retry (attempts == 1).
	tr.errs = []error{NewPermanentError(errors.New("403 forbidden"))}
	beforeCount := len(tr.Sent())
	m.Enqueue(Message{
		To:       "owner@example.com",
		Subject:  "Permanent fail",
		TextBody: "Body",
		Category: "request_created",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.Shutdown(ctx)

	if got := len(tr.Sent()) - beforeCount; got != 1 {
		t.Fatalf("expected exactly 1 attempt for permanent error, got %d", got)
	}
	if !strings.Contains(logBuf.String(), "email delivery failed permanently") {
		t.Fatalf("expected permanent failure log, got:\n%s", logBuf.String())
	}
}
