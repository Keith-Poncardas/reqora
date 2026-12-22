package auth

import (
	"errors"
	"log/slog"
	"net/http"

	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

// errServiceUnavailable is returned when session validation encounters a
// transient database outage so the SPA displays a retry state rather than
// falsely logging out an authenticated user.
var errServiceUnavailable = security.NewAPIError(
	http.StatusServiceUnavailable,
	"service_unavailable",
	"Authentication service is temporarily unavailable. Please try again.",
)

// SessionMiddleware inspects the reqora_session cookie on incoming requests
// (skipping /api/healthz). When a valid active session is found, it attaches
// security.WithActorID, security.WithCSRFHash, and auth.WithSessionContext to
// r.Context() for downstream per-user rate limiting, CSRF enforcement, and
// handlers. Invalid, expired, or revoked cookies are marked stale without
// granting authentication.
func SessionMiddleware(svc *Service, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if svc == nil || r.URL.Path == "/api/healthz" {
				next.ServeHTTP(w, r)
				return
			}

			cookie, err := r.Cookie(security.SessionCookieName)
			if err != nil || cookie.Value == "" {
				next.ServeHTTP(w, r)
				return
			}

			authSess, err := svc.AuthenticateSession(r.Context(), cookie.Value)
			if err != nil {
				if errors.Is(err, ErrSessionNotFound) {
					ctx := WithStaleSessionCookie(r.Context())
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
				if log != nil {
					log.Error("session authentication lookup failed", "path", r.URL.Path, "error", err.Error())
				}
				setNoStoreHeaders(w)
				security.WriteAPIError(w, errServiceUnavailable)
				return
			}

			ctx := security.WithActorID(r.Context(), authSess.User.ID)
			ctx = security.WithCSRFHash(ctx, authSess.Session.CSRFSecretHash)
			ctx = WithSessionContext(ctx, authSess)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireAuth enforces that a valid authenticated session was resolved by
// SessionMiddleware. Unauthenticated requests receive 401 unauthorized, and
// any stale session/CSRF cookies are cleared cleanly.
func RequireAuth(env config.Env) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := SessionFromContext(r.Context()); !ok {
				setNoStoreHeaders(w)
				if HasStaleSessionCookie(r.Context()) {
					clearAuthCookies(w, env)
				}
				security.WriteAPIError(w, security.ErrUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireOwner enforces that the authenticated caller holds the global owner
// role. Unauthenticated requests receive 401 unauthorized; authenticated
// developers and clients receive 403 forbidden.
func RequireOwner(env config.Env) func(http.Handler) http.Handler {
	requireAuth := RequireAuth(env)
	return func(next http.Handler) http.Handler {
		return requireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authSess, ok := SessionFromContext(r.Context())
			if !ok {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, security.ErrUnauthorized)
				return
			}
			if authSess.User.GlobalRole != RoleOwner {
				setNoStoreHeaders(w)
				security.WriteAPIError(w, security.ErrForbidden)
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}
