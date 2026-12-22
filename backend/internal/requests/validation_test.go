package requests

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateRequestType(t *testing.T) {
	valid := []string{
		"bug_report",
		"feature_request",
		"quick_fix",
		"improvement",
		"general_concern",
		"other",
		"  bug_report  ",
	}
	for _, in := range valid {
		if _, err := ValidateRequestType(in); err != nil {
			t.Fatalf("expected %q to be valid, got err: %v", in, err)
		}
	}

	invalid := []string{"", "urgent", "high_priority", "task", "BUG_REPORT"}
	for _, in := range invalid {
		_, err := ValidateRequestType(in)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for %q, got %v", in, err)
		}
	}
}

func TestValidateRequestStatus(t *testing.T) {
	valid := []string{"submitted", "under_review", "in_progress", "ready_for_testing", "completed", "declined"}
	for _, in := range valid {
		if _, err := ValidateRequestStatus(in); err != nil {
			t.Fatalf("expected %q to be valid, got err: %v", in, err)
		}
	}
	if _, err := ValidateRequestStatus("unknown"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for unknown status, got %v", err)
	}
}

func TestValidateStatusTransition(t *testing.T) {
	// Non-declined status with nil or blank decline_reason succeeds and clears decline_reason to nil.
	st, reason, err := ValidateStatusTransition("in_progress", nil)
	if err != nil || st != StatusInProgress || reason != nil {
		t.Fatalf("expected in_progress/nil, got (%q, %v, %v)", st, reason, err)
	}
	blank := "   "
	st, reason, err = ValidateStatusTransition("completed", &blank)
	if err != nil || st != StatusCompleted || reason != nil {
		t.Fatalf("expected completed/nil for blank reason, got (%q, %v, %v)", st, reason, err)
	}

	// Non-declined status with non-empty decline_reason must be rejected.
	stray := "Not needed anymore"
	if _, _, err := ValidateStatusTransition("under_review", &stray); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation when decline_reason sent for non-declined status, got %v", err)
	}

	// Declined status requires non-empty trimmed explanation within 1..2000 runes.
	if _, _, err := ValidateStatusTransition("declined", nil); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for declined with nil reason, got %v", err)
	}
	if _, _, err := ValidateStatusTransition("declined", &blank); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for declined with blank reason, got %v", err)
	}
	oversized := strings.Repeat("x", MaxDeclineReasonRunes+1)
	if _, _, err := ValidateStatusTransition("declined", &oversized); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for oversized decline_reason, got %v", err)
	}

	// Valid declined explanation normalizes CRLF and trims whitespace while preserving newlines.
	validReason := "  Out of scope for v1.\r\n\x00Please revisit in Q3.  "
	st, reason, err = ValidateStatusTransition("declined", &validReason)
	if err != nil || st != StatusDeclined || reason == nil || *reason != "Out of scope for v1.\nPlease revisit in Q3." {
		t.Fatalf("unexpected declined result: (%q, %v, %v)", st, reason, err)
	}
}

func TestParseSinceParam(t *testing.T) {
	if got, err := ParseSinceParam("  "); err != nil || got != nil {
		t.Fatalf("expected blank since to return nil, got (%v, %v)", got, err)
	}
	got, err := ParseSinceParam("2026-12-22T04:00:00.123456Z")
	if err != nil || got == nil || got.Location().String() != "UTC" {
		t.Fatalf("expected valid UTC timestamp, got (%v, %v)", got, err)
	}
	if _, err := ParseSinceParam("2026-12-22T12:00:00+08:00"); err != nil {
		t.Fatalf("expected offset RFC3339 timestamp to parse, got %v", err)
	}
	for _, bad := range []string{"not-a-date", "2026-12-22", "1700000000"} {
		if _, err := ParseSinceParam(bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for %q, got %v", bad, err)
		}
	}
}

func TestNormalizeTitle(t *testing.T) {
	got, err := NormalizeTitle("  Fix\tcheckout\nbutton  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "Fix checkout button" {
		t.Fatalf("expected normalized title, got %q", got)
	}

	if _, err := NormalizeTitle("   \x00\t\n  "); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for blank title, got %v", err)
	}

	oversized := strings.Repeat("a", MaxTitleRunes+1)
	if _, err := NormalizeTitle(oversized); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for oversized title, got %v", err)
	}

	exact := strings.Repeat("é", MaxTitleRunes)
	if got, err := NormalizeTitle(exact); err != nil || got != exact {
		t.Fatalf("expected exact %d-rune title to succeed, got err=%v", MaxTitleRunes, err)
	}
}

