package auth_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/auth"
	"reqora/backend/internal/config"
	"reqora/backend/internal/httpserver"
	"reqora/backend/internal/id"
	"reqora/backend/internal/security"
)

type memAuditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (m *memAuditRecorder) Record(_ context.Context, ev audit.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev)
	return nil
}

func (m *memAuditRecorder) snapshot() []audit.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]audit.Event, len(m.events))
	copy(out, m.events)
	return out
}

type memAuthRepo struct {
	mu       sync.Mutex
	users    map[uuid.UUID]auth.User
	sessions map[uuid.UUID]auth.Session
}

func newMemAuthRepo() *memAuthRepo {
	return &memAuthRepo{
		users:    make(map[uuid.UUID]auth.User),
		sessions: make(map[uuid.UUID]auth.Session),
	}
}

func (r *memAuthRepo) UpsertGoogleUser(_ context.Context, identity auth.GoogleIdentity, ownerEmail string, now time.Time) (auth.UpsertUserResult, error) {
	norm, err := auth.NormalizeGoogleIdentity(identity)
	if err != nil {
		return auth.UpsertUserResult{}, err
	}
	normOwner := strings.ToLower(strings.TrimSpace(ownerEmail))
	ts := now.UTC()

	r.mu.Lock()
	defer r.mu.Unlock()

	var existing *auth.User
	for _, u := range r.users {
		if u.GoogleSub == norm.GoogleSub {
			copyU := u
			existing = &copyU
			break
		}
	}

	// Enforce unique email across distinct google_sub accounts.
	for _, u := range r.users {
		if u.Email == norm.Email && (existing == nil || u.ID != existing.ID) {
			return auth.UpsertUserResult{}, auth.ErrEmailConflict
		}
	}

	if existing != nil {
		promoted := false
		if normOwner != "" && existing.GlobalRole != auth.RoleOwner && norm.Email == normOwner {
			ownerExists := false
			for _, u := range r.users {
				if u.GlobalRole == auth.RoleOwner {
					ownerExists = true
					break
				}
			}
			if !ownerExists {
				existing.GlobalRole = auth.RoleOwner
				promoted = true
			}
		}
		existing.Email = norm.Email
		existing.FullName = norm.FullName
		existing.AvatarURL = norm.AvatarURL
		existing.LastLoginAt = &ts
		existing.UpdatedAt = ts
		r.users[existing.ID] = *existing
		return auth.UpsertUserResult{User: *existing, IsNew: false, PromotedToOwner: promoted}, nil
	}

	role := auth.RoleClient
	if normOwner != "" && norm.Email == normOwner {
		role = auth.RoleOwner
	}
	uid, _ := id.NewV7()
	created := auth.User{
		ID:                        uid,
		GoogleSub:                 norm.GoogleSub,
		Email:                     norm.Email,
		FullName:                  norm.FullName,
		AvatarURL:                 norm.AvatarURL,
		GlobalRole:                role,
		EmailNotificationsEnabled: true,
		Onboarding: auth.UserOnboarding{
			Status:      auth.OnboardingNotStarted,
			TourVersion: auth.DefaultOnboardingTourVersion,
		},
		LastLoginAt: &ts,
		CreatedAt:   ts,
		UpdatedAt:   ts,
	}
	r.users[uid] = created
	return auth.UpsertUserResult{User: created, IsNew: true}, nil
}

func (r *memAuthRepo) CreateSession(_ context.Context, params auth.CreateSessionParams) (auth.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	sid, _ := id.NewV7()
	sess := auth.Session{
		ID:             sid,
		UserID:         params.UserID,
		TokenHash:      params.TokenHash,
		CSRFSecretHash: params.CSRFSecretHash,
		IPAddress:      params.IPAddress,
		UserAgent:      audit.TruncateUserAgent(params.UserAgent),
		LastSeenAt:     params.Now.UTC(),
		ExpiresAt:      params.ExpiresAt.UTC(),
		CreatedAt:      params.Now.UTC(),
	}
	r.sessions[sid] = sess
	return sess, nil
}

