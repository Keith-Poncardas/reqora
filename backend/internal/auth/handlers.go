package auth

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

const (
	// TestStubSecretHeader carries the shared secret required to invoke the
	// strictly non-production CI OAuth stub endpoint.
	TestStubSecretHeader = "X-Test-Auth-Secret"
)

var (
	errAuthNotConfigured = security.NewAPIError(
		http.StatusServiceUnavailable,
		"auth_not_configured",
		"Google authentication is not configured on this server.",
	)
	errEmailNotificationsRequired = security.NewAPIError(
		http.StatusBadRequest,
		"bad_request",
		"email_notifications_enabled is required.",
	)
	errInvalidOnboardingPayload = security.NewAPIError(
		http.StatusBadRequest,
		"bad_request",
		"Invalid onboarding progress update.",
	)
)

// Handler exposes HTTP endpoints for Google OAuth 2.0, hashed session
// inspection/logout, user settings, and the strictly non-production CI stub.
type Handler struct {
	env              config.Env
	cfg              config.AuthConfig
	trustedProxyHops int
	svc              *Service
	audit            *audit.Service
	logger           *slog.Logger
}

// HandlerDeps bundles the dependencies required to construct an auth Handler.
type HandlerDeps struct {
	Env              config.Env
	AuthConfig       config.AuthConfig
	TrustedProxyHops int
	Service          *Service
	Audit            *audit.Service
	Logger           *slog.Logger
}

// NewHandler creates an HTTP Handler for authentication and user settings.
func NewHandler(deps HandlerDeps) *Handler {
	return &Handler{
		env:              deps.Env,
		cfg:              deps.AuthConfig,
		trustedProxyHops: deps.TrustedProxyHops,
		svc:              deps.Service,
		audit:            deps.Audit,
		logger:           deps.Logger,
	}
}

// RegisterRoutes mounts all authentication and user settings endpoints on mux,
// applying dedicated per-IP rate limiting to OAuth initiation, callback, and
// non-production test stub endpoints.
func (h *Handler) RegisterRoutes(mux *http.ServeMux, limiter *security.RateLimiter) {
	if mux == nil || h == nil {
		return
	}

	wrapAuthLimit := func(handler http.Handler) http.Handler {
		if limiter == nil {
			return handler
		}
		policy := security.RateLimitPolicy{
			Name:       "auth_ip",
			RatePerSec: float64(h.cfg.RateLimitAuthIPPerMin) / 60.0,
			Burst:      h.cfg.RateLimitAuthIPBurst,
			KeyFunc:    security.KeyByIP(h.trustedProxyHops),
		}
		return security.RateLimitMiddleware(limiter, policy, h.trustedProxyHops, h.audit, h.logger)(handler)
	}

	requireAuth := RequireAuth(h.env)

	mux.Handle("GET /api/auth/google/start", wrapAuthLimit(http.HandlerFunc(h.handleGoogleStart)))
	mux.Handle("GET /api/auth/google/callback", wrapAuthLimit(http.HandlerFunc(h.handleGoogleCallback)))
	mux.Handle("GET /api/auth/me", requireAuth(http.HandlerFunc(h.handleMe)))
	mux.Handle("POST /api/auth/logout", requireAuth(http.HandlerFunc(h.handleLogout)))
	mux.Handle("PATCH /api/users/me/settings", requireAuth(http.HandlerFunc(h.handleUpdateSettings)))
	mux.Handle("PATCH /api/users/me/onboarding", requireAuth(http.HandlerFunc(h.handleUpdateOnboarding)))

	// Register the CI E2E OAuth stub ONLY outside production when explicitly
	// enabled with a valid shared secret. Otherwise this route returns 404.
	if h.svc != nil && h.svc.TestStubEnabled() {
		mux.Handle("POST /api/auth/test/login", wrapAuthLimit(http.HandlerFunc(h.handleTestStubLogin)))
	}
}

