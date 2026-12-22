package audit

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type threadSafeRecorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *threadSafeRecorder) Record(_ context.Context, event Event) error {
	r.mu.Lock()
	r.events = append(r.events, event)
	r.mu.Unlock()
	return nil
}

func (r *threadSafeRecorder) countByType(et EventType) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, e := range r.events {
		if e.EventType == et {
			count++
		}
	}
	return count
}

func (r *threadSafeRecorder) lastByType(et EventType) (Event, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].EventType == et {
			return r.events[i], true
		}
	}
	return Event{}, false
}

func TestAnomalyMonitor_TriggersThresholdRespectsCooldownAndPreventsRecursion(t *testing.T) {
	rec := &threadSafeRecorder{}
	svc := NewService(rec, nil)

	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	cooldownClaimed := map[AnomalyCategory]bool{}
	var dispatched []SecurityAlertEvent

	dispatcher := AlertDispatcherFunc(func(_ context.Context, alert SecurityAlertEvent) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		dispatched = append(dispatched, alert)
		if cooldownClaimed[alert.Category] {
			// Simulate PostgreSQL email_debounce_state suppressing repeat alert within cooldown.
			return 0, nil
		}
		cooldownClaimed[alert.Category] = true
		return 1, nil
	})

	monitor := NewAnomalyMonitor(AnomalyMonitorConfig{
		Window:               5 * time.Minute,
		Cooldown:             15 * time.Minute,
		AuthFailureThreshold: 3,
		RateLimitThreshold:   2,
		TurnstileThreshold:   2,
		CSRFOriginThreshold:  2,
		Now:                  func() time.Time { return now },
	}, dispatcher, svc, nil)
	svc.AddOnRecordedHook(monitor.Observe)

	// Send 2 auth failures (below threshold 3) -> zero dispatches.
	for i := 0; i < 2; i++ {
		ip := netip.MustParseAddr("198.51.100.10")
		if err := svc.Record(context.Background(), Event{
			EventType: EventAuthLoginFailure,
			IPAddress: &ip,
			CreatedAt: now,
		}); err != nil {
			t.Fatalf("Record auth failure %d: %v", i, err)
		}
	}
	// Send 1 unrelated event -> must not count.
	_ = svc.Record(context.Background(), Event{EventType: EventProjectCreated, CreatedAt: now})

	// Cross threshold (3rd, 4th, 5th auth failure with distinct IPs).
	ips := []string{"198.51.100.11", "198.51.100.12", "198.51.100.13", "198.51.100.14", "198.51.100.15", "198.51.100.16"}
	for _, rawIP := range ips {
		ip := netip.MustParseAddr(rawIP)
		if err := svc.Record(context.Background(), Event{
			EventType: EventAuthLoginFailure,
			IPAddress: &ip,
			CreatedAt: now,
		}); err != nil {
			t.Fatalf("Record spike event: %v", err)
		}
	}

	// Trigger rate-limit, turnstile, and csrf/origin categories too.
	for i := 0; i < 2; i++ {
		_ = svc.Record(context.Background(), Event{EventType: EventSecurityRateLimitExceeded, CreatedAt: now})
		_ = svc.Record(context.Background(), Event{EventType: EventSecurityTurnstileFailed, CreatedAt: now})
	}
	_ = svc.Record(context.Background(), Event{EventType: EventSecurityCSRFFailed, CreatedAt: now})
	_ = svc.Record(context.Background(), Event{EventType: EventSecurityInvalidOrigin, CreatedAt: now})

	// Drain all async dispatches cleanly.
	drainCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	monitor.Shutdown(drainCtx)

	// Exactly 4 security.alert_sent rows (one per category that claimed cooldown)
	// despite continued auth failure bursts and zero recursion from alert_sent itself.
	if got := rec.countByType(EventSecurityAlertSent); got != 4 {
		t.Fatalf("expected 4 security.alert_sent audit entries (one per category), got %d", got)
	}

	lastAlert, ok := rec.lastByType(EventSecurityAlertSent)
	if !ok {
		t.Fatal("expected recorded security.alert_sent event")
	}
	if lastAlert.Metadata["notified_owners"] != 1 {
		t.Fatalf("expected notified_owners=1 in audit metadata, got %v", lastAlert.Metadata["notified_owners"])
	}

	mu.Lock()
	defer mu.Unlock()
	for _, d := range dispatched {
		if len(d.SampleIPs) > maxSampleIPsPerAlert {
			t.Fatalf("sample IPs exceeded cap %d: got %d", maxSampleIPsPerAlert, len(d.SampleIPs))
		}
	}
}

func TestAnomalyMonitor_WindowExpirationPreventsFalsePositive(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	var dispatchCount atomic.Int32

	monitor := NewAnomalyMonitor(AnomalyMonitorConfig{
		Window:               5 * time.Minute,
		Cooldown:             15 * time.Minute,
		AuthFailureThreshold: 3,
		Now:                  func() time.Time { return now },
	}, AlertDispatcherFunc(func(_ context.Context, _ SecurityAlertEvent) (int, error) {
		dispatchCount.Add(1)
		return 1, nil
	}), nil, nil)

	// 2 failures at t=0
	monitor.Observe(context.Background(), Event{EventType: EventAuthLoginFailure, CreatedAt: now})
	monitor.Observe(context.Background(), Event{EventType: EventAuthLoginFailure, CreatedAt: now})

	// Advance clock past 5m window: prior samples expire.
	now = now.Add(6 * time.Minute)
	monitor.Observe(context.Background(), Event{EventType: EventAuthLoginFailure, CreatedAt: now})
	monitor.Observe(context.Background(), Event{EventType: EventAuthLoginFailure, CreatedAt: now})

	// Also ensure direct EventSecurityAlertSent is strictly ignored.
	monitor.Observe(context.Background(), Event{EventType: EventSecurityAlertSent, CreatedAt: now})

	drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	monitor.Shutdown(drainCtx)

	if dispatchCount.Load() != 0 {
		t.Fatalf("expected 0 dispatches after window expiration, got %d", dispatchCount.Load())
	}
}
