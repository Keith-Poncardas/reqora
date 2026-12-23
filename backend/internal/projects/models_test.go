package projects

import (
	"errors"
	"strings"
	"testing"
)

func TestTitleCaseProjectName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "mixed case words", in: "InVentory sYsTEM", want: "Inventory System"},
		{name: "all lowercase", in: "inventory system", want: "Inventory System"},
		{name: "all uppercase", in: "INVENTORY SYSTEM", want: "Inventory System"},
		{name: "hyphenated compound", in: "direct-selling", want: "Direct-Selling"},
		{name: "ampersand and hyphen", in: "unilevel membership & direct-selling portal", want: "Unilevel Membership & Direct-Selling Portal"},
		{name: "apostrophe inside word", in: "client's portal", want: "Client's Portal"},
		{name: "curly apostrophe inside word", in: "CLIENT’S PORTAL", want: "Client’s Portal"},
		{name: "parenthetical word", in: "system (beta)", want: "System (Beta)"},
		{name: "letter before digit", in: "Inventory v2", want: "Inventory V2"},
		{name: "digit before letters", in: "2nd quarter roadmap", want: "2nd Quarter Roadmap"},
		{name: "preserves internal and trailing spaces", in: "  inVentory   sYsTEM  ", want: "  Inventory   System  "},
		{name: "unicode accented letters", in: "café & résumé tracker", want: "Café & Résumé Tracker"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := TitleCaseProjectName(tc.in); got != tc.want {
				t.Fatalf("TitleCaseProjectName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeProjectName(t *testing.T) {
	t.Parallel()

	got, err := NormalizeProjectName("  InVentory sYsTEM  ")
	if err != nil {
		t.Fatalf("NormalizeProjectName returned unexpected error: %v", err)
	}
	if got != "Inventory System" {
		t.Fatalf("NormalizeProjectName = %q, want %q", got, "Inventory System")
	}

	got, err = NormalizeProjectName("direct-selling portal")
	if err != nil {
		t.Fatalf("NormalizeProjectName returned unexpected error: %v", err)
	}
	if got != "Direct-Selling Portal" {
		t.Fatalf("NormalizeProjectName = %q, want %q", got, "Direct-Selling Portal")
	}

	if _, err := NormalizeProjectName("   \t\n  "); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for blank name, got %v", err)
	}

	exact120 := strings.Repeat("a", MaxProjectNameRunes)
	got, err = NormalizeProjectName(exact120)
	if err != nil {
		t.Fatalf("expected 120-rune name to succeed, got %v", err)
	}
	if got != "A"+strings.Repeat("a", MaxProjectNameRunes-1) {
		t.Fatalf("unexpected 120-rune normalized name: %q", got)
	}

	over120 := strings.Repeat("a", MaxProjectNameRunes+1)
	if _, err := NormalizeProjectName(over120); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for 121-rune name, got %v", err)
	}
}
