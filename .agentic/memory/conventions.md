# Project Conventions

> Coding standards, naming rules, error handling patterns, and repository conventions.
> Add entries via `atool memory add conventions --title "..." --body "..."`.

## Go Backend Layout, Migrations & PostgreSQL Test Conventions

- **Date:** 2026-12-21

Backend lives under backend/ (Go module reqora/backend) using stdlib net/http + log/slog, pgx/v5/pgxpool, google/uuid (UUIDv7), and pressly/goose/v3 embedded SQL migrations. Runtime cmd/api uses DATABASE_URL (pooled Neon -pooler + reqora_app least-privilege role, mandatory TLS in APP_ENV=production); cmd/migrate exclusively uses DATABASE_MIGRATION_URL (direct endpoint) and blocks down -all in production. Cross-platform verification uses 'go -C backend test|vet|build ./...'; PostgreSQL integration tests run automatically when TEST_DATABASE_URL is set.

## Security Middleware Stack, Append-Only Audit Core & Postgres Test Lock

- **Date:** 2026-12-21

All API servers wire httpserver.NewAppHandler in outer-to-inner order: HeadersMiddleware (prod-only HSTS) -> RecoverMiddleware -> RequestLogging -> RateLimit (IP, User) -> MaxBodyBytes -> OriginMiddleware -> EnforceCSRFIfSessionPresent -> Mux. Errors use security.WriteAPIError / security.HandleInternalError with canonical JSON error envelope; JSON payloads use security.DecodeJSON (DisallowUnknownFields). Audit events write exclusively via append-only internal/audit (Record / RecordBestEffort, UUIDv7 IDs, recursive secret/DSN redaction, 512-rune UA cap). Parallel Go packages running schema-resetting PostgreSQL integration tests against TEST_DATABASE_URL serialize DDL via PostgreSQL advisory lock 73910021.

## SvelteKit 3 Pure SPA, Tailwind v4, Deep Lucide Imports & CSP-Clean Build

- **Date:** 2026-12-21

Frontend lives under frontend/ managed with pnpm (pnpm-lock.yaml). SvelteKit 3 configures @sveltejs/adapter-static directly inside vite.config.ts (no svelte.config.js) with root +layout.ts enforcing ssr=false and prerender=false, and tsconfig.json extending $app/tsconfig with @sveltejs/ts-content-mapper for TypeScript 7. Always import icons via deep paths (@lucide/svelte/icons/<kebab-name>) instead of barrel imports so Vitest and Vite stay fast. Pre-paint theme initialization uses external static/theme-init.js and build runs scripts/externalize-boot-script.mjs so build/index.html contains zero inline script tags under vercel.json strict script-src self CSP.

## Google OAuth, Hashed Sessions, CSRF Sync & Non-Prod Stub (P2-S1)

- **Date:** 2026-12-21

Authentication lives in backend/internal/auth (stdlib OAuth2/PKCE S256 + cached JWKS RS256 OIDC verifier + AES-256-GCM reqora_oauth_tx cookie) with zero added Go/npm deps. httpserver.NewAppHandler inserts auth.SessionMiddleware between RateLimit[IP] and RateLimit[User] so valid reqora_session cookies bind ActorID, CSRFHash, and SessionContext while expired/revoked cookies pass through to RequireAuth for clean 401 + cookie clearing. Companion reqora_csrf cookie is verified against PostgreSQL sessions.csrf_secret_hash and lazily rotated via GET /api/auth/me. Non-prod CI stub POST /api/auth/test/login is triple-gated (APP_ENV!=production, ENABLE_TEST_OAUTH_STUB=true, X-Test-Auth-Secret) and config.LoadAPI fails startup if enabled in production.

## Projects RBAC, Anti-Enumeration & Archived Immutability (P2-S2)

- **Date:** 2026-12-21

