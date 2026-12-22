package requests

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// htmlCommentRe matches complete HTML comments and unclosed comment openers.
	htmlCommentRe = regexp.MustCompile(`(?is)<!--.*?-->|<!--.*$`)
	// dangerousHTMLBlockRe matches paired dangerous HTML elements along with
	// their inner payload so script/style/iframe/svg bodies are dropped entirely.
	dangerousHTMLBlockRe = regexp.MustCompile(`(?is)<\s*(script|style|iframe|object|embed|noscript|svg|math|template)\b[^>]*>.*?<\s*/\s*(script|style|iframe|object|embed|noscript|svg|math|template)\s*>`)
	// dangerousHTMLOpenRe matches unclosed raw-text script/style tags to the
	// end of segment so trailing script payloads cannot leak into prose.
	dangerousHTMLOpenRe = regexp.MustCompile(`(?is)<\s*(script|style)\b[^>]*>.*$`)
	// rawHTMLTagRe matches any remaining raw HTML tag (e.g. <img onerror=...>,
	// <svg/onload=...>, <a href=...>, <div>, </p>) while sparing plain-text
	// comparisons like "a < b".
	rawHTMLTagRe = regexp.MustCompile(`(?is)</?[a-z][a-z0-9:-]*(?:\s[^<>]*|/[^<>]*)?/?>`)
	// httpAutolinkRe matches safe Markdown autolinks such as <https://example.com>
	// so they can be unwrapped to plain URLs before raw HTML tags are stripped.
	httpAutolinkRe = regexp.MustCompile(`(?i)<(https?://[^\s<>]+)>`)
	// markdownImageRe matches Markdown images ![alt](target) (supporting one
	// level of balanced parentheses in target) so v1 neutralizes embeds to alt.
	markdownImageRe = regexp.MustCompile(`!\[([^\]]*)\]\(((?:[^()\n]|\([^()\n]*\))*)\)`)
	// markdownLinkRe matches basic Markdown links [label](target) (supporting
	// one level of balanced parentheses in target such as Wikipedia URLs or
	// javascript:alert(1)).
	markdownLinkRe = regexp.MustCompile(`\[([^\]]+)\]\(((?:[^()\n]|\([^()\n]*\))*)\)`)
)

// ValidateRequestType checks that raw matches one of the 6 canonical client
// request categories supported by Reqora.
func ValidateRequestType(raw string) (RequestType, error) {
	switch RequestType(strings.TrimSpace(raw)) {
	case TypeBugReport,
		TypeFeatureRequest,
		TypeQuickFix,
		TypeImprovement,
		TypeGeneralConcern,
		TypeOther:
		return RequestType(strings.TrimSpace(raw)), nil
	default:
		return "", &ValidationError{
			Message: "Request type must be one of: bug_report, feature_request, quick_fix, improvement, general_concern, or other.",
		}
	}
}

// ValidateRequestStatus checks that raw matches one of the 6 finalized Kanban
// workflow statuses.
func ValidateRequestStatus(raw string) (RequestStatus, error) {
	switch RequestStatus(strings.TrimSpace(raw)) {
	case StatusSubmitted,
		StatusUnderReview,
		StatusInProgress,
		StatusReadyForTesting,
		StatusCompleted,
		StatusDeclined:
		return RequestStatus(strings.TrimSpace(raw)), nil
	default:
		return "", &ValidationError{
			Message: "Request status must be one of: submitted, under_review, in_progress, ready_for_testing, completed, or declined.",
		}
	}
}

// ValidateStatusTransition validates a Kanban workflow status move and its
// companion decline_reason rule:
//   - Moving to "declined" requires a trimmed, non-empty explanation of 1..2000
//     runes (matching PostgreSQL chk_requests_decline_reason).
//   - Moving to any other status rejects a non-empty decline_reason and returns
//     nil so PostgreSQL clears any previous decline explanation.
func ValidateStatusTransition(rawStatus string, rawDeclineReason *string) (RequestStatus, *string, error) {
	status, err := ValidateRequestStatus(rawStatus)
	if err != nil {
		return "", nil, err
	}

	if status == StatusDeclined {
		if rawDeclineReason == nil {
			return "", nil, &ValidationError{Message: "A written explanation is required when declining a request."}
		}
		normalized := strings.ReplaceAll(*rawDeclineReason, "\r\n", "\n")
		normalized = strings.ReplaceAll(normalized, "\r", "\n")
		cleaned := strings.TrimSpace(stripControlChars(normalized, true))
		n := utf8.RuneCountInString(cleaned)
		if n == 0 {
			return "", nil, &ValidationError{Message: "A written explanation is required when declining a request."}
		}
		if n > MaxDeclineReasonRunes {
			return "", nil, &ValidationError{Message: "Decline explanation must be 2000 characters or fewer."}
		}
		return status, &cleaned, nil
	}

	if rawDeclineReason != nil {
		cleaned := strings.TrimSpace(stripControlChars(*rawDeclineReason, true))
		if cleaned != "" {
			return "", nil, &ValidationError{Message: "Decline explanation is only allowed when setting status to declined."}
		}
	}
	return status, nil, nil
}