func (r *memAuthRepo) GetActiveSessionByTokenHash(_ context.Context, tokenHash string, now time.Time, idleTTL time.Duration) (auth.AuthenticatedSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ts := now.UTC()
	cutoff := ts.Add(-idleTTL)
	for _, s := range r.sessions {
		if s.TokenHash == tokenHash && s.RevokedAt == nil && s.ExpiresAt.After(ts) && !s.LastSeenAt.Before(cutoff) {
			u, ok := r.users[s.UserID]
			if !ok {
				return auth.AuthenticatedSession{}, auth.ErrSessionNotFound
			}
			return auth.AuthenticatedSession{Session: s, User: u}, nil
		}
	}
	return auth.AuthenticatedSession{}, auth.ErrSessionNotFound
}

func (r *memAuthRepo) TouchSessionLastSeen(_ context.Context, sessionID uuid.UUID, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[sessionID]; ok && s.RevokedAt == nil {
		s.LastSeenAt = now.UTC()
		r.sessions[sessionID] = s
	}
	return nil
}

func (r *memAuthRepo) UpdateSessionCSRFHash(_ context.Context, sessionID uuid.UUID, csrfSecretHash string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[sessionID]
	if !ok || s.RevokedAt != nil {
		return auth.ErrSessionNotFound
	}
	s.CSRFSecretHash = csrfSecretHash
	r.sessions[sessionID] = s
	return nil
}

func (r *memAuthRepo) RevokeSession(_ context.Context, sessionID uuid.UUID, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.sessions[sessionID]; ok && s.RevokedAt == nil {
		ts := now.UTC()
		s.RevokedAt = &ts
		r.sessions[sessionID] = s
	}
	return nil
}

func (r *memAuthRepo) RevokeAllUserSessions(_ context.Context, userID uuid.UUID, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ts := now.UTC()
	for sid, s := range r.sessions {
		if s.UserID == userID && s.RevokedAt == nil {
			s.RevokedAt = &ts
			r.sessions[sid] = s
		}
	}
	return nil
}

func (r *memAuthRepo) UpdateEmailNotifications(_ context.Context, userID uuid.UUID, enabled bool, now time.Time) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	u.EmailNotificationsEnabled = enabled
	u.UpdatedAt = now.UTC()
	r.users[userID] = u
	return u, nil
}

func (r *memAuthRepo) UpdateOnboarding(_ context.Context, userID uuid.UUID, params auth.UpdateOnboardingParams, now time.Time) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[userID]
	if !ok {
		return auth.User{}, auth.ErrUserNotFound
	}
	ts := now.UTC()
	if u.Onboarding.Status == auth.OnboardingCompleted &&
		u.Onboarding.TourVersion >= params.TourVersion &&
		params.Status == auth.OnboardingInProgress {
		return u, nil
	}
	u.Onboarding.Status = params.Status
	if params.TourVersion > u.Onboarding.TourVersion {
		u.Onboarding.TourVersion = params.TourVersion
	}
	if params.Status == auth.OnboardingCompleted {
		u.Onboarding.CurrentStep = nil
		if u.Onboarding.CompletedAt == nil {
			u.Onboarding.CompletedAt = &ts
		}
	} else {
		var stepCopy *string
		if params.CurrentStep != nil {
			s := *params.CurrentStep
			stepCopy = &s
		}
		u.Onboarding.CurrentStep = stepCopy
		u.Onboarding.CompletedAt = nil
	}
	u.UpdatedAt = ts
	r.users[userID] = u
	return u, nil
}

type noopHealthChecker struct{}

func (noopHealthChecker) Check(context.Context) error { return nil }

