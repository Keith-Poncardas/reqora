package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/config"
	"reqora/backend/internal/security"
)

const (
	// CSRFCookieName is the companion non-HttpOnly cookie holding the raw
	// session-bound CSRF token whose SHA-256 digest is verified against
	// sessions.csrf_secret_hash in PostgreSQL.
	CSRFCookieName = "reqora_csrf"
)

// IssuedSession carries the newly authenticated user, created session metadata,
// and plaintext tokens to be placed into browser cookies (never persisted in DB).
type IssuedSession struct {
	User            User
	Session         Session
	RawSessionToken string
	RawCSRFToken    string
}

// ServiceDeps bundles all collaborators and policy settings for Service.
type ServiceDeps struct {
	Env              config.Env
	AuthConfig       config.AuthConfig
	TrustedProxyHops int
	Repo             Repository
	Provider         OAuthProvider
	TxCipher         *TxCookieCipher
	Audit            *audit.Service
	Logger           *slog.Logger
	Now              func() time.Time
}

// Service coordinates Google OAuth 2.0 flows, OWNER_EMAIL bootstrapping,
// SHA-256 hashed session issuance/lookup/revocation, user settings updates,
// and append-only audit logging.
type Service struct {
	env              config.Env
	cfg              config.AuthConfig
	trustedProxyHops int
	repo             Repository
	provider         OAuthProvider
	txCipher         *TxCookieCipher
	audit            *audit.Service
	logger           *slog.Logger
	now              func() time.Time

	// OnSessionRevoked is an optional hook invoked immediately after a session
	// is revoked (e.g., POST /api/auth/logout) so P4-S1's WebSocket hub can
	// terminate all live sockets bound to that session immediately.
	OnSessionRevoked func(ctx context.Context, sessionID, userID uuid.UUID)
}

// NewService constructs an authenticated session & OAuth Service.
func NewService(deps ServiceDeps) (*Service, error) {
	if deps.Repo == nil {
		return nil, errors.New("auth service requires a non-nil Repository")
	}
	if deps.TxCipher == nil {
		cipher, err := NewTxCookieCipher(deps.AuthConfig.OAuthStateSecret)
		if err != nil {
			return nil, fmt.Errorf("init oauth tx cookie cipher: %w", err)
		}
		deps.TxCipher = cipher
	}
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Service{
		env:              deps.Env,
		cfg:              deps.AuthConfig,
		trustedProxyHops: deps.TrustedProxyHops,
		repo:             deps.Repo,
		provider:         deps.Provider,
		txCipher:         deps.TxCipher,
		audit:            deps.Audit,
		logger:           deps.Logger,
		now:              nowFn,
	}, nil
}

// BeginGoogleLogin generates fresh 256-bit state, nonce, and PKCE S256
// parameters, seals them inside an AES-256-GCM transaction cookie value, and
// returns Google's authorization redirect URL.
func (s *Service) BeginGoogleLogin(nextPath string) (authURL string, sealedTx string, err error) {
	if s.provider == nil || !s.provider.IsConfigured() {
		return "", "", ErrOAuthNotConfigured
	}

	state, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return "", "", fmt.Errorf("generate oauth state: %w", err)
	}
	nonce, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return "", "", fmt.Errorf("generate oauth nonce: %w", err)
	}
	codeVerifier, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return "", "", fmt.Errorf("generate pkce verifier: %w", err)
	}

	safeNext := SanitizeNextPath(nextPath)
	tx := OAuthTransaction{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		Next:         safeNext,
		ExpiresAt:    s.now().UTC().Add(OAuthTxTTL).Unix(),
	}

	sealedTx, err = s.txCipher.Seal(tx)
	if err != nil {
		return "", "", fmt.Errorf("seal oauth transaction: %w", err)
	}

	challenge := ComputePKCEChallenge(codeVerifier)
	authURL, err = s.provider.AuthCodeURL(state, nonce, challenge)
	if err != nil {
		return "", "", err
	}

	return authURL, sealedTx, nil
}

