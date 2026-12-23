<!-- Generated from docs/roadmap/roadmap.yaml by 'atool roadmap render'. Do not hand-edit statuses. -->

# Development Roadmap

- **Roadmap Status:** `approved` (v2)
- **Progress:** 33/33 specifications implemented (100%)

| Status | Count |
|---|---:|
| IMPLEMENTED | 33 |
| IN PROGRESS | 0 |
| PLANNED | 0 |
| BLOCKED | 0 |
| SUPERSEDED | 0 |

## Overview

```text
PHASE-1 — Core Infrastructure, Security Baseline & Design Shell  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] P1-S1 — Go Backend Scaffolding, Neon PostgreSQL Pool & Initial Migrations
    [IMPLEMENTED] P1-S2 — Enterprise Security Middleware, Rate Limiting & Append-Only Audit Core
    [IMPLEMENTED] P1-S3 — SvelteKit Pure SPA Shell, shadcn-svelte Design System & Reqora Branding

PHASE-2 — Authentication, RBAC & Multi-Project Access Control  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] P2-S1 — Exclusive Google OAuth 2.0, Hashed Sessions & User Settings
    [IMPLEMENTED] P2-S2 — Multi-Project CRUD, Archive/Delete Lifecycle & Developer RBAC
    [IMPLEMENTED] P2-S3 — Shareable Invite Links, Cloudflare Turnstile & Client Access Approvals

PHASE-3 — Client Request Management & Trello-Like Kanban Board  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] P3-S1 — Client Request Submission, Edit/Withdraw Rules & Safe Markdown/URLs
    [IMPLEMENTED] P3-S2 — Shared 6-Column Kanban Board, Developer Drag-and-Drop & Decline Modal
    [IMPLEMENTED] P3-S3 — Per-Request Comment Threads & Clarification Workflow

PHASE-4 — Real-Time WebSocket, Project Group Chat & Notifications  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] P4-S1 — Single-Use WS Tickets, Multiplexed Hub & Live Kanban Sync
    [IMPLEMENTED] P4-S2 — Full-Featured Lightweight Project Group Chat
    [IMPLEMENTED] P4-S3 — Real-Time In-App Notification Tray & Provider-Agnostic Free SMTP Mailer

PHASE-5 — Security Operations, Full Verification & Production CI/CD  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] P5-S1 — Owner Audit Log Viewer & Suspicious-Activity SMTP Alerts
    [IMPLEMENTED] P5-S2 — Playwright E2E Suite, Security Verification, GitHub Actions CI/CD & Encrypted Backups

FIXES — Bug Fixes & Maintenance  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] FIX-001 — Sanitized PostgreSQL Connect Diagnostics and Dev DB Preflight
    [IMPLEMENTED] FIX-002 — Minimal OAuth Sign-In Card & Consistent Pre-Hydration Page Loader
    [IMPLEMENTED] FIX-003 — Consolidate Sidebar Footer Actions into Single Popover
    [IMPLEMENTED] FIX-004 — Real-Time Project Visibility & Bidirectional Approval Sync
    [IMPLEMENTED] FIX-005 — Production HTTPS Email Delivery (Gmail API + SMTP), Retries & Observability
    [IMPLEMENTED] FIX-006 — Enforce Real-Time & Server-Side Title Case Project Naming
    [IMPLEMENTED] FIX-007 — Client-Friendly New Request Rich Text Editor & Request Type Help Popover
    [IMPLEMENTED] FIX-008 — Responsive Multi-Line Project Name Sizing in Home Workspace Cards
    [IMPLEMENTED] FIX-009 — Replace Dynamic Project Name in Invite Request Access Button with Static Label
    [IMPLEMENTED] FIX-010 — Highlight active Access Requests link in AppSidebar

FEATURES — Post-MVP Features & Enhancements  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] FEAT-001 — Trello-Style Tactile Kanban Card Drag-and-Drop
    [IMPLEMENTED] FEAT-002 — Real-Time Notification Sounds for Group Chat and Notifications
    [IMPLEMENTED] FEAT-003 — Open-Source Project README & Local Setup Guide
    [IMPLEMENTED] FEAT-008 — Automatic Render Free-Tier Server Wake-Up & Readiness Gate
    [IMPLEMENTED] FEAT-009 — Interactive Guided Onboarding Tour for New Clients

RELEASE-1 — Initial Release & Production Deployment  [STATUS: IMPLEMENTED]
    [IMPLEMENTED] FEAT-004 — Initial Git Release & Repository Publishing
    [IMPLEMENTED] FEAT-005 — Production MCP Connections & Core Infrastructure Setup
    [IMPLEMENTED] FEAT-006 — Production Transactional SMTP & Deliverability Configuration
    [IMPLEMENTED] FEAT-007 — Production Deployment Cutover & End-to-End Verification

```

