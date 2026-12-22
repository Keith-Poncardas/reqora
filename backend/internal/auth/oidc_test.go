package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSanitizeNextPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "/"},
		{"/", "/"},
		{"/invite/abc123", "/invite/abc123"},
		{"/projects/123?tab=chat", "/projects/123?tab=chat"},
		{"https://evil.example.com/phish", "/"},
		{"http://evil.example.com", "/"},
		{"//evil.example.com/phish", "/"},
		{"/\\evil.example.com", "/"},
		{"/foo\\bar", "/"},
		{"/login\r\nSet-Cookie: a=b", "/"},
		{"/api/auth/me", "/"},
		{"/api", "/"},
		{"javascript:alert(1)", "/"},
		{"/" + strings.Repeat("a", maxNextPathLength+10), "/"},
	}

	for _, tc := range cases {
		if got := SanitizeNextPath(tc.in); got != tc.want {
			t.Errorf("SanitizeNextPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTxCookieCipher_SealOpenAndTamper(t *testing.T) {
	cipher, err := NewTxCookieCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTxCookieCipher failed: %v", err)
	}

	now := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	tx := OAuthTransaction{
		State:        "state-token-123",
		Nonce:        "nonce-token-456",
		CodeVerifier: "verifier-token-789",
		Next:         "/invite/secret-token",
		ExpiresAt:    now.Add(10 * time.Minute).Unix(),
	}

	sealed, err := cipher.Seal(tx)
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if strings.Contains(sealed, tx.State) || strings.Contains(sealed, tx.CodeVerifier) {
		t.Fatal("sealed cookie must not expose plaintext state or code_verifier")
	}

	opened, err := cipher.Open(sealed, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if opened != tx {
		t.Fatalf("opened tx mismatch: got %+v want %+v", opened, tx)
	}

	// Expired transaction must be rejected.
	if _, err := cipher.Open(sealed, now.Add(11*time.Minute)); !errors.Is(err, ErrInvalidOAuthTx) {
		t.Fatalf("expected ErrInvalidOAuthTx for expired cookie, got %v", err)
	}

	// Tampered ciphertext must be rejected.
	tampered := sealed[:len(sealed)-2] + "AA"
	if _, err := cipher.Open(tampered, now); !errors.Is(err, ErrInvalidOAuthTx) {
		t.Fatalf("expected ErrInvalidOAuthTx for tampered cookie, got %v", err)
	}

	// Different secret must fail decryption.
	otherCipher, _ := NewTxCookieCipher("fedcba9876543210fedcba9876543210")
	if _, err := otherCipher.Open(sealed, now); !errors.Is(err, ErrInvalidOAuthTx) {
		t.Fatalf("expected ErrInvalidOAuthTx for wrong secret, got %v", err)
	}
}

func TestComputePKCEChallenge(t *testing.T) {
	// RFC 7636 Appendix B test vector.
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := ComputePKCEChallenge(verifier); got != want {
		t.Fatalf("ComputePKCEChallenge = %q, want %q", got, want)
	}
}

func generateTestRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return key
}

func signTestJWT(t *testing.T, key *rsa.PrivateKey, alg, kid string, claims map[string]any) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]any{"alg": alg, "kid": kid, "typ": "JWT"})
	claimsJSON, _ := json.Marshal(claims)

	h := base64.RawURLEncoding.EncodeToString(hdrJSON)
	p := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signingInput := h + "." + p

	if alg == "none" {
		return signingInput + "."
	}
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func jwksJSONForKeys(keys map[string]*rsa.PrivateKey) []byte {
	entries := make([]jwkEntry, 0, len(keys))
	for kid, priv := range keys {
		eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
		entries = append(entries, jwkEntry{
			Kty: "RSA",
			Kid: kid,
			Use: "sig",
			Alg: "RS256",
			N:   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
			E:   base64.RawURLEncoding.EncodeToString(eBytes),
		})
	}
	raw, _ := json.Marshal(jwksDocument{Keys: entries})
	return raw
}