func makeTestIDToken(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "test-kid-1", "typ": "JWT"})
	p, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("sign id token: %v", err)
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestGoogleOAuthEndToEnd_SessionCSRFAndSettings(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	currentTime := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return currentTime }

	var capturedNonce string
	var capturedChallenge string
	clientID := "reqora-google-client"
	clientSecret := "reqora-google-secret"
	redirectURL := "https://reqora.example.com/api/auth/google/callback"

	mockGoogle := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			eBytes := big.NewInt(int64(rsaKey.PublicKey.E)).Bytes()
			doc := map[string]any{
				"keys": []map[string]any{{
					"kty": "RSA",
					"kid": "test-kid-1",
					"use": "sig",
					"alg": "RS256",
					"n":   base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(doc)
		case "/token":
			_ = r.ParseForm()
			verifier := r.Form.Get("code_verifier")
			if auth.ComputePKCEChallenge(verifier) != capturedChallenge {
				http.Error(w, "pkce mismatch", http.StatusBadRequest)
				return
			}
			tok := makeTestIDToken(t, rsaKey, map[string]any{
				"iss":            "https://accounts.google.com",
				"sub":            "sub-owner-1",
				"aud":            clientID,
				"exp":            currentTime.Add(15 * time.Minute).Unix(),
				"iat":            currentTime.Unix(),
				"nonce":          capturedNonce,
				"email":          "Owner@Reqora.Example.com",
				"email_verified": true,
				"name":           "Keith Owner",
				"picture":        "https://lh3.googleusercontent.com/a/owner",
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": tok})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGoogle.Close()

	repo := newMemAuthRepo()
	auditRec := &memAuditRecorder{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(auditRec, log)

	authCfg := config.AuthConfig{
		GoogleClientID:                clientID,
		GoogleClientSecret:            clientSecret,
		GoogleRedirectURL:             redirectURL,
		GoogleAuthURL:                 mockGoogle.URL + "/auth",
		GoogleTokenURL:                mockGoogle.URL + "/token",
		GoogleJWKSURL:                 mockGoogle.URL + "/jwks",
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    "owner@reqora.example.com",
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                2 * time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		RateLimitAuthIPPerMin:         60,
		RateLimitAuthIPBurst:          30,
	}

	oidcClient := auth.NewGoogleOIDCClient(auth.GoogleOIDCConfig{
		ClientID:     authCfg.GoogleClientID,
		ClientSecret: authCfg.GoogleClientSecret,
		RedirectURL:  authCfg.GoogleRedirectURL,
		AuthURL:      authCfg.GoogleAuthURL,
		TokenURL:     authCfg.GoogleTokenURL,
		JWKSURL:      authCfg.GoogleJWKSURL,
		HTTPClient:   mockGoogle.Client(),
		Now:          nowFn,
	})

	svc, err := auth.NewService(auth.ServiceDeps{
		Env:              config.EnvProduction,
		AuthConfig:       authCfg,
		TrustedProxyHops: 0,
		Repo:             repo,
		Provider:         oidcClient,
		Audit:            auditSvc,
		Logger:           log,
		Now:              nowFn,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	handler := auth.NewHandler(auth.HandlerDeps{
		Env:              config.EnvProduction,
		AuthConfig:       authCfg,
		TrustedProxyHops: 0,
		Service:          svc,
		Audit:            auditSvc,
		Logger:           log,
	})

	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 1000})
	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvProduction,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"https://reqora.example.com"},
			TrustedProxyHops:    0,
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    100,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  100,
			RateLimitMaxBuckets: 1000,
		},
		HealthChecker:     noopHealthChecker{},
		HealthTimeout:     time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(svc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			handler.RegisterRoutes(mux, limiter)
		},
	})

	// 1. Start Google OAuth with a malicious open-redirect attempt -> sanitized to "/".
	startReq := httptest.NewRequest(http.MethodGet, "/api/auth/google/start?next=https://evil.example.com", nil)
	startRec := httptest.NewRecorder()
	app.ServeHTTP(startRec, startReq)

	if startRec.Code != http.StatusFound {
		t.Fatalf("expected 302 from /start, got %d", startRec.Code)
	}
	txCookie := findCookie(startRec.Result().Cookies(), auth.OAuthTxCookieName)
	if txCookie == nil || !txCookie.HttpOnly || !txCookie.Secure || txCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected hardened HttpOnly+Secure+SameSite=Lax tx cookie, got %+v", txCookie)
	}

	locURL, err := url.Parse(startRec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect url: %v", err)
	}
	state := locURL.Query().Get("state")
	capturedNonce = locURL.Query().Get("nonce")
	capturedChallenge = locURL.Query().Get("code_challenge")
	if state == "" || capturedNonce == "" || capturedChallenge == "" {
		t.Fatalf("missing OAuth params on redirect: %s", locURL.String())
	}

	// 2. Callback with tampered state must fail and record auth.login_failure.
	badStateReq := httptest.NewRequest(http.MethodGet, "/api/auth/google/callback?code=c1&state=wrong-state", nil)
	badStateReq.AddCookie(txCookie)
	badStateRec := httptest.NewRecorder()
	app.ServeHTTP(badStateRec, badStateReq)
	if badStateRec.Code != http.StatusFound || badStateRec.Header().Get("Location") != "/login?error=oauth_failed" {
		t.Fatalf("expected redirect to /login?error=oauth_failed, got %d %q", badStateRec.Code, badStateRec.Header().Get("Location"))
	}

	// 3. Valid callback completes login, bootstraps OWNER_EMAIL as owner, sets hardened cookies, redirects to "/".
	cbReq := httptest.NewRequest(http.MethodGet, "/api/auth/google/callback?code=valid-code&state="+url.QueryEscape(state), nil)
	cbReq.AddCookie(txCookie)
	cbRec := httptest.NewRecorder()
	app.ServeHTTP(cbRec, cbReq)

	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/" {
		t.Fatalf("expected redirect to /, got %d %q", cbRec.Code, cbRec.Header().Get("Location"))
	}

	sessCookie := findCookie(cbRec.Result().Cookies(), security.SessionCookieName)
	csrfCookie := findCookie(cbRec.Result().Cookies(), auth.CSRFCookieName)
	if sessCookie == nil || !sessCookie.HttpOnly || !sessCookie.Secure || sessCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected hardened prod session cookie, got %+v", sessCookie)
	}
	if csrfCookie == nil || csrfCookie.HttpOnly || !csrfCookie.Secure {
		t.Fatalf("expected companion non-HttpOnly secure CSRF cookie, got %+v", csrfCookie)
	}

	// Verify only SHA-256 hashes (never raw tokens) exist in repository.
	for _, s := range repo.sessions {
		if s.TokenHash == sessCookie.Value || s.CSRFSecretHash == csrfCookie.Value {
			t.Fatal("raw token was stored instead of SHA-256 hash")
		}
		if s.TokenHash != security.HashToken(sessCookie.Value) || s.CSRFSecretHash != security.HashToken(csrfCookie.Value) {
			t.Fatal("stored hashes do not match SHA-256 digests of cookies")
		}
	}

	// 4. GET /api/auth/me returns sanitized Owner profile (no google_sub) + CSRF token + no-store.
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.AddCookie(sessCookie)
	meReq.AddCookie(csrfCookie)
	meRec := httptest.NewRecorder()
	app.ServeHTTP(meRec, meReq)

	if meRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/auth/me, got %d: %s", meRec.Code, meRec.Body.String())
	}
	if meRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", meRec.Header().Get("Cache-Control"))
	}
	if strings.Contains(meRec.Body.String(), "sub-owner-1") {
		t.Fatal("/api/auth/me must not expose google_sub")
	}
	var mePayload struct {
		User      auth.UserDTO `json:"user"`
		CSRFToken string       `json:"csrf_token"`
	}
	if err := json.Unmarshal(meRec.Body.Bytes(), &mePayload); err != nil {
		t.Fatalf("decode /api/auth/me: %v", err)
	}
	if mePayload.User.GlobalRole != auth.RoleOwner || !mePayload.User.EmailNotificationsEnabled || mePayload.CSRFToken != csrfCookie.Value {
		t.Fatalf("unexpected /api/auth/me payload: %+v", mePayload)
	}

	// 5. PATCH /api/users/me/settings without CSRF token is rejected with 403.
	noCSRFReq := httptest.NewRequest(http.MethodPatch, "/api/users/me/settings", bytes.NewBufferString(`{"email_notifications_enabled":false}`))
	noCSRFReq.Header.Set("Origin", "https://reqora.example.com")
	noCSRFReq.Header.Set("Content-Type", "application/json")
	noCSRFReq.AddCookie(sessCookie)
	noCSRFRec := httptest.NewRecorder()
	app.ServeHTTP(noCSRFRec, noCSRFReq)
	if noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without X-CSRF-Token, got %d", noCSRFRec.Code)
	}

	// 6. PATCH /api/users/me/settings rejects unknown fields (full_name/global_role).
	unknownReq := httptest.NewRequest(http.MethodPatch, "/api/users/me/settings", bytes.NewBufferString(`{"email_notifications_enabled":false,"full_name":"Hacker"}`))
	unknownReq.Header.Set("Origin", "https://reqora.example.com")
	unknownReq.Header.Set("Content-Type", "application/json")
	unknownReq.Header.Set(security.CSRFHeaderName, mePayload.CSRFToken)
	unknownReq.AddCookie(sessCookie)
	unknownRec := httptest.NewRecorder()
	app.ServeHTTP(unknownRec, unknownReq)
	if unknownRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on unknown field, got %d", unknownRec.Code)
	}

	// 7. Valid PATCH /api/users/me/settings toggles email_notifications_enabled=false.
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/users/me/settings", bytes.NewBufferString(`{"email_notifications_enabled":false}`))
	patchReq.Header.Set("Origin", "https://reqora.example.com")
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set(security.CSRFHeaderName, mePayload.CSRFToken)
	patchReq.AddCookie(sessCookie)
	patchRec := httptest.NewRecorder()
	app.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from PATCH settings, got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	if !strings.Contains(patchRec.Body.String(), `"email_notifications_enabled":false`) {
		t.Fatalf("expected email_notifications_enabled:false, got %s", patchRec.Body.String())
	}

	// 8. POST /api/auth/test/login must return 404 in production.
	stubReq := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", bytes.NewBufferString(`{"google_sub":"x","email":"a@b.c","full_name":"X"}`))
	stubReq.Header.Set("Origin", "https://reqora.example.com")
	stubReq.Header.Set("Content-Type", "application/json")
	stubRec := httptest.NewRecorder()
	app.ServeHTTP(stubRec, stubReq)
	if stubRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for test stub in production, got %d", stubRec.Code)
	}

	// 9. POST /api/auth/logout revokes session, invokes OnSessionRevoked, and clears cookies; subsequent /api/auth/me returns 401.
	var revokedSessID, revokedUserID uuid.UUID
	svc.OnSessionRevoked = func(_ context.Context, sessionID, userID uuid.UUID) {
		revokedSessID = sessionID
		revokedUserID = userID
	}

	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Origin", "https://reqora.example.com")
	logoutReq.Header.Set(security.CSRFHeaderName, mePayload.CSRFToken)
	logoutReq.AddCookie(sessCookie)
	logoutRec := httptest.NewRecorder()
	app.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 from logout, got %d: %s", logoutRec.Code, logoutRec.Body.String())
	}
	if revokedSessID == uuid.Nil || revokedUserID.String() != mePayload.User.ID {
		t.Fatalf("expected OnSessionRevoked to fire for user %s, got session=%s user=%s", mePayload.User.ID, revokedSessID, revokedUserID)
	}

	afterLogoutReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	afterLogoutReq.AddCookie(sessCookie)
	afterLogoutRec := httptest.NewRecorder()
	app.ServeHTTP(afterLogoutRec, afterLogoutReq)
	if afterLogoutRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", afterLogoutRec.Code)
	}

	// Verify audit trail captured failure, success, and logout.
	events := auditRec.snapshot()
	seen := map[audit.EventType]bool{}
	for _, ev := range events {
		seen[ev.EventType] = true
	}
	for _, want := range []audit.EventType{audit.EventAuthLoginFailure, audit.EventAuthLoginSuccess, audit.EventAuthLogout} {
		if !seen[want] {
			t.Fatalf("expected audit event %q to be recorded, saw %+v", want, seen)
		}
	}
}

