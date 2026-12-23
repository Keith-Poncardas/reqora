// Package auth implements exclusive Google OAuth 2.0 authentication (state,
// PKCE S256, OIDC nonce and RS256 JWKS verification), automatic OWNER_EMAIL
// bootstrap, SHA-256 hashed server-side sessions, user settings management,
// and strictly non-production CI OAuth stub handlers for Reqora.
package auth

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// GlobalRole identifies a user's platform-level RBAC role matching PostgreSQL's
// chk_users_global_role constraint.
type GlobalRole string

const (
	// RoleOwner has full platform administrative control.
	RoleOwner GlobalRole = "owner"
	// RoleDeveloper collaborates on assigned projects and manages Kanban work.
	RoleDeveloper GlobalRole = "developer"
	// RoleClient accesses approved projects and submits/tracks requests.
	RoleClient GlobalRole = "client"
)

const (
	// maxFullNameRunes matches chk_users_full_name in PostgreSQL.
	maxFullNameRunes = 200
	// maxAvatarURLLength matches chk_users_avatar_url in PostgreSQL.
	maxAvatarURLLength = 2048
	// maxNextPathLength caps post-login redirect paths to prevent abuse.
	maxNextPathLength = 512
	// maxOnboardingStepLength matches chk_users_onboarding_current_step in PostgreSQL.
	maxOnboardingStepLength = 64
	// DefaultOnboardingTourVersion is the initial client guided onboarding version.
	DefaultOnboardingTourVersion int16 = 1
)

// OnboardingStatus represents a client's persisted guided onboarding progress
// matching PostgreSQL's chk_users_onboarding_status constraint.
type OnboardingStatus string

const (
	// OnboardingNotStarted indicates a newly registered client has not started the tour.
	OnboardingNotStarted OnboardingStatus = "not_started"
	// OnboardingInProgress indicates a client is partway through the required steps.
	OnboardingInProgress OnboardingStatus = "in_progress"
	// OnboardingCompleted indicates the client finished all required steps (or was grandfathered).
	OnboardingCompleted OnboardingStatus = "completed"
)

// Sentinel errors returned by auth repository, OIDC verification, and service
// operations so handlers map failures to safe client responses.
var (
	ErrSessionNotFound         = errors.New("session not found or expired")
	ErrEmailConflict           = errors.New("email already associated with another account")
	ErrOAuthNotConfigured      = errors.New("google oauth credentials are not configured")
	ErrInvalidIdentity         = errors.New("invalid google identity claims")
	ErrInvalidOAuthTx          = errors.New("invalid or expired oauth transaction")
	ErrInvalidOIDCToken        = errors.New("invalid google id token")
	ErrOIDCExchangeFailed      = errors.New("google token exchange failed")
	ErrEmailNotVerified        = errors.New("google account email is not verified")
	ErrUserNotFound            = errors.New("user not found")
	ErrInvalidOnboardingUpdate = errors.New("invalid onboarding update payload")
	ErrOnboardingForbidden     = errors.New("client onboarding is restricted to client accounts")
)

// UserOnboarding captures a user's persisted guided onboarding state.
type UserOnboarding struct {
	Status      OnboardingStatus
	CurrentStep *string
	TourVersion int16
	CompletedAt *time.Time
}

// UpdateOnboardingParams holds validated fields for PATCH /api/users/me/onboarding.
type UpdateOnboardingParams struct {
	Status      OnboardingStatus
	CurrentStep *string
	TourVersion int16
}

// User represents a row in the users table backed exclusively by Google OAuth.
type User struct {
	ID                        uuid.UUID
	GoogleSub                 string
	Email                     string
	FullName                  string
	AvatarURL                 string
	GlobalRole                GlobalRole
	EmailNotificationsEnabled bool
	Onboarding                UserOnboarding
	LastLoginAt               *time.Time
	CreatedAt                 time.Time
	UpdatedAt                 time.Time
}

// Session represents a server-side session row storing SHA-256 token digests.
type Session struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	TokenHash      string
	CSRFSecretHash string
	IPAddress      *netip.Addr
	UserAgent      string
	LastSeenAt     time.Time
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	CreatedAt      time.Time
}

// AuthenticatedSession pairs a validated Session with its owning User.
type AuthenticatedSession struct {
	Session Session
	User    User
}

// GoogleIdentity carries verified profile claims obtained from Google OIDC
// (or the strictly non-production CI OAuth test stub).
type GoogleIdentity struct {
	GoogleSub string
	Email     string
	FullName  string
	AvatarURL string
}

// UserOnboardingDTO is the sanitized JSON representation of a user's guided
// onboarding state returned inside UserDTO.
type UserOnboardingDTO struct {
	Status      OnboardingStatus `json:"status"`
	CurrentStep *string          `json:"current_step"`
	TourVersion int16            `json:"tour_version"`
	CompletedAt *time.Time       `json:"completed_at"`
}

