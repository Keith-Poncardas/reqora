// Package audit provides the append-only security and administrative audit log
// domain types, metadata redaction helpers, and PostgreSQL persistence writer
// for Reqora's audit_logs table.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"reqora/backend/internal/logger"
)

// EventType identifies a structured dot-code security or administrative event
// persisted in audit_logs.event_type.
type EventType string

const (
	// Authentication lifecycle audit events.
	EventAuthLoginSuccess EventType = "auth.login_success"
	EventAuthLoginFailure EventType = "auth.login_failure"
	EventAuthLogout       EventType = "auth.logout"

	// RBAC and project lifecycle audit events.
	EventRoleChanged       EventType = "role.changed"
	EventProjectCreated    EventType = "project.created"
	EventProjectUpdated    EventType = "project.updated"
	EventProjectArchived   EventType = "project.archived"
	EventProjectUnarchived EventType = "project.unarchived"
	EventProjectDeleted    EventType = "project.deleted"

	// Project invite and client access approval audit events.
	EventInviteCreated   EventType = "invite.created"
	EventInviteRotated   EventType = "invite.rotated"
	EventInviteRevoked   EventType = "invite.revoked"
	EventAccessRequested EventType = "access.requested"
	EventAccessApproved  EventType = "access.approved"
	EventAccessDeclined  EventType = "access.declined"

	// Project membership audit events.
	EventMemberAdded   EventType = "member.added"
	EventMemberRemoved EventType = "member.removed"

	// Client request lifecycle audit events.
	EventRequestCreated        EventType = "request.created"
	EventRequestUpdated        EventType = "request.updated"
	EventRequestWithdrawn      EventType = "request.withdrawn"
	EventRequestStatusChanged  EventType = "request.status_changed"
	EventRequestCommentCreated EventType = "request.comment_created"
	EventRequestCommentDeleted EventType = "request.comment_deleted"

	// Defense-in-depth security enforcement audit events.
	EventSecurityRateLimitExceeded EventType = "security.rate_limit_exceeded"
	EventSecurityCSRFFailed        EventType = "security.csrf_failed"
	EventSecurityInvalidOrigin     EventType = "security.invalid_origin"
	EventSecurityTurnstileFailed   EventType = "security.turnstile_failed"
	EventSecurityWSTicketInvalid   EventType = "security.ws_ticket_invalid"
	EventSecurityAlertSent         EventType = "security.alert_sent"

	// Administrative operational verification events.
	EventAdminEmailTest EventType = "admin.email_test"
)

const (
	// MaxEventTypeLength matches chk_audit_logs_event_type in PostgreSQL.
	MaxEventTypeLength = 100
	// MaxUserAgentRunes matches chk_audit_logs_user_agent in PostgreSQL.
	MaxUserAgentRunes = 512
	// MaxMetadataBytes caps serialized JSONB metadata to prevent row bloat.
	MaxMetadataBytes = 8192

	redactedPlaceholder = "[REDACTED]"
)

// sensitiveKeySubstrings lists lowercase substrings whose metadata keys must
// always be redacted before serialization into audit_logs.metadata.
var sensitiveKeySubstrings = []string{
	"password",
	"passwd",
	"secret",
	"token",
	"cookie",
	"authorization",
	"csrf",
	"dsn",
	"api_key",
	"apikey",
	"private_key",
	"session",
	"ticket",
	"smtp_pass",
}

// Event describes a single immutable record to append to audit_logs.
type Event struct {
	ActorID    *uuid.UUID
	ProjectID  *uuid.UUID
	EventType  EventType
	TargetType string
	TargetID   *uuid.UUID
	IPAddress  *netip.Addr
	UserAgent  string
	Metadata   map[string]any
	CreatedAt  time.Time
}

// Recorder defines the append-only persistence contract for audit events.
// By design, no Update or Delete operations exist on this interface.
type Recorder interface {
	Record(ctx context.Context, event Event) error
}

// ValidateEventType checks that eventType is non-empty after trimming and
// within PostgreSQL's chk_audit_logs_event_type length constraint.
func ValidateEventType(eventType EventType) (string, error) {
	trimmed := strings.TrimSpace(string(eventType))
	if trimmed == "" {
		return "", errors.New("audit event_type is required")
	}
	if utf8.RuneCountInString(trimmed) > MaxEventTypeLength {
		return "", fmt.Errorf("audit event_type exceeds %d characters", MaxEventTypeLength)
	}
	return trimmed, nil
}

// TruncateUserAgent trims whitespace and truncates ua safely on UTF-8 rune
// boundaries to at most MaxUserAgentRunes characters so PostgreSQL never
// rejects invalid byte sequences or oversized User-Agent headers.
func TruncateUserAgent(ua string) string {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return ""
	}
	if utf8.RuneCountInString(trimmed) <= MaxUserAgentRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return string(runes[:MaxUserAgentRunes])
}

// NormalizeIP returns an unmapped canonical IP string pointer suitable for a
// PostgreSQL inet column, or nil when addr is nil or invalid.
func NormalizeIP(addr *netip.Addr) *string {
	if addr == nil || !addr.IsValid() {
		return nil
	}
	s := addr.Unmap().String()
	return &s
}

// SanitizeMetadata recursively redacts sensitive keys and embedded PostgreSQL
// credentials from metadata, then serializes it to JSON bounded by
// MaxMetadataBytes. A nil or empty map serializes to "{}".
func SanitizeMetadata(metadata map[string]any) ([]byte, error) {
	if len(metadata) == 0 {
		return []byte("{}"), nil
	}

	cleaned := sanitizeMap(metadata, 0)
	encoded, err := json.Marshal(cleaned)
	if err != nil {
		return nil, fmt.Errorf("marshal sanitized audit metadata: %w", err)
	}
	if len(encoded) > MaxMetadataBytes {
		return []byte(`{"_truncated":true}`), nil
	}
	return encoded, nil
}

// sanitizeMap recursively cleans map entries while guarding recursion depth.
func sanitizeMap(m map[string]any, depth int) map[string]any {
	if depth > 8 {
		return map[string]any{"_truncated": true}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if isSensitiveKey(k) {
			out[k] = redactedPlaceholder
			continue
		}
		out[k] = sanitizeValue(v, depth+1)
	}
	return out
}

// sanitizeValue recursively cleans nested maps, slices, and strings.
func sanitizeValue(v any, depth int) any {
	switch val := v.(type) {
	case map[string]any:
		return sanitizeMap(val, depth)
	case []any:
		if depth > 8 {
			return redactedPlaceholder
		}
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = sanitizeValue(elem, depth+1)
		}
		return out
	case []string:
		out := make([]string, len(val))
		for i, s := range val {
			out[i] = redactStringValue(s)
		}
		return out
	case string:
		return redactStringValue(val)
	default:
		return v
	}
}

// isSensitiveKey reports whether key matches any configured sensitive substring.
func isSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// redactStringValue strips embedded PostgreSQL DSN credentials from arbitrary
// string values using logger.RedactDSN on matching tokens.
func redactStringValue(raw string) string {
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "postgres://") &&
		!strings.Contains(lower, "postgresql://") &&
		!strings.Contains(lower, "password=") {
		return raw
	}

	fields := strings.Fields(raw)
	for i, f := range fields {
		fl := strings.ToLower(f)
		if strings.HasPrefix(fl, "postgres://") || strings.HasPrefix(fl, "postgresql://") || strings.Contains(fl, "password=") {
			fields[i] = logger.RedactDSN(f)
		}
	}
	return strings.Join(fields, " ")
}
