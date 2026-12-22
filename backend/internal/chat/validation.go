package chat

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SanitizeMessageBody normalizes line endings, strips NUL and disallowed ASCII
// control characters (preserving newline and tab), trims leading/trailing
// whitespace, and enforces the 1..4000 Unicode rune length constraint matching
// PostgreSQL chk_chat_messages_body.
func SanitizeMessageBody(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", ValidationError{Message: "Message must contain valid UTF-8 text."}
	}

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")

	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		if r == 0 || (unicode.IsControl(r) && r != '\n' && r != '\t') {
			continue
		}
		b.WriteRune(r)
	}

	cleaned := strings.TrimSpace(b.String())
	runeCount := utf8.RuneCountInString(cleaned)
	if runeCount == 0 {
		return "", ValidationError{Message: "Message cannot be empty."}
	}
	if runeCount > MaxMessageBodyRunes {
		return "", ValidationError{
			Message: fmt.Sprintf("Message must be %d characters or fewer.", MaxMessageBodyRunes),
		}
	}
	return cleaned, nil
}

// ParsePageLimit parses the optional ?limit= query parameter, returning
// DefaultPageLimit when raw is empty and rejecting values outside 1..MaxPageLimit.
func ParsePageLimit(raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultPageLimit, nil
	}
	parsed, err := strconv.Atoi(trimmed)
	if err != nil || parsed < 1 || parsed > MaxPageLimit {
		return 0, ValidationError{
			Message: fmt.Sprintf("limit must be an integer between 1 and %d.", MaxPageLimit),
		}
	}
	return parsed, nil
}