## Phase Details

### PHASE-1 — Core Infrastructure, Security Baseline & Design Shell (`IMPLEMENTED`)
**Milestone:** Go backend, Neon PostgreSQL schema, enterprise security middleware, and Reqora SPA design shell verified locally

#### `[IMPLEMENTED]` P1-S1: Go Backend Scaffolding, Neon PostgreSQL Pool & Initial Migrations
- **Objective:** Establish the modular Go REST API layout, Neon PostgreSQL pooled connection, least-privilege DB roles, and versioned SQL migrations for all 14 schema tables and indexes.
- **Depends on:** None
- **Completed at:** `2026-12-21T11:55:36Z`
- **Acceptance Criteria:**
  - [x] All 14 tables, constraints, and indexes migrate cleanly up and down against PostgreSQL
  - [x] requests table enforces mandatory decline_reason on declined status, submitted-only withdrawal, http(s) reference_url, and contains no priority/urgency column
  - [x] reqora_app DB role cannot UPDATE or DELETE rows in audit_logs
  - [x] /api/healthz returns 200 OK with database connectivity check and baseline go test passes

#### `[IMPLEMENTED]` P1-S2: Enterprise Security Middleware, Rate Limiting & Append-Only Audit Core
- **Objective:** Implement defense-in-depth HTTP security headers, per-IP/per-user rate limiting, Origin/CSRF protection, payload validation limits, and the append-only audit logging service before exposing auth or domain endpoints.
- **Depends on:** P1-S1
- **Completed at:** `2026-12-21T12:10:26Z`
- **Acceptance Criteria:**
  - [x] All API responses include strict security and anti-indexing headers
  - [x] Mutating requests with invalid Origin or missing/invalid CSRF token are rejected with 403
  - [x] Excessive requests trigger 429 rate limiting and record security.rate_limit_exceeded audit entries
  - [x] Internal errors return sanitized generic messages without leaking SQL, tokens, or stack traces

#### `[IMPLEMENTED]` P1-S3: SvelteKit Pure SPA Shell, shadcn-svelte Design System & Reqora Branding
- **Objective:** Scaffold the SvelteKit pure SPA frontend on Vite with Tailwind CSS v4, shadcn-svelte, Light/Dark/System themes, custom Reqora geometric branding, Vercel proxy config, and responsive workspace shell.
- **Depends on:** None
- **Completed at:** `2026-12-21T13:25:58Z`
- **Acceptance Criteria:**
  - [x] Static SPA builds cleanly for Vercel with zero SSR dependencies and strict CSP compatibility
  - [x] Theme switcher toggles Light, Dark, and System modes dynamically and persists across reloads without flicker
  - [x] robots.txt disallows all crawlers and Reqora geometric logo/favicon render cleanly in both light and dark modes
  - [x] Baseline Vitest and Testing Library component tests pass with JSDoc coverage on modules

### PHASE-2 — Authentication, RBAC & Multi-Project Access Control (`IMPLEMENTED`)
**Milestone:** Exclusive Google OAuth login, Owner bootstrap, multi-project lifecycle, Turnstile-protected invites, and approval-gated client onboarding working end-to-end

#### `[IMPLEMENTED]` P2-S1: Exclusive Google OAuth 2.0, Hashed Sessions & User Settings
- **Objective:** Implement exclusive Google OAuth 2.0 (state + PKCE S256) authentication, Owner bootstrap via OWNER_EMAIL, hashed server-side sessions with HttpOnly cookies, user settings, and the minimal Login UI.
- **Depends on:** P1-S2, P1-S3
- **Completed at:** `2026-12-21T14:28:18Z`
- **Acceptance Criteria:**
  - [x] Users authenticate exclusively via Google OAuth with zero email/password login or avatar upload controls
  - [x] Session cookies are HttpOnly, Secure (in prod), SameSite=Lax, and only SHA-256 hashes are stored in PostgreSQL
  - [x] First sign-in matching OWNER_EMAIL receives global_role=owner; other new users default to client
  - [x] Auth login successes, failures, and logouts are written to audit_logs and verified by unit/integration tests

