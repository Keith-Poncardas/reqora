-- +goose Up
-- Initial Reqora PostgreSQL schema (all 14 tables, CHECK constraints, composite FKs, and indexes).
-- Primary keys are application-generated RFC 9562 UUIDv7 values.

-- 1. users: Google OAuth profiles and global RBAC roles (no local passwords or custom avatars).
CREATE TABLE users (
    id                          uuid PRIMARY KEY,
    google_sub                  text NOT NULL UNIQUE
                                    CONSTRAINT chk_users_google_sub CHECK (char_length(btrim(google_sub)) BETWEEN 1 AND 255),
    email                       text NOT NULL UNIQUE
                                    CONSTRAINT chk_users_email CHECK (email = lower(btrim(email)) AND char_length(email) BETWEEN 3 AND 320),
    full_name                   text NOT NULL
                                    CONSTRAINT chk_users_full_name CHECK (char_length(btrim(full_name)) >= 1 AND char_length(full_name) <= 200),
    avatar_url                  text NOT NULL
                                    CONSTRAINT chk_users_avatar_url CHECK (avatar_url = '' OR (char_length(avatar_url) <= 2048 AND avatar_url ~* '^https?://')),
    global_role                 text NOT NULL DEFAULT 'client'
                                    CONSTRAINT chk_users_global_role CHECK (global_role IN ('owner', 'developer', 'client')),
    email_notifications_enabled boolean NOT NULL DEFAULT true,
    last_login_at               timestamptz,
    created_at                  timestamptz NOT NULL DEFAULT now(),
    updated_at                  timestamptz NOT NULL DEFAULT now()
);