Project workspaces and RBAC live in backend/internal/projects with auth.RequireOwner in internal/auth. Exported projects.AuthorizeProject(AccessAnyMember|AccessDeveloperOrOwner|AccessOwnerOnly) returns 404 not_found for invalid/unknown project UUIDs and non-members (BOLA anti-enumeration), 403 forbidden for insufficient member roles, and binds ProjectContext. Exported projects.RequireActiveProject enforces 409 project_archived on archived mutations, paired with transactional archived_at IS NULL SQL checks. Archived project hard-delete uses POST /api/projects/{projectId}/delete with JSON {confirm_name} (avoiding proxy DELETE-body stripping) and preserves audit_logs via ON DELETE SET NULL. Global developer demotion atomically soft-removes active developer project_members rows and fires Service.OnMemberRemoved hooks for P4-S1/P4-S3.

## Shareable Invite Links, Cloudflare Turnstile & Access Approvals (P2-S3)

- **Date:** 2026-12-21

Invite links and approval-gated client onboarding live in backend/internal/invites. Config TurnstileConfig defaults to Cloudflare dummy keys in dev/test and fails fast in production if keys are missing or dummy. Public GET /api/invites/{token} exposes project_name only when unauthenticated (project_id returned strictly when viewer_state=member) and is protected by dedicated invite IP rate limiting. POST /api/invites/{token}/request verifies Cloudflare Turnstile server-side before creating pending project_access_requests and logs security.turnstile_failed on failure. Owner and assigned Developers approve/decline via transactional WHERE id= AND project_id= queries (preventing cross-project BOLA) with OnAccessRequested/OnAccessDecision hooks for P4-S3. Frontend vercel.json permits https://challenges.cloudflare.com in script-src/frame-src with zero unsafe-inline, and TurnstileWidget loads Turnstile lazily only on /invite/[token].

## Client Request CRUD, Safe Markdown AST & Inert Reference URLs (P3-S1)

- **Date:** 2026-12-22

Project-scoped client requests live in backend/internal/requests behind projects.AuthorizeProject(AccessAnyMember) and RequireActiveProject() on mutations, using DisallowUnknownFields to reject injected priority/urgency/severity/status keys with 400 and FOR UPDATE transactions enforcing submitter-only Submitted-status editing/withdrawal and archived-project immutability. Both backend validation.go and frontend src/lib/utils/markdown.ts strip raw HTML tags/comments outside code spans/blocks, neutralize Markdown image embeds and non-http(s) link schemes (supporting balanced parentheses), and validate optional reference_url strictly as inert http(s) without userinfo or outbound SSRF fetches. SafeMarkdown.svelte renders typed AST nodes using pure Svelte text interpolation with zero {@html}. Service exposes OnRequestCreated, OnRequestUpdated, and OnRequestWithdrawn hooks for P4-S1/P4-S3.

## Kanban Status Transitions, ?since= Catch-Up & Request Detail Sheet (P3-S2)

- **Date:** 2026-12-22

PATCH /api/projects/{projectId}/requests/{requestId}/status sits behind AccessDeveloperOrOwner + RequireActiveProject() with DisallowUnknownFields, FOR UPDATE transactions, mandatory 1..2000-rune decline_reason for declined (automatically cleared to NULL on reopen), idempotent no-op handling, status_updated_by_name LEFT JOIN, request.status_changed auditing, and Service.OnRequestStatusChanged hook for P4-S1/P4-S3. GET .../requests supports optional RFC3339/RFC3339Nano ?since= returning active updates, withdrawn_ids, and UTC server_time paired with requestsStore.syncRequestsSince. Frontend Board tab mounts KanbanBoard (6 equal 304px desktop columns, <768px status-pill tab bar, native HTML5 drag-and-drop + Bits UI Change Status keyboard menu, strictly read-only for Clients/archived projects), DeclineRequestDialog, and 560px RequestDetailSheet.

## Per-Request Comment Threads, Composite FK Isolation & Live Board Sync (P3-S3)

- **Date:** 2026-12-22