#### `[IMPLEMENTED]` P2-S2: Multi-Project CRUD, Archive/Delete Lifecycle & Developer RBAC
- **Objective:** Build isolated multi-project workspaces with Owner project management, archive/unarchive read-only mode, gated archived hard-delete, Developer promotion/assignment, and member removal.
- **Depends on:** P2-S1
- **Completed at:** `2026-12-21T15:59:36Z`
- **Acceptance Criteria:**
  - [x] Non-members receive 403/404 on every project resource endpoint; Developers cannot create projects or manage global Developer accounts
  - [x] Archived projects block all mutating operations while preserving full read-only visibility; active projects cannot be hard-deleted
  - [x] Removing a member revokes project API access immediately while retaining their historical attribution
  - [x] All role changes, project lifecycle transitions, and member removals emit audit_logs entries

#### `[IMPLEMENTED]` P2-S3: Shareable Invite Links, Cloudflare Turnstile & Client Access Approvals
- **Objective:** Enable Owner-managed shareable project invite links (copy/rotate/revoke), Turnstile-protected client access requests, and Owner/Developer approval workflows.
- **Depends on:** P2-S2
- **Completed at:** `2026-12-21T16:38:24Z`
- **Acceptance Criteria:**
  - [x] Clients cannot access any project resources until explicitly approved by Owner or an assigned Developer
  - [x] Access request submission rejects invalid/missing Cloudflare Turnstile tokens and logs security.turnstile_failed
  - [x] Rotating or revoking an invite link immediately invalidates the old token while keeping existing approved members intact
  - [x] Integration tests verify full invite -> Turnstile -> pending -> approve/decline -> project access isolation flow

### PHASE-3 — Client Request Management & Trello-Like Kanban Board (`IMPLEMENTED`)
**Milestone:** Clients submit, edit, and withdraw requests with zero priority controls; Developers manage the 6-column Kanban board with drag-and-drop, mandatory decline reasons, and per-request comments

#### `[IMPLEMENTED]` P3-S1: Client Request Submission, Edit/Withdraw Rules & Safe Markdown/URLs
- **Objective:** Implement project-scoped client request creation, listing, submitter-only edit/withdraw while Submitted, safe Markdown sanitization, and inert reference URL validation with zero priority fields.
- **Depends on:** P2-S3
- **Completed at:** `2026-12-22T04:22:02Z`
- **Acceptance Criteria:**
  - [x] No priority or urgency field exists in API payloads, database schema, or frontend forms
  - [x] Clients can view all non-withdrawn requests in their approved project and edit/withdraw their own only while status is submitted
  - [x] Malicious Markdown HTML/JS payloads and non-http(s) reference URLs are sanitized or rejected server-side and client-side
  - [x] Archived projects reject request creation, editing, and withdrawal

#### `[IMPLEMENTED]` P3-S2: Shared 6-Column Kanban Board, Developer Drag-and-Drop & Decline Modal
- **Objective:** Deliver the shared Trello-like 6-column Kanban board with developer-only drag-and-drop and keyboard status changes, mandatory written decline reasons, and the Request Detail Sheet.
- **Depends on:** P3-S1
- **Completed at:** `2026-12-22T05:14:24Z`
- **Acceptance Criteria:**
  - [x] Clients receive 403 when attempting status transitions and see read-only cards without drag handles
  - [x] Developers can move cards via pointer drag-and-drop or keyboard menu; moving to Declined requires a written explanation displayed on the Request Detail Sheet
  - [x] Only Developers and Owner can move requests to Completed; card counts and columns match automatic updated_at DESC sorting
  - [x] Component and handler tests cover RBAC enforcement, decline validation, and mobile/desktop Kanban states

#### `[IMPLEMENTED]` P3-S3: Per-Request Comment Threads & Clarification Workflow
- **Objective:** Add chronological per-request comment threads inside the Request Detail Sheet so clients and developers can clarify individual requests cleanly.
- **Depends on:** P3-S2
- **Completed at:** `2026-12-22T05:37:48Z`
- **Acceptance Criteria:**
  - [x] Approved clients and assigned developers can post and view comments only on requests within their authorized project
  - [x] Cross-project request_id access attempts are rejected at both API authorization and composite FK layers
  - [x] Authors can soft-delete their own comments and archived projects disable new comments

### PHASE-4 — Real-Time WebSocket, Project Group Chat & Notifications (`IMPLEMENTED`)
**Milestone:** Single multiplexed WebSocket delivering live Kanban sync, full-featured lightweight project group chat, real-time in-app notifications, and debounced free SMTP emails

