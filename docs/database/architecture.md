---
artifact: database-architecture
status: approved
version: 2
updated_at: '2026-12-21T11:24:22Z'
upstream_hashes:
  project_context: f6f394002d4a20803a802cc82145828b65f346b1dfb50c5289a1573bb15d2d2c
---

# Database Architecture — Reqora

## 1. Database Paradigm & Overview
- **Paradigm:** **Relational (SQL)** — PostgreSQL (latest stable version supported by **Neon PostgreSQL**).
- **Architectural Rationale:** Reqora's core domain is strongly relational and authorization-heavy: multi-project memberships, approval-gated client onboarding, strict RBAC/project isolation, Kanban state invariants, ordered chat histories, notifications, and tamper-resistant security audit logs. PostgreSQL enforces domain invariants natively via `CHECK` constraints, partial unique indexes, composite foreign keys, and ACID transactions—eliminating the need for a separate cache/broker (such as Redis) on Render's free tier.
- **Key Conventions:**
  - **Primary Keys (`uuid` — UUIDv7):** Generated in Go using time-ordered UUIDv7. This combines B-tree insert locality (preventing random UUIDv4 index fragmentation) and natural chronological cursor pagination with **non-enumerable identifiers** (mitigating IDOR/scraping enumeration).
  - **Timestamps (`timestamptz`):** All timestamps stored in UTC with timezone awareness.
  - **Text Columns:** Prefer PostgreSQL `text` with explicit `CHECK (char_length(...) <= N)` constraints over arbitrary `varchar(N)`.
  - **Token Storage:** Session cookies and one-time WebSocket tickets are **never stored in plaintext**—only `SHA-256` hex digests are persisted.
  - **Ephemeral Real-Time State:** Typing indicators are strictly in-memory WebSocket broadcasts with **zero database writes**.

## 2. Entity / Collection Reference

### 2.1 Identity, Sessions & WebSocket Auth

#### `users`
Stores Google OAuth profiles and global RBAC role. No password or custom avatar columns exist.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `google_sub` | `text` | NOT NULL | UNIQUE — immutable Google OAuth subject ID |
| `email` | `text` | NOT NULL | UNIQUE — normalized lowercase |
| `full_name` | `text` | NOT NULL | CHECK `char_length(full_name) BETWEEN 1 AND 200` |
| `avatar_url` | `text` | NOT NULL | Google profile avatar URL (never user-uploaded) |
| `global_role` | `text` | NOT NULL | DEFAULT `'client'`, CHECK IN `('owner', 'developer', 'client')` |
| `email_notifications_enabled` | `boolean` | NOT NULL | DEFAULT `true` (per-user email mute toggle) |
| `last_login_at` | `timestamptz` | NULL | Updated on Google OAuth sign-in |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |
| `updated_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `sessions`
Server-side opaque sessions backing same-origin `HttpOnly`, `Secure`, `SameSite=Lax` cookies.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `user_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE CASCADE |
| `token_hash` | `text` | NOT NULL | UNIQUE — SHA-256 hex digest of cookie token |
| `csrf_secret_hash` | `text` | NOT NULL | SHA-256 hash / session-bound CSRF verifier |
| `ip_address` | `inet` | NULL | Client IP at issuance |
| `user_agent` | `text` | NULL | Truncated client User-Agent (`<= 512` chars) |
| `last_seen_at` | `timestamptz` | NOT NULL | DEFAULT `now()` (throttled updates to avoid write amplification) |
| `expires_at` | `timestamptz` | NOT NULL | Bounded absolute session expiry |
| `revoked_at` | `timestamptz` | NULL | Set on logout or forced security revocation |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `ws_tickets`
Short-lived (e.g., 30s TTL), single-use tickets authenticating direct WebSocket upgrades to Render.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `user_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE CASCADE |
| `session_id` | `uuid` | NOT NULL | FK → `sessions(id)` ON DELETE CASCADE |
| `ticket_hash` | `text` | NOT NULL | UNIQUE — SHA-256 hex digest of random one-time ticket |
| `expires_at` | `timestamptz` | NOT NULL | Short TTL (~30 seconds) |
| `consumed_at` | `timestamptz` | NULL | Atomically stamped on first WS handshake (prevents replay) |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

---

### 2.2 Projects, Invites, Access Approvals & Membership

#### `projects`
Isolated multi-project workspaces.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `name` | `text` | NOT NULL | CHECK `char_length(btrim(name)) BETWEEN 1 AND 120` |
| `description` | `text` | NOT NULL | DEFAULT `''`, CHECK `char_length(description) <= 2000` |
| `created_by` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE RESTRICT |
| `archived_at` | `timestamptz` | NULL | NULL = active; non-NULL = read-only archived |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |
| `updated_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `project_invites`
Shareable project invite links supporting copy, rotation, and revocation (at most one active invite per project).

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `project_id` | `uuid` | NOT NULL | FK → `projects(id)` ON DELETE CASCADE |
| `token` | `text` | NOT NULL | UNIQUE — 256-bit cryptographically random URL-safe token |
| `created_by` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE RESTRICT |
| `revoked_at` | `timestamptz` | NULL | Non-NULL when rotated or revoked |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `project_access_requests`
Approval gate for clients requesting access via a shareable invite link (protected by Cloudflare Turnstile before insert).

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `project_id` | `uuid` | NOT NULL | FK → `projects(id)` ON DELETE CASCADE |
| `user_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE CASCADE |
| `invite_id` | `uuid` | NULL | FK → `project_invites(id)` ON DELETE SET NULL |
| `status` | `text` | NOT NULL | DEFAULT `'pending'`, CHECK IN `('pending', 'approved', 'declined')` |
| `reviewed_by` | `uuid` | NULL | FK → `users(id)` ON DELETE SET NULL |
| `reviewed_at` | `timestamptz` | NULL | Set when approved or declined |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `project_members`
Authorized membership per project. Soft-removal (`removed_at`) revokes access immediately while retaining history.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `project_id` | `uuid` | NOT NULL | FK → `projects(id)` ON DELETE CASCADE |
| `user_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE CASCADE |
| `role` | `text` | NOT NULL | CHECK IN `('owner', 'developer', 'client')` |
| `added_by` | `uuid` | NULL | FK → `users(id)` ON DELETE SET NULL |
| `removed_at` | `timestamptz` | NULL | NULL = active member; non-NULL = revoked |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

