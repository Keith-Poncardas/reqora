package id

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestNewV7_VersionVariantUniquenessAndOrder(t *testing.T) {
	const count = 256
	seen := make(map[uuid.UUID]struct{}, count)
	var prev string

	for i := 0; i < count; i++ {
		u, err := NewV7()
		if err != nil {
			t.Fatalf("NewV7() failed at iteration %d: %v", i, err)
		}
		if u.Version() != uuid.Version(7) {
			t.Fatalf("expected UUID version 7, got %d", u.Version())
		}
		if u.Variant() != uuid.RFC4122 {
			t.Fatalf("expected RFC4122 variant, got %v", u.Variant())
		}
		if _, dup := seen[u]; dup {
			t.Fatalf("duplicate UUIDv7 generated: %s", u)
		}
		seen[u] = struct{}{}

		curr := u.String()
		if prev != "" && curr < prev {
			t.Fatalf("UUIDv7 not monotonically non-decreasing: %s < %s", curr, prev)
		}
		prev = curr
	}
}

func TestParse(t *testing.T) {
	generated, err := NewV7()
	if err != nil {
		t.Fatalf("NewV7() failed: %v", err)
	}

	parsed, err := Parse("  " + generated.String() + "  ")
	if err != nil {
		t.Fatalf("Parse() failed on valid UUID: %v", err)
	}
	if parsed != generated {
		t.Fatalf("expected %s, got %s", generated, parsed)
	}

	for _, bad := range []string{"", "   ", "not-a-uuid", "12345"} {
		if _, err := Parse(bad); !errors.Is(err, ErrInvalidUUID) {
			t.Fatalf("expected ErrInvalidUUID for %q, got %v", bad, err)
		}
	}
}
