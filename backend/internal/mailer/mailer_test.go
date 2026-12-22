package mailer

import (
	"bytes"
	"context"
	"errors"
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
	blockCh chan struct{}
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