// CompleteGoogleLogin verifies the sealed transaction cookie and OAuth state,
// exchanges the authorization code with PKCE, verifies the OIDC ID token,
// upserts the user with OWNER_EMAIL bootstrap, creates a hashed session, and
// records an auth.login_success (or auth.login_failure) audit entry.
func (s *Service) CompleteGoogleLogin(ctx context.Context, r *http.Request, sealedTx, code, returnedState string) (IssuedSession, string, error) {
	if s.provider == nil || !s.provider.IsConfigured() {
		return IssuedSession{}, "/", ErrOAuthNotConfigured
	}

	now := s.now().UTC()
	tx, err := s.txCipher.Open(sealedTx, now)
	if err != nil {
		s.recordLoginFailure(ctx, r, "google", "invalid_or_expired_tx")
		return IssuedSession{}, "/", ErrInvalidOAuthTx
	}

	if returnedState == "" || subtle.ConstantTimeCompare([]byte(returnedState), []byte(tx.State)) != 1 {
		s.recordLoginFailure(ctx, r, "google", "state_mismatch")
		return IssuedSession{}, "/", ErrInvalidOAuthTx
	}

	if strings.TrimSpace(code) == "" {
		s.recordLoginFailure(ctx, r, "google", "missing_code")
		return IssuedSession{}, "/", ErrInvalidOIDCToken
	}

	identity, err := s.provider.ExchangeAndVerify(ctx, code, tx.CodeVerifier, tx.Nonce)
	if err != nil {
		reason := "oidc_verification_failed"
		switch {
		case errors.Is(err, ErrOIDCExchangeFailed):
			reason = "token_exchange_failed"
		case errors.Is(err, ErrEmailNotVerified):
			reason = "email_not_verified"
		}
		s.recordLoginFailure(ctx, r, "google", reason)
		return IssuedSession{}, "/", err
	}

	issued, err := s.completeIdentityLogin(ctx, r, identity, "google")
	if err != nil {
		return IssuedSession{}, "/", err
	}
	return issued, tx.Next, nil
}

// CompleteTestStubLogin authenticates a synthetic Google identity through the
// exact same OWNER_EMAIL bootstrap, hashed session, and audit-logging pipeline.
// It refuses to run in production or when ENABLE_TEST_OAUTH_STUB is disabled.
func (s *Service) CompleteTestStubLogin(ctx context.Context, r *http.Request, identity GoogleIdentity) (IssuedSession, error) {
	if !s.TestStubEnabled() {
		return IssuedSession{}, ErrOAuthNotConfigured
	}
	return s.completeIdentityLogin(ctx, r, identity, "test_stub")
}

// TestStubEnabled reports whether the strictly non-production CI OAuth stub is
// compiled in and explicitly enabled with a valid shared secret outside
// production.
func (s *Service) TestStubEnabled() bool {
	return testStubBuildAllowed &&
		s.env != config.EnvProduction &&
		s.cfg.EnableTestOAuthStub &&
		len(s.cfg.TestOAuthStubSecret) >= 16
}

// VerifyTestStubSecret performs a constant-time check of the X-Test-Auth-Secret
// header against TEST_OAUTH_STUB_SECRET.
func (s *Service) VerifyTestStubSecret(presented string) bool {
	if !s.TestStubEnabled() || presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(s.cfg.TestOAuthStubSecret)) == 1
}

// AuthenticateSession resolves a raw reqora_session cookie token by SHA-256
// lookup, enforcing absolute expiry, idle timeout, and revocation, and
// lazily refreshes last_seen_at at most once per SessionLastSeenUpdateInterval.
func (s *Service) AuthenticateSession(ctx context.Context, rawSessionToken string) (AuthenticatedSession, error) {
	trimmed := strings.TrimSpace(rawSessionToken)
	if trimmed == "" {
		return AuthenticatedSession{}, ErrSessionNotFound
	}

	now := s.now().UTC()
	tokenHash := security.HashToken(trimmed)

	authSess, err := s.repo.GetActiveSessionByTokenHash(ctx, tokenHash, now, s.cfg.SessionIdleTTL)
	if err != nil {
		return AuthenticatedSession{}, err
	}

	if now.Sub(authSess.Session.LastSeenAt) >= s.cfg.SessionLastSeenUpdateInterval {
		if touchErr := s.repo.TouchSessionLastSeen(ctx, authSess.Session.ID, now); touchErr != nil && s.logger != nil {
			s.logger.Warn("failed to update session last_seen_at", "error", touchErr.Error())
		} else {
			authSess.Session.LastSeenAt = now
		}
	}

	return authSess, nil
}

