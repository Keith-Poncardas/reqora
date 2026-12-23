package auth

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"reqora/backend/internal/audit"
	"reqora/backend/internal/id"
)

// UpsertUserResult captures the outcome of upserting a Google-authenticated user.
type UpsertUserResult struct {
	User            User
	IsNew           bool
	PromotedToOwner bool
}

// CreateSessionParams holds the hashed credentials and metadata required to
// persist a new server-side session row.
type CreateSessionParams struct {
	UserID         uuid.UUID
	TokenHash      string
	CSRFSecretHash string
	IPAddress      *netip.Addr
	UserAgent      string
	Now            time.Time
	ExpiresAt      time.Time
}

// Repository defines the persistence contract for users and hashed sessions.
type Repository interface {
	UpsertGoogleUser(ctx context.Context, identity GoogleIdentity, ownerEmail string, now time.Time) (UpsertUserResult, error)
	CreateSession(ctx context.Context, params CreateSessionParams) (Session, error)
	GetActiveSessionByTokenHash(ctx context.Context, tokenHash string, now time.Time, idleTTL time.Duration) (AuthenticatedSession, error)
	TouchSessionLastSeen(ctx context.Context, sessionID uuid.UUID, now time.Time) error
	UpdateSessionCSRFHash(ctx context.Context, sessionID uuid.UUID, csrfSecretHash string) error
	RevokeSession(ctx context.Context, sessionID uuid.UUID, now time.Time) error
	RevokeAllUserSessions(ctx context.Context, userID uuid.UUID, now time.Time) error
	UpdateEmailNotifications(ctx context.Context, userID uuid.UUID, enabled bool, now time.Time) (User, error)
	UpdateOnboarding(ctx context.Context, userID uuid.UUID, params UpdateOnboardingParams, now time.Time) (User, error)
}

// userColumns lists the exact 14 columns selected/returned for every users query
// so scanUser stays guaranteed in lockstep with SQL projections.
const userColumns = `id, google_sub, email, full_name, avatar_url, global_role,
		email_notifications_enabled, onboarding_status, onboarding_current_step,
		onboarding_tour_version, onboarding_completed_at, last_login_at, created_at, updated_at`

// scanUser scans a single row matching userColumns into a domain User.
func scanUser(row pgx.Row) (User, error) {
	var u User
	var roleStr string
	var onboardingStatusStr string
	err := row.Scan(
		&u.ID,
		&u.GoogleSub,
		&u.Email,
		&u.FullName,
		&u.AvatarURL,
		&roleStr,
		&u.EmailNotificationsEnabled,
		&onboardingStatusStr,
		&u.Onboarding.CurrentStep,
		&u.Onboarding.TourVersion,
		&u.Onboarding.CompletedAt,
		&u.LastLoginAt,
		&u.CreatedAt,
		&u.UpdatedAt,
	)
	if err != nil {
		return User{}, err
	}
	u.GlobalRole = GlobalRole(roleStr)
	u.Onboarding.Status = OnboardingStatus(onboardingStatusStr)
	return u, nil
}

// PostgresRepository persists Reqora users and hashed sessions in PostgreSQL
// using strictly parameterized queries safe for Neon's PgBouncer pooler.
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository creates a Repository backed by pool.
func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("auth repository requires a non-nil pgxpool.Pool")
	}
	return &PostgresRepository{pool: pool}, nil
}

