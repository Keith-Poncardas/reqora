package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"time"
)

const (
	// OAuthTxCookieName holds the AES-256-GCM sealed OAuth 2.0 state, PKCE
	// code_verifier, OIDC nonce, and sanitized redirect target between
	// /api/auth/google/start and /api/auth/google/callback.
	OAuthTxCookieName = "reqora_oauth_tx"
	// OAuthTxTTL bounds how long an initiated Google OAuth flow remains valid.
	OAuthTxTTL = 10 * time.Minute
)

// OAuthTransaction stores ephemeral per-login OAuth 2.0 anti-CSRF, PKCE, and
// OIDC replay-protection values inside an encrypted browser cookie so flows
// survive Render free-tier restarts without extra database tables or Redis.
type OAuthTransaction struct {
	State        string `json:"s"`
	Nonce        string `json:"n"`
	CodeVerifier string `json:"v"`
	Next         string `json:"x"`
	ExpiresAt    int64  `json:"e"`
}

// TxCookieCipher encrypts and authenticates OAuthTransaction payloads using
// AES-256-GCM with a key derived from OAUTH_STATE_SECRET.
type TxCookieCipher struct {
	aead cipher.AEAD
}

// NewTxCookieCipher derives a 256-bit AES-GCM cipher from secret.
func NewTxCookieCipher(secret string) (*TxCookieCipher, error) {
	if len(secret) < 16 {
		return nil, errors.New("oauth state secret must be at least 16 bytes")
	}
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &TxCookieCipher{aead: aead}, nil
}

// Seal serializes and authenticates tx into a compact URL-safe base64 string
// suitable for storage inside an HttpOnly cookie.
func (c *TxCookieCipher) Seal(tx OAuthTransaction) (string, error) {
	if c == nil || c.aead == nil {
		return "", ErrInvalidOAuthTx
	}
	plaintext, err := json.Marshal(tx)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := c.aead.Seal(nonce, nonce, plaintext, []byte(OAuthTxCookieName))
	return base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

// Open decrypts, authenticates, and checks expiration of a sealed cookie value
// relative to now.
func (c *TxCookieCipher) Open(raw string, now time.Time) (OAuthTransaction, error) {
	if c == nil || c.aead == nil || raw == "" {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}
	sealed, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}
	nonceSize := c.aead.NonceSize()
	if len(sealed) <= nonceSize {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}

	nonce, ciphertext := sealed[:nonceSize], sealed[nonceSize:]
	plaintext, err := c.aead.Open(nil, nonce, ciphertext, []byte(OAuthTxCookieName))
	if err != nil {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}

	var tx OAuthTransaction
	if err := json.Unmarshal(plaintext, &tx); err != nil {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}
	if tx.State == "" || tx.Nonce == "" || tx.CodeVerifier == "" || tx.ExpiresAt <= now.Unix() {
		return OAuthTransaction{}, ErrInvalidOAuthTx
	}
	tx.Next = SanitizeNextPath(tx.Next)
	return tx, nil
}