// EnsureCSRFToken validates the presented reqora_csrf cookie value against the
// active session's SHA-256 csrf_secret_hash. If missing or mismatched while
// the HttpOnly session cookie is valid, it rotates a fresh 256-bit CSRF token,
// persists its SHA-256 hash, and signals rotated=true so the handler updates
// the companion reqora_csrf cookie.
func (s *Service) EnsureCSRFToken(ctx context.Context, sess Session, cookieCSRF string) (rawToken string, rotated bool, err error) {
	presented := strings.TrimSpace(cookieCSRF)
	if presented != "" && security.VerifyTokenHash(presented, sess.CSRFSecretHash) {
		return presented, false, nil
	}

	fresh, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return "", false, fmt.Errorf("generate fresh csrf token: %w", err)
	}
	if err := s.repo.UpdateSessionCSRFHash(ctx, sess.ID, security.HashToken(fresh)); err != nil {
		return "", false, err
	}
	return fresh, true, nil
}

// Logout revokes the active session in PostgreSQL, notifies any registered
// OnSessionRevoked listener (such as the real-time WebSocket hub), and records
// auth.logout in audit_logs.
func (s *Service) Logout(ctx context.Context, r *http.Request, authSess AuthenticatedSession) error {
	now := s.now().UTC()
	if err := s.repo.RevokeSession(ctx, authSess.Session.ID, now); err != nil {
		return err
	}

	if s.OnSessionRevoked != nil {
		s.OnSessionRevoked(ctx, authSess.Session.ID, authSess.User.ID)
	}

	if s.audit != nil {
		actorID := authSess.User.ID
		targetID := authSess.Session.ID
		ev := security.AuditEventFromRequest(r, s.trustedProxyHops, audit.EventAuthLogout, map[string]any{
			"global_role": string(authSess.User.GlobalRole),
		})
		ev.ActorID = &actorID
		ev.TargetType = "session"
		ev.TargetID = &targetID
		s.audit.RecordBestEffort(ctx, ev)
	}
	return nil
}

// UpdateEmailNotifications updates the authenticated user's email notification
// mute preference.
func (s *Service) UpdateEmailNotifications(ctx context.Context, userID uuid.UUID, enabled bool) (User, error) {
	return s.repo.UpdateEmailNotifications(ctx, userID, enabled, s.now().UTC())
}

// UpdateOnboarding validates and persists guided onboarding progress or
// completion strictly for client accounts (global_role == 'client').
func (s *Service) UpdateOnboarding(ctx context.Context, user User, params UpdateOnboardingParams) (User, error) {
	if user.GlobalRole != RoleClient {
		return User{}, ErrOnboardingForbidden
	}

	tourVersion := params.TourVersion
	if tourVersion == 0 {
		tourVersion = DefaultOnboardingTourVersion
	}
	if tourVersion < 1 {
		return User{}, ErrInvalidOnboardingUpdate
	}

	switch params.Status {
	case OnboardingInProgress:
		if params.CurrentStep == nil {
			return User{}, ErrInvalidOnboardingUpdate
		}
		step := strings.TrimSpace(*params.CurrentStep)
		if !ValidateOnboardingStepID(step) {
			return User{}, ErrInvalidOnboardingUpdate
		}
		return s.repo.UpdateOnboarding(ctx, user.ID, UpdateOnboardingParams{
			Status:      OnboardingInProgress,
			CurrentStep: &step,
			TourVersion: tourVersion,
		}, s.now().UTC())
	case OnboardingCompleted:
		return s.repo.UpdateOnboarding(ctx, user.ID, UpdateOnboardingParams{
			Status:      OnboardingCompleted,
			CurrentStep: nil,
			TourVersion: tourVersion,
		}, s.now().UTC())
	default:
		return User{}, ErrInvalidOnboardingUpdate
	}
}

