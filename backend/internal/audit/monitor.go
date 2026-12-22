package audit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"reqora/backend/internal/logger"
)

// AnomalyCategory identifies one security spike category tracked by
// AnomalyMonitor and keyed in email_debounce_state as "security:<category>".
type AnomalyCategory string

const (
	// CategoryAuthFailures tracks spikes in auth.login_failure events.
	CategoryAuthFailures AnomalyCategory = "auth_failures"
	// CategoryRateLimitBurst tracks spikes in security.rate_limit_exceeded events.
	CategoryRateLimitBurst AnomalyCategory = "rate_limit_burst"
	// CategoryTurnstileFailures tracks spikes in security.turnstile_failed events.
	CategoryTurnstileFailures AnomalyCategory = "turnstile_failures"
	// CategoryCSRFOriginFailures tracks spikes in CSRF, Origin, and WS ticket abuse events.
	CategoryCSRFOriginFailures AnomalyCategory = "csrf_origin_failures"
)

const (
	defaultMaxConcurrentDispatches = 4
	defaultDispatchTimeout         = 5 * time.Second
	maxSampleIPsPerAlert           = 5
	minWindowRetentionCap          = 256
)

// SecurityAlertEvent carries sanitized threshold-breach details passed to
// AlertDispatcher for Owner notification and SMTP alert delivery.
type SecurityAlertEvent struct {
	Category         AnomalyCategory
	PrimaryEventType EventType
	EventTypes       []EventType
	ObservedCount    int
	Threshold        int
	Window           time.Duration
	Cooldown         time.Duration
	SampleIPs        []string
	TriggeredAt      time.Time
}

// AlertDispatcher decouples audit.AnomalyMonitor from notifications and mailer
// packages (avoiding import cycles). Implementations enforce atomic PostgreSQL
// cooldown throttling via email_debounce_state and return the count of Owners
// who claimed the cooldown slot and received an alert.
type AlertDispatcher interface {
	DispatchSecurityAlert(ctx context.Context, alert SecurityAlertEvent) (int, error)
}

// AlertDispatcherFunc adapts a plain function to AlertDispatcher.
type AlertDispatcherFunc func(ctx context.Context, alert SecurityAlertEvent) (int, error)

// DispatchSecurityAlert calls f(ctx, alert).
func (f AlertDispatcherFunc) DispatchSecurityAlert(ctx context.Context, alert SecurityAlertEvent) (int, error) {
	return f(ctx, alert)
}

// AnomalyMonitorConfig configures sliding-window spike detection, per-category
// thresholds, cooldown duration, and bounded async dispatch limits.
type AnomalyMonitorConfig struct {
	Window                  time.Duration
	Cooldown                time.Duration
	AuthFailureThreshold    int
	RateLimitThreshold      int
	TurnstileThreshold      int
	CSRFOriginThreshold     int
	MaxConcurrentDispatches int
	DispatchTimeout         time.Duration
	Now                     func() time.Time
}

type windowSample struct {
	at time.Time
	ip string
}

type categoryRule struct {
	category         AnomalyCategory
	primaryEventType EventType
	eventTypes       []EventType
	threshold        int
}

type categoryWindow struct {
	rule            categoryRule
	samples         []windowSample
	inFlight        bool
	suppressedUntil time.Time
}

// AnomalyMonitor observes persisted security audit events in bounded in-memory
// sliding windows (zero extra DB reads per normal request) and triggers
// rate-limited Owner security alerts whenever a category crosses its threshold.
type AnomalyMonitor struct {
	window          time.Duration
	cooldown        time.Duration
	dispatchTimeout time.Duration
	now             func() time.Time
	dispatcher      AlertDispatcher
	auditSvc        *Service
	log             *slog.Logger

	mu         sync.Mutex
	closed     bool
	byEvent    map[EventType]AnomalyCategory
	categories map[AnomalyCategory]*categoryWindow
	sem        chan struct{}
	wg         sync.WaitGroup
}