// handleGoogleStart initiates the Google OAuth 2.0 + PKCE S256 + OIDC nonce
// redirect flow and stores the sealed single-use transaction cookie.
func (h *Handler) handleGoogleStart(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	nextPath := r.URL.Query().Get("next")
	authURL, sealedTx, err := h.svc.BeginGoogleLogin(nextPath)
	if err != nil {
		if errors.Is(err, ErrOAuthNotConfigured) {
			security.WriteAPIError(w, errAuthNotConfigured)
			return
		}
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	// #nosec G124 -- Secure is true in APP_ENV=production; localhost HTTP dev/test requires Secure=false.
	http.SetCookie(w, &http.Cookie{
		Name:     OAuthTxCookieName,
		Value:    sealedTx,
		Path:     "/api/auth/google",
		HttpOnly: true,
		Secure:   h.env == config.EnvProduction,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(OAuthTxTTL.Seconds()),
	})
	// #nosec G710 -- authURL is constructed exclusively from Google's fixed OAuth authorization endpoint.
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleGoogleCallback verifies the single-use OAuth transaction cookie,
// exchanges the authorization code with PKCE, validates Google's RS256 OIDC
// ID token, creates a hashed session, sets auth cookies, and redirects to the
// validated post-login path.
func (h *Handler) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	// Always clear the OAuth transaction cookie immediately (single-use).
	clearOAuthTxCookie(w, h.env)

	q := r.URL.Query()
	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		reason := "google_error"
		redirectCode := "oauth_failed"
		if oauthErr == "access_denied" {
			reason = "user_cancelled"
			redirectCode = "oauth_cancelled"
		}
		h.svc.RecordLoginFailure(r.Context(), r, "google", reason)
		redirectLoginError(w, r, redirectCode)
		return
	}

	txCookie, err := r.Cookie(OAuthTxCookieName)
	if err != nil || strings.TrimSpace(txCookie.Value) == "" {
		h.svc.RecordLoginFailure(r.Context(), r, "google", "missing_tx_cookie")
		redirectLoginError(w, r, "oauth_failed")
		return
	}

	issued, nextPath, err := h.svc.CompleteGoogleLogin(
		r.Context(),
		r,
		txCookie.Value,
		q.Get("code"),
		q.Get("state"),
	)
	if err != nil {
		switch {
		case errors.Is(err, ErrEmailConflict):
			redirectLoginError(w, r, "account_conflict")
		case errors.Is(err, ErrInvalidOAuthTx),
			errors.Is(err, ErrInvalidOIDCToken),
			errors.Is(err, ErrOIDCExchangeFailed),
			errors.Is(err, ErrEmailNotVerified),
			errors.Is(err, ErrInvalidIdentity):
			redirectLoginError(w, r, "oauth_failed")
		case errors.Is(err, ErrOAuthNotConfigured):
			security.WriteAPIError(w, errAuthNotConfigured)
		default:
			if h.logger != nil {
				h.logger.Error("google oauth callback internal error", "error", err.Error())
			}
			redirectLoginError(w, r, "oauth_failed")
		}
		return
	}

	setAuthCookies(w, h.env, issued.RawSessionToken, issued.RawCSRFToken, int(h.cfg.SessionAbsoluteTTL.Seconds()))
	// #nosec G710 -- SanitizeNextPath strictly allows only relative same-origin paths starting with a single '/'.
	http.Redirect(w, r, SanitizeNextPath(nextPath), http.StatusFound)
}

// authSessionResponse is the JSON payload returned by GET /api/auth/me and
// POST /api/auth/test/login.
type authSessionResponse struct {
	User      UserDTO `json:"user"`
	CSRFToken string  `json:"csrf_token"`
}