// UpsertGoogleUser inserts a new user on first Google sign-in (bootstrapping
// global_role='owner' when email matches normalized ownerEmail, otherwise
// 'client') or updates Google profile metadata for an existing google_sub
// without overwriting promoted roles.
func (r *PostgresRepository) UpsertGoogleUser(ctx context.Context, identity GoogleIdentity, ownerEmail string, now time.Time) (UpsertUserResult, error) {
	normIdentity, err := NormalizeGoogleIdentity(identity)
	if err != nil {
		return UpsertUserResult{}, err
	}
	normOwner := strings.ToLower(strings.TrimSpace(ownerEmail))
	ts := now.UTC()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return UpsertUserResult{}, fmt.Errorf("begin upsert user tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	existing, err := scanUser(tx.QueryRow(ctx, `
		SELECT `+userColumns+`
		FROM users
		WHERE google_sub = $1
		FOR UPDATE
	`, normIdentity.GoogleSub))

	if err == nil {
		nextRole := existing.GlobalRole
		promoted := false

		// Promote a returning user matching OWNER_EMAIL only if no owner exists yet.
		if normOwner != "" && existing.GlobalRole != RoleOwner && normIdentity.Email == normOwner {
			var ownerExists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE global_role = 'owner')`).Scan(&ownerExists); err != nil {
				return UpsertUserResult{}, fmt.Errorf("check existing owner: %w", err)
			}
			if !ownerExists {
				nextRole = RoleOwner
				promoted = true
			}
		}

		updated, err := scanUser(tx.QueryRow(ctx, `
			UPDATE users
			SET email = $2,
			    full_name = $3,
			    avatar_url = $4,
			    global_role = $5,
			    last_login_at = $6,
			    updated_at = $6
			WHERE id = $1
			RETURNING `+userColumns+`
		`, existing.ID, normIdentity.Email, normIdentity.FullName, normIdentity.AvatarURL, string(nextRole), ts))
		if err != nil {
			if isEmailUniqueViolation(err) {
				return UpsertUserResult{}, ErrEmailConflict
			}
			return UpsertUserResult{}, fmt.Errorf("update google user: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return UpsertUserResult{}, fmt.Errorf("commit update user tx: %w", err)
		}
		return UpsertUserResult{User: updated, IsNew: false, PromotedToOwner: promoted}, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return UpsertUserResult{}, fmt.Errorf("query user by google_sub: %w", err)
	}

	role := RoleClient
	if normOwner != "" && normIdentity.Email == normOwner {
		role = RoleOwner
	}

	newID, err := id.NewV7()
	if err != nil {
		return UpsertUserResult{}, fmt.Errorf("generate user uuidv7: %w", err)
	}

	created, err := scanUser(tx.QueryRow(ctx, `
		INSERT INTO users (
			id, google_sub, email, full_name, avatar_url, global_role,
			email_notifications_enabled, last_login_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, true, $7, $7, $7)
		RETURNING `+userColumns+`
	`, newID, normIdentity.GoogleSub, normIdentity.Email, normIdentity.FullName, normIdentity.AvatarURL, string(role), ts))
	if err != nil {
		if isEmailUniqueViolation(err) {
			return UpsertUserResult{}, ErrEmailConflict
		}
		return UpsertUserResult{}, fmt.Errorf("insert google user: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return UpsertUserResult{}, fmt.Errorf("commit insert user tx: %w", err)
	}
	return UpsertUserResult{User: created, IsNew: true, PromotedToOwner: false}, nil
}

// CreateSession inserts a new server-side session storing only SHA-256 token
// and CSRF digests.
func (r *PostgresRepository) CreateSession(ctx context.Context, params CreateSessionParams) (Session, error) {
	sessionID, err := id.NewV7()
	if err != nil {
		return Session{}, fmt.Errorf("generate session uuidv7: %w", err)
	}

	ipStr := audit.NormalizeIP(params.IPAddress)
	ua := audit.TruncateUserAgent(params.UserAgent)
	var uaPtr *string
	if ua != "" {
		uaPtr = &ua
	}

	ts := params.Now.UTC()
	exp := params.ExpiresAt.UTC()

	var sess Session
	var ipOut *string
	var uaOut *string
	err = r.pool.QueryRow(ctx, `
		INSERT INTO sessions (
			id, user_id, token_hash, csrf_secret_hash, ip_address, user_agent,
			last_seen_at, expires_at, created_at
		)
		VALUES ($1, $2, $3, $4, $5::inet, $6, $7, $8, $7)
		RETURNING id, user_id, token_hash, csrf_secret_hash, host(ip_address),
		          user_agent, last_seen_at, expires_at, revoked_at, created_at
	`, sessionID, params.UserID, params.TokenHash, params.CSRFSecretHash, ipStr, uaPtr, ts, exp).Scan(
		&sess.ID,
		&sess.UserID,
		&sess.TokenHash,
		&sess.CSRFSecretHash,
		&ipOut,
		&uaOut,
		&sess.LastSeenAt,
		&sess.ExpiresAt,
		&sess.RevokedAt,
		&sess.CreatedAt,
	)
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}

	sess.IPAddress = parseOptionalIP(ipOut)
	if uaOut != nil {
		sess.UserAgent = *uaOut
	}
	return sess, nil
}