---

### 2.3 Client Requests & Per-Request Comments

#### `requests`
Client-submitted items tracked on the project's 6-column Kanban board. **Intentionally excludes any `priority` or `urgency` column.**

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7); UNIQUE `(id, project_id)` for cross-project FK safety |
| `project_id` | `uuid` | NOT NULL | FK → `projects(id)` ON DELETE CASCADE |
| `submitted_by` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE RESTRICT |
| `title` | `text` | NOT NULL | CHECK `char_length(btrim(title)) BETWEEN 1 AND 200` |
| `description` | `text` | NOT NULL | CHECK `char_length(btrim(description)) BETWEEN 1 AND 10000` (basic Markdown) |
| `request_type` | `text` | NOT NULL | CHECK IN `('bug_report', 'feature_request', 'quick_fix', 'improvement', 'general_concern', 'other')` |
| `reference_url` | `text` | NULL | CHECK `reference_url IS NULL OR (char_length(reference_url) <= 2048 AND reference_url ~* '^https?://')` |
| `status` | `text` | NOT NULL | DEFAULT `'submitted'`, CHECK IN `('submitted', 'under_review', 'in_progress', 'ready_for_testing', 'completed', 'declined')` |
| `decline_reason` | `text` | NULL | CHECK `(status <> 'declined') OR (decline_reason IS NOT NULL AND char_length(btrim(decline_reason)) BETWEEN 1 AND 2000)` |
| `status_updated_by` | `uuid` | NULL | FK → `users(id)` ON DELETE SET NULL |
| `status_updated_at` | `timestamptz` | NULL | Updated on every status move |
| `withdrawn_at` | `timestamptz` | NULL | CHECK `(withdrawn_at IS NULL) OR (status = 'submitted')` |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |
| `updated_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `request_comments`
Chronological clarification comments attached to a specific request.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `request_id` | `uuid` | NOT NULL | Composite FK `(request_id, project_id)` → `requests(id, project_id)` ON DELETE CASCADE |
| `project_id` | `uuid` | NOT NULL | Part of composite FK guaranteeing same-project isolation |
| `author_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE RESTRICT |
| `body` | `text` | NOT NULL | CHECK `char_length(btrim(body)) BETWEEN 1 AND 4000` |
| `deleted_at` | `timestamptz` | NULL | Soft-deletion support |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |
| `updated_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

---

### 2.4 Project Group Chat & Read Receipts

#### `chat_messages`
Project-scoped group chat messages supporting author editing, soft deletion, and cursor pagination.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7 — cursor pagination key) |
| `project_id` | `uuid` | NOT NULL | FK → `projects(id)` ON DELETE CASCADE |
| `sender_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE RESTRICT |
| `body` | `text` | NOT NULL | CHECK `char_length(body) BETWEEN 1 AND 4000` |
| `edited_at` | `timestamptz` | NULL | Non-NULL displays `(edited)` indicator |
| `deleted_at` | `timestamptz` | NULL | Soft-deleted by sender; API masks body when non-NULL |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `chat_read_receipts`
Lightweight per-user, per-project read watermark (`O(members)` rows instead of `O(members × messages)`).

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `project_id` | `uuid` | NOT NULL | Composite PK, FK → `projects(id)` ON DELETE CASCADE |
| `user_id` | `uuid` | NOT NULL | Composite PK, FK → `users(id)` ON DELETE CASCADE |
| `last_read_message_id` | `uuid` | NULL | FK → `chat_messages(id)` ON DELETE SET NULL |
| `last_read_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

---

### 2.5 Notifications, Email Debouncing & Security Audit Logs

#### `notifications`
Persistent real-time in-app notification inbox per recipient.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `recipient_id` | `uuid` | NOT NULL | FK → `users(id)` ON DELETE CASCADE |
| `project_id` | `uuid` | NULL | FK → `projects(id)` ON DELETE CASCADE |
| `actor_id` | `uuid` | NULL | FK → `users(id)` ON DELETE SET NULL |
| `type` | `text` | NOT NULL | CHECK IN `('request_created', 'request_status_changed', 'request_commented', 'access_requested', 'access_approved', 'access_declined', 'chat_message', 'member_removed', 'security_alert')` |
| `title` | `text` | NOT NULL | CHECK `char_length(title) BETWEEN 1 AND 200` |
| `body` | `text` | NOT NULL | CHECK `char_length(body) BETWEEN 1 AND 1000` |
| `entity_type` | `text` | NULL | Deep-link hint (`'request'`, `'chat'`, `'access_request'`, `'project'`) |
| `entity_id` | `uuid` | NULL | Target entity UUID |
| `read_at` | `timestamptz` | NULL | NULL = unread |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

#### `email_debounce_state`
Crash-safe, cold-start-safe atomic throttle for 15-minute offline-only chat/comment emails and rate-limited Owner security alert emails (eliminates need for Redis).

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `user_id` | `uuid` | NOT NULL | Composite PK, FK → `users(id)` ON DELETE CASCADE |
| `scope_key` | `text` | NOT NULL | Composite PK (e.g., `'chat:<project_id>'`, `'comment:<project_id>'`, `'security:<category>'`) |
| `last_emailed_at` | `timestamptz` | NOT NULL | Compared atomically against debounce window |

#### `audit_logs`
Append-only security and administrative audit trail surfaced in the Owner-only Audit Log viewer.

| Column | Type | Null | Constraints / Notes |
|---|---|---|---|
| `id` | `uuid` | NOT NULL | PK (UUIDv7) |
| `actor_id` | `uuid` | NULL | FK → `users(id)` ON DELETE SET NULL (NULL for unauthenticated/system events) |
| `project_id` | `uuid` | NULL | FK → `projects(id)` ON DELETE SET NULL (survives archived project deletion) |
| `event_type` | `text` | NOT NULL | Structured dot-code (`auth.login_success`, `auth.login_failure`, `role.changed`, `project.archived`, `invite.rotated`, `access.approved`, `member.removed`, `security.rate_limit_exceeded`, etc.) |
| `target_type` | `text` | NULL | Affected resource type |
| `target_id` | `uuid` | NULL | Affected resource UUID |
| `ip_address` | `inet` | NULL | Request IP |
| `user_agent` | `text` | NULL | Truncated User-Agent (`<= 512` chars) |
| `metadata` | `jsonb` | NOT NULL | DEFAULT `'{}'::jsonb` (sanitized non-secret context) |
| `created_at` | `timestamptz` | NOT NULL | DEFAULT `now()` |

## 3. Relationships & Access Patterns

### Primary Cardinalities
- `users` 1 ── N `sessions`, `ws_tickets`, `notifications`, `email_debounce_state`
- `projects` M ── N `users` via `project_members` (with active-membership filter `removed_at IS NULL`) and via `project_access_requests`
- `projects` 1 ── N `project_invites` (at most 1 non-revoked active invite at any time)
- `projects` 1 ── N `requests` 1 ── N `request_comments`
- `projects` 1 ── N `chat_messages` and 1 ── N `chat_read_receipts`
- `projects` / `users` 1 ── N `audit_logs` (nullable FKs so audit history is never lost on user/project removal)

### Hot Query Access Patterns
1. **Session Auth & WS Ticket Exchange:** Lookup `sessions` by `token_hash` where `revoked_at IS NULL AND expires_at > now()`; atomic single-use consume on `ws_tickets` by `ticket_hash` (`UPDATE ... WHERE consumed_at IS NULL AND expires_at > now() RETURNING user_id, session_id`).
2. **Project Authorization Guard (Every Project Route/WS Subscription):** Check `users.global_role = 'owner'` OR existence in `project_members` where `project_id = $1 AND user_id = $2 AND removed_at IS NULL`.
3. **Kanban Board Fetch & Reconnect Catch-Up:** Query `requests` by `project_id` where `withdrawn_at IS NULL`, ordered by `updated_at DESC`, optionally filtered by `updated_at > $since` during WebSocket reconnect catch-up.
4. **Group Chat Cursor Pagination:** Keyset pagination on `chat_messages` (`WHERE project_id = $1 AND id < $cursor ORDER BY id DESC LIMIT 50`) paired with `chat_read_receipts` for the project (`SELECT user_id, last_read_message_id, last_read_at`).
5. **Notification Tray & Unread Count:** `COUNT(*)` on `notifications` where `recipient_id = $1 AND read_at IS NULL`; keyset-paginated list ordered by `id DESC`; bulk `UPDATE notifications SET read_at = now() WHERE recipient_id = $1 AND read_at IS NULL`.
6. **Owner Audit Log Viewer & Anomaly Detection:** Paginated query on `audit_logs` filtered by `event_type`, `project_id`, `actor_id`, and `created_at` range; lightweight sliding-window count on `security.*` / `auth.login_failure` events to trigger rate-limited SMTP Owner alerts.

## 4. Business Rules & Data Integrity Constraints
- **No Priority/Urgency Invariant:** `requests` has no priority, severity, or urgency column by design.
- **Mandatory Decline Explanation:** Database `CHECK` constraint enforces that whenever `requests.status = 'declined'`, `decline_reason` must be non-empty trimmed text.
- **Submitter Withdrawal Guard:** Database `CHECK` constraint enforces `withdrawn_at IS NULL OR status = 'submitted'` (and application service verifies `submitted_by = current_user_id` and `project.archived_at IS NULL`).
- **One Active Invite Per Project:** Partial unique index on `project_invites(project_id) WHERE revoked_at IS NULL` guarantees clean invite rotation inside a single transaction (revoke old → insert new).
- **No Duplicate Active Memberships or Pending Requests:**
  - Partial unique index on `project_members(project_id, user_id) WHERE removed_at IS NULL`.
  - Partial unique index on `project_access_requests(project_id, user_id) WHERE status = 'pending'`.
- **Same-Project Isolation for Comments:** Composite FK `(request_id, project_id)` on `request_comments` referencing `requests(id, project_id)` guarantees at the database level that a comment can never reference a request in a different project.
- **Archived Project Immutability & Gated Hard-Delete:** All mutating endpoints check `projects.archived_at IS NULL` inside the transaction before inserting/updating requests, comments, chat messages, or access approvals. Hard-deleting a project is only permitted when `archived_at IS NOT NULL` (cascading project-owned tables while preserving `audit_logs` via `ON DELETE SET NULL`).
- **Append-Only Audit Log Enforcement:** Runtime application database role (`reqora_app`) is granted **only `SELECT` and `INSERT`** on `audit_logs` (no `UPDATE` or `DELETE`), preventing compromised app code from erasing audit history.
- **Least-Privilege DB Access & Safe Connections:** Runtime app connects over TLS (`sslmode=require`) using the least-privilege `reqora_app` role (DML only, zero DDL). Schema migrations run separately via a dedicated migration role on Neon's direct endpoint.

## 5. Indexing & Scalability Strategy

### Planned Indexes (All Foreign Keys & Hot Paths Covered)
| Table | Index Definition | Purpose |
|---|---|---|
| `sessions` | `UNIQUE (token_hash)` | O(1) cookie session auth lookup |
| `sessions` | `(user_id) WHERE revoked_at IS NULL` | Fast revoke-all-sessions on user removal/security event |
| `sessions` | `(expires_at)` | Lightweight periodic cleanup of expired sessions |
| `ws_tickets` | `UNIQUE (ticket_hash)` & `(expires_at)` | O(1) atomic ticket consumption & expiry cleanup |
| `project_invites` | `UNIQUE (token)` | O(1) invite link lookup |
| `project_invites` | `UNIQUE (project_id) WHERE revoked_at IS NULL` | Enforce at most 1 active invite link per project |
| `project_access_requests` | `UNIQUE (project_id, user_id) WHERE status = 'pending'` | Prevent duplicate pending requests |
| `project_access_requests` | `(project_id, created_at DESC) WHERE status = 'pending'` | Instant pending approvals queue per project |
| `project_members` | `UNIQUE (project_id, user_id) WHERE removed_at IS NULL` | O(1) RBAC membership check + uniqueness |
| `project_members` | `(user_id, project_id) WHERE removed_at IS NULL` | Fast sidebar project list for a user |
| `requests` | `UNIQUE (id, project_id)` | Supports composite FK from `request_comments` |
| `requests` | `(project_id, status, updated_at DESC) WHERE withdrawn_at IS NULL` | Single-index Kanban board load + automatic column sorting |
| `requests` | `(project_id, updated_at DESC)` | Fast WebSocket reconnect catch-up (`updated_at > $since`) |
| `requests` | `(submitted_by, project_id)` | FK index & user-submitted request lookups |
| `request_comments` | `(request_id, id ASC) WHERE deleted_at IS NULL` | Ordered comment thread per request |
| `chat_messages` | `(project_id, id DESC)` | Keyset cursor pagination for project group chat |
| `chat_messages` | `(sender_id)` | FK index on `users(id)` |
| `notifications` | `(recipient_id, id DESC)` | Keyset-paginated notification feed |
| `notifications` | `(recipient_id) WHERE read_at IS NULL` | Fast unread badge count & mark-all-read |
| `notifications` | `(project_id)` | FK cascade efficiency on archived project deletion |
| `audit_logs` | `(created_at DESC)` | Default Owner Audit Log chronological feed |
| `audit_logs` | `(project_id, created_at DESC) WHERE project_id IS NOT NULL` | Project-filtered audit queries |
| `audit_logs` | `(event_type, created_at DESC)` | Security spike detection & event-type filtering |

### Neon Free-Tier & Connection Pooling Strategy
- **Pooled Runtime Connection (`-pooler`):** The Go backend uses `pgx/v5/pgxpool` connected to Neon's built-in PgBouncer transaction pooler (`sslmode=require`), configured with conservative bounds (`MaxConns: 8`, `MinConns: 0`, `MaxConnIdleTime: 2m`, `MaxConnLifetime: 30m`) so Neon compute auto-suspends cleanly during idle periods and never exhausts free-tier connection limits.
- **PgBouncer Transaction Mode Compatibility:** Use `pgx` query execution mode compatible with PgBouncer transaction pooling (e.g., `QueryExecModeCacheDescribe` or `QueryExecModeSimpleProtocol`) so prepared statements never collide across pooled backend connections.
- **No `OFFSET` Pagination:** Chat messages, notifications, and audit logs strictly use **UUIDv7 keyset/cursor pagination** (`WHERE id < $cursor ORDER BY id DESC LIMIT N`) for constant `O(log N)` query latency as tables grow.
- **Backup & Recovery:** Neon built-in PITR supplemented by a daily GitHub Actions job executing `pg_dump --format=custom` over Neon's direct endpoint, encrypted with `age`/GPG and stored off-Neon, with a documented restore drill.

## 6. Design Decisions & Rationale
1. **UUIDv7 Over Auto-Increment Integers or UUIDv4:** Prevents ID enumeration/scraping (OWASP API/BOLA defense) while preserving B-tree index locality and monotonic cursor pagination without extra sort columns.
2. **Separate `project_access_requests` and `project_members` Tables:** Keeps hot authorization checks on `project_members` minimal and unambiguous while retaining full approval/decline lifecycle history in `project_access_requests`.
3. **Read-Receipt Watermarks (`chat_read_receipts`) Instead of Per-Message Receipts:** Scales at `O(project_members)` rows rather than `O(members × messages)`, delivering full "Seen by" group chat receipts with negligible Neon storage and write load.
4. **PostgreSQL `email_debounce_state` Instead of Redis:** Preserves atomic 15-minute offline email throttling and Owner security-alert rate limiting across Render free-tier sleep/restarts with zero extra paid or third-party infrastructure.
5. **Ephemeral In-Memory Typing Indicators:** Keeps typing feedback instantaneous over WebSocket while guaranteeing zero Neon compute wakeups or write amplification.
6. **Append-Only Least-Privilege `audit_logs` + Nullable FKs:** Guarantees tamper-resistant security auditing that survives member removals or deletion of archived projects.
