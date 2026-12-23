// Package mailer provides a provider-agnostic, asynchronous transactional email
// engine supporting both standard TCP SMTP (github.com/wneessen/go-mail via
// SMTP_* env vars) and zero-dependency HTTPS Gmail REST API delivery
// (EMAIL_TRANSPORT=gmail_api over port 443 for Render Free Web Services where
// outbound SMTP ports 25/465/587 are blocked). It is shared by P4-S3
// notification emails and P5-S1 Owner security alerts, never blocks HTTP
// handlers, retries transient failures with bounded backoff, and drains cleanly
// during graceful server shutdown.
package mailer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	mail "github.com/wneessen/go-mail"

	"reqora/backend/internal/config"
)

const (
	defaultMaxAttempts    = 3
	defaultRetryBaseDelay = 1 * time.Second
)

// ErrMailerDisabled is returned by SendDirect when no email transport is configured.
var ErrMailerDisabled = errors.New("email delivery is not configured")

// PermanentError marks a delivery error that should not be retried (such as
// invalid recipient syntax, revoked OAuth refresh token, or 4xx policy rejection).
type PermanentError struct {
	Err error
}

// Error implements error.
func (e *PermanentError) Error() string {
	if e == nil || e.Err == nil {
		return "permanent email delivery error"
	}
	return e.Err.Error()
}