#### `[IMPLEMENTED]` P4-S1: Single-Use WS Tickets, Multiplexed Hub & Live Kanban Sync
- **Objective:** Build the single multiplexed WebSocket connection per user session authenticated via short-lived single-use tickets, with Render free-tier reconnection resilience and real-time Kanban board updates.
- **Depends on:** P3-S3
- **Completed at:** `2026-12-22T07:33:18Z`
- **Acceptance Criteria:**
  - [x] Replaying or using an expired WS ticket fails handshake with 401; unauthorized project subscriptions are rejected
  - [x] Dragging a Kanban card or posting a request comment updates other connected project members' screens in real time without polling
  - [x] Simulating a Render socket drop triggers the subtle Reconnecting banner, auto-reconnects, and reconciles missed board changes via REST catch-up
  - [x] Removing a project member immediately terminates their live project event delivery

#### `[IMPLEMENTED]` P4-S2: Full-Featured Lightweight Project Group Chat
- **Objective:** Implement real-time project group chat over the multiplexed WebSocket with cursor-paginated history, sender editing, soft-deletion, ephemeral typing indicators, and lightweight read-receipt watermarks.
- **Depends on:** P4-S1
- **Completed at:** `2026-12-22T08:53:18Z`
- **Acceptance Criteria:**
  - [x] Multiple developers and clients in a project exchange messages in real time with sender name, Google avatar, and timestamps
  - [x] Authors can edit (showing edited indicator) and soft-delete (showing deleted placeholder) only their own messages; archived projects are strictly read-only
  - [x] Typing indicators broadcast ephemerally without writing to PostgreSQL, and read-receipt watermarks scale at O(members) rows
  - [x] Unauthorized users cannot read history, send messages, or receive WS chat events for another project

#### `[IMPLEMENTED]` P4-S3: Real-Time In-App Notification Tray & Provider-Agnostic Free SMTP Mailer
- **Objective:** Deliver real-time in-app notifications and free SMTP transactional emails across all Developer and Client triggers with 15-minute offline chat/comment debouncing and user mute controls.
- **Depends on:** P4-S2
- **Completed at:** `2026-12-22T10:17:13Z`
- **Acceptance Criteria:**
  - [x] Every status change, new request, access request/decision, comment, and chat message creates targeted in-app notifications pushed live via WebSocket
  - [x] High-signal events dispatch immediate SMTP emails while active chat bursts send at most 1 email per project per 15 minutes only to offline recipients
  - [x] Users with email_notifications_enabled=false receive in-app notifications but zero outbound emails
  - [x] Notification bell unread count updates live, supports mark-read/mark-all-read, and deep-links to the referenced project/request/chat

### PHASE-5 — Security Operations, Full Verification & Production CI/CD (`IMPLEMENTED`)
**Milestone:** Owner Audit Log viewer and anomaly alerts, full Playwright E2E and security test suites, GitHub Actions release gates, and daily encrypted PostgreSQL backups operational

#### `[IMPLEMENTED]` P5-S1: Owner Audit Log Viewer & Suspicious-Activity SMTP Alerts
- **Objective:** Expose the append-only security audit trail to the Owner in a filterable UI and add threshold-based, rate-limited SMTP security alerts for suspicious activity spikes.
- **Depends on:** P4-S3
- **Completed at:** `2026-12-22T12:44:52Z`
- **Acceptance Criteria:**
  - [x] Developers and Clients receive 403 on /api/admin/audit-logs and cannot see the Audit Logs navigation item
  - [x] Owner can filter and paginate audit records cleanly without slow OFFSET queries
  - [x] Simulated auth/rate-limit spikes trigger a rate-limited security alert email to the Owner and log an audit entry without spamming

#### `[IMPLEMENTED]` P5-S2: Playwright E2E Suite, Security Verification, GitHub Actions CI/CD & Encrypted Backups
- **Objective:** Complete the mandatory Playwright end-to-end suite, dedicated security verification suite, automated GitHub Actions deployment gates, and daily encrypted Neon PostgreSQL backup automation.
- **Depends on:** P5-S1
- **Completed at:** `2026-12-22T17:09:19Z`
- **Acceptance Criteria:**
  - [x] All unit, integration, security, and Playwright E2E suites pass deterministically in GitHub Actions CI
  - [x] Vulnerability scans (govulncheck, gosec, npm/pnpm audit) and production builds succeed with zero high/critical findings blocking release
  - [x] Non-production OAuth test stub is verified completely disabled when production build/env flags are active
  - [x] Encrypted daily backup workflow and documented restore drill execute cleanly against a test PostgreSQL database

