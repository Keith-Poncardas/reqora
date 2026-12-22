// Package mailer provides a provider-agnostic, asynchronous SMTP delivery
// engine backed by github.com/wneessen/go-mail and configured solely through
// standard SMTP_* environment variables. It is shared by P4-S3 notification
// emails and P5-S1 Owner security alerts, never blocks HTTP handlers, and
// drains cleanly during graceful server shutdown.
package mailer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mail "github.com/wneessen/go-mail"

	"reqora/backend/internal/config"
)

// Message represents a single outbound transactional email rendered with
// plain-text and optional HTML alternatives.
type Message struct {
	To       string
	Subject  string
	TextBody string
	HTMLBody string
	// Category is a non-secret operational tag used strictly in structured logs
	// (e.g., "request_created", "chat_message", "security_alert").
	Category string
}

// Transport delivers a single email message synchronously using an underlying
// SMTP implementation or test double.
type Transport interface {
	Send(ctx context.Context, msg Message) error
}

// Sender enqueues outbound emails asynchronously without blocking HTTP handlers.
type Sender interface {
	Enabled() bool
	Enqueue(msg Message) bool
}

// SanitizeHeaderValue strips CR, LF, and ASCII control characters from header
// values such as Subject or display names to prevent SMTP header injection.
func SanitizeHeaderValue(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == '\r' || r == '\n' || r == 0 || (r > 0 && r < 0x20) || r == 0x7f {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

// NoopTransport silently discards messages when SMTP_HOST is not configured
// (typical in local development and offline test environments).
type NoopTransport struct{}

// Send implements Transport by succeeding without network activity.
func (NoopTransport) Send(context.Context, Message) error {
	return nil
}

// GoMailTransport delivers transactional emails over any standards-compliant
// SMTP relay (Gmail SMTP App Password, Brevo free SMTP, etc.) using
// github.com/wneessen/go-mail.
type GoMailTransport struct {
	cfg    config.SMTPConfig
	client *mail.Client
}

// NewGoMailTransport constructs a validated GoMailTransport from cfg.
func NewGoMailTransport(cfg config.SMTPConfig) (*GoMailTransport, error) {
	if !cfg.Enabled() {
		return nil, errors.New("smtp transport requires non-empty SMTP_HOST")
	}
	if strings.TrimSpace(cfg.FromAddress) == "" {
		return nil, errors.New("smtp transport requires non-empty SMTP_FROM")
	}
	port := cfg.Port
	if port <= 0 {
		port = 587
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	opts := []mail.Option{
		mail.WithPort(port),
		mail.WithTimeout(timeout),
	}

	switch cfg.TLSMode {
	case config.SMTPTLSModeSSL:
		opts = append(opts, mail.WithSSL(), mail.WithTLSPolicy(mail.TLSMandatory))
	case config.SMTPTLSModeNone:
		opts = append(opts, mail.WithTLSPolicy(mail.NoTLS))
	default:
		opts = append(opts, mail.WithTLSPolicy(mail.TLSMandatory))
	}

	if strings.TrimSpace(cfg.Username) != "" {
		opts = append(opts,
			mail.WithSMTPAuth(mail.SMTPAuthAutoDiscover),
			mail.WithUsername(cfg.Username),
			mail.WithPassword(cfg.Password),
		)
	}

	client, err := mail.NewClient(cfg.Host, opts...)
	if err != nil {
		return nil, fmt.Errorf("create smtp client: %w", err)
	}

	return &GoMailTransport{
		cfg:    cfg,
		client: client,
	}, nil
}

// BuildMailMessage constructs a sanitized go-mail *mail.Msg from msg without
// opening a network connection (exposed for deterministic unit testing).
func (t *GoMailTransport) BuildMailMessage(msg Message) (*mail.Msg, error) {
	to := strings.TrimSpace(msg.To)
	if to == "" || strings.ContainsAny(to, "\r\n") {
		return nil, errors.New("invalid recipient email address")
	}
	subject := SanitizeHeaderValue(msg.Subject)
	if subject == "" {
		return nil, errors.New("email subject cannot be empty")
	}

	m := mail.NewMsg()
	fromName := SanitizeHeaderValue(t.cfg.FromName)
	if fromName != "" {
		if err := m.FromFormat(fromName, t.cfg.FromAddress); err != nil {
			return nil, fmt.Errorf("set from address: %w", err)
		}
	} else {
		if err := m.From(t.cfg.FromAddress); err != nil {
			return nil, fmt.Errorf("set from address: %w", err)
		}
	}

	if err := m.To(to); err != nil {
		return nil, fmt.Errorf("set recipient address: %w", err)
	}
	m.Subject(subject)

	textBody := strings.TrimSpace(msg.TextBody)
	if textBody == "" {
		textBody = subject
	}
	m.SetBodyString(mail.TypeTextPlain, textBody)

	if strings.TrimSpace(msg.HTMLBody) != "" {
		m.AddAlternativeString(mail.TypeTextHTML, msg.HTMLBody)
	}
	return m, nil
}

// Send dials the configured SMTP relay and delivers msg within ctx/timeout.
func (t *GoMailTransport) Send(ctx context.Context, msg Message) error {
	m, err := t.BuildMailMessage(msg)
	if err != nil {
		return err
	}
	return t.client.DialAndSendWithContext(ctx, m)
}

// AsyncMailer wraps a Transport with a bounded in-memory queue and fixed worker
// pool so transactional emails never stall HTTP requests or grow memory
// unbounded on free-tier instances.
type AsyncMailer struct {
	enabled   bool
	transport Transport
	timeout   time.Duration
	logger    *slog.Logger

	mu     sync.RWMutex
	closed bool
	queue  chan Message
	wg     sync.WaitGroup
}

// NewAsyncMailer constructs an AsyncMailer from cfg. When cfg.Enabled() is
// false, it runs in clean no-op mode without starting background goroutines.
func NewAsyncMailer(cfg config.SMTPConfig, logger *slog.Logger) (*AsyncMailer, error) {
	if !cfg.Enabled() {
		return NewAsyncMailerWithTransport(false, NoopTransport{}, cfg, logger), nil
	}
	transport, err := NewGoMailTransport(cfg)
	if err != nil {
		return nil, err
	}
	return NewAsyncMailerWithTransport(true, transport, cfg, logger), nil
}

// NewAsyncMailerWithTransport constructs an AsyncMailer backed by an explicit
// Transport (used for deterministic unit and integration tests).
func NewAsyncMailerWithTransport(enabled bool, transport Transport, cfg config.SMTPConfig, logger *slog.Logger) *AsyncMailer {
	if transport == nil {
		transport = NoopTransport{}
		enabled = false
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	workers := cfg.WorkerConcurrency
	if workers <= 0 {
		workers = 2
	}
	queueSize := cfg.QueueSize
	if queueSize <= 0 {
		queueSize = 128
	}

	m := &AsyncMailer{
		enabled:   enabled,
		transport: transport,
		timeout:   timeout,
		logger:    logger,
	}

	if !enabled {
		return m
	}

	m.queue = make(chan Message, queueSize)
	for i := 0; i < workers; i++ {
		m.wg.Add(1)
		go m.worker()
	}
	return m
}

// Enabled reports whether the mailer is active and configured to deliver email.
func (m *AsyncMailer) Enabled() bool {
	if m == nil {
		return false
	}
	return m.enabled
}

// Enqueue attempts to place msg onto the bounded delivery queue without
// blocking. It returns true when accepted, and false when disabled, shutting
// down, or saturated.
func (m *AsyncMailer) Enqueue(msg Message) bool {
	if m == nil || !m.enabled {
		return false
	}
	msg.Subject = SanitizeHeaderValue(msg.Subject)
	msg.To = strings.TrimSpace(msg.To)
	if msg.To == "" || msg.Subject == "" {
		return false
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed || m.queue == nil {
		return false
	}

	select {
	case m.queue <- msg:
		return true
	default:
		if m.logger != nil {
			m.logger.Warn("smtp delivery queue full; dropping email",
				"category", msg.Category,
			)
		}
		return false
	}
}

// Shutdown stops accepting new messages and waits for in-flight deliveries to
// drain until ctx expires. Safe to call multiple times.
func (m *AsyncMailer) Shutdown(ctx context.Context) {
	if m == nil || !m.enabled {
		return
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.queue)
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.wg.Wait()
	}()

	select {
	case <-done:
	case <-ctx.Done():
		if m.logger != nil {
			m.logger.Warn("smtp mailer shutdown timed out before queue drained")
		}
	}
}

// worker consumes queued messages until the channel is closed, enforcing per-send
// timeouts and logging sanitized operational failures without leaking secrets.
func (m *AsyncMailer) worker() {
	defer m.wg.Done()
	for msg := range m.queue {
		sendCtx, cancel := context.WithTimeout(context.Background(), m.timeout)
		err := m.transport.Send(sendCtx, msg)
		cancel()
		if err != nil && m.logger != nil {
			m.logger.Warn("smtp email delivery failed",
				"category", msg.Category,
				"error", err.Error(),
			)
		}
	}
}