// NewAnomalyMonitor constructs an AnomalyMonitor configured with cfg.
// If dispatcher is nil, alerts are logged without external delivery.
func NewAnomalyMonitor(cfg AnomalyMonitorConfig, dispatcher AlertDispatcher, auditSvc *Service, log *slog.Logger) *AnomalyMonitor {
	window := cfg.Window
	if window <= 0 {
		window = 5 * time.Minute
	}
	cooldown := cfg.Cooldown
	if cooldown <= 0 {
		cooldown = 15 * time.Minute
	}
	maxConc := cfg.MaxConcurrentDispatches
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrentDispatches
	}
	dispatchTimeout := cfg.DispatchTimeout
	if dispatchTimeout <= 0 {
		dispatchTimeout = defaultDispatchTimeout
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	authThresh := cfg.AuthFailureThreshold
	if authThresh <= 0 {
		authThresh = 10
	}
	rateThresh := cfg.RateLimitThreshold
	if rateThresh <= 0 {
		rateThresh = 15
	}
	turnstileThresh := cfg.TurnstileThreshold
	if turnstileThresh <= 0 {
		turnstileThresh = 10
	}
	csrfThresh := cfg.CSRFOriginThreshold
	if csrfThresh <= 0 {
		csrfThresh = 15
	}

	rules := []categoryRule{
		{
			category:         CategoryAuthFailures,
			primaryEventType: EventAuthLoginFailure,
			eventTypes:       []EventType{EventAuthLoginFailure},
			threshold:        authThresh,
		},
		{
			category:         CategoryRateLimitBurst,
			primaryEventType: EventSecurityRateLimitExceeded,
			eventTypes:       []EventType{EventSecurityRateLimitExceeded},
			threshold:        rateThresh,
		},
		{
			category:         CategoryTurnstileFailures,
			primaryEventType: EventSecurityTurnstileFailed,
			eventTypes:       []EventType{EventSecurityTurnstileFailed},
			threshold:        turnstileThresh,
		},
		{
			category:         CategoryCSRFOriginFailures,
			primaryEventType: EventSecurityCSRFFailed,
			eventTypes:       []EventType{EventSecurityCSRFFailed, EventSecurityInvalidOrigin, EventSecurityWSTicketInvalid},
			threshold:        csrfThresh,
		},
	}

	byEvent := make(map[EventType]AnomalyCategory, 8)
	categories := make(map[AnomalyCategory]*categoryWindow, len(rules))
	for _, rule := range rules {
		categories[rule.category] = &categoryWindow{rule: rule}
		for _, et := range rule.eventTypes {
			byEvent[et] = rule.category
		}
	}

	return &AnomalyMonitor{
		window:          window,
		cooldown:        cooldown,
		dispatchTimeout: dispatchTimeout,
		now:             nowFn,
		dispatcher:      dispatcher,
		auditSvc:        auditSvc,
		log:             log,
		byEvent:         byEvent,
		categories:      categories,
		sem:             make(chan struct{}, maxConc),
	}
}

// Observe evaluates a newly recorded audit event against its sliding-window
// threshold. It unconditionally ignores EventSecurityAlertSent and non-monitored
// events to guarantee zero recursion and minimal overhead.
func (m *AnomalyMonitor) Observe(ctx context.Context, event Event) {
	if m == nil {
		return
	}
	// Anti-recursion guard: alert emission events never feed back into monitoring.
	if event.EventType == EventSecurityAlertSent {
		return
	}

	category, tracked := m.byEvent[event.EventType]
	if !tracked {
		return
	}

	now := m.now().UTC()
	eventTime := event.CreatedAt.UTC()
	if event.CreatedAt.IsZero() {
		eventTime = now
	}
	// Ignore stale backdated events already outside the active sliding window.
	cutoff := now.Add(-m.window)
	if eventTime.Before(cutoff) {
		return
	}

	ipText := ""
	if norm := NormalizeIP(event.IPAddress); norm != nil {
		ipText = *norm
	}

	var alert *SecurityAlertEvent

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}

	cw := m.categories[category]
	pruned := cw.samples[:0]
	for _, sample := range cw.samples {
		if !sample.at.Before(cutoff) {
			pruned = append(pruned, sample)
		}
	}
	cw.samples = append(pruned, windowSample{at: eventTime, ip: ipText})

	// Cap per-category retention to protect Render free-tier memory under DoS.
	maxCap := cw.rule.threshold * 2
	if maxCap < minWindowRetentionCap {
		maxCap = minWindowRetentionCap
	}
	if len(cw.samples) > maxCap {
		cw.samples = append([]windowSample(nil), cw.samples[len(cw.samples)-maxCap:]...)
	}

	observed := len(cw.samples)
	if observed >= cw.rule.threshold && !cw.inFlight && (cw.suppressedUntil.IsZero() || !now.Before(cw.suppressedUntil)) {
		sampleIPs := collectDistinctSampleIPs(cw.samples, maxSampleIPsPerAlert)
		eventTypesCopy := make([]EventType, len(cw.rule.eventTypes))
		copy(eventTypesCopy, cw.rule.eventTypes)
		alert = &SecurityAlertEvent{
			Category:         cw.rule.category,
			PrimaryEventType: cw.rule.primaryEventType,
			EventTypes:       eventTypesCopy,
			ObservedCount:    observed,
			Threshold:        cw.rule.threshold,
			Window:           m.window,
			Cooldown:         m.cooldown,
			SampleIPs:        sampleIPs,
			TriggeredAt:      now,
		}
	}

	if alert == nil {
		m.mu.Unlock()
		return
	}

	// Acquire bounded concurrency slot while holding m.mu so Shutdown cannot
	// race with wg.Add(1) and a burst in one category cannot starve others.
	select {
	case m.sem <- struct{}{}:
		cw.inFlight = true
		m.wg.Add(1)
		m.mu.Unlock()
	default:
		m.mu.Unlock()
		if m.log != nil {
			m.log.Warn("dropping security anomaly alert dispatch because concurrency limit is saturated",
				"category", string(alert.Category),
				"observed_count", alert.ObservedCount,
			)
		}
		return
	}

	go m.dispatchAsync(context.WithoutCancel(ctx), *alert)
}