### FIXES — Bug Fixes & Maintenance (`IMPLEMENTED`)
**Milestone:** Verified bug fixes and regression safeguards.

#### `[IMPLEMENTED]` `[FIX]` FIX-001: Sanitized PostgreSQL Connect Diagnostics and Dev DB Preflight
- **Objective:** Opaque PostgreSQL startup failure on local dev -> local postgresql-x64-18 service stopped (ECONNREFUSED) masked by discarded ping error in database.NewPool/newMigrationProvider and missing local DB preflight in scripts/dev.mjs
- **Depends on:** None
- **Completed at:** `2026-12-22T13:57:53Z`

#### `[IMPLEMENTED]` `[FIX]` FIX-002: Minimal OAuth Sign-In Card & Consistent Pre-Hydration Page Loader
- **Objective:** Cluttered /login card copy and visually mismatched, abruptly removed #reqora-boot-loader (with favicon dark-mode mismatch) -> streamline /login card to logo, heading, and Google CTA and redesign the page loader to share Reqora's minimal monochrome visual language with smooth transitions
- **Depends on:** None
- **Completed at:** `2026-12-22T14:53:15Z`

#### `[IMPLEMENTED]` `[FIX]` FIX-003: Consolidate Sidebar Footer Actions into Single Popover
- **Objective:** Bottom sidebar renders 3 separate square icon buttons crowding user profile and collapsed rail -> consolidate Settings, Theme, and Sign Out into one compact popover trigger reusing ui/popover PopoverContent
- **Depends on:** None
- **Completed at:** `2026-12-22T15:22:52Z`

#### `[IMPLEMENTED]` `[FIX]` FIX-004: Real-Time Project Visibility & Bidirectional Approval Sync
- **Objective:** Ensure newly approved projects immediately appear on the client dashboard, sidebar, and pending invite screen without manual reload, while synchronizing approval queues and member rosters across admin/developer tabs over the existing multiplexed WebSocket.
- **Depends on:** None
- **Completed at:** `2026-12-23T05:18:02Z`
- **Acceptance Criteria:**
  - [x] Client approval immediately surfaces the project on / and in AppSidebar without manual page refresh via forced projectsStore refresh and project.access_granted / notification.created handling in realtimeStore
  - [x] ProjectsStore and InvitesStore enforce monotonic loadSeq guards preventing stale in-flight fetches from overwriting newer forced refreshes
  - [x] realtimeStore.runReconnectCatchUp reconciles projectsStore and invitesStore after Render cold starts or transient disconnects
  - [x] Authenticated clients waiting on /invite/[token] in pending state connect realtimeStore, auto-navigate to /projects/{projectId} with a toast on approval, and flip to declined in place on decline
  - [x] Owners and assigned Developers receive real-time access_request.created and access_request.updated WS events keeping pending badges, /admin/approvals, and ProjectMembersPanel synchronized across tabs
  - [x] Go and Vitest regression tests cover invite realtime hooks, forced refresh race guards, reconnect catch-up, and pending invite screen transitions

#### `[IMPLEMENTED]` `[FIX]` FIX-005: Production HTTPS Email Delivery (Gmail API + SMTP), Retries & Observability
- **Objective:** Resolve Render Free-Tier outbound SMTP port 25/465/587 blocking by adding a zero-dependency Go stdlib Gmail REST API HTTPS transport behind mailer.Transport alongside existing GoMail SMTP, plus bounded retries, secret-free delivery observability, safe debounce handling, and a rate-limited Owner-only test-email endpoint.
- **Depends on:** None
- **Completed at:** `2026-12-23T07:20:25Z`
- **Acceptance Criteria:**
  - [x] Zero-dependency Go stdlib GmailAPITransport delivers multipart RFC 2822 emails over HTTPS port 443 using narrow gmail.send OAuth2 refresh-token auth while preserving GoMailTransport (SMTP_*) via EMAIL_TRANSPORT=auto|gmail_api|smtp
  - [x] AsyncMailer performs bounded retries with backoff on transient failures, cancels cleanly on shutdown, and emits secret-free structured logs for delivery success, retry, failure, and skip/drop events
  - [x] notifications.Service inspects Enqueue results and avoids burning email_debounce_state slots when enqueueing is rejected
  - [x] Rate-limited Owner-only POST /api/admin/email/test executes synchronous transport delivery, audits invocation, and returns accepted status or sanitized error without leaking secrets
  - [x] Go unit/httptest suites, docs/operations/smtp-deliverability.md, and live end-to-end inbox receipt from Render confirm actual email delivery across test endpoint and important notification triggers

