package security

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
)

const (
	// SessionCookieName is the canonical name of Reqora's same-origin HttpOnly
	// session cookie configured in P2-S1.
	SessionCookieName = "reqora_session"
	// CSRFHeaderName is the required custom request header carrying the
	// session-bound CSRF token on state-changing requests.
	CSRFHeaderName = "X-CSRF-Token"
)

// CSRFHashResolver resolves the expected SHA-256 CSRF token hex digest for r.
// When ok is false, no active session CSRF hash is bound to the request.
type CSRFHashResolver func(r *http.Request) (expectedHash string, ok bool)

// isSafeHTTPMethod reports whether method is read-only/preflight and exempt
// from Origin/Referer and CSRF mutation checks.
func isSafeHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// OriginMiddleware validates Origin (falling back to Referer when Origin is
// absent) against allowedOrigins on all state-changing HTTP methods. Requests
// with missing, "null", malformed, or non-allowlisted origins are rejected
// with HTTP 403 and recorded as security.invalid_origin audit events.
func OriginMiddleware(allowedOrigins []string, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger) func(http.Handler) http.Handler {
	allowSet := make(map[string]struct{}, len(allowedOrigins))
	for _, raw := range allowedOrigins {
		if norm, err := config.NormalizeOrigin(raw); err == nil {
			allowSet[norm] = struct{}{}
		}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeHTTPMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}

			originHeader := strings.TrimSpace(r.Header.Get("Origin"))
			if originHeader != "" {
				norm, err := config.NormalizeOrigin(originHeader)
				if err == nil {
					if _, ok := allowSet[norm]; ok {
						next.ServeHTTP(w, r)
						return
					}
				}
				rejectOrigin(w, r, trustedProxyHops, auditSvc, log, "origin_not_allowed")
				return
			}

			refererHeader := strings.TrimSpace(r.Header.Get("Referer"))
			if refererHeader != "" {
				if norm, ok := extractOriginFromReferer(refererHeader); ok {
					if _, allowed := allowSet[norm]; allowed {
						next.ServeHTTP(w, r)
						return
					}
				}
				rejectOrigin(w, r, trustedProxyHops, auditSvc, log, "referer_not_allowed")
				return
			}

			rejectOrigin(w, r, trustedProxyHops, auditSvc, log, "missing_origin_and_referer")
		})
	}
}

// RequireCSRF enforces constant-time session-bound X-CSRF-Token verification
// on all state-changing HTTP methods. Use this middleware on authenticated
// route groups where every mutating request must present a valid CSRF token.
func RequireCSRF(resolver CSRFHashResolver, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger) func(http.Handler) http.Handler {
	if resolver == nil {
		resolver = defaultCSRFHashResolver
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeHTTPMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}

			expectedHash, ok := resolver(r)
			if !ok {
				rejectCSRF(w, r, trustedProxyHops, auditSvc, log, "missing_session_csrf_hash")
				return
			}

			presented := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
			if !VerifyTokenHash(presented, expectedHash) {
				reason := "invalid_csrf_token"
				if presented == "" {
					reason = "missing_csrf_token"
				}
				rejectCSRF(w, r, trustedProxyHops, auditSvc, log, reason)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// EnforceCSRFIfSessionPresent enforces constant-time X-CSRF-Token validation
// on mutating requests whenever either a session cookie or a context-bound
// CSRF hash is present. Public pre-authentication endpoints without a session
// cookie pass through to their own anti-abuse guards (e.g., Turnstile or OAuth
// state/PKCE), while any session-bearing mutating request is strictly guarded.
func EnforceCSRFIfSessionPresent(sessionCookieName string, resolver CSRFHashResolver, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger) func(http.Handler) http.Handler {
	if strings.TrimSpace(sessionCookieName) == "" {
		sessionCookieName = SessionCookieName
	}
	if resolver == nil {
		resolver = defaultCSRFHashResolver
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeHTTPMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}

			expectedHash, hasExpected := resolver(r)
			_, cookieErr := r.Cookie(sessionCookieName)
			hasSessionCookie := cookieErr == nil

			if !hasExpected && !hasSessionCookie {
				next.ServeHTTP(w, r)
				return
			}

			if !hasExpected {
				rejectCSRF(w, r, trustedProxyHops, auditSvc, log, "missing_session_csrf_hash")
				return
			}

			presented := strings.TrimSpace(r.Header.Get(CSRFHeaderName))
			if !VerifyTokenHash(presented, expectedHash) {
				reason := "invalid_csrf_token"
				if presented == "" {
					reason = "missing_csrf_token"
				}
				rejectCSRF(w, r, trustedProxyHops, auditSvc, log, reason)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// defaultCSRFHashResolver reads the session-bound CSRF hash from request context.
func defaultCSRFHashResolver(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	return CSRFHashFromContext(r.Context())
}

// extractOriginFromReferer parses a full Referer URL and returns its canonical
// normalized "scheme://host[:port]" origin.
func extractOriginFromReferer(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	norm, err := config.NormalizeOrigin(parsed.Scheme + "://" + parsed.Host)
	if err != nil {
		return "", false
	}
	return norm, true
}

// rejectOrigin logs, audits, and responds with HTTP 403 invalid_origin.
func rejectOrigin(w http.ResponseWriter, r *http.Request, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger, reason string) {
	if log != nil {
		log.Warn("rejected request due to invalid origin",
			"method", r.Method,
			"path", r.URL.Path,
			"reason", reason,
		)
	}
	if auditSvc != nil {
		event := AuditEventFromRequest(r, trustedProxyHops, audit.EventSecurityInvalidOrigin, map[string]any{
			"method": r.Method,
			"path":   r.URL.Path,
			"reason": reason,
		})
		auditSvc.RecordBestEffort(r.Context(), event)
	}
	WriteAPIError(w, ErrInvalidOrigin)
}

// rejectCSRF logs, audits, and responds with HTTP 403 csrf_validation_failed
// without ever logging or persisting presented or expected CSRF tokens.
func rejectCSRF(w http.ResponseWriter, r *http.Request, trustedProxyHops int, auditSvc *audit.Service, log *slog.Logger, reason string) {
	if log != nil {
		log.Warn("rejected request due to csrf validation failure",
			"method", r.Method,
			"path", r.URL.Path,
			"reason", reason,
		)
	}
	if auditSvc != nil {
		event := AuditEventFromRequest(r, trustedProxyHops, audit.EventSecurityCSRFFailed, map[string]any{
			"method": r.Method,
			"path":   r.URL.Path,
			"reason": reason,
		})
		auditSvc.RecordBestEffort(r.Context(), event)
	}
	WriteAPIError(w, ErrCSRFFailed)
}