// GetActiveSessionByTokenHash resolves an active, non-revoked, non-expired,
// and within-idle-window session alongside its owning user.
func (r *PostgresRepository) GetActiveSessionByTokenHash(ctx context.Context, tokenHash string, now time.Time, idleTTL time.Duration) (AuthenticatedSession, error) {
	ts := now.UTC()
	idleCutoff := ts.Add(-idleTTL)

	var out AuthenticatedSession
	var ipOut *string
	var uaOut *string
	var roleStr string
	var onboardingStatusStr string

	err := r.pool.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.token_hash, s.csrf_secret_hash, host(s.ip_address),
		       s.user_agent, s.last_seen_at, s.expires_at, s.revoked_at, s.created_at,
		       u.id, u.google_sub, u.email, u.full_name, u.avatar_url, u.global_role,
		       u.email_notifications_enabled, u.onboarding_status, u.onboarding_current_step,
		       u.onboarding_tour_version, u.onboarding_completed_at, u.last_login_at, u.created_at, u.updated_at
		FROM sessions s
		INNER JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > $2
		  AND s.last_seen_at >= $3
	`, tokenHash, ts, idleCutoff).Scan(
		&out.Session.ID,
		&out.Session.UserID,
		&out.Session.TokenHash,
		&out.Session.CSRFSecretHash,
		&ipOut,
		&uaOut,
		&out.Session.LastSeenAt,
		&out.Session.ExpiresAt,
		&out.Session.RevokedAt,
		&out.Session.CreatedAt,
		&out.User.ID,
		&out.User.GoogleSub,
		&out.User.Email,
		&out.User.FullName,
		&out.User.AvatarURL,
		&roleStr,
		&out.User.EmailNotificationsEnabled,
		&onboardingStatusStr,
		&out.User.Onboarding.CurrentStep,
		&out.User.Onboarding.TourVersion,
		&out.User.Onboarding.CompletedAt,
		&out.User.LastLoginAt,
		&out.User.CreatedAt,
		&out.User.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AuthenticatedSession{}, ErrSessionNotFound
		}
		return AuthenticatedSession{}, fmt.Errorf("lookup active session: %w", err)
	}

	out.Session.IPAddress = parseOptionalIP(ipOut)
	if uaOut != nil {
		out.Session.UserAgent = *uaOut
	}
	out.User.GlobalRole = GlobalRole(roleStr)
	out.User.Onboarding.Status = OnboardingStatus(onboardingStatusStr)
	return out, nil
}

// TouchSessionLastSeen updates last_seen_at for an active session to support
// sliding idle-timeout enforcement while callers throttle update frequency.
func (r *PostgresRepository) TouchSessionLastSeen(ctx context.Context, sessionID uuid.UUID, now time.Time) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE sessions
		SET last_seen_at = $2
		WHERE id = $1 AND revoked_at IS NULL
	`, sessionID, now.UTC())
	if err != nil {
		return fmt.Errorf("touch session last_seen_at: %w", err)
	}
	return nil
}

