package security

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
)

// contextKey is an unexported type preventing collisions with context keys in
// other packages.
type contextKey uint8

const (
	ctxKeyActorID contextKey = iota + 1
	ctxKeyCSRFHash
)

// WithActorID stores the authenticated user's UUID on ctx for downstream rate
// limiting, authorization, and audit recording.
func WithActorID(ctx context.Context, actorID uuid.UUID) context.Context {
	return context.WithValue(ctx, ctxKeyActorID, actorID)
}

// ActorIDFromContext retrieves the authenticated user's UUID from ctx when
// present and non-nil.
func ActorIDFromContext(ctx context.Context) (uuid.UUID, bool) {
	if ctx == nil {
		return uuid.Nil, false
	}
	id, ok := ctx.Value(ctxKeyActorID).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// WithCSRFHash stores the active session's SHA-256 CSRF token hex digest on
// ctx so CSRF middleware can verify X-CSRF-Token in constant time.
func WithCSRFHash(ctx context.Context, csrfHash string) context.Context {
	return context.WithValue(ctx, ctxKeyCSRFHash, strings.TrimSpace(csrfHash))
}

// CSRFHashFromContext retrieves the active session's expected SHA-256 CSRF
// token hex digest from ctx when present and non-empty.
func CSRFHashFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	hash, ok := ctx.Value(ctxKeyCSRFHash).(string)
	if !ok || hash == "" {
		return "", false
	}
	return hash, true
}

// ClientIP extracts the normalized client IP address from r while resisting
// X-Forwarded-For spoofing. When trustedProxyHops <= 0, X-Forwarded-For is
// ignored and r.RemoteAddr is used directly. When trustedProxyHops > 0, the
// entry trustedProxyHops from the right of X-Forwarded-For is parsed, falling
// back to r.RemoteAddr if missing or malformed.
func ClientIP(r *http.Request, trustedProxyHops int) (netip.Addr, bool) {
	if r == nil {
		return netip.Addr{}, false
	}

	if trustedProxyHops > 0 {
		xffValues := r.Header.Values("X-Forwarded-For")
		if len(xffValues) > 0 {
			var entries []string
			for _, headerVal := range xffValues {
				for _, part := range strings.Split(headerVal, ",") {
					trimmed := strings.TrimSpace(part)
					if trimmed != "" {
						entries = append(entries, trimmed)
					}
				}
			}
			if len(entries) > 0 {
				idx := len(entries) - trustedProxyHops
				if idx < 0 {
					idx = 0
				}
				if addr, ok := parseIPAddress(entries[idx]); ok {
					return addr, true
				}
			}
		}
	}

	return parseIPAddress(r.RemoteAddr)
}

// AuditEventFromRequest constructs an audit.Event populated with the request's
// resolved client IP, optional authenticated actor ID, User-Agent, and metadata.
func AuditEventFromRequest(r *http.Request, trustedProxyHops int, eventType audit.EventType, metadata map[string]any) audit.Event {
	var ipPtr *netip.Addr
	if addr, ok := ClientIP(r, trustedProxyHops); ok {
		ipPtr = &addr
	}
	var actorPtr *uuid.UUID
	if r != nil {
		if actorID, ok := ActorIDFromContext(r.Context()); ok {
			actorPtr = &actorID
		}
	}
	return audit.EventFromRequest(r, ipPtr, actorPtr, eventType, metadata)
}

// parseIPAddress parses either a bare IP address or a host:port string into an
// unmapped, zone-stripped netip.Addr.
func parseIPAddress(raw string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return netip.Addr{}, false
	}

	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")

	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsValid() {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}