// handleMe returns the authenticated user's sanitized profile and verified
// session-bound CSRF token.
func (h *Handler) handleMe(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	authSess, ok := SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	cookieCSRF := ""
	if c, err := r.Cookie(CSRFCookieName); err == nil {
		cookieCSRF = c.Value
	}

	csrfToken, rotated, err := h.svc.EnsureCSRFToken(r.Context(), authSess.Session, cookieCSRF)
	if err != nil {
		security.HandleInternalError(w, r, h.logger, err)
		return
	}
	if rotated {
		setCSRFCookie(w, h.env, csrfToken, int(h.cfg.SessionAbsoluteTTL.Seconds()))
	}

	writeJSON(w, http.StatusOK, authSessionResponse{
		User:      authSess.User.ToDTO(),
		CSRFToken: csrfToken,
	})
}

// handleLogout revokes the caller's active session, clears authentication
// cookies, records auth.logout in audit_logs, and responds with 204 No Content.
func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	authSess, ok := SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	if err := h.svc.Logout(r.Context(), r, authSess); err != nil {
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	clearAuthCookies(w, h.env)
	w.WriteHeader(http.StatusNoContent)
}

// updateSettingsRequest strictly accepts only the email notification mute flag.
// Unknown fields (such as full_name, email, avatar_url, or global_role) are
// rejected by security.DecodeJSON.
type updateSettingsRequest struct {
	EmailNotificationsEnabled *bool `json:"email_notifications_enabled"`
}

// userEnvelope wraps a single sanitized UserDTO response.
type userEnvelope struct {
	User UserDTO `json:"user"`
}

// handleUpdateSettings updates the authenticated user's email notification
// preference and returns the updated sanitized profile.
func (h *Handler) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	authSess, ok := SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	var req updateSettingsRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}
	if req.EmailNotificationsEnabled == nil {
		security.WriteAPIError(w, errEmailNotificationsRequired)
		return
	}

	updated, err := h.svc.UpdateEmailNotifications(r.Context(), authSess.User.ID, *req.EmailNotificationsEnabled)
	if err != nil {
		security.HandleInternalError(w, r, h.logger, err)
		return
	}

	writeJSON(w, http.StatusOK, userEnvelope{User: updated.ToDTO()})
}

// updateOnboardingRequest strictly accepts guided onboarding progress fields.
// Unknown fields are rejected by security.DecodeJSON.
type updateOnboardingRequest struct {
	Status      string  `json:"status"`
	CurrentStep *string `json:"current_step"`
	TourVersion *int    `json:"tour_version"`
}

// handleUpdateOnboarding persists the authenticated client's guided onboarding
// progress or completion and returns the updated sanitized profile.
func (h *Handler) handleUpdateOnboarding(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	authSess, ok := SessionFromContext(r.Context())
	if !ok {
		security.WriteAPIError(w, security.ErrUnauthorized)
		return
	}

	var req updateOnboardingRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	tourVersion := DefaultOnboardingTourVersion
	if req.TourVersion != nil {
		if *req.TourVersion < 1 || *req.TourVersion > 32767 {
			security.WriteAPIError(w, errInvalidOnboardingPayload)
			return
		}
		tourVersion = int16(*req.TourVersion)
	}

	updated, err := h.svc.UpdateOnboarding(r.Context(), authSess.User, UpdateOnboardingParams{
		Status:      OnboardingStatus(strings.TrimSpace(req.Status)),
		CurrentStep: req.CurrentStep,
		TourVersion: tourVersion,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrOnboardingForbidden):
			security.WriteAPIError(w, security.ErrForbidden)
		case errors.Is(err, ErrInvalidOnboardingUpdate):
			security.WriteAPIError(w, errInvalidOnboardingPayload)
		default:
			security.HandleInternalError(w, r, h.logger, err)
		}
		return
	}

	writeJSON(w, http.StatusOK, userEnvelope{User: updated.ToDTO()})
}

// testStubLoginRequest defines the strict JSON body accepted by the non-prod
// CI OAuth stub endpoint.
type testStubLoginRequest struct {
	GoogleSub string `json:"google_sub"`
	Email     string `json:"email"`
	FullName  string `json:"full_name"`
	AvatarURL string `json:"avatar_url"`
}