// ParseSinceParam parses an optional RFC3339 or RFC3339Nano catch-up timestamp
// query parameter and normalizes it to UTC. Empty strings return nil.
func ParseSinceParam(raw string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		return nil, &ValidationError{Message: "The since parameter must be a valid RFC3339 timestamp."}
	}
	utc := parsed.UTC()
	return &utc, nil
}

// NormalizeTitle strips unsafe control characters, trims surrounding
// whitespace, and enforces PostgreSQL's chk_requests_title bounds (1..200 runes).
func NormalizeTitle(raw string) (string, error) {
	cleaned := stripControlChars(raw, false)
	trimmed := strings.TrimSpace(cleaned)
	n := utf8.RuneCountInString(trimmed)
	if n == 0 {
		return "", &ValidationError{Message: "Request title is required."}
	}
	if n > MaxTitleRunes {
		return "", &ValidationError{Message: "Request title must be 200 characters or fewer."}
	}
	return trimmed, nil
}

// ValidateReferenceURL validates an optional reference URL strictly as an inert
// http:// or https:// URL without embedded userinfo, whitespace, or control
// characters. It never performs any outbound network or DNS request (zero SSRF).
// A nil or whitespace-only input normalizes to nil.
func ValidateReferenceURL(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > MaxReferenceURLRunes {
		return nil, &ValidationError{Message: "Reference URL must be 2048 characters or fewer."}
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return nil, &ValidationError{Message: "Reference URL must not contain spaces or control characters."}
		}
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, &ValidationError{Message: "Reference URL must be a valid http:// or https:// URL."}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, &ValidationError{Message: "Reference URL must start with http:// or https://."}
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return nil, &ValidationError{Message: "Reference URL must include a valid hostname."}
	}
	if parsed.User != nil {
		return nil, &ValidationError{Message: "Reference URL must not contain embedded credentials."}
	}

	return &trimmed, nil
}

// SanitizeMarkdownDescription normalizes line endings, strips unsafe control
// characters, removes raw HTML tags/comments and dangerous script/style/iframe
// blocks outside code spans/fenced blocks, neutralizes Markdown image embeds
// and non-http(s) Markdown link schemes, and validates that the resulting
// description satisfies PostgreSQL's chk_requests_description bounds (1..10000).
func SanitizeMarkdownDescription(raw string) (string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = stripControlChars(normalized, true)

	cleaned := sanitizeMarkdownPreservingCode(normalized)
	trimmed := strings.TrimSpace(cleaned)

	n := utf8.RuneCountInString(trimmed)
	if n == 0 {
		return "", &ValidationError{Message: "Request description is required."}
	}
	if n > MaxDescriptionRunes {
		return "", &ValidationError{Message: "Request description must be 10000 characters or fewer."}
	}
	return trimmed, nil
}

// SanitizeCommentBody normalizes line endings, strips unsafe control
// characters, removes raw HTML tags/comments and dangerous script/style/iframe
// blocks outside code spans/fenced blocks, neutralizes Markdown image embeds
// and non-http(s) Markdown link schemes, and validates that the resulting
// comment satisfies PostgreSQL's chk_request_comments_body bounds (1..4000).
func SanitizeCommentBody(raw string) (string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = stripControlChars(normalized, true)

	cleaned := sanitizeMarkdownPreservingCode(normalized)
	trimmed := strings.TrimSpace(cleaned)

	n := utf8.RuneCountInString(trimmed)
	if n == 0 {
		return "", &ValidationError{Message: "Comment body is required."}
	}
	if n > MaxCommentBodyRunes {
		return "", &ValidationError{Message: "Comment body must be 4000 characters or fewer."}
	}
	return trimmed, nil
}

// sanitizeMarkdownPreservingCode splits raw Markdown across fenced code blocks
// (```...```) so prose lines are sanitized while literal code block lines
// remain untouched (clients render fenced code purely as escaped text).
func sanitizeMarkdownPreservingCode(input string) string {
	lines := strings.Split(input, "\n")
	var out []string
	var proseBuf []string
	inFence := false

	flushProse := func() {
		if len(proseBuf) == 0 {
			return
		}
		sanitized := sanitizeInlinePreservingBackticks(strings.Join(proseBuf, "\n"))
		out = append(out, sanitized)
		proseBuf = proseBuf[:0]
	}

	for _, line := range lines {
		trimmedLeft := strings.TrimLeft(line, " ")
		leadingSpaces := len(line) - len(trimmedLeft)
		if leadingSpaces <= 3 && strings.HasPrefix(trimmedLeft, "```") {
			if !inFence {
				flushProse()
				inFence = true
				// Sanitize any raw HTML smuggled into the fence info string.
				info := strings.TrimSpace(strings.TrimPrefix(trimmedLeft, "```"))
				info = stripHTMLTags(info)
				if info != "" {
					out = append(out, "```"+info)
				} else {
					out = append(out, "```")
				}
			} else {
				inFence = false
				out = append(out, "```")
			}
			continue
		}

		if inFence {
			out = append(out, line)
		} else {
			proseBuf = append(proseBuf, line)
		}
	}

	flushProse()
	return strings.Join(out, "\n")
}