GET/POST /api/projects/{projectId}/requests/{requestId}/comments and DELETE .../comments/{commentId} live in backend/internal/requests (comments_{models,repository,service,handlers}.go) behind AccessAnyMember (+ RequireActiveProject on mutations), using DisallowUnknownFields, SanitizeCommentBody (1..4000 runes), FOR UPDATE locks on projects/requests/comments, SQL effective author role resolution preserving historical member attribution, composite FK fk_request_comments_request_project isolation, requests.updated_at bumps + authoritative comment_count sync, request.comment_created/deleted audit events, and Service.OnCommentCreated/OnCommentDeleted hooks for P4-S1/P4-S3. Frontend mounts RequestCommentsSection inside RequestDetailSheet using commentsStore (monotonic sequence guard + requestsStore.updateRequestCommentSummary), reusable RoleBadge, SafeMarkdown (zero {@html}), and AlertDialog author soft-delete confirmation.

## Multiplexed WebSocket Tickets, Hub & Live Kanban Sync (P4-S1)

- **Date:** 2026-12-22

backend/internal/realtime uses github.com/coder/websocket with POST /api/auth/ws-ticket (201 no-store, SHA-256 hashed 30s single-use ws_tickets, dedicated ws_ticket_user rate limit) and GET /api/ws?ticket=... (explicit ALLOWED_ORIGINS CSWSH check, atomic UPDATE...FROM sessions JOIN users consume, cleared HTTP deadlines via ResponseController). Hub enforces per-user (4008 oldest eviction) and total caps, 8192B frame limit, inbound rate limit (1008), 64-frame bounded slow-client eviction, 25s Ping/60s Pong heartbeats, 1001 shutdown, OnSessionRevoked (4001), OnMemberRemoved (project.access_revoked), and BindRequestHooks viewer-neutral Kanban/comment fan-out while exposing BroadcastProject, SendToUser, IsUserOnline, and RegisterMessageHandler for P4-S2/P4-S3. Frontend realtimeStore (VITE_WS_URL -> ws_url -> same-origin /api/ws with Vite ws:true proxy) drives AppShell ConnectionBanner, jittered backoff, REST ?since= + open comment catch-up, self-echo deduplication, and reduced-motion-safe 600ms Kanban card pulse with zero polling.

## Project Group Chat, Ephemeral Typing & Messenger Read Receipts (P4-S2)

- **Date:** 2026-12-22

Project group chat lives in backend/internal/chat behind projects.AuthorizeProject(AccessAnyMember) (+ RequireActiveProject and FOR UPDATE archived_at IS NULL on mutations). GET /api/projects/{projectId}/chat/messages uses latest-first UUIDv7 keyset pagination (before/after, zero OFFSET) paired with active-member chat_read_receipts; POST atomically inserts message + advances sender watermark; PATCH/DELETE enforce author-only ownership (403 non-author, 409 already-deleted) and dual SQL+DTO body masking on soft-delete; PUT .../chat/read-receipt enforces cross-project message check and monotonic O(members) upsert. realtime.BindChatHooks fans out chat.message_created/updated/deleted and chat.read_receipt and handles zero-DB throttled (1500ms) chat.typing verifying hub.IsSubscribed. Client.closeWithCode runs conn.Close asynchronously before cancelling c.ctx so WebSocket close codes (4001/4008/1008/1001) deliver deterministically. Frontend chatStore enforces a 200-message sliding window with bidirectional IntersectionObserver infinite scroll, scrollHeight anchoring, latest-first open focus, live-only bubble animations, Messenger-style stacked bubbles and circular 18px Google seen avatars, and reconnect catch-up.

## Real-Time Notifications, Provider-Agnostic Free SMTP & Email Debouncing (P4-S3)

- **Date:** 2026-12-22
- **Tags:** notifications, smtp, websocket, frontend