// UpdateSessionCSRFHash replaces csrf_secret_hash for an active session when
// lazily re-issuing a missing companion CSRF cookie on /api/auth/me.
func (r *PostgresRepository) UpdateSessionCSRFHash(ctx context.Context, sessionID uuid.UUID, csrfSecretHash string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE sessions
		SET csrf_secret_hash = $2
		WHERE id = $1 AND revoked_at IS NULL
	`, sessionID, csrfSecretHash)
	if err != nil {
		return fmt.Errorf("update session csrf hash: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSessionNotFound
	}
	return nil
}

// RevokeSession marks a single session as revoked immediately.
func (r *PostgresRepository) RevokeSession(ctx context.Context, sessionID uuid.UUID, now time.Time) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE sessions
		SET revoked_at = $2
		WHERE id = $1 AND revoked_at IS NULL
	`, sessionID, now.UTC())
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeAllUserSessions revokes every active session owned by userID.
func (r *PostgresRepository) RevokeAllUserSessions(ctx context.Context, userID uuid.UUID, now time.Time) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE sessions
		SET revoked_at = $2
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID, now.UTC())
	if err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}

// UpdateEmailNotifications updates the user's email_notifications_enabled mute
// toggle without allowing modifications to Google-synced profile columns.
func (r *PostgresRepository) UpdateEmailNotifications(ctx context.Context, userID uuid.UUID, enabled bool, now time.Time) (User, error) {
	updated, err := scanUser(r.pool.QueryRow(ctx, `
		UPDATE users
		SET email_notifications_enabled = $2,
		    updated_at = $3
		WHERE id = $1
		RETURNING `+userColumns+`
	`, userID, enabled, now.UTC()))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("update email notifications: %w", err)
	}
	return updated, nil
}

// UpdateOnboarding persists a client's guided onboarding progress or completion
// atomically while enforcing non-regressive completion semantics: once a user
// is completed for tour_version >= params.TourVersion, an in_progress update
// preserves the existing completed state unchanged.
func (r *PostgresRepository) UpdateOnboarding(ctx context.Context, userID uuid.UUID, params UpdateOnboardingParams, now time.Time) (User, error) {
	ts := now.UTC()
	var stepPtr *string
	if params.Status == OnboardingInProgress && params.CurrentStep != nil {
		trimmed := strings.TrimSpace(*params.CurrentStep)
		if trimmed != "" {
			stepPtr = &trimmed
		}
	}

	updated, err := scanUser(r.pool.QueryRow(ctx, `
		UPDATE users
		SET
			onboarding_status = CASE
				WHEN onboarding_status = 'completed' AND onboarding_tour_version >= $3 AND $2 = 'in_progress'
					THEN onboarding_status
				ELSE $2
			END,
			onboarding_current_step = CASE
				WHEN onboarding_status = 'completed' AND onboarding_tour_version >= $3 AND $2 = 'in_progress'
					THEN onboarding_current_step
				WHEN $2 = 'completed'
					THEN NULL
				ELSE $4
			END,
			onboarding_tour_version = CASE
				WHEN onboarding_status = 'completed' AND onboarding_tour_version >= $3 AND $2 = 'in_progress'
					THEN onboarding_tour_version
				ELSE GREATEST(onboarding_tour_version, $3)
			END,
			onboarding_completed_at = CASE
				WHEN onboarding_status = 'completed' AND onboarding_tour_version >= $3 AND $2 = 'in_progress'
					THEN onboarding_completed_at
				WHEN $2 = 'completed'
					THEN COALESCE(onboarding_completed_at, $5)
				ELSE NULL
			END,
			updated_at = CASE
				WHEN onboarding_status = 'completed' AND onboarding_tour_version >= $3 AND $2 = 'in_progress'
					THEN updated_at
				ELSE $5
			END
		WHERE id = $1
		RETURNING `+userColumns+`
	`, userID, string(params.Status), params.TourVersion, stepPtr, ts))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return User{}, ErrUserNotFound
		}
		return User{}, fmt.Errorf("update onboarding: %w", err)
	}
	return updated, nil
}

// isEmailUniqueViolation reports whether err is a PostgreSQL unique constraint
// violation on users.email.
func isEmailUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23505" && strings.Contains(strings.ToLower(pgErr.ConstraintName), "email")
}

// parseOptionalIP converts an optional canonical IP string from PostgreSQL's
// host(inet) function back into a *netip.Addr.
func parseOptionalIP(raw *string) *netip.Addr {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(*raw))
	if err != nil || !addr.IsValid() {
		return nil
	}
	unmapped := addr.Unmap()
	return &unmapped
}