// sanitizeInlinePreservingBackticks sanitizes non-code prose while preserving
// balanced inline backtick code spans (`...`) verbatim.
func sanitizeInlinePreservingBackticks(segment string) string {
	var b strings.Builder
	b.Grow(len(segment))

	i := 0
	for i < len(segment) {
		tickIdx := strings.IndexByte(segment[i:], '`')
		if tickIdx == -1 {
			b.WriteString(sanitizeProseChunk(segment[i:]))
			break
		}

		// Sanitize prose preceding the backtick run.
		if tickIdx > 0 {
			b.WriteString(sanitizeProseChunk(segment[i : i+tickIdx]))
		}
		start := i + tickIdx
		tickLen := 0
		for start+tickLen < len(segment) && segment[start+tickLen] == '`' {
			tickLen++
		}
		delimiter := segment[start : start+tickLen]
		closeRel := strings.Index(segment[start+tickLen:], delimiter)
		if closeRel == -1 {
			// Unmatched backticks: treat remainder as prose.
			b.WriteString(delimiter)
			i = start + tickLen
			continue
		}
		end := start + tickLen + closeRel + tickLen
		b.WriteString(segment[start:end])
		i = end
	}

	return b.String()
}

// sanitizeProseChunk strips raw HTML tags/comments, neutralizes Markdown image
// embeds, and strips non-http(s) Markdown link protocols from a prose segment.
func sanitizeProseChunk(chunk string) string {
	if chunk == "" {
		return ""
	}

	// Preserve valid http(s) autolinks as plain URLs before stripping raw HTML tags.
	s := httpAutolinkRe.ReplaceAllStringFunc(chunk, func(match string) string {
		sub := httpAutolinkRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return ""
		}
		candidate := sub[1]
		if safe, err := ValidateReferenceURL(&candidate); err == nil && safe != nil {
			return *safe
		}
		return ""
	})

	// Neutralize Markdown images ![alt](url) -> alt (v1 disallows embedded images).
	s = markdownImageRe.ReplaceAllString(s, "$1")

	// Sanitize Markdown links [label](target) allowing strictly validated http(s) URLs.
	s = markdownLinkRe.ReplaceAllStringFunc(s, func(match string) string {
		sub := markdownLinkRe.FindStringSubmatch(match)
		if len(sub) < 3 {
			return match
		}
		label := sub[1]
		rawTarget := extractMarkdownLinkTarget(sub[2])
		if safeURL, ok := sanitizeMarkdownLinkTarget(rawTarget); ok {
			return "[" + label + "](" + safeURL + ")"
		}
		return label
	})

	// Strip HTML comments, dangerous element blocks, and remaining raw HTML tags.
	s = stripHTMLTags(s)

	return s
}

// stripHTMLTags iteratively removes HTML comments, dangerous element blocks,
// and raw HTML tags until stable so nested obfuscation (e.g. <scr<script>ipt>)
// cannot survive sanitization.
func stripHTMLTags(input string) string {
	s := input
	for pass := 0; pass < 8; pass++ {
		prev := s
		s = htmlCommentRe.ReplaceAllString(s, "")
		s = dangerousHTMLBlockRe.ReplaceAllString(s, "")
		s = dangerousHTMLOpenRe.ReplaceAllString(s, "")
		s = rawHTMLTagRe.ReplaceAllString(s, "")
		if s == prev {
			break
		}
	}
	return s
}

// extractMarkdownLinkTarget trims optional surrounding angle brackets and
// trailing link title quotes from a Markdown link destination.
func extractMarkdownLinkTarget(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "<") {
		if end := strings.IndexByte(trimmed, '>'); end > 1 {
			return strings.TrimSpace(trimmed[1:end])
		}
	}
	// Strip optional Markdown title suffix (e.g. https://example.com "Title").
	if idx := strings.IndexAny(trimmed, " \t"); idx != -1 {
		trimmed = trimmed[:idx]
	}
	return strings.TrimSpace(trimmed)
}

// sanitizeMarkdownLinkTarget validates a Markdown link destination against the
// strict http(s)-only URL rule after unescaping HTML entities to defeat
// obfuscated schemes like java&#x09;script:alert(1).
func sanitizeMarkdownLinkTarget(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	unescaped := html.UnescapeString(raw)
	candidate := strings.TrimSpace(unescaped)
	safe, err := ValidateReferenceURL(&candidate)
	if err != nil || safe == nil {
		return "", false
	}
	return *safe, true
}

// stripControlChars removes ASCII control characters from raw. When allowNewlines
// is true, '\n' and '\t' are preserved for Markdown formatting; otherwise they
// are converted to spaces for single-line titles.
func stripControlChars(raw string, allowNewlines bool) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r == 0 || r == 0x7f {
			continue
		}
		if r < 0x20 {
			if allowNewlines && (r == '\n' || r == '\t') {
				b.WriteRune(r)
			} else if !allowNewlines && (r == '\n' || r == '\r' || r == '\t') {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
