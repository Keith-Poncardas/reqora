-- +goose Up
-- Persist client guided onboarding progress and completion directly on users
-- (automatically inheriting reqora_app DML privileges) while atomically
-- grandfathering all pre-existing users as completed.

ALTER TABLE users
    ADD COLUMN onboarding_status text NOT NULL DEFAULT 'not_started'
        CONSTRAINT chk_users_onboarding_status CHECK (onboarding_status IN ('not_started', 'in_progress', 'completed')),
    ADD COLUMN onboarding_current_step text
        CONSTRAINT chk_users_onboarding_current_step CHECK (
            onboarding_current_step IS NULL
            OR (char_length(onboarding_current_step) BETWEEN 1 AND 64 AND onboarding_current_step ~ '^[a-z0-9_]+$')
        ),
    ADD COLUMN onboarding_tour_version smallint NOT NULL DEFAULT 1
        CONSTRAINT chk_users_onboarding_tour_version CHECK (onboarding_tour_version >= 1),
    ADD COLUMN onboarding_completed_at timestamptz,
    ADD CONSTRAINT chk_users_onboarding_completed_consistency CHECK (
        (onboarding_status = 'completed' AND onboarding_completed_at IS NOT NULL)
        OR (onboarding_status <> 'completed' AND onboarding_completed_at IS NULL)
    );

UPDATE users
SET onboarding_status = 'completed',
    onboarding_current_step = NULL,
    onboarding_tour_version = 1,
    onboarding_completed_at = COALESCE(last_login_at, created_at, now())
WHERE onboarding_status = 'not_started';

-- +goose Down
ALTER TABLE users
    DROP CONSTRAINT IF EXISTS chk_users_onboarding_completed_consistency,
    DROP COLUMN IF EXISTS onboarding_completed_at,
    DROP COLUMN IF EXISTS onboarding_tour_version,
    DROP COLUMN IF EXISTS onboarding_current_step,
    DROP COLUMN IF EXISTS onboarding_status;
