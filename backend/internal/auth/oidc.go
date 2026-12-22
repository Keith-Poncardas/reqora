package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultOIDCHTTPTimeout = 10 * time.Second
	maxOIDCResponseBytes   = 1 << 20 // 1 MiB safety bound for Google token/JWKS payloads
	minJWKSCacheTTL        = 1 * time.Minute
	defaultJWKSCacheTTL    = 1 * time.Hour
	maxJWKSCacheTTL        = 24 * time.Hour
	jwksForceRefreshGap    = 10 * time.Second
	idTokenClockSkew       = 30 * time.Second
)

// OAuthProvider abstracts Google OAuth 2.0 URL generation and authorization
// code exchange + OIDC ID-token verification for testability.
type OAuthProvider interface {
	IsConfigured() bool
	AuthCodeURL(state, nonce, codeChallenge string) (string, error)
	ExchangeAndVerify(ctx context.Context, code, codeVerifier, expectedNonce string) (GoogleIdentity, error)
}

// GoogleOIDCConfig configures the stdlib Google OAuth 2.0 and OIDC RS256 JWKS
// verification client.
type GoogleOIDCConfig struct {
	ClientID       string
	ClientSecret   string
	RedirectURL    string
	AuthURL        string
	TokenURL       string
	JWKSURL        string
	AllowedIssuers []string
	HTTPClient     *http.Client
	Now            func() time.Time
}

// GoogleOIDCClient implements OAuthProvider using Go's standard library
// (PKCE S256, form-encoded token exchange, cached JWKS, and RS256 ID-token
// verification with strict iss, aud, exp, nonce, and email_verified checks).
type GoogleOIDCClient struct {
	clientID       string
	clientSecret   string
	redirectURL    string
	authURL        string
	tokenURL       string
	jwksURL        string
	allowedIssuers map[string]struct{}
	httpClient     *http.Client
	now            func() time.Time

	mu              sync.RWMutex
	keys            map[string]*rsa.PublicKey
	keysExpiresAt   time.Time
	lastForceUpdate time.Time
}

// NewGoogleOIDCClient constructs a GoogleOIDCClient with safe defaults for
// Google's OAuth 2.0 and OIDC endpoints and bounded HTTP timeouts.
func NewGoogleOIDCClient(cfg GoogleOIDCConfig) *GoogleOIDCClient {
	authURL := strings.TrimSpace(cfg.AuthURL)
	if authURL == "" {
		authURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		tokenURL = "https://oauth2.googleapis.com/token"
	}
	jwksURL := strings.TrimSpace(cfg.JWKSURL)
	if jwksURL == "" {
		jwksURL = "https://www.googleapis.com/oauth2/v3/certs"
	}

	issuers := cfg.AllowedIssuers
	if len(issuers) == 0 {
		issuers = []string{"https://accounts.google.com", "accounts.google.com"}
	}
	issuerSet := make(map[string]struct{}, len(issuers))
	for _, iss := range issuers {
		if trimmed := strings.TrimSpace(iss); trimmed != "" {
			issuerSet[trimmed] = struct{}{}
		}
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultOIDCHTTPTimeout}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &GoogleOIDCClient{
		clientID:       strings.TrimSpace(cfg.ClientID),
		clientSecret:   strings.TrimSpace(cfg.ClientSecret),
		redirectURL:    strings.TrimSpace(cfg.RedirectURL),
		authURL:        authURL,
		tokenURL:       tokenURL,
		jwksURL:        jwksURL,
		allowedIssuers: issuerSet,
		httpClient:     httpClient,
		now:            nowFn,
		keys:           make(map[string]*rsa.PublicKey),
	}
}

// IsConfigured reports whether Google OAuth credentials and redirect URI are
// populated and ready to initiate login flows.
func (c *GoogleOIDCClient) IsConfigured() bool {
	return c != nil && c.clientID != "" && c.clientSecret != "" && c.redirectURL != ""
}

