// Package id provides RFC 9562 UUIDv7 identifier generation and parsing for
// Reqora entities. UUIDv7 combines non-enumerable random entropy (mitigating
// IDOR/scraping enumeration) with chronological monotonicity for PostgreSQL
// B-tree locality and keyset cursor pagination.
package id

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// ErrInvalidUUID indicates that a supplied string is not a valid UUID.
var ErrInvalidUUID = errors.New("invalid uuid")

// NewV7 generates a new RFC 9562 version-7 UUID backed by crypto/rand.
func NewV7() (uuid.UUID, error) {
	u, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate uuidv7: %w", err)
	}
	return u, nil
}

// Parse trims and validates a UUID string, returning ErrInvalidUUID on failure
// without exposing low-level parser internals.
func Parse(raw string) (uuid.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return uuid.Nil, ErrInvalidUUID
	}
	u, err := uuid.Parse(trimmed)
	if err != nil {
		return uuid.Nil, ErrInvalidUUID
	}
	return u, nil
}