func TestValidateReferenceURL(t *testing.T) {
	if got, err := ValidateReferenceURL(nil); err != nil || got != nil {
		t.Fatalf("expected nil url to succeed as nil, got %v, %v", got, err)
	}
	blank := "   "
	if got, err := ValidateReferenceURL(&blank); err != nil || got != nil {
		t.Fatalf("expected blank url to normalize to nil, got %v, %v", got, err)
	}

	validURLs := []string{
		"https://app.example.com/reports?tab=1#top",
		"http://localhost:5173/dashboard",
		"  HTTPS://Example.COM/page  ",
	}
	for _, raw := range validURLs {
		u := raw
		got, err := ValidateReferenceURL(&u)
		if err != nil || got == nil {
			t.Fatalf("expected valid URL %q, got %v, %v", raw, got, err)
		}
	}

	invalidURLs := []string{
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
		"ftp://example.com/file.zip",
		"//evil.example.com/path",
		"https://",
		"https:///missing-host",
		"https://user:secret@example.com/private",
		"https://example.com/has space",
		"https://example.com/ctrl\x00char",
		"https://example.com/" + strings.Repeat("a", MaxReferenceURLRunes),
	}
	for _, raw := range invalidURLs {
		u := raw
		if got, err := ValidateReferenceURL(&u); !errors.Is(err, ErrValidation) || got != nil {
			t.Fatalf("expected ErrValidation for invalid URL %q, got (%v, %v)", raw, got, err)
		}
	}
}

func TestSanitizeMarkdownDescription_StripsMaliciousHTMLAndUnsafeLinks(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantSub   string
		forbid    []string
		wantError bool
	}{
		{
			name:    "preserves valid basic markdown and http links",
			input:   "## Bug Summary\r\n\r\nClicking **Export** fails on `Safari`.\n- Check [docs](https://example.com/docs)\n- Verify a < b comparison",
			wantSub: "[docs](https://example.com/docs)",
			forbid:  []string{"\r"},
		},
		{
			name:    "strips script tags and inner js",
			input:   "<script>alert(1)</script>Login button breaks",
			wantSub: "Login button breaks",
			forbid:  []string{"<script", "alert(1)"},
		},
		{
			name:    "strips nested obfuscated script tags",
			input:   "<scr<script>ipt>alert('xss')</script>Safe text",
			wantSub: "Safe text",
			forbid:  []string{"<script", "alert("},
		},
		{
			name:    "strips img onerror and svg onload",
			input:   `<img src=x onerror=alert(1)><svg/onload=alert(2)><!-- secret -->Hello`,
			wantSub: "Hello",
			forbid:  []string{"<img", "onerror", "<svg", "onload", "<!--"},
		},
		{
			name:    "neutralizes javascript data and entity-obfuscated markdown links",
			input:   `See [click](javascript:alert(1)) and [obf](java&#x09;script:alert(2)) and [d](data:text/html,boom) and ![pic](https://evil.test/track.png)`,
			wantSub: "See click and obf and d and pic",
			forbid:  []string{"javascript:", "data:text", "![pic]"},
		},
		{
			name:    "preserves inline and fenced code literals",
			input:   "Use `<script>` only as example:\n```html\n<div onclick=\"x\">demo</div>\n```",
			wantSub: "`<script>`",
		},
		{
			name:      "rejects pure malicious html leaving empty body",
			input:     "<script>alert(1)</script><iframe src='https://evil.test'></iframe>",
			wantError: true,
		},
		{
			name:      "rejects oversized description",
			input:     strings.Repeat("x", MaxDescriptionRunes+1),
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeMarkdownDescription(tc.input)
			if tc.wantError {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("expected ErrValidation, got (%q, %v)", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected %q to contain %q", got, tc.wantSub)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(strings.ToLower(got), strings.ToLower(bad)) {
					t.Fatalf("sanitized output %q unexpectedly contained %q", got, bad)
				}
			}
		})
	}
}

func TestSanitizeCommentBody(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantSub   string
		forbid    []string
		wantError bool
	}{
		{
			name:    "preserves clean clarification markdown and safe links",
			input:   "Confirmed on **Chrome 131** (`v2.4`). See [steps](https://example.com/repro).\r\nThanks!",
			wantSub: "[steps](https://example.com/repro)",
			forbid:  []string{"\r"},
		},
		{
			name:    "strips xss html payloads and unsafe links",
			input:   `<script>alert(1)</script><img src=x onerror=alert(2)>[bad](javascript:alert(3)) ![img](https://evil.test/x.png) Still reproducible`,
			wantSub: "bad img Still reproducible",
			forbid:  []string{"<script", "<img", "onerror", "javascript:", "![img]"},
		},
		{
			name:      "rejects blank whitespace body",
			input:     "   \n\t  ",
			wantError: true,
		},
		{
			name:      "rejects pure malicious html leaving empty body",
			input:     `<svg/onload=alert(1)><iframe src="https://evil.test"></iframe>`,
			wantError: true,
		},
		{
			name:    "accepts exact 4000-rune boundary",
			input:   strings.Repeat("é", MaxCommentBodyRunes),
			wantSub: "éé",
		},
		{
			name:      "rejects 4001-rune body",
			input:     strings.Repeat("a", MaxCommentBodyRunes+1),
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeCommentBody(tc.input)
			if tc.wantError {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("expected ErrValidation, got (%q, %v)", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected %q to contain %q", got, tc.wantSub)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(strings.ToLower(got), strings.ToLower(bad)) {
					t.Fatalf("sanitized output %q unexpectedly contained %q", got, bad)
				}
			}
		})
	}
}