// Unwrap allows errors.Is and errors.As inspection of the underlying cause.
func (e *PermanentError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewPermanentError wraps err as a non-retryable delivery failure.
func NewPermanentError(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsRetryable reports whether err represents a transient failure eligible for
// bounded retry backoff.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var perm *PermanentError
	return !errors.As(err, &perm)
}

// Message represents a single outbound transactional email rendered with
// plain-text and optional HTML alternatives.
type Message struct {
	To       string
	Subject  string
	TextBody string
	HTMLBody string
	// Category is a non-secret operational tag used strictly in structured logs
	// (e.g., "request_created", "chat_message", "security_alert", "admin_test").
	Category string
}

// DeliveryResult summarizes a completed synchronous email delivery attempt.
type DeliveryResult struct {
	Transport string
	Duration  time.Duration
	Attempts  int
}

// Transport delivers a single email message synchronously using an underlying
// SMTP or HTTPS implementation or test double.
type Transport interface {
	Send(ctx context.Context, msg Message) error
}

// NamedTransport optionally exposes a non-secret transport name for structured logs.
type NamedTransport interface {
	Name() string
}

// Sender enqueues outbound emails asynchronously without blocking HTTP handlers
// and supports direct synchronous delivery for Owner verification checks.
type Sender interface {
	Enabled() bool
	TransportName() string
	Enqueue(msg Message) bool
	SendDirect(ctx context.Context, msg Message) (DeliveryResult, error)
}

// SanitizeHeaderValue strips CR, LF, and ASCII control characters from header
// values such as Subject or display names to prevent SMTP/MIME header injection.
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

// RecipientDomain extracts the non-PII domain portion of an email address for
// structured operational logging without logging full user emails unnecessarily.
func RecipientDomain(email string) string {
	trimmed := strings.TrimSpace(email)
	at := strings.LastIndex(trimmed, "@")
	if at < 0 || at == len(trimmed)-1 {
		return "unknown"
	}
	return strings.ToLower(trimmed[at+1:])
}

// NoopTransport silently discards messages when no email transport is configured
// (typical in local development and offline test environments).
type NoopTransport struct{}

// Name returns "noop".
func (NoopTransport) Name() string {
	return string(config.EmailTransportNoop)
}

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
	if strings.TrimSpace(cfg.Host) == "" {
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

// Name returns "smtp".
func (*GoMailTransport) Name() string {
	return string(config.EmailTransportSMTP)
}

// BuildMailMessage constructs a sanitized go-mail *mail.Msg from msg without
// opening a network connection (exposed for deterministic unit testing).
func (t *GoMailTransport) BuildMailMessage(msg Message) (*mail.Msg, error) {
	to := strings.TrimSpace(msg.To)
	if to == "" || strings.ContainsAny(to, "\r\n") {
		return nil, NewPermanentError(errors.New("invalid recipient email address"))
	}
	subject := SanitizeHeaderValue(msg.Subject)
	if subject == "" {
		return nil, NewPermanentError(errors.New("email subject cannot be empty"))
	}

	m := mail.NewMsg()
	fromName := SanitizeHeaderValue(t.cfg.FromName)
	if fromName != "" {
		if err := m.FromFormat(fromName, t.cfg.FromAddress); err != nil {
			return nil, NewPermanentError(fmt.Errorf("set from address: %w", err))
		}
	} else {
		if err := m.From(t.cfg.FromAddress); err != nil {
			return nil, NewPermanentError(fmt.Errorf("set from address: %w", err))
		}
	}

	if err := m.To(to); err != nil {
		return nil, NewPermanentError(fmt.Errorf("set recipient address: %w", err))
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
	if err := t.client.DialAndSendWithContext(ctx, m); err != nil {
		return sanitizeTransportErr(err, t.cfg)
	}
	return nil
}

// AsyncMailer wraps a Transport with a bounded in-memory queue, fixed worker
// pool, and bounded retry backoff so transactional emails never stall HTTP
// requests or grow memory unbounded on free-tier instances.
type AsyncMailer struct {
	enabled        bool
	transport      Transport
	transportName  string
	cfg            config.SMTPConfig
	timeout        time.Duration
	maxAttempts    int
	retryBaseDelay time.Duration
	logger         *slog.Logger

	workerCtx    context.Context
	workerCancel context.CancelFunc

	mu     sync.RWMutex
	closed bool
	queue  chan Message
	wg     sync.WaitGroup
}

// NewAsyncMailer constructs an AsyncMailer from cfg using cfg.ResolvedTransport().
// When disabled ("noop"), it runs cleanly without background goroutines.
func NewAsyncMailer(cfg config.SMTPConfig, logger *slog.Logger) (*AsyncMailer, error) {
	switch cfg.ResolvedTransport() {
	case config.EmailTransportNoop:
		return NewAsyncMailerWithTransport(false, NoopTransport{}, cfg, logger), nil
	case config.EmailTransportGmailAPI:
		transport, err := NewGmailAPITransport(cfg)
		if err != nil {
			return nil, err
		}
		return NewAsyncMailerWithTransport(true, transport, cfg, logger), nil
	case config.EmailTransportSMTP:
		transport, err := NewGoMailTransport(cfg)
		if err != nil {
			return nil, err
		}
		if os.Getenv("RENDER") != "" && isRenderBlockedSMTPPort(cfg.Port) && logger != nil {
			logger.Warn("smtp transport targets a Render Free-Tier blocked outbound port",
				"transport", "smtp",
				"smtp_port", cfg.Port,
				"hint", "Render Free Web Services block outbound TCP ports 25, 465, and 587; set GMAIL_REFRESH_TOKEN (EMAIL_TRANSPORT=gmail_api over HTTPS port 443) or upgrade to a paid Render plan",
			)
		}
		return NewAsyncMailerWithTransport(true, transport, cfg, logger), nil
	default:
		return NewAsyncMailerWithTransport(false, NoopTransport{}, cfg, logger), nil
	}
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
	maxAttempts := cfg.MaxRetries
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}

	tName := "custom"
	if named, ok := transport.(NamedTransport); ok {
		tName = named.Name()
	} else if !enabled {
		tName = string(config.EmailTransportNoop)
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())

	m := &AsyncMailer{
		enabled:        enabled,
		transport:      transport,
		transportName:  tName,
		cfg:            cfg,
		timeout:        timeout,
		maxAttempts:    maxAttempts,
		retryBaseDelay: defaultRetryBaseDelay,
		logger:         logger,
		workerCtx:      workerCtx,
		workerCancel:   workerCancel,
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

// SetRetryBaseDelayForTests overrides the retry backoff base interval so unit
// tests verify retry behavior deterministically without multi-second sleeps.
func (m *AsyncMailer) SetRetryBaseDelayForTests(d time.Duration) {
	if m == nil || d <= 0 {
		return
	}
	m.retryBaseDelay = d
}

// Enabled reports whether the mailer is active and configured to deliver email.
func (m *AsyncMailer) Enabled() bool {
	if m == nil {
		return false
	}
	return m.enabled
}

// TransportName returns the active non-secret transport identifier ("gmail_api",
// "smtp", "noop", or "custom").
func (m *AsyncMailer) TransportName() string {
	if m == nil || !m.enabled {
		return string(config.EmailTransportNoop)
	}
	return m.transportName
}

// Enqueue attempts to place msg onto the bounded delivery queue without
// blocking. It returns true when accepted, and false when disabled, shutting
// down, invalid, or saturated.
func (m *AsyncMailer) Enqueue(msg Message) bool {
	if m == nil || !m.enabled {
		return false
	}
	msg.Subject = SanitizeHeaderValue(msg.Subject)
	msg.To = strings.TrimSpace(msg.To)
	if msg.To == "" || msg.Subject == "" {
		if m.logger != nil {
			m.logger.Warn("email rejected before enqueue due to empty recipient or subject",
				"transport", m.transportName,
				"category", msg.Category,
			)
		}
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
			m.logger.Warn("email delivery queue full; dropping message",
				"transport", m.transportName,
				"category", msg.Category,
				"recipient_domain", RecipientDomain(msg.To),
			)
		}
		return false
	}
}

// SendDirect synchronously delivers msg using the configured transport (single
// direct attempt bounded by ctx and SMTP_TIMEOUT) for Owner delivery tests.
func (m *AsyncMailer) SendDirect(ctx context.Context, msg Message) (DeliveryResult, error) {
	if m == nil || !m.enabled {
		return DeliveryResult{Transport: string(config.EmailTransportNoop)}, ErrMailerDisabled
	}

	msg.Subject = SanitizeHeaderValue(msg.Subject)
	msg.To = strings.TrimSpace(msg.To)
	if msg.To == "" || msg.Subject == "" {
		return DeliveryResult{Transport: m.transportName}, NewPermanentError(errors.New("recipient and subject are required"))
	}

	sendCtx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()

	start := time.Now()
	err := m.transport.Send(sendCtx, msg)
	elapsed := time.Since(start)

	res := DeliveryResult{
		Transport: m.transportName,
		Duration:  elapsed,
		Attempts:  1,
	}

	if err != nil {
		sanitized := sanitizeTransportErr(err, m.cfg)
		if m.logger != nil {
			m.logger.Warn("direct email delivery failed",
				"transport", m.transportName,
				"category", msg.Category,
				"recipient_domain", RecipientDomain(msg.To),
				"duration_ms", elapsed.Milliseconds(),
				"error", sanitized.Error(),
			)
		}
		return res, sanitized
	}

	if m.logger != nil {
		m.logger.Info("email delivered",
			"transport", m.transportName,
			"category", msg.Category,
			"recipient_domain", RecipientDomain(msg.To),
			"attempt", 1,
			"duration_ms", elapsed.Milliseconds(),
		)
	}
	return res, nil
}

// Shutdown stops accepting new messages and waits for in-flight deliveries to
// drain until ctx expires. Safe to call multiple times.
func (m *AsyncMailer) Shutdown(ctx context.Context) {
	if m == nil {
		return
	}
	if !m.enabled {
		if m.workerCancel != nil {
			m.workerCancel()
		}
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
		m.workerCancel()
	case <-ctx.Done():
		m.workerCancel()
		if m.logger != nil {
			m.logger.Warn("email mailer shutdown timed out before queue drained",
				"transport", m.transportName,
			)
		}
	}
}

// worker consumes queued messages until the channel is closed, enforcing per-send
// timeouts, bounded transient retries, and secret-free structured delivery logs.
func (m *AsyncMailer) worker() {
	defer m.wg.Done()
	for msg := range m.queue {
		m.deliverWithRetries(msg)
	}
}

func (m *AsyncMailer) deliverWithRetries(msg Message) {
	domain := RecipientDomain(msg.To)
	overallStart := time.Now()

	for attempt := 1; attempt <= m.maxAttempts; attempt++ {
		if m.workerCtx.Err() != nil {
			return
		}

		attemptStart := time.Now()
		sendCtx, cancel := context.WithTimeout(m.workerCtx, m.timeout)
		err := m.transport.Send(sendCtx, msg)
		cancel()
		attemptDur := time.Since(attemptStart)

		if err == nil {
			if m.logger != nil {
				m.logger.Info("email delivered",
					"transport", m.transportName,
					"category", msg.Category,
					"recipient_domain", domain,
					"attempt", attempt,
					"duration_ms", attemptDur.Milliseconds(),
				)
			}
			return
		}

		sanitizedErr := sanitizeTransportErr(err, m.cfg)
		retryable := IsRetryable(err) && attempt < m.maxAttempts && m.workerCtx.Err() == nil
		if !retryable {
			if m.logger != nil {
				args := []any{
					"transport", m.transportName,
					"category", msg.Category,
					"recipient_domain", domain,
					"attempts", attempt,
					"duration_ms", time.Since(overallStart).Milliseconds(),
					"retryable", IsRetryable(err),
					"error", sanitizedErr.Error(),
				}
				if m.transportName == string(config.EmailTransportSMTP) && isLikelyBlockedSMTPTimeout(sanitizedErr.Error()) {
					args = append(args, "hint", "outbound SMTP port 25/465/587 timeout detected; if running on Render Free Tier, switch to EMAIL_TRANSPORT=gmail_api over HTTPS port 443")
				}
				m.logger.Error("email delivery failed permanently", args...)
			}
			return
		}

		backoff := m.retryBackoff(attempt)
		if m.logger != nil {
			m.logger.Warn("email delivery attempt failed; retrying",
				"transport", m.transportName,
				"category", msg.Category,
				"recipient_domain", domain,
				"attempt", attempt,
				"max_attempts", m.maxAttempts,
				"duration_ms", attemptDur.Milliseconds(),
				"retry_in_ms", backoff.Milliseconds(),
				"error", sanitizedErr.Error(),
			)
		}

		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-m.workerCtx.Done():
			timer.Stop()
			return
		}
	}
}

func (m *AsyncMailer) retryBackoff(attempt int) time.Duration {
	base := m.retryBaseDelay
	if base <= 0 {
		base = defaultRetryBaseDelay
	}
	// Linear/exponential bounded ramp: 1x, 3x, 6x, ...
	switch attempt {
	case 1:
		return base
	case 2:
		return 3 * base
	default:
		return 6 * base
	}
}

func isRenderBlockedSMTPPort(port int) bool {
	return port == 25 || port == 465 || port == 587
}

func isLikelyBlockedSMTPTimeout(errMsg string) bool {
	lower := strings.ToLower(errMsg)
	if !strings.Contains(lower, "timeout") && !strings.Contains(lower, "deadline exceeded") {
		return false
	}
	return strings.Contains(lower, ":25") || strings.Contains(lower, ":465") || strings.Contains(lower, ":587")
}

// sanitizeTransportErr strips configured credentials/tokens from error messages
// so SMTP passwords or OAuth secrets can never leak into logs or API responses.
func sanitizeTransportErr(err error, cfg config.SMTPConfig) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	secrets := []string{
		cfg.Password,
		cfg.GmailClientSecret,
		cfg.GmailRefreshToken,
	}
	redacted := false
	for _, s := range secrets {
		trimmed := strings.TrimSpace(s)
		if len(trimmed) >= 4 && strings.Contains(msg, trimmed) {
			msg = strings.ReplaceAll(msg, trimmed, "[REDACTED]")
			redacted = true
		}
	}
	if !redacted {
		return err
	}
	var perm *PermanentError
	if errors.As(err, &perm) {
		return NewPermanentError(errors.New(msg))
	}
	return errors.New(msg)
}
