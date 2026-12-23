---
artifact: database-erd
status: approved
version: 3
updated_at: '2026-12-23T05:04:58Z'
upstream_hashes:
  project_context: 4f67de487e76345cb3affb7b854a8a3aaa74069ad9e595315e57d471212d5672
---

# Database Entity Relationship Diagram (ERD) — Reqora

> Relational schema targeting **Neon PostgreSQL** (UUIDv7 primary keys, `timestamptz`, strict RBAC & project isolation, append-only security audit logs, zero `priority` column on `requests`).

```mermaid
erDiagram
    USERS {
        uuid id PK
        text google_sub UK
        text email UK
        text full_name
        text avatar_url
        text global_role
        boolean email_notifications_enabled
        timestamptz last_login_at
        timestamptz created_at
        timestamptz updated_at
    }

    SESSIONS {
        uuid id PK
        uuid user_id FK
        text token_hash UK
        text csrf_secret_hash
        inet ip_address
        text user_agent
        timestamptz last_seen_at
        timestamptz expires_at
        timestamptz revoked_at
        timestamptz created_at
    }

    WS_TICKETS {
        uuid id PK
        uuid user_id FK
        uuid session_id FK
        text ticket_hash UK
        timestamptz expires_at
        timestamptz consumed_at
        timestamptz created_at
    }

    PROJECTS {
        uuid id PK
        text name
        text description
        uuid created_by FK
        timestamptz archived_at
        timestamptz created_at
        timestamptz updated_at
    }

    PROJECT_INVITES {
        uuid id PK
        uuid project_id FK
        text token UK
        uuid created_by FK
        timestamptz revoked_at
        timestamptz created_at
    }

    PROJECT_ACCESS_REQUESTS {
        uuid id PK
        uuid project_id FK
        uuid user_id FK
        uuid invite_id FK
        text status
        uuid reviewed_by FK
        timestamptz reviewed_at
        timestamptz created_at
    }

    PROJECT_MEMBERS {
        uuid id PK
        uuid project_id FK
        uuid user_id FK
        text role
        uuid added_by FK
        timestamptz removed_at
        timestamptz created_at
    }

    REQUESTS {
        uuid id PK
        uuid project_id FK
        uuid submitted_by FK
        text title
        text description
        text request_type
        text reference_url
        text status
        text decline_reason
        uuid status_updated_by FK
        timestamptz status_updated_at
        timestamptz withdrawn_at
        timestamptz created_at
        timestamptz updated_at
    }

    REQUEST_COMMENTS {
        uuid id PK
        uuid request_id FK
        uuid project_id FK
        uuid author_id FK
        text body
        timestamptz deleted_at
        timestamptz created_at
        timestamptz updated_at
    }

    CHAT_MESSAGES {
        uuid id PK
        uuid project_id FK
        uuid sender_id FK
        text body
        timestamptz edited_at
        timestamptz deleted_at
        timestamptz created_at
    }

    CHAT_READ_RECEIPTS {
        uuid project_id PK,FK
        uuid user_id PK,FK
        uuid last_read_message_id FK
        timestamptz last_read_at
    }

    NOTIFICATIONS {
        uuid id PK
        uuid recipient_id FK
        uuid project_id FK
        uuid actor_id FK
        text type
        text title
        text body
        text entity_type
        uuid entity_id
        timestamptz read_at
        timestamptz created_at
    }

    EMAIL_DEBOUNCE_STATE {
        uuid user_id PK,FK
        text scope_key PK
        timestamptz last_emailed_at
    }

    AUDIT_LOGS {
        uuid id PK
        uuid actor_id FK
        uuid project_id FK
        text event_type
        text target_type
        uuid target_id
        inet ip_address
        text user_agent
        jsonb metadata
        timestamptz created_at
    }

    USERS ||--o{ SESSIONS : "authenticates via"
    USERS ||--o{ WS_TICKETS : "requests"
    SESSIONS ||--o{ WS_TICKETS : "issues"

    USERS ||--o{ PROJECTS : "creates"
    PROJECTS ||--o{ PROJECT_INVITES : "generates"
    USERS ||--o{ PROJECT_INVITES : "rotates"

    PROJECTS ||--o{ PROJECT_ACCESS_REQUESTS : "receives"
    USERS ||--o{ PROJECT_ACCESS_REQUESTS : "submits"
    PROJECT_INVITES ||--o{ PROJECT_ACCESS_REQUESTS : "originates"

    PROJECTS ||--o{ PROJECT_MEMBERS : "grants access to"
    USERS ||--o{ PROJECT_MEMBERS : "belongs to"

    PROJECTS ||--o{ REQUESTS : "tracks"
    USERS ||--o{ REQUESTS : "submits"
    REQUESTS ||--o{ REQUEST_COMMENTS : "has discussion"
    USERS ||--o{ REQUEST_COMMENTS : "writes"

    PROJECTS ||--o{ CHAT_MESSAGES : "contains"
    USERS ||--o{ CHAT_MESSAGES : "sends"
    PROJECTS ||--o{ CHAT_READ_RECEIPTS : "tracks read watermark"
    USERS ||--o{ CHAT_READ_RECEIPTS : "marks read"
    CHAT_MESSAGES ||--o{ CHAT_READ_RECEIPTS : "referenced by"

    USERS ||--o{ NOTIFICATIONS : "receives"
    PROJECTS ||--o{ NOTIFICATIONS : "scopes"
    USERS ||--o{ EMAIL_DEBOUNCE_STATE : "throttles emails for"

    USERS ||--o{ AUDIT_LOGS : "recorded as actor"
    PROJECTS ||--o{ AUDIT_LOGS : "audited under"
```