Provider-agnostic SMTP delivery lives in backend/internal/mailer (github.com/wneessen/go-mail via SMTP_* env vars, no-op when SMTP_HOST is unset, SMTP_TLS_MODE=none blocked in prod, CR/LF subject sanitization, bounded async worker pool drained in RunWithShutdown). Persistent in-app notifications live in backend/internal/notifications (UUIDv7 keyset GET /api/notifications, unread-count, recipient-isolated PATCH .../read returning 404 on cross-user IDs, POST .../read-all) wired onto requests, invites, projects, and chat services via BindDomainHooks and pushed user-scoped via realtime.NewNotificationsBridge (notification.created/read/read_all). High-signal events send immediate HTML-escaped multipart emails; chat_message and request_commented enforce offline-only (!IsUserOnline) 15-minute atomic PostgreSQL debouncing via ClaimEmailDebounce (email_debounce_state, reusable by P5-S1 security alerts); users.email_notifications_enabled=false skips SMTP and debounce slots. Frontend mounts NotificationBellPopover (Bits UI ui/popover) in WorkspaceChrome/AppHeader backed by notificationsStore (100-item cap, reconnect catch-up, live Sonner toasts suppressed on active project Chat tab, sidebar approvals/projects sync) and ?tab= + ?request= deep-linking in /projects/[projectId].

## Owner Audit Log Viewer, Cycle-Free auditapi & Sliding-Window Security Alerts (P5-S1)

- **Date:** 2026-12-22
- **Tags:** audit, security, notifications, frontend

backend/internal/audit remains a cycle-free leaf package exposing SELECT-only UUIDv7 keyset List (a.id < cursor ORDER BY a.id DESC, zero OFFSET, 15-col LEFT JOIN users/projects + host(ip_address)), chainable AddOnRecordedHook (post-success only), and AnomalyMonitor (4 categories: auth_failures, rate_limit_burst, turnstile_failures, csrf_origin_failures; per-category in-flight & local cooldown gating; anti-recursion ignoring security.alert_sent; Shutdown drained before asyncMailer). Owner-only GET /api/admin/audit-logs lives in backend/internal/auditapi behind auth.RequireAuth + auth.RequireOwner with Cache-Control: no-store. notifications.Service.NotifySecurityAlert atomically claims PostgreSQL email_debounce_state (scope_key=security:<category>), persists security_alert (entity_type=NULL), pushes WS, and enqueues HTML-escaped multipart SMTP emails bypassing routine mute. Frontend adds reusable shadcn-svelte ui/select (Bits UI) and ui/date-picker (Popover calendar), Owner-only /admin/audit-logs toolbar + expandable sanitized JSON viewer, and CSRF token headers on notification markRead/markAllRead mutations.

## Trello-Style Pointer Drag Controller & Optimistic Kanban Transitions (FEAT-001)

- **Date:** 2026-12-22
- **Tags:** frontend, kanban, ux

Desktop (>=768px) Kanban card drag-and-drop uses a zero-dependency Svelte 5 Pointer Events controller (frontend/src/lib/components/requests/kanban-drag.svelte.ts) rather than native HTML5 drag ghosts. Outer fixed overlay handles zero-lag rAF translate3d positioning while inner overlay handles 180ms lift/tilt (rotate 2.5deg, scale 1.02, Light/Dark --shadow-dragged-card) and drop settle animations. Pickup triggers anywhere on the card after 6px mouse/pen travel or 200ms tablet touch hold (excluding card-status-menu-trigger and nested interactive elements), renders recessed origin and top-of-column landing placeholders, preserves horizontal edge auto-scroll, honors prefers-reduced-motion, and calls requestsStore.transitionRequestStatus(..., { optimistic: true }) with snapshot rollback on API error while returning Declined drops to origin for DeclineRequestDialog confirmation.

## Zero-Asset Web Audio Notification Sounds & Cross-Event Deduplication (FEAT-002)

- **Date:** 2026-12-22
- **Tags:** frontend, notifications, chat, audio

Real-time notification sounds live in frontend/src/lib/stores/sound.svelte.ts using zero-asset Web Audio API synthesis (two distinct low-volume profiles: chat D5->A5 sine pop and notification E5->B5+E6 chime) requiring zero static audio assets and zero vercel.json header/rewrite changes. AudioContext is lazily created/unlocked only after a user gesture (pointerdown/keydown/click via WorkspaceChrome), silently dropping pre-interaction blocked events without queueing stale chimes and disconnecting finished nodes via onended. realtimeStore.applyBuiltInEvent triggers soundStore.play non-invasively on live WS frames only (never on REST hydration or reconnect catch-up), excluding self-sent chat messages and deduplicating overlapping chat.message_created + notification.created(type=chat_message) via shared key chat:<messageId> in a 200-item FIFO cache plus 400ms per-channel cooldown. Client-side mute toggle in UserSettingsDialog persists to localStorage key reqora-notification-sounds with cross-tab storage sync.