-- 2. sessions: Server-side opaque sessions storing SHA-256 digests only.
CREATE TABLE sessions (
    id               uuid PRIMARY KEY,
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash       text NOT NULL UNIQUE
                         CONSTRAINT chk_sessions_token_hash CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    csrf_secret_hash text NOT NULL
                         CONSTRAINT chk_sessions_csrf_secret_hash CHECK (csrf_secret_hash ~ '^[0-9a-f]{64}$'),
    ip_address       inet,
    user_agent       text
                         CONSTRAINT chk_sessions_user_agent CHECK (user_agent IS NULL OR char_length(user_agent) <= 512),
    last_seen_at     timestamptz NOT NULL DEFAULT now(),
    expires_at       timestamptz NOT NULL,
    revoked_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_sessions_active_user ON sessions (user_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_sessions_expires_at ON sessions (expires_at);

-- 3. ws_tickets: Short-lived, single-use WebSocket upgrade tickets (SHA-256 hashed at rest).
CREATE TABLE ws_tickets (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    session_id  uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    ticket_hash text NOT NULL UNIQUE
                    CONSTRAINT chk_ws_tickets_ticket_hash CHECK (ticket_hash ~ '^[0-9a-f]{64}$'),
    expires_at  timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_ws_tickets_expires_at ON ws_tickets (expires_at);

-- 4. projects: Isolated multi-project workspaces.
CREATE TABLE projects (
    id          uuid PRIMARY KEY,
    name        text NOT NULL
                    CONSTRAINT chk_projects_name CHECK (char_length(btrim(name)) >= 1 AND char_length(name) <= 120),
    description text NOT NULL DEFAULT ''
                    CONSTRAINT chk_projects_description CHECK (char_length(description) <= 2000),
    created_by  uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    archived_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- 5. project_invites: Shareable invite links (at most one active invite per project).
CREATE TABLE project_invites (
    id         uuid PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    token      text NOT NULL UNIQUE
                   CONSTRAINT chk_project_invites_token CHECK (char_length(token) BETWEEN 32 AND 128),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_project_invites_active_project ON project_invites (project_id) WHERE revoked_at IS NULL;

-- 6. project_access_requests: Approval gate for clients joining via invite links.
CREATE TABLE project_access_requests (
    id          uuid PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    invite_id   uuid REFERENCES project_invites(id) ON DELETE SET NULL,
    status      text NOT NULL DEFAULT 'pending'
                    CONSTRAINT chk_project_access_requests_status CHECK (status IN ('pending', 'approved', 'declined')),
    reviewed_by uuid REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_project_access_requests_pending ON project_access_requests (project_id, user_id) WHERE status = 'pending';
CREATE INDEX idx_project_access_requests_pending_queue ON project_access_requests (project_id, created_at DESC) WHERE status = 'pending';

-- 7. project_members: Authorized project membership with soft-removal preserving history.
CREATE TABLE project_members (
    id         uuid PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       text NOT NULL
                   CONSTRAINT chk_project_members_role CHECK (role IN ('owner', 'developer', 'client')),
    added_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    removed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX uq_project_members_active ON project_members (project_id, user_id) WHERE removed_at IS NULL;
CREATE INDEX idx_project_members_active_user ON project_members (user_id, project_id) WHERE removed_at IS NULL;

-- 8. requests: Client requests tracked on the 6-column Kanban board.
-- Intentionally omits any priority, severity, or urgency column by hard domain invariant.
CREATE TABLE requests (
    id                uuid PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    submitted_by      uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    title             text NOT NULL
                          CONSTRAINT chk_requests_title CHECK (char_length(btrim(title)) >= 1 AND char_length(title) <= 200),
    description       text NOT NULL
                          CONSTRAINT chk_requests_description CHECK (char_length(btrim(description)) >= 1 AND char_length(description) <= 10000),
    request_type      text NOT NULL
                          CONSTRAINT chk_requests_type CHECK (request_type IN ('bug_report', 'feature_request', 'quick_fix', 'improvement', 'general_concern', 'other')),
    reference_url     text
                          CONSTRAINT chk_requests_reference_url CHECK (reference_url IS NULL OR (char_length(reference_url) <= 2048 AND reference_url ~* '^https?://')),
    status            text NOT NULL DEFAULT 'submitted'
                          CONSTRAINT chk_requests_status CHECK (status IN ('submitted', 'under_review', 'in_progress', 'ready_for_testing', 'completed', 'declined')),
    decline_reason    text,
    status_updated_by uuid REFERENCES users(id) ON DELETE SET NULL,
    status_updated_at timestamptz,
    withdrawn_at      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT uq_requests_id_project_id UNIQUE (id, project_id),
    CONSTRAINT chk_requests_decline_reason CHECK (
        (status <> 'declined' AND (decline_reason IS NULL OR char_length(decline_reason) <= 2000))
        OR
        (status = 'declined' AND decline_reason IS NOT NULL AND char_length(btrim(decline_reason)) >= 1 AND char_length(decline_reason) <= 2000)
    ),
    CONSTRAINT chk_requests_withdrawn_submitted_only CHECK (withdrawn_at IS NULL OR status = 'submitted')
);

CREATE INDEX idx_requests_board_active ON requests (project_id, status, updated_at DESC) WHERE withdrawn_at IS NULL;
CREATE INDEX idx_requests_project_updated ON requests (project_id, updated_at DESC);
CREATE INDEX idx_requests_submitted_by_project ON requests (submitted_by, project_id);

-- 9. request_comments: Per-request clarification thread with composite FK guaranteeing project isolation.
CREATE TABLE request_comments (
    id         uuid PRIMARY KEY,
    request_id uuid NOT NULL,
    project_id uuid NOT NULL,
    author_id  uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    body       text NOT NULL
                   CONSTRAINT chk_request_comments_body CHECK (char_length(btrim(body)) >= 1 AND char_length(body) <= 4000),
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT fk_request_comments_request_project
        FOREIGN KEY (request_id, project_id) REFERENCES requests(id, project_id) ON DELETE CASCADE
);

CREATE INDEX idx_request_comments_active_thread ON request_comments (request_id, id ASC) WHERE deleted_at IS NULL;

-- 10. chat_messages: Project-scoped group chat messages with edit & soft-delete support.
CREATE TABLE chat_messages (
    id         uuid PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    sender_id  uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    body       text NOT NULL
                   CONSTRAINT chk_chat_messages_body CHECK (char_length(btrim(body)) >= 1 AND char_length(body) <= 4000),
    edited_at  timestamptz,
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_chat_messages_project_id_desc ON chat_messages (project_id, id DESC);
CREATE INDEX idx_chat_messages_sender_id ON chat_messages (sender_id);

-- 11. chat_read_receipts: Lightweight O(members) read-receipt watermarks per project.
CREATE TABLE chat_read_receipts (
    project_id           uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id              uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    last_read_message_id uuid REFERENCES chat_messages(id) ON DELETE SET NULL,
    last_read_at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);

-- 12. notifications: Persistent real-time in-app notification inbox per recipient.
CREATE TABLE notifications (
    id           uuid PRIMARY KEY,
    recipient_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    project_id   uuid REFERENCES projects(id) ON DELETE CASCADE,
    actor_id     uuid REFERENCES users(id) ON DELETE SET NULL,
    type         text NOT NULL
                     CONSTRAINT chk_notifications_type CHECK (type IN (
                         'request_created',
                         'request_status_changed',
                         'request_commented',
                         'access_requested',
                         'access_approved',
                         'access_declined',
                         'chat_message',
                         'member_removed',
                         'security_alert'
                     )),
    title        text NOT NULL
                     CONSTRAINT chk_notifications_title CHECK (char_length(btrim(title)) >= 1 AND char_length(title) <= 200),
    body         text NOT NULL
                     CONSTRAINT chk_notifications_body CHECK (char_length(btrim(body)) >= 1 AND char_length(body) <= 1000),
    entity_type  text
                     CONSTRAINT chk_notifications_entity_type CHECK (entity_type IS NULL OR entity_type IN ('request', 'chat', 'access_request', 'project')),
    entity_id    uuid,
    read_at      timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_notifications_recipient_id_desc ON notifications (recipient_id, id DESC);
CREATE INDEX idx_notifications_recipient_unread ON notifications (recipient_id) WHERE read_at IS NULL;
CREATE INDEX idx_notifications_project_id ON notifications (project_id);

-- 13. email_debounce_state: Atomic PostgreSQL throttle for offline email digests and security alerts.
CREATE TABLE email_debounce_state (
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope_key       text NOT NULL
                        CONSTRAINT chk_email_debounce_scope_key CHECK (char_length(btrim(scope_key)) >= 1 AND char_length(scope_key) <= 200),
    last_emailed_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, scope_key)
);

-- 14. audit_logs: Append-only security & administrative audit trail (SELECT/INSERT only for reqora_app).
CREATE TABLE audit_logs (
    id          uuid PRIMARY KEY,
    actor_id    uuid REFERENCES users(id) ON DELETE SET NULL,
    project_id  uuid REFERENCES projects(id) ON DELETE SET NULL,
    event_type  text NOT NULL
                    CONSTRAINT chk_audit_logs_event_type CHECK (char_length(btrim(event_type)) >= 1 AND char_length(event_type) <= 100),
    target_type text,
    target_id   uuid,
    ip_address  inet,
    user_agent  text
                    CONSTRAINT chk_audit_logs_user_agent CHECK (user_agent IS NULL OR char_length(user_agent) <= 512),
    metadata    jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_audit_logs_created_at_desc ON audit_logs (created_at DESC);
CREATE INDEX idx_audit_logs_project_created ON audit_logs (project_id, created_at DESC) WHERE project_id IS NOT NULL;
CREATE INDEX idx_audit_logs_event_created ON audit_logs (event_type, created_at DESC);
CREATE INDEX idx_audit_logs_actor_created ON audit_logs (actor_id, created_at DESC) WHERE actor_id IS NOT NULL;

-- +goose Down
-- Drop all 14 tables in reverse foreign-key dependency order.
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS email_debounce_state;
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS chat_read_receipts;
DROP TABLE IF EXISTS chat_messages;
DROP TABLE IF EXISTS request_comments;
DROP TABLE IF EXISTS requests;
DROP TABLE IF EXISTS project_members;
DROP TABLE IF EXISTS project_access_requests;
DROP TABLE IF EXISTS project_invites;
DROP TABLE IF EXISTS projects;
DROP TABLE IF EXISTS ws_tickets;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