// ComputePKCEChallenge computes the RFC 7636 S256 PKCE code_challenge from a
// random URL-safe code_verifier.
func ComputePKCEChallenge(codeVerifier string) string {
	sum := sha256.Sum256([]byte(codeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthCodeURL builds Google's OAuth 2.0 authorization URL binding state, OIDC
// nonce, and PKCE S256 code_challenge.
func (c *GoogleOIDCClient) AuthCodeURL(state, nonce, codeChallenge string) (string, error) {
	if !c.IsConfigured() {
		return "", ErrOAuthNotConfigured
	}
	parsed, err := url.Parse(c.authURL)
	if err != nil {
		return "", fmt.Errorf("invalid google auth url: %w", err)
	}
	q := parsed.Query()
	q.Set("client_id", c.clientID)
	q.Set("redirect_uri", c.redirectURL)
	q.Set("response_type", "code")
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	q.Set("prompt", "select_account")
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

// tokenExchangeResponse models the subset of Google's OAuth token endpoint
// response needed for OIDC sign-in.
type tokenExchangeResponse struct {
	IDToken string `json:"id_token"`
}

// ExchangeAndVerify exchanges an authorization code and PKCE code_verifier at
// Google's token endpoint and verifies the returned RS256 OIDC ID token.
func (c *GoogleOIDCClient) ExchangeAndVerify(ctx context.Context, code, codeVerifier, expectedNonce string) (GoogleIdentity, error) {
	if !c.IsConfigured() {
		return GoogleIdentity{}, ErrOAuthNotConfigured
	}
	if strings.TrimSpace(code) == "" || strings.TrimSpace(codeVerifier) == "" || strings.TrimSpace(expectedNonce) == "" {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", c.clientID)
	form.Set("client_secret", c.clientSecret)
	form.Set("redirect_uri", c.redirectURL)
	form.Set("code_verifier", codeVerifier)

	// #nosec G704 -- c.tokenURL is Google's fixed OIDC token endpoint configured at startup, never user input.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return GoogleIdentity{}, ErrOIDCExchangeFailed
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	// #nosec G704 -- c.httpClient targets only Google's fixed OIDC token endpoint with bounded timeout.
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return GoogleIdentity{}, ErrOIDCExchangeFailed
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return GoogleIdentity{}, ErrOIDCExchangeFailed
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOIDCResponseBytes))
	if err != nil {
		return GoogleIdentity{}, ErrOIDCExchangeFailed
	}

	var tokenResp tokenExchangeResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil || strings.TrimSpace(tokenResp.IDToken) == "" {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	return c.VerifyIDToken(ctx, tokenResp.IDToken, expectedNonce)
}

// jwsHeader represents the decoded protected header of an OIDC ID token.
type jwsHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

// oidcClaims models the validated Google OIDC ID token payload fields.
type oidcClaims struct {
	Iss           string          `json:"iss"`
	Sub           string          `json:"sub"`
	Aud           json.RawMessage `json:"aud"`
	Azp           string          `json:"azp"`
	Exp           int64           `json:"exp"`
	Nbf           int64           `json:"nbf"`
	Iat           int64           `json:"iat"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
	Name          string          `json:"name"`
	Picture       string          `json:"picture"`
}

// VerifyIDToken cryptographically verifies a compact RS256 JWS Google ID token
// against cached JWKS public keys and validates iss, aud, exp, nbf, iat,
// constant-time nonce, and email_verified==true.
func (c *GoogleOIDCClient) VerifyIDToken(ctx context.Context, rawToken, expectedNonce string) (GoogleIdentity, error) {
	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	var hdr jwsHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	if hdr.Alg != "RS256" || strings.TrimSpace(hdr.Kid) == "" {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	pubKey, err := c.getSigningKey(ctx, hdr.Kid)
	if err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	signingInput := parts[0] + "." + parts[1]
	digest := sha256.Sum256([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], signature); err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	var claims oidcClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	if _, ok := c.allowedIssuers[claims.Iss]; !ok {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	if !validateAudience(claims.Aud, claims.Azp, c.clientID) {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	now := c.now()
	if claims.Exp == 0 || now.After(time.Unix(claims.Exp, 0).Add(idTokenClockSkew)) {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	if claims.Nbf != 0 && now.Add(idTokenClockSkew).Before(time.Unix(claims.Nbf, 0)) {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	if claims.Iat != 0 && now.Add(5*time.Minute).Before(time.Unix(claims.Iat, 0)) {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}

	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return GoogleIdentity{}, ErrInvalidOIDCToken
	}
	if !isEmailVerified(claims.EmailVerified) {
		return GoogleIdentity{}, ErrEmailNotVerified
	}

	return NormalizeGoogleIdentity(GoogleIdentity{
		GoogleSub: claims.Sub,
		Email:     claims.Email,
		FullName:  claims.Name,
		AvatarURL: claims.Picture,
	})
}

// getSigningKey returns the RSA public key matching kid from the in-memory
// JWKS cache, refreshing from Google's JWKS endpoint on expiry or unknown kid.
func (c *GoogleOIDCClient) getSigningKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	now := c.now()

	c.mu.RLock()
	if now.Before(c.keysExpiresAt) {
		if key, ok := c.keys[kid]; ok {
			c.mu.RUnlock()
			return key, nil
		}
	}
	canForceRefresh := now.Sub(c.lastForceUpdate) >= jwksForceRefreshGap
	expired := !now.Before(c.keysExpiresAt)
	c.mu.RUnlock()

	if !expired && !canForceRefresh {
		return nil, errors.New("signing key not found")
	}

	keys, ttl, err := c.fetchJWKS(ctx)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.keys = keys
	c.keysExpiresAt = c.now().Add(ttl)
	c.lastForceUpdate = c.now()
	key, ok := c.keys[kid]
	c.mu.Unlock()

	if !ok {
		return nil, errors.New("signing key not found after refresh")
	}
	return key, nil
}

// jwksDocument models the JSON Web Key Set returned by Google's OIDC certs URL.
type jwksDocument struct {
	Keys []jwkEntry `json:"keys"`
}

// jwkEntry models an individual RSA JWK inside a JWKS document.
type jwkEntry struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// fetchJWKS retrieves and parses RSA signing keys from c.jwksURL.
func (c *GoogleOIDCClient) fetchJWKS(ctx context.Context) (map[string]*rsa.PublicKey, time.Duration, error) {
	// #nosec G704 -- c.jwksURL is Google's fixed OIDC JWKS endpoint configured at startup, never user input.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.jwksURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")

	// #nosec G704 -- c.httpClient targets only Google's fixed OIDC JWKS endpoint with bounded timeout.
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, 0, fmt.Errorf("jwks fetch failed with status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOIDCResponseBytes))
	if err != nil {
		return nil, 0, err
	}

	var doc jwksDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, 0, err
	}

	parsed := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, entry := range doc.Keys {
		if entry.Kty != "RSA" || entry.Kid == "" {
			continue
		}
		if entry.Use != "" && entry.Use != "sig" {
			continue
		}
		pub, err := parseRSAPublicKey(entry.N, entry.E)
		if err != nil {
			continue
		}
		parsed[entry.Kid] = pub
	}
	if len(parsed) == 0 {
		return nil, 0, errors.New("jwks contained no valid RSA signing keys")
	}

	return parsed, parseCacheControlMaxAge(resp.Header.Get("Cache-Control")), nil
}

// parseRSAPublicKey decodes base64url modulus (n) and exponent (e) into an
// *rsa.PublicKey suitable for RS256 verification.
func parseRSAPublicKey(nB64, eB64 string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(nB64)
	if err != nil || len(nBytes) == 0 {
		return nil, errors.New("invalid rsa modulus")
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(eB64)
	if err != nil || len(eBytes) == 0 || len(eBytes) > 8 {
		return nil, errors.New("invalid rsa exponent")
	}
	n := new(big.Int).SetBytes(nBytes)
	e := int(new(big.Int).SetBytes(eBytes).Int64())
	if n.Sign() <= 0 || e < 3 {
		return nil, errors.New("invalid rsa key parameters")
	}
	return &rsa.PublicKey{N: n, E: e}, nil
}

// parseCacheControlMaxAge extracts a bounded JWKS cache duration from an HTTP
// Cache-Control header.
func parseCacheControlMaxAge(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if strings.HasPrefix(part, "max-age=") {
			secs, err := strconv.Atoi(strings.TrimPrefix(part, "max-age="))
			if err == nil && secs > 0 {
				d := time.Duration(secs) * time.Second
				if d < minJWKSCacheTTL {
					return minJWKSCacheTTL
				}
				if d > maxJWKSCacheTTL {
					return maxJWKSCacheTTL
				}
				return d
			}
		}
	}
	return defaultJWKSCacheTTL
}

// validateAudience verifies that aud (either a single JSON string or a JSON
// string array per RFC 7519) contains expectedClientID and that azp matches
// when multiple audiences are present.
func validateAudience(rawAud json.RawMessage, azp, expectedClientID string) bool {
	if len(rawAud) == 0 || expectedClientID == "" {
		return false
	}
	var single string
	if err := json.Unmarshal(rawAud, &single); err == nil {
		return subtle.ConstantTimeCompare([]byte(single), []byte(expectedClientID)) == 1
	}
	var multi []string
	if err := json.Unmarshal(rawAud, &multi); err == nil && len(multi) > 0 {
		found := false
		for _, a := range multi {
			if subtle.ConstantTimeCompare([]byte(a), []byte(expectedClientID)) == 1 {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		if len(multi) > 1 {
			return subtle.ConstantTimeCompare([]byte(azp), []byte(expectedClientID)) == 1
		}
		return true
	}
	return false
}

// isEmailVerified parses Google's email_verified claim (boolean true or string
// "true") strictly, returning false for all other values.
func isEmailVerified(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.EqualFold(strings.TrimSpace(s), "true")
	}
	return false
}