## Playwright E2E, OWASP Security Suite, CI/CD Gates & Encrypted Backups (P5-S2)

- **Date:** 2026-12-22
- **Tags:** security, e2e, cicd, backups

Production Render builds use 'go -C backend build -tags production ./cmd/api' which compiles out POST /api/auth/test/login via backend/internal/auth/stub_build_prod.go in addition to APP_ENV=production runtime checks. Dedicated OWASP/ASVS security tests live in backend/internal/securitysuite (offline config/CSP/build-tag tests plus full-stack PostgreSQL/HTTP/WS BOLA, CSRF, XSS/SQLi/SSRF canary, rate-limit, WS ticket, and reqora_app 42501 tests serialized with advisory lock 73910021). frontend/vite.config.ts sets build.assetsInlineLimit=0 so self-hosted woff2 font subsets never emit data: URIs blocked by vercel.json strict font-src self CSP. Playwright E2E runs via pnpm --dir frontend test:e2e (scripts/e2e-harness.mjs serving frontend/build behind a vercel.json-CSP HTTP/WS proxy against real PostgreSQL + compiled cmd/api + loopback Turnstile mock). GitHub Actions ci.yml gates Neon/Render/Vercel deploys behind gofmt, go vet, svelte-check, govulncheck@v1.11.0, gosec@v2.31.0, pnpm audit, gitleaks, Go/Vitest/Playwright E2E, and scripts/backup-restore-drill.mjs; db-backup.yml runs daily age public-key encrypted pg_dump archives with Cloudflare R2 + 30-day artifact retention.

## Automatic Render Free-Tier Wake-Up & Readiness Gate (FEAT-008)

- **Date:** 2026-12-23
- **Tags:** frontend, backend, wakeup, resilience

GET/HEAD /api/healthz (backend/internal/httpserver/health.go) always emits Cache-Control: no-store and Pragma: no-cache alongside Neon DB health verification and global_ip rate limiting. Frontend apiFetch supports AbortController timeoutMs, parses 429 Retry-After into ApiError.retryAfterSeconds, and exports isWakeableBackendError (matching status 502/503/504 and status 0 network_error/request_timeout). Singleton serverWakeupStore (frontend/src/lib/stores/server-wakeup.svelte.ts) deduplicates concurrent wake-up requests, skips probing on a 30s markReady() fast path when awake, runs sequential 2s->3s->4s polling with 8s per-probe timeouts and a 90s max wait budget, surfaces jargon-free progressive copy on PageLoader/ServerWakeupScreen, and automatically wakes/resumes AuthGuard, /login (including Google OAuth CTA), and /invite/[token] while leaving 32px ConnectionBanner for mid-session WebSocket drops.

## Client Guided Onboarding Tour & Bits UI Dialog Layering (FEAT-009)

- **Date:** 2026-12-23
- **Tags:** onboarding, svelte5, bits-ui, postgres

Client onboarding progress is persisted directly on users (00002_client_onboarding.sql) via PATCH /api/users/me/onboarding with non-regressive completion semantics and client-only RBAC (403 for owner/developer). Frontend guided steps live declaratively in frontend/src/lib/onboarding/steps.ts paired with data-tour anchors. OnboardingTour mounts directly under document.body via a Svelte 5 {@attach portalToBody} attachment with explicit pointer-events-auto and aria-hidden/inert guard so tour buttons stay clickable and accessible above Bits UI Dialog portals (which set body pointer-events:none and aria-hidden on siblings). Keep project UI bridge registration in a dedicated  separate from authStore.user evaluation so saving completion never tears down the bridge mid-transition.