#### `[IMPLEMENTED]` `[FIX]` FIX-006: Enforce Real-Time & Server-Side Title Case Project Naming
- **Objective:** Normalize project names strictly to Every-Word Title Case (with hyphen splits) in real time on frontend inputs and server-side on POST/PATCH APIs while leaving legacy DB rows untouched until edited
- **Depends on:** None
- **Completed at:** `2026-12-23T11:26:36Z`
- **Acceptance Criteria:**
  - [x] Shared Go and TypeScript strict Every-Word Title Case normalizer handles whitespace, mixed casing (e.g. InVentory sYsTEM -> Inventory System), and hyphens (direct-selling -> Direct-Selling)
  - [x] CreateProjectDialog and ProjectSettingsPanel format Project Name in real time while preserving caret position and mid-typing spaces
  - [x] Backend NormalizeProjectName auto-normalizes POST /api/projects and PATCH /api/projects/{projectId} payloads while enforcing 1..120 rune bounds and keeping archived confirmName exact-match intact
  - [x] Go unit/handler tests, Vitest component/util tests, and E2E specs pass with full regression coverage

#### `[IMPLEMENTED]` `[FIX]` FIX-007: Client-Friendly New Request Rich Text Editor & Request Type Help Popover
- **Objective:** Replace the Markdown textarea and Write/Preview tabs in RequestFormDialog with a minimal zero-dependency Rich Text Editor (Headings, Normal text, Bold, Bulleted/Numbered lists, inline Popover Links) backed by sanitized Markdown, and add an inline circled ? Popover explaining all 6 Request Types in plain language
- **Depends on:** None
- **Completed at:** `2026-12-23T11:40:10Z`
- **Acceptance Criteria:**
  - [x] Zero-dependency Svelte 5 RichTextEditor replaces Markdown textarea and Write/Preview tabs in RequestFormDialog (Create & Edit modes) with only Heading (H2), Normal text, Bold, Bulleted list, Numbered list, and Link tools
  - [x] Editor hydrates existing Markdown safely and serializes back to canonical Markdown compatible with backend SanitizeMarkdownDescription, strict CSP, and zero-{@html} SafeMarkdown rendering
  - [x] Link button opens an inline Popover (reusing ui/popover) with http(s)-validated URL, optional display text, and Unlink action
  - [x] Circled question mark icon inline beside Request type heading opens the existing Popover wrapper on hover, click, and keyboard focus with plain-English explanations of all 6 request types
  - [x] Client onboarding tour copy in steps.ts and Vitest/E2E tests are updated and passing

#### `[IMPLEMENTED]` `[FIX]` FIX-008: Responsive Multi-Line Project Name Sizing in Home Workspace Cards
- **Objective:** Replace single-line truncate on Home (/) Workspace project card titles with responsive bold typography tiers that wrap cleanly and only clamp after 3 lines on excessively long names while preserving CardDescription styling
- **Depends on:** None
- **Completed at:** `2026-12-23T12:58:56Z`
- **Acceptance Criteria:**
  - [x] Home (/) Workspace project card titles dynamically apply bold typography tiers (<=28 chars: 16px, 29-55 chars: 14px wrapping, >55 chars: 13px with line-clamp-3 fallback and native title tooltip)
  - [x] CardDescription styling, Archived badge alignment, card footer layout, and compact single-line AppSidebar/AppHeader titles remain preserved
  - [x] Vitest unit tests verify length-tier styling, bold weight, wrapping, fallback clamp, and preserved CardDescription

#### `[IMPLEMENTED]` `[FIX]` FIX-009: Replace Dynamic Project Name in Invite Request Access Button with Static Label
- **Objective:** Long project titles overflow the fixed-height nowrap Request Access button on /invite/[token] -> remove dynamic project_name from the CTA label and keep layout responsive
- **Depends on:** None
- **Completed at:** `2026-12-23T14:43:40Z`

#### `[IMPLEMENTED]` `[FIX]` FIX-010: Highlight active Access Requests link in AppSidebar
- **Objective:** Access Requests sidebar item lacked active styling and aria-current on /admin/approvals -> wire activeAdminNav === 'approvals' in AppSidebar matching sibling admin links
- **Depends on:** None
- **Completed at:** `2026-12-23T14:57:08Z`