// handleTestStubLogin authenticates a synthetic Google identity in strictly
// non-production environments when ENABLE_TEST_OAUTH_STUB=true and the caller
// presents a matching X-Test-Auth-Secret header.
func (h *Handler) handleTestStubLogin(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)

	if !h.svc.TestStubEnabled() {
		security.WriteAPIError(w, security.ErrNotFound)
		return
	}

	secret := strings.TrimSpace(r.Header.Get(TestStubSecretHeader))
	if !h.svc.VerifyTestStubSecret(secret) {
		h.svc.RecordLoginFailure(r.Context(), r, "test_stub", "invalid_test_stub_secret")
		security.WriteAPIError(w, security.ErrForbidden)
		return
	}

	var req testStubLoginRequest
	if err := security.DecodeJSON(w, r, &req); err != nil {
		return
	}

	issued, err := h.svc.CompleteTestStubLogin(r.Context(), r, GoogleIdentity{
		GoogleSub: req.GoogleSub,
		Email:     req.Email,
		FullName:  req.FullName,
		AvatarURL: req.AvatarURL,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidIdentity):
			security.WriteAPIError(w, security.ErrBadRequest)
		case errors.Is(err, ErrEmailConflict):
			security.WriteAPIError(w, security.ErrConflict)
		default:
			security.HandleInternalError(w, r, h.logger, err)
		}
		return
	}

	setAuthCookies(w, h.env, issued.RawSessionToken, issued.RawCSRFToken, int(h.cfg.SessionAbsoluteTTL.Seconds()))
	writeJSON(w, http.StatusOK, authSessionResponse{
		User:      issued.User.ToDTO(),
		CSRFToken: issued.RawCSRFToken,
	})
}

// setAuthCookies writes both the HttpOnly session cookie and companion
// SameSite=Lax CSRF cookie.
func setAuthCookies(w http.ResponseWriter, env config.Env, rawSession, rawCSRF string, maxAge int) {
	secure := env == config.EnvProduction
	// #nosec G124 -- Secure is true in APP_ENV=production; HttpOnly and SameSite=Lax are always set.
	http.SetCookie(w, &http.Cookie{
		Name:     security.SessionCookieName,
		Value:    rawSession,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	setCSRFCookie(w, env, rawCSRF, maxAge)
}

// setCSRFCookie writes the non-HttpOnly companion CSRF cookie bound to the
// session's SHA-256 csrf_secret_hash in PostgreSQL.
func setCSRFCookie(w http.ResponseWriter, env config.Env, rawCSRF string, maxAge int) {
	// #nosec G124 -- Companion CSRF cookie is intentionally readable by same-origin JS and verified against DB hash; Secure is true in production.
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    rawCSRF,
		Path:     "/",
		HttpOnly: false,
		Secure:   env == config.EnvProduction,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

// clearAuthCookies expires both reqora_session and reqora_csrf immediately.
func clearAuthCookies(w http.ResponseWriter, env config.Env) {
	secure := env == config.EnvProduction
	// #nosec G124 -- Expiring empty session cookie; Secure is true in production.
	http.SetCookie(w, &http.Cookie{
		Name:     security.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	// #nosec G124 -- Expiring empty CSRF cookie; Secure is true in production.
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// clearOAuthTxCookie immediately expires the single-use OAuth transaction cookie.
func clearOAuthTxCookie(w http.ResponseWriter, env config.Env) {
	// #nosec G124 -- Expiring empty OAuth tx cookie; Secure is true in production.
	http.SetCookie(w, &http.Cookie{
		Name:     OAuthTxCookieName,
		Value:    "",
		Path:     "/api/auth/google",
		HttpOnly: true,
		Secure:   env == config.EnvProduction,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// setNoStoreHeaders prevents browsers and intermediaries from caching sensitive
// authentication, CSRF, or profile payloads.
func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// redirectLoginError redirects the browser to /login with a safe allowlisted
// error code.
func redirectLoginError(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?error="+url.QueryEscape(code), http.StatusFound)
}

// writeJSON serializes v as UTF-8 JSON with the given HTTP status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
