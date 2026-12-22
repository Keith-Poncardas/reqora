-- Reqora Least-Privilege Runtime Database Role Setup
--
-- Purpose:
--   Provisions and hardens the runtime application role (`reqora_app`) so the
--   API server can execute DML on domain tables, append-only INSERT/SELECT on
--   `audit_logs`, and ZERO DDL or migration-table mutations.
--
-- Usage (execute as database owner / migration role AFTER running `cmd/migrate up`):
--   1. Neon PostgreSQL:
--      - Create the `reqora_app` role in the Neon Console (which manages its
--        generated password cleanly), OR let this script create the role and
--        then set its password out-of-band:
--          ALTER ROLE reqora_app WITH PASSWORD '<strong-random-password>';
--      - Run this script against Neon's direct endpoint:
--          psql "$DATABASE_MIGRATION_URL" -f backend/scripts/setup_roles.sql
--   2. Local PostgreSQL:
--      - Run:
--          psql "$DATABASE_MIGRATION_URL" -f backend/scripts/setup_roles.sql
--          psql "$DATABASE_MIGRATION_URL" -c "ALTER ROLE reqora_app WITH PASSWORD 'dev_password';"
--
-- Never hardcode or commit role passwords in this file.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'reqora_app') THEN
        CREATE ROLE reqora_app LOGIN;
    END IF;
END
$$;

-- Enforce zero DDL privileges at runtime.
REVOKE CREATE ON SCHEMA public FROM PUBLIC, reqora_app;
GRANT USAGE ON SCHEMA public TO reqora_app;

-- Grant standard DML on the 13 non-audit application tables.
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
    users,
    sessions,
    ws_tickets,
    projects,
    project_invites,
    project_access_requests,
    project_members,
    requests,
    request_comments,
    chat_messages,
    chat_read_receipts,
    notifications,
    email_debounce_state
TO reqora_app;

-- Enforce strictly append-only permissions on audit_logs (no UPDATE, DELETE, or TRUNCATE).
REVOKE ALL PRIVILEGES ON TABLE audit_logs FROM PUBLIC, reqora_app;
GRANT SELECT, INSERT ON TABLE audit_logs TO reqora_app;

-- Ensure runtime role cannot inspect or tamper with migration tracking metadata.
DO $$
BEGIN
    IF to_regclass('public.goose_db_version') IS NOT NULL THEN
        REVOKE ALL PRIVILEGES ON TABLE public.goose_db_version FROM PUBLIC, reqora_app;
    END IF;
END
$$;