// RecordLoginFailure records a sanitized auth.login_failure audit event.
func (s *Service) RecordLoginFailure(ctx context.Context, r *http.Request, provider, reason string) {
	s.recordLoginFailure(ctx, r, provider, reason)
}

// completeIdentityLogin runs user upsert, hashed session creation, and audit
// logging shared between live Google OAuth and the non-prod CI test stub.
func (s *Service) completeIdentityLogin(ctx context.Context, r *http.Request, identity GoogleIdentity, provider string) (IssuedSession, error) {
	now := s.now().UTC()
	upsertRes, err := s.repo.UpsertGoogleUser(ctx, identity, s.cfg.OwnerEmail, now)
	if err != nil {
		if errors.Is(err, ErrEmailConflict) {
			s.recordLoginFailure(ctx, r, provider, "email_conflict")
		} else if errors.Is(err, ErrInvalidIdentity) {
			s.recordLoginFailure(ctx, r, provider, "invalid_identity")
		}
		return IssuedSession{}, err
	}

	rawSessionToken, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return IssuedSession{}, fmt.Errorf("generate session token: %w", err)
	}
	rawCSRFToken, err := security.GenerateOpaqueToken(security.DefaultTokenBytes)
	if err != nil {
		return IssuedSession{}, fmt.Errorf("generate csrf token: %w", err)
	}

	var ipPtr *netip.Addr
	if addr, ok := security.ClientIP(r, s.trustedProxyHops); ok {
		ipPtr = &addr
	}
	ua := ""
	if r != nil {
		ua = r.UserAgent()
	}

	sess, err := s.repo.CreateSession(ctx, CreateSessionParams{
		UserID:         upsertRes.User.ID,
		TokenHash:      security.HashToken(rawSessionToken),
		CSRFSecretHash: security.HashToken(rawCSRFToken),
		IPAddress:      ipPtr,
		UserAgent:      ua,
		Now:            now,
		ExpiresAt:      now.Add(s.cfg.SessionAbsoluteTTL),
	})
	if err != nil {
		return IssuedSession{}, err
	}

	if s.audit != nil {
		actorID := upsertRes.User.ID
		sessionID := sess.ID

		if upsertRes.PromotedToOwner {
			roleEv := security.AuditEventFromRequest(r, s.trustedProxyHops, audit.EventRoleChanged, map[string]any{
				"new_role": string(RoleOwner),
				"reason":   "owner_email_bootstrap",
			})
			roleEv.ActorID = &actorID
			roleEv.TargetType = "user"
			roleEv.TargetID = &actorID
			s.audit.RecordBestEffort(ctx, roleEv)
		}

		loginEv := security.AuditEventFromRequest(r, s.trustedProxyHops, audit.EventAuthLoginSuccess, map[string]any{
			"provider":    provider,
			"new_user":    upsertRes.IsNew,
			"global_role": string(upsertRes.User.GlobalRole),
		})
		loginEv.ActorID = &actorID
		loginEv.TargetType = "session"
		loginEv.TargetID = &sessionID
		s.audit.RecordBestEffort(ctx, loginEv)
	}

	return IssuedSession{
		User:            upsertRes.User,
		Session:         sess,
		RawSessionToken: rawSessionToken,
		RawCSRFToken:    rawCSRFToken,
	}, nil
}

// recordLoginFailure writes a sanitized auth.login_failure audit row without
// ever recording tokens, codes, or OAuth secrets.
func (s *Service) recordLoginFailure(ctx context.Context, r *http.Request, provider, reason string) {
	if s.audit == nil {
		return
	}
	ev := security.AuditEventFromRequest(r, s.trustedProxyHops, audit.EventAuthLoginFailure, map[string]any{
		"provider": provider,
		"reason":   reason,
	})
	s.audit.RecordBestEffort(ctx, ev)
}