// UserDTO is the sanitized JSON representation of a User returned by
// /api/auth/me, /api/users/me/settings, and /api/users/me/onboarding. It
// intentionally omits google_sub and any session or CSRF digests.
type UserDTO struct {
	ID                        string            `json:"id"`
	Email                     string            `json:"email"`
	FullName                  string            `json:"full_name"`
	AvatarURL                 string            `json:"avatar_url"`
	GlobalRole                GlobalRole        `json:"global_role"`
	EmailNotificationsEnabled bool              `json:"email_notifications_enabled"`
	Onboarding                UserOnboardingDTO `json:"onboarding"`
	LastLoginAt               *time.Time        `json:"last_login_at,omitempty"`
	CreatedAt                 time.Time         `json:"created_at"`
}

// ToDTO converts a domain User into its client-safe JSON representation.
func (u User) ToDTO() UserDTO {
	var lastLogin *time.Time
	if u.LastLoginAt != nil {
		utc := u.LastLoginAt.UTC()
		lastLogin = &utc
	}
	status := u.Onboarding.Status
	if status == "" {
		status = OnboardingNotStarted
	}
	tourVersion := u.Onboarding.TourVersion
	if tourVersion < 1 {
		tourVersion = DefaultOnboardingTourVersion
	}
	var currentStep *string
	if u.Onboarding.CurrentStep != nil && *u.Onboarding.CurrentStep != "" {
		stepCopy := *u.Onboarding.CurrentStep
		currentStep = &stepCopy
	}
	var completedAt *time.Time
	if u.Onboarding.CompletedAt != nil {
		utc := u.Onboarding.CompletedAt.UTC()
		completedAt = &utc
	}
	return UserDTO{
		ID:                        u.ID.String(),
		Email:                     u.Email,
		FullName:                  u.FullName,
		AvatarURL:                 u.AvatarURL,
		GlobalRole:                u.GlobalRole,
		EmailNotificationsEnabled: u.EmailNotificationsEnabled,
		Onboarding: UserOnboardingDTO{
			Status:      status,
			CurrentStep: currentStep,
			TourVersion: tourVersion,
			CompletedAt: completedAt,
		},
		LastLoginAt: lastLogin,
		CreatedAt:   u.CreatedAt.UTC(),
	}
}

// ValidateOnboardingStepID reports whether step is a valid snake_case
// onboarding step identifier matching chk_users_onboarding_current_step.
func ValidateOnboardingStepID(step string) bool {
	if len(step) == 0 || len(step) > maxOnboardingStepLength {
		return false
	}
	for i := 0; i < len(step); i++ {
		c := step[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '_' {
			return false
		}
	}
	return true
}

// SanitizeNextPath validates an optional post-login redirect target and
// rejects open-redirect vectors (external URLs, protocol-relative URLs,
// backslashes, control characters, and /api/* paths), defaulting to "/".
func SanitizeNextPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxNextPathLength {
		return "/"
	}
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/\\") {
		return "/"
	}
	if strings.ContainsRune(trimmed, '\\') {
		return "/"
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Scheme != "" || parsed.User != nil {
		return "/"
	}
	if parsed.Path == "/api" || strings.HasPrefix(parsed.Path, "/api/") {
		return "/"
	}
	return trimmed
}

// NormalizeGoogleIdentity validates and normalizes verified Google identity
// claims so they satisfy PostgreSQL constraints on the users table.
func NormalizeGoogleIdentity(in GoogleIdentity) (GoogleIdentity, error) {
	sub := strings.TrimSpace(in.GoogleSub)
	if sub == "" || utf8.RuneCountInString(sub) > 255 {
		return GoogleIdentity{}, ErrInvalidIdentity
	}

	email := strings.ToLower(strings.TrimSpace(in.Email))
	if len(email) < 3 || len(email) > 320 || !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\r\n") {
		return GoogleIdentity{}, ErrInvalidIdentity
	}

	fullName := strings.TrimSpace(in.FullName)
	if fullName == "" {
		local, _, _ := strings.Cut(email, "@")
		fullName = strings.TrimSpace(local)
	}
	if fullName == "" {
		fullName = "Reqora User"
	}
	if utf8.RuneCountInString(fullName) > maxFullNameRunes {
		fullName = string([]rune(fullName)[:maxFullNameRunes])
	}

	avatarURL := strings.TrimSpace(in.AvatarURL)
	if avatarURL != "" {
		if len(avatarURL) > maxAvatarURLLength || !isSafeHTTPURL(avatarURL) {
			// Drop malformed/non-http(s) avatar URLs cleanly rather than failing login.
			avatarURL = ""
		}
	}

	return GoogleIdentity{
		GoogleSub: sub,
		Email:     email,
		FullName:  fullName,
		AvatarURL: avatarURL,
	}, nil
}

// isSafeHTTPURL reports whether raw is an http:// or https:// URL with a host.
func isSafeHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	return (scheme == "https" || scheme == "http") && parsed.Host != "" && parsed.User == nil
}