// dispatchAsync delivers the security alert under a bounded timeout and records
// one audit.EventSecurityAlertSent entry when at least one Owner claimed the
// PostgreSQL debounce slot.
func (m *AnomalyMonitor) dispatchAsync(baseCtx context.Context, alert SecurityAlertEvent) {
	notifiedOwners := 0
	defer func() {
		m.mu.Lock()
		if cw, ok := m.categories[alert.Category]; ok {
			cw.inFlight = false
			if notifiedOwners > 0 {
				cw.suppressedUntil = alert.TriggeredAt.Add(m.cooldown)
			}
		}
		m.mu.Unlock()
		<-m.sem
		m.wg.Done()
	}()

	if m.dispatcher == nil {
		return
	}

	ctx, cancel := context.WithTimeout(baseCtx, m.dispatchTimeout)
	defer cancel()

	var err error
	notifiedOwners, err = m.dispatcher.DispatchSecurityAlert(ctx, alert)
	if err != nil {
		if m.log != nil {
			m.log.Error("failed to dispatch security anomaly alert",
				"category", string(alert.Category),
				"observed_count", alert.ObservedCount,
				"error", logger.RedactDSN(err.Error()),
			)
		}
		return
	}

	if notifiedOwners <= 0 {
		// Suppressed by PostgreSQL email_debounce_state cooldown or no Owners yet.
		return
	}

	if m.auditSvc != nil {
		eventTypeStrings := make([]string, len(alert.EventTypes))
		for i, et := range alert.EventTypes {
			eventTypeStrings[i] = string(et)
		}
		m.auditSvc.RecordBestEffort(ctx, Event{
			EventType:  EventSecurityAlertSent,
			TargetType: "security_anomaly",
			Metadata: map[string]any{
				"category":         string(alert.Category),
				"event_types":      eventTypeStrings,
				"observed_count":   alert.ObservedCount,
				"threshold":        alert.Threshold,
				"window_seconds":   int(alert.Window.Seconds()),
				"cooldown_seconds": int(alert.Cooldown.Seconds()),
				"sample_ips":       alert.SampleIPs,
				"notified_owners":  notifiedOwners,
			},
			CreatedAt: m.now().UTC(),
		})
	}
}

// Shutdown stops accepting new anomaly alert dispatches and waits for in-flight
// dispatches to complete until ctx expires.
func (m *AnomalyMonitor) Shutdown(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}
}

// collectDistinctSampleIPs returns up to maxIPs unique non-empty IP addresses
// from the most recent samples in chronological reverse order.
func collectDistinctSampleIPs(samples []windowSample, maxIPs int) []string {
	if maxIPs <= 0 || len(samples) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, maxIPs)
	out := make([]string, 0, maxIPs)
	for i := len(samples) - 1; i >= 0 && len(out) < maxIPs; i-- {
		ip := samples[i].ip
		if ip == "" {
			continue
		}
		if _, dup := seen[ip]; dup {
			continue
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	return out
}