### FEATURES — Post-MVP Features & Enhancements (`IMPLEMENTED`)
**Milestone:** Incremental context-anchored product features.

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-001: Trello-Style Tactile Kanban Card Drag-and-Drop
- **Objective:** Upgrade Kanban request card drag-and-drop with a pointer-driven lifted and tilted floating card, responsive column drop-zone previews, and smooth drop settle animations while preserving existing board behavior and RBAC.
- **Depends on:** None
- **Completed at:** `2026-12-22T14:31:54Z`

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-002: Real-Time Notification Sounds for Group Chat and Notifications
- **Objective:** Add distinct, lightweight, duplicate-safe notification sounds for incoming Group Chat messages and in-app Notifications integrated into existing real-time event handlers with browser autoplay handling.
- **Depends on:** None
- **Completed at:** `2026-12-22T16:05:42Z`

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-003: Open-Source Project README & Local Setup Guide
- **Objective:** Write a comprehensive open-source README.md under the MIT License with step-by-step local setup, environment configuration, architecture, testing, and contribution documentation for users and developers.
- **Depends on:** None
- **Completed at:** `2026-12-22T17:31:05Z`

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-008: Automatic Render Free-Tier Server Wake-Up & Readiness Gate
- **Objective:** Harden GET /api/healthz (Cache-Control: no-store, Neon DB ping, polling-safe per-IP rate limit) and implement a singleton automatic backend readiness wake-up controller across all entry routes with zero-delay fast path when awake, sequential non-overlapping 2s->3s->4s polling, 8s per-probe timeouts, 90s max wait recovery UI, and jargon-free progressive copy on PageLoader.
- **Depends on:** None
- **Completed at:** `2026-12-23T03:49:26Z`
- **Acceptance Criteria:**
  - [x] GET /api/healthz returns Cache-Control: no-store, validates PostgreSQL readiness, and allows controlled wake-up polling without false 429s
  - [x] All entry routes (/login, /invite/[token], /, /projects/*, /admin/*) automatically detect sleeping/unavailable backends, deduplicate wake-up probes, and proceed seamlessly once ready with zero manual refresh or clicks
  - [x] Already-awake backends follow a zero-delay fast path without blocking normal app usage, and mid-session WebSocket drops continue using the 32px ConnectionBanner
  - [x] Sequential non-overlapping 2s->3s->4s polling with 8s AbortController per-probe timeouts shows jargon-free progressive PageLoader copy and transitions cleanly to a Retry recovery state after 90s max wait

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-009: Interactive Guided Onboarding Tour for New Clients
- **Objective:** Persist client onboarding progress and completion in PostgreSQL (backfilling existing users as completed) and build a zero-dependency, responsive Svelte 5 spotlight onboarding tour for new clients aligned with Reqora invariants (no priority fields, read-only Google profile), with non-skippable required steps, skippable optional steps, cross-session resume, and manual Replay support.
- **Depends on:** None
- **Completed at:** `2026-12-23T04:42:29Z`
- **Acceptance Criteria:**
  - [x] SQL migration 00002_client_onboarding.sql persists client onboarding state/progress across sessions and devices while backfilling existing users as completed so returning clients are never forced into the tour
  - [x] Zero-dependency responsive Svelte 5 spotlight tour targets global_role=client exclusively, shows a brief non-blocking tip on / with 0 projects, and auto-launches on first entry into an active non-archived approved project
  - [x] Required non-skippable steps cover Workspace overview, Navigation, interactive non-destructive RequestFormDialog walkthrough (Request Type, Title, Description, Optional Reference URL, Submit), 6-column Kanban & type filter, Request Details/Edit-Withdraw/Comments, and Group Chat + Notification Bell with plain-English copy
  - [x] Optional individually skippable steps cover Appearance/Theme and Account Settings (Email mute & Notification sounds); completing all required steps permanently marks onboarding complete, interrupted required sessions resume cleanly, and Settings exposes a manual Replay Guided Tour action

### RELEASE-1 — Initial Release & Production Deployment (`IMPLEMENTED`)
**Milestone:** v1.0.0 GitHub Release published and Reqora live in production on Vercel, Render, Neon PostgreSQL, Google OAuth 2.0, Cloudflare Turnstile, and Brevo Free SMTP

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-004: Initial Git Release & Repository Publishing
- **Objective:** Add DRAFT.md to .gitignore, verify zero secrets in working tree, commit all project changes to main, push to origin, confirm GitHub Actions CI passes green, create annotated tag v1.0.0, and publish the full v1.0.0 GitHub Release.
- **Depends on:** None
- **Completed at:** `2026-12-22T18:13:24Z`
- **Acceptance Criteria:**
  - [x] DRAFT.md is gitignored (preserved locally) and zero .env/secret files are tracked or committed
  - [x] All project code, SDD docs/specs, and AI adapters are committed cleanly to main and pushed to origin
  - [x] GitHub Actions CI (.github/workflows/ci.yml) passes green on origin/main before tagging
  - [x] Annotated Git tag v1.0.0 and full GitHub Release with structured release notes are published and verified synchronized

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-005: Production MCP Connections & Core Infrastructure Setup
- **Objective:** Connect and verify Vercel, Neon, and Render MCP integrations; provision co-located Singapore (ap-southeast-1) Neon PostgreSQL (reqora-prod) and Render Go API (reqora-api) plus Vercel SPA (reqora); run migrations and reqora_app role hardening; configure dedicated Reqora Google OAuth 2.0 Web Client, Cloudflare Turnstile production keys, and offline age backup keypair.
- **Depends on:** FEAT-004
- **Completed at:** `2026-12-22T18:48:15Z`
- **Acceptance Criteria:**
  - [x] Vercel plugin MCP, official remote Neon MCP, and official remote Render MCP connections are authenticated and verified
  - [x] Dedicated Neon project reqora-prod (Singapore) has all 14 migrations applied and reqora_app least-privilege role hardened (append-only audit_logs)
  - [x] Dedicated Render service reqora-api (Singapore, -tags production) and Vercel project reqora are provisioned with OWNER_EMAIL=poncardask03@gmail.com and zero committed secrets
  - [x] Dedicated Reqora Google OAuth 2.0 Web Client (poncardask03@gmail.com consent contact), real Cloudflare Turnstile production keys, and offline age backup keypair are configured

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-006: Production Transactional SMTP & Deliverability Configuration
- **Objective:** Configure Brevo Free SMTP (smtp-relay.brevo.com:587, starttls, 300 emails/day) with verified sender poncardask03@gmail.com for Reqora's existing P4-S3 notifications and P5-S1 Owner security alerts, inject SMTP_* env vars into Render, and verify live outbound delivery.
- **Depends on:** FEAT-005
- **Completed at:** `2026-12-22T19:15:39Z`
- **Acceptance Criteria:**
  - [x] Brevo Free SMTP account and verified sender poncardask03@gmail.com (SMTP_FROM_NAME=Reqora) are configured with zero code changes to wneessen/go-mail
  - [x] SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS, SMTP_FROM, SMTP_FROM_NAME, and SMTP_TLS_MODE=starttls are stored exclusively in Render environment variables
  - [x] Exclusive Google OAuth 2.0 scope is preserved (notifications and security alerts only; zero local password reset flows) and future custom-domain SPF/DKIM/DMARC steps are documented
  - [x] Live transactional email delivery succeeds and is confirmed in Brevo delivery logs and recipient inbox

#### `[IMPLEMENTED]` `[FEATURE]` FEAT-007: Production Deployment Cutover & End-to-End Verification
- **Objective:** Align frontend/vercel.json rewrite target with the live Render URL, disable Render/Vercel git auto-deploy so GitHub Actions ci.yml gates every release, configure production and db-backup.yml GitHub Actions secrets, run the gated production deployment, and verify live end-to-end flows.
- **Depends on:** FEAT-006
- **Completed at:** `2026-12-22T19:38:46Z`
- **Acceptance Criteria:**
  - [x] frontend/vercel.json /api/* rewrite points to the live production Render backend URL and Render/Vercel git auto-deploy is disabled in favor of GitHub Actions ci.yml
  - [x] All required GitHub Actions secrets for ci.yml deploy and db-backup.yml (30-day encrypted artifact retention) are configured and gated deploy succeeds
  - [x] Production smoke tests pass: /api/healthz 200 OK, Google OAuth login & Owner bootstrap (poncardask03@gmail.com), Turnstile invite flow, live WebSocket Kanban/chat sync, and Brevo SMTP notification delivery
  - [x] Manual workflow_dispatch run of db-backup.yml succeeds and produces a verified encrypted .dump.age + .sha256 artifact
