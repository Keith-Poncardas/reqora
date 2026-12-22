package security

import (
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"reqora/backend/internal/audit"
)

const (
	defaultMaxEntries = 10000
	defaultStaleTTL   = 10 * time.Minute
)

// RateLimitPolicy configures a named token-bucket rate limit and how requests
// are mapped to bucket keys (for example, per-IP or per-authenticated-user).
type RateLimitPolicy struct {
	Name       string
	RatePerSec float64
	Burst      int
	KeyFunc    func(r *http.Request) (key string, ok bool)
}

// RateLimiterConfig tunes memory bounds, stale-bucket eviction, audit
// coalescing, and clock injection for RateLimiter.
type RateLimiterConfig struct {
	MaxEntries    int
	StaleTTL      time.Duration
	AuditCooldown time.Duration
	Now           func() time.Time
}

// tokenBucket tracks a single key's continuous token balance and timestamps.
type tokenBucket struct {
	tokens      float64
	lastRefill  time.Time
	lastSeen    time.Time
	lastAudited time.Time
}

// RateLimiter is a concurrency-safe, bounded-memory in-memory token-bucket
// rate limiter designed for Render's free-tier memory envelope with zero Redis
// dependency.
type RateLimiter struct {
	mu            sync.Mutex
	buckets       map[string]*tokenBucket
	maxEntries    int
	staleTTL      time.Duration
	auditCooldown time.Duration
	now           func() time.Time
}

// NewRateLimiter creates a bounded-memory token-bucket RateLimiter.
func NewRateLimiter(cfg RateLimiterConfig) *RateLimiter {
	maxEntries := cfg.MaxEntries
	if maxEntries <= 0 {
		maxEntries = defaultMaxEntries
	}
	staleTTL := cfg.StaleTTL
	if staleTTL <= 0 {
		staleTTL = defaultStaleTTL
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	auditCooldown := cfg.AuditCooldown
	if auditCooldown < 0 {
		auditCooldown = 0
	}

	return &RateLimiter{
		buckets:       make(map[string]*tokenBucket),
		maxEntries:    maxEntries,
		staleTTL:      staleTTL,
		auditCooldown: auditCooldown,
		now:           nowFn,
	}
}

// Allow checks and consumes one token for (policyName, key). When denied, it
// returns a whole-second Retry-After duration (>= 1) and reports whether a
// security.rate_limit_exceeded audit event should be persisted according to
// the configured audit cooldown window.
func (rl *RateLimiter) Allow(policyName, key string, ratePerSec float64, burst int) (allowed bool, remaining int, retryAfterSec int, shouldAudit bool) {
	if rl == nil || ratePerSec <= 0 || burst <= 0 {
		return true, burst, 0, false
	}

	now := rl.now()
	bucketKey := policyName + ":" + key

	rl.mu.Lock()
	defer rl.mu.Unlock()

	bucket, exists := rl.buckets[bucketKey]
	if !exists {
		if len(rl.buckets) >= rl.maxEntries {
			rl.evictLocked(now)
		}
		bucket = &tokenBucket{
			tokens:     float64(burst),
			lastRefill: now,
			lastSeen:   now,
		}
		rl.buckets[bucketKey] = bucket
	} else {
		elapsed := now.Sub(bucket.lastRefill).Seconds()
		if elapsed > 0 {
			bucket.tokens = math.Min(float64(burst), bucket.tokens+elapsed*ratePerSec)
			bucket.lastRefill = now
		}
		bucket.lastSeen = now
	}

	if bucket.tokens >= 1.0 {
		bucket.tokens -= 1.0
		return true, int(math.Floor(bucket.tokens)), 0, false
	}

	needed := 1.0 - bucket.tokens
	waitSec := int(math.Ceil(needed / ratePerSec))
	if waitSec < 1 {
		waitSec = 1
	}

	if bucket.lastAudited.IsZero() || rl.auditCooldown == 0 || now.Sub(bucket.lastAudited) >= rl.auditCooldown {
		bucket.lastAudited = now
		shouldAudit = true
	}

	return false, 0, waitSec, shouldAudit
}

// BucketCount returns the current number of active buckets tracked in memory.
func (rl *RateLimiter) BucketCount() int {
	if rl == nil {
		return 0
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

// evictLocked removes stale buckets first; if the map is still at capacity, it
// removes the least-recently-seen bucket so memory stays strictly bounded.
func (rl *RateLimiter) evictLocked(now time.Time) {
	for k, b := range rl.buckets {
		if now.Sub(b.lastSeen) >= rl.staleTTL {
			delete(rl.buckets, k)
		}
	}
	if len(rl.buckets) < rl.maxEntries {
		return
	}

	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, b := range rl.buckets {
		if first || b.lastSeen.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.lastSeen
			first = false
		}
	}
	if !first {
		delete(rl.buckets, oldestKey)
	}
}

// KeyByIP returns a RateLimitPolicy KeyFunc that keys requests by normalized
// trusted-proxy client IP address.
func KeyByIP(trustedProxyHops int) func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		if addr, ok := ClientIP(r, trustedProxyHops); ok {
			return "ip:" + addr.String(), true
		}
		return "ip:unknown", true
	}
}

// KeyByUserOrIP returns a RateLimitPolicy KeyFunc that keys authenticated
// requests by actor UUID and falls back to client IP when unauthenticated.
func KeyByUserOrIP(trustedProxyHops int) func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		if r != nil {
			if actorID, ok := ActorIDFromContext(r.Context()); ok {
				return "user:" + actorID.String(), true
			}
		}
		return KeyByIP(trustedProxyHops)(r)
	}
}

// KeyByUserOnly returns a RateLimitPolicy KeyFunc that applies only to
// requests carrying an authenticated actor UUID in context.
func KeyByUserOnly() func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		if r == nil {
			return "", false
		}
		actorID, ok := ActorIDFromContext(r.Context())
		if !ok {
			return "", false
		}
		return "user:" + actorID.String(), true
	}
}

// RateLimitMiddleware enforces policy using limiter, sets rate-limit response
// headers, returns HTTP 429 with Retry-After when exhausted, and records
// coalesced security.rate_limit_exceeded audit entries.
func RateLimitMiddleware(limiter *RateLimiter, policy RateLimitPolicy, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limiter == nil || policy.KeyFunc == nil || policy.RatePerSec <= 0 || policy.Burst <= 0 {
				next.ServeHTTP(w, r)
				return
			}

			key, ok := policy.KeyFunc(r)
			if !ok || key == "" {
				next.ServeHTTP(w, r)
				return
			}

			allowed, remaining, retryAfterSec, shouldAudit := limiter.Allow(policy.Name, key, policy.RatePerSec, policy.Burst)
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(policy.Burst))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))

			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfterSec))
				if log != nil {
					log.Warn("rate limit exceeded",
						"policy", policy.Name,
						"method", r.Method,
						"path", r.URL.Path,
						"retry_after_seconds", retryAfterSec,
					)
				}
				if shouldAudit && auditSvc != nil {
					event := AuditEventFromRequest(r, trustedProxyHops, audit.EventSecurityRateLimitExceeded, map[string]any{
						"policy":              policy.Name,
						"method":              r.Method,
						"path":                r.URL.Path,
						"retry_after_seconds": retryAfterSec,
					})
					auditSvc.RecordBestEffort(r.Context(), event)
				}
				WriteAPIError(w, ErrRateLimitExceeded)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