func TestGoogleOIDCClient_AuthURLAndExchangeAndVerify(t *testing.T) {
	key1 := generateTestRSAKey(t)
	now := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)

	expectedCode := "auth-code-123"
	expectedVerifier := "verifier-secret-value-123456"
	expectedNonce := "nonce-abc-999"
	clientID := "reqora-test-client-id"
	clientSecret := "reqora-test-client-secret"
	redirectURL := "http://localhost:5173/api/auth/google/callback"

	idToken := signTestJWT(t, key1, "RS256", "kid-1", map[string]any{
		"iss":            "https://accounts.google.com",
		"sub":            "google-sub-001",
		"aud":            clientID,
		"exp":            now.Add(15 * time.Minute).Unix(),
		"iat":            now.Unix(),
		"nonce":          expectedNonce,
		"email":          "Owner@Example.com",
		"email_verified": true,
		"name":           "Alex Rivera",
		"picture":        "https://lh3.googleusercontent.com/a/avatar123",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=300")
			_, _ = w.Write(jwksJSONForKeys(map[string]*rsa.PrivateKey{"kid-1": key1}))
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.Form.Get("code") != expectedCode ||
				r.Form.Get("code_verifier") != expectedVerifier ||
				r.Form.Get("client_id") != clientID ||
				r.Form.Get("client_secret") != clientSecret ||
				r.Form.Get("redirect_uri") != redirectURL {
				http.Error(w, "invalid token exchange params", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"id_token": idToken})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewGoogleOIDCClient(GoogleOIDCConfig{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		AuthURL:      srv.URL + "/auth",
		TokenURL:     srv.URL + "/token",
		JWKSURL:      srv.URL + "/jwks",
		HTTPClient:   srv.Client(),
		Now:          func() time.Time { return now },
	})

	challenge := ComputePKCEChallenge(expectedVerifier)
	authURL, err := client.AuthCodeURL("state-123", expectedNonce, challenge)
	if err != nil {
		t.Fatalf("AuthCodeURL failed: %v", err)
	}
	parsedURL, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	if parsedURL.Query().Get("code_challenge_method") != "S256" ||
		parsedURL.Query().Get("code_challenge") != challenge ||
		parsedURL.Query().Get("state") != "state-123" ||
		parsedURL.Query().Get("nonce") != expectedNonce {
		t.Fatalf("missing OAuth security params in auth URL: %s", authURL)
	}

	identity, err := client.ExchangeAndVerify(context.Background(), expectedCode, expectedVerifier, expectedNonce)
	if err != nil {
		t.Fatalf("ExchangeAndVerify failed: %v", err)
	}
	if identity.GoogleSub != "google-sub-001" || identity.Email != "owner@example.com" || identity.FullName != "Alex Rivera" {
		t.Fatalf("unexpected verified identity: %+v", identity)
	}

	// Negative ID-token verification security cases.
	otherKey := generateTestRSAKey(t)
	badCases := []struct {
		name    string
		token   string
		wantErr error
	}{
		{
			name:    "rejects alg=none",
			token:   signTestJWT(t, key1, "none", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": clientID, "exp": now.Add(time.Hour).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects forged signature from unknown private key",
			token:   signTestJWT(t, otherKey, "RS256", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": clientID, "exp": now.Add(time.Hour).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects wrong nonce",
			token:   signTestJWT(t, key1, "RS256", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": clientID, "exp": now.Add(time.Hour).Unix(), "nonce": "different-nonce", "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects wrong audience",
			token:   signTestJWT(t, key1, "RS256", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": "wrong-client", "exp": now.Add(time.Hour).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects wrong issuer",
			token:   signTestJWT(t, key1, "RS256", "kid-1", map[string]any{"iss": "https://evil.example.com", "sub": "s", "aud": clientID, "exp": now.Add(time.Hour).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects expired token",
			token:   signTestJWT(t, key1, "RS256", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": clientID, "exp": now.Add(-2 * time.Minute).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": true}),
			wantErr: ErrInvalidOIDCToken,
		},
		{
			name:    "rejects unverified email",
			token:   signTestJWT(t, key1, "RS256", "kid-1", map[string]any{"iss": "https://accounts.google.com", "sub": "s", "aud": clientID, "exp": now.Add(time.Hour).Unix(), "nonce": expectedNonce, "email": "a@b.c", "email_verified": false}),
			wantErr: ErrEmailNotVerified,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := client.VerifyIDToken(context.Background(), tc.token, expectedNonce); !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err=%v, want %v", err, tc.wantErr)
			}
		})
	}
}
