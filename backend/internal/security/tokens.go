package security

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

const (
	// DefaultTokenBytes is the default 256-bit entropy size for opaque session,
	// CSRF, WebSocket ticket, and invite tokens.
	DefaultTokenBytes = 32
	// minTokenBytes enforces at least 128 bits of cryptographic entropy.
	minTokenBytes = 16
	// sha256HexLen is the exact hex-encoded byte length of a SHA-256 digest.
	sha256HexLen = 64
)

// GenerateOpaqueToken generates a cryptographically random, URL-safe
// base64-encoded token containing numBytes of entropy (minimum 16 bytes).
func GenerateOpaqueToken(numBytes int) (string, error) {
	if numBytes < minTokenBytes {
		return "", errors.New("opaque token size must be at least 16 bytes")
	}
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken returns the lowercase hexadecimal SHA-256 digest of raw for safe
// at-rest storage in PostgreSQL (sessions.token_hash, sessions.csrf_secret_hash,
// and ws_tickets.ticket_hash).
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// VerifyTokenHash hashes presented with SHA-256 and compares the resulting hex
// digest against expectedHexHash in constant time to prevent timing attacks.
func VerifyTokenHash(presented, expectedHexHash string) bool {
	if presented == "" {
		return false
	}
	expected := strings.ToLower(strings.TrimSpace(expectedHexHash))
	if len(expected) != sha256HexLen {
		return false
	}
	if _, err := hex.DecodeString(expected); err != nil {
		return false
	}
	actual := HashToken(presented)
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}