func TestNonProdOAuthTestStub_TripleGateAndBootstrap(t *testing.T) {
	repo := newMemAuthRepo()
	auditRec := &memAuditRecorder{}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auditSvc := audit.NewService(auditRec, log)

	authCfg := config.AuthConfig{
		OAuthStateSecret:              "0123456789abcdef0123456789abcdef",
		OwnerEmail:                    "owner@test.local",
		SessionAbsoluteTTL:            24 * time.Hour,
		SessionIdleTTL:                1 * time.Hour,
		SessionLastSeenUpdateInterval: 5 * time.Minute,
		RateLimitAuthIPPerMin:         60,
		RateLimitAuthIPBurst:          30,
		EnableTestOAuthStub:           true,
		TestOAuthStubSecret:           "ci-only-stub-secret-2026",
	}

	svc, err := auth.NewService(auth.ServiceDeps{
		Env:        config.EnvTest,
		AuthConfig: authCfg,
		Repo:       repo,
		Audit:      auditSvc,
		Logger:     log,
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	handler := auth.NewHandler(auth.HandlerDeps{
		Env:        config.EnvTest,
		AuthConfig: authCfg,
		Service:    svc,
		Audit:      auditSvc,
		Logger:     log,
	})

	limiter := security.NewRateLimiter(security.RateLimiterConfig{MaxEntries: 100})
	app := httpserver.NewAppHandler(httpserver.AppDeps{
		Env: config.EnvTest,
		Security: config.SecurityConfig{
			AllowedOrigins:      []string{"http://localhost:5173"},
			MaxBodyBytes:        65536,
			RateLimitIPPerMin:   600,
			RateLimitIPBurst:    100,
			RateLimitUserPerMin: 600,
			RateLimitUserBurst:  100,
			RateLimitMaxBuckets: 1000,
		},
		HealthChecker:     noopHealthChecker{},
		HealthTimeout:     time.Second,
		Audit:             auditSvc,
		Logger:            log,
		RateLimiter:       limiter,
		SessionMiddleware: auth.SessionMiddleware(svc, log),
		ExtraRoutes: func(mux *http.ServeMux) {
			handler.RegisterRoutes(mux, limiter)
		},
	})

	// When compiled with -tags production, the test stub MUST be compiled out
	// completely and return 404 even with APP_ENV=test and a valid secret.
	if !svc.TestStubEnabled() {
		prodReq := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", bytes.NewBufferString(`{"google_sub":"sub-client-1","email":"client@test.local","full_name":"Client One"}`))
		prodReq.Header.Set("Origin", "http://localhost:5173")
		prodReq.Header.Set("Content-Type", "application/json")
		prodReq.Header.Set(auth.TestStubSecretHeader, "ci-only-stub-secret-2026")
		prodRec := httptest.NewRecorder()
		app.ServeHTTP(prodRec, prodReq)
		if prodRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 when test stub is compiled out (-tags production), got %d", prodRec.Code)
		}
		return
	}

	// Wrong secret must return 403.
	badReq := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", bytes.NewBufferString(`{"google_sub":"sub-1","email":"client@test.local","full_name":"Client One"}`))
	badReq.Header.Set("Origin", "http://localhost:5173")
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set(auth.TestStubSecretHeader, "wrong-secret")
	badRec := httptest.NewRecorder()
	app.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong stub secret, got %d", badRec.Code)
	}

	// Valid secret creates client user + session.
	okReq := httptest.NewRequest(http.MethodPost, "/api/auth/test/login", bytes.NewBufferString(`{"google_sub":"sub-client-1","email":"client@test.local","full_name":"Client One"}`))
	okReq.Header.Set("Origin", "http://localhost:5173")
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set(auth.TestStubSecretHeader, "ci-only-stub-secret-2026")
	okRec := httptest.NewRecorder()
	app.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from test stub login, got %d: %s", okRec.Code, okRec.Body.String())
	}
	if !strings.Contains(okRec.Body.String(), `"global_role":"client"`) {
		t.Fatalf("expected client role for non-owner email, got %s", okRec.Body.String())
	}
}

func TestRequireOwnerMiddleware(t *testing.T) {
	protected := auth.RequireOwner(config.EnvTest)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))

	// 1. Unauthenticated request receives 401 unauthorized.
	unauthReq := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
	unauthRec := httptest.NewRecorder()
	protected.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated request, got %d", unauthRec.Code)
	}
	if unauthRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", unauthRec.Header().Get("Cache-Control"))
	}

	// 2. Client and Developer sessions receive 403 forbidden.
	for _, role := range []auth.GlobalRole{auth.RoleClient, auth.RoleDeveloper} {
		req := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
		req = req.WithContext(auth.WithSessionContext(req.Context(), auth.AuthenticatedSession{
			Session: auth.Session{ID: uuid.New()},
			User:    auth.User{ID: uuid.New(), GlobalRole: role},
		}))
		rec := httptest.NewRecorder()
		protected.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for role %q, got %d", role, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
			t.Fatalf("expected forbidden code for role %q, got %s", role, rec.Body.String())
		}
	}

	// 3. Owner session is allowed through.
	ownerReq := httptest.NewRequest(http.MethodPost, "/api/projects", nil)
	ownerReq = ownerReq.WithContext(auth.WithSessionContext(ownerReq.Context(), auth.AuthenticatedSession{
		Session: auth.Session{ID: uuid.New()},
		User:    auth.User{ID: uuid.New(), GlobalRole: auth.RoleOwner},
	}))
	ownerRec := httptest.NewRecorder()
	protected.ServeHTTP(ownerRec, ownerReq)
	if ownerRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for owner role, got %d", ownerRec.Code)
	}
}
