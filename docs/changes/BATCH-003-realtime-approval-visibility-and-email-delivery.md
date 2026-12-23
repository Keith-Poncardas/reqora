---
artifact: batch
status: approved
version: 2
updated_at: '2026-12-23T05:01:34Z'
upstream_hashes:
  project_context: 4f67de487e76345cb3affb7b854a8a3aaa74069ad9e595315e57d471212d5672
  database: 1e8ec21ca0ae5445b12940f4bf0fa83caa8a983886089a5a645655d5ef1592d8
  design: 32f7b8dc4adcd2da143a24b8f13a024e8a7214e9e6cca77c2ed47bc65706446f
---

# Batch Change Intake: BATCH-003 — Real-Time Project Visibility After Client Approval & Production Email Delivery Fix

## 1. Verbatim Raw Request
> Please fix the following two issues in the web application:
>
> ### 1. Real-Time Project Visibility After Client Approval
>
> There is a slight issue with the project invitation and approval workflow.
>
> When a client accepts and gets approved through the **Invite Client** feature, the associated project should automatically become visible in the client's dashboard.
>
> However, the current behavior is that the approved project does not immediately appear. I have to manually refresh the entire page before the project becomes visible.
>
> **Expected behavior:**
> - Once a client has been successfully approved, the associated project should immediately appear in their dashboard.
> - Implement real-time updates so the client does not need to manually refresh the page.
> - Ensure the project visibility is synchronized between the admin and client sides.
> - Make sure the update happens reliably after the approval process is completed.
> - Avoid unnecessary full-page reloads.
>
> Please investigate the existing approval workflow and identify why the client dashboard is not updating automatically. Implement the appropriate solution based on the application's existing architecture and real-time capabilities.
>
> ### 2. Fix SMTP Email Notifications
>
> The SMTP email notification system also appears to be broken.
>
> I have already tried testing the email notifications, but I am not receiving any emails at all, including important notifications that should be delivered to users.
>
> **Expected behavior:**
> - Investigate and fix the existing SMTP configuration and email delivery implementation.
> - Ensure that the application can successfully send emails using the configured SMTP credentials.
> - Verify that important notification events actually trigger email delivery.
> - Check the email sending logic, SMTP connection, authentication, environment variables, and error handling.
> - Make sure failed email deliveries are properly logged so issues can be identified and debugged.
> - Ensure that important notifications are not silently skipped or lost.
> - Test the actual email delivery process rather than simply checking whether the SMTP connection succeeds.
>
> **Important:** Do not just implement a superficial fix. Trace the complete notification flow, from the event that triggers the notification to the actual email delivery.
>
> ### General Requirements
>
> - Inspect the existing codebase before making changes.
> - Follow the application's existing architecture, coding conventions, and design patterns.
> - Avoid unnecessary dependencies or introducing a new architecture just to solve these issues.
> - Ensure that the fixes do not break existing features or workflows.
> - Pay attention to error handling, reliability, and maintainability.
> - Test both fixes thoroughly and verify that they work as expected.
>
> The goal is to make project approval updates genuinely real-time and ensure that important email notifications are reliably delivered to their intended recipients.

## 2. Context Impact Scan & Verified Root-Cause Grouping

These are **two independent defects** with distinct root causes across the real-time WebSocket/store layer (Fix #1) and the production email transport/notification delivery pipeline (Fix #2). Neither requires a new database migration or a new architecture.

### Bug Group 1 — Real-Time Project Visibility After Client Approval (Client & Admin Sync)
- **Project Context Alignment:** `docs/context/project-context.md` Sections 4.1 (approval-gated client onboarding), 4.4 (real-time notifications over the single multiplexed WebSocket), and 5.1 (Render free-tier reconnect catch-up without polling).
- **Verified Root Causes (Exact File Paths & Symbols):**
  1. **Primary Root Cause — Stale Cache Short-Circuit on `access_approved` & `access_requested` (`frontend/src/lib/components/projects/WorkspaceChrome.svelte` L165–171, L204–223; `frontend/src/lib/stores/projects.svelte.ts` L54–62; `frontend/src/lib/stores/invites.svelte.ts` L190–199):**
     - `WorkspaceChrome.svelte` calls `projectsStore.loadProjects()` and `invitesStore.loadPendingApprovals()` **without `{ force: true }`** when live `notification.created` frames arrive (`access_approved`, `member_removed`, `access_requested`) and inside `handleSelectNotification`.
     - Because `ProjectsStore.loadProjects()` returns cached `this.projects` whenever `!force && this.loaded` is `true` (already `true` after initial `/` load holding `[]`), **no `GET /api/projects` request is ever issued** until a manual full-page reload.
  2. **Concurrent Fetch Ordering Race (`frontend/src/lib/stores/projects.svelte.ts`, `frontend/src/lib/stores/invites.svelte.ts`):**
     - Neither store has a monotonic `loadSeq` guard; an older in-flight fetch can overwrite a newer forced post-approval refresh.
  3. **Missing Reconnect Catch-Up (`frontend/src/lib/stores/realtime.svelte.ts` `runReconnectCatchUp`, L465–510):**
     - Reconnecting after a Render sleep or transient disconnect reconciles requests, comments, chat, and notifications, but never refreshes `projectsStore` or `invitesStore`.
  4. **Lifecycle Coupling & `/invite/[token]` Pending-Screen Gap (`frontend/src/routes/invite/[token]/+page.svelte`, `frontend/src/lib/components/projects/WorkspaceChrome.svelte`):**
     - Store sync lives only inside `WorkspaceChrome.svelte`'s `$effect`, and `/invite/[token]` does not connect `realtimeStore` while waiting in `pending` state.
  5. **Admin-Side Multi-Tab Synchronization Gap (`backend/internal/invites/service.go`, `backend/internal/realtime/`, `frontend/src/routes/admin/approvals/+page.svelte`, `frontend/src/lib/components/projects/ProjectMembersPanel.svelte`):**
     - Approving/declining a client does not broadcast a sync event to all Owners and assigned Developers, leaving other open admin tabs' pending approvals badge, `/admin/approvals` queue, and `ProjectMembersPanel` member list/count out of date.
- **Locked Decisions (from Grill):**
  - Connect `realtimeStore` on `/invite/[token]` for authenticated visitors in `pending` state; upon real-time approval, force-refresh `projectsStore`, show a success toast, and **auto-navigate directly to `/projects/{projectId}`** (and on real-time decline, update the card state to `declined`).
  - Push explicit user-scoped WebSocket sync events from a new `realtime.BindInviteHooks` bridge: `project.access_granted` to the approved client (symmetric with `project.access_revoked`) and `access_request.updated` / `access_request.created` to Owners and assigned Developers so pending badges, `/admin/approvals`, and `ProjectMembersPanel` synchronize immediately across admin tabs.
  - Keep existing 8 `P4-S3` notification/email triggers unchanged (`AssignDeveloper` stays out of scope).
- **Database Impact:** None.
- **Design / UI Impact:** None — reuses existing `/` workspace grid, `AppSidebar`, `NotificationBellPopover`, Sonner toasts, and `/invite/[token]` states.

### Bug Group 2 — Broken Production Email Notifications (Render SMTP Block + Delivery Pipeline Reliability)
- **Project Context Alignment:** `docs/context/project-context.md` Sections 4.4, 5.2, 6, and `.agentic/memory/decisions.md` (`ADR-002`, `ADR-007`, `ADR-008`).
- **Verified Root Causes (Live Production Evidence + Full Code Trace):**
  1. **Primary Production Root Cause — Render Free Tier Blocks Outbound SMTP Ports 25, 465, and 587 (Confirmed via Render MCP Logs & Service Inspection):**
     - Live Render service `reqora-api` (`srv-dclc61avcj2c73enbt5g`, `plan: "free"`, Singapore) has all 7 `SMTP_*` variables configured (`smtp_configured: true`, `smtp_port: 587`, `smtp_tls_mode: starttls`).
     - Live Render application logs (`2026-12-22T19:44:54Z`–`19:46:54Z`) show **8/8** real notification emails (`access_requested`, `access_approved`, `request_status_changed`) failing with `dial failed: dial tcp 142.251.12.109:587: i/o timeout` (`smtp.gmail.com:587`) because Render Free Web Services block outbound TCP ports 25, 465, and 587.
     - Locally, `backend/.env` omits all `SMTP_*` variables, running in silent `NoopTransport` mode.
  2. **Zero Retry / Backoff (`backend/internal/mailer/mailer.go` `AsyncMailer.worker`, L316–331):** Single delivery attempt permanently drops important notifications on transient failures.
  3. **Ignored Enqueue Results & Weak Observability (`backend/internal/mailer/mailer.go`, `backend/internal/notifications/service.go` L764–791 & L236–253):** `s.mailer.Enqueue(...)` return value is discarded; no structured delivery-success log (`INFO`) or detailed failure metadata (`transport`, `attempt`, `duration_ms`, error classification); silent skips without diagnostic traces.
  4. **Premature Debounce Slot Consumption (`backend/internal/notifications/service.go` L778–788):** `email_debounce_state` is stamped before `Enqueue` succeeds, suppressing offline digests for 15 minutes even if queueing fails.
- **Locked Decisions (from Grill):**
  - Implement a zero-dependency **Gmail REST API over HTTPS (port 443)** transport (`GmailAPITransport` using Go stdlib `net/http` + `encoding/base64` RFC 2822 multipart MIME against `https://gmail.googleapis.com/gmail/v1/users/me/messages/send` with narrow `https://www.googleapis.com/auth/gmail.send` OAuth2 refresh-token auth) implementing the existing `mailer.Transport` interface—~500 emails/day free, native `gmail.com` SPF/DKIM/DMARC PASS for `poncardask03@gmail.com` with zero custom domain and zero Render port blocking.
  - Preserve provider-agnostic `GoMailTransport` (`SMTP_*`) intact for local dev, paid Render instances, and self-hosted deployments, selected via `EMAIL_TRANSPORT=auto|gmail_api|smtp` (`auto` prefers `gmail_api` when `GMAIL_REFRESH_TOKEN` is configured, else `smtp` when `SMTP_HOST` is set, else `noop`), with a startup warning if `smtp` targets ports `25`/`465`/`587` in a Render environment.
  - Harden `AsyncMailer` with bounded transient retries (exponential backoff, non-retryable 4xx fast-fail, graceful shutdown cancellation), structured success/retry/failure/skip logging (strictly secret-free), enqueue-failure handling (rolling back/avoiding burned debounce slots on rejected enqueue), and a rate-limited Owner-only **`POST /api/admin/email/test`** endpoint (CSRF + Origin protected, audited, synchronous `transport.Send` returning delivery confirmation or sanitized error) so actual end-to-end email delivery can be verified directly from the deployed Render runtime alongside real notification triggers.
- **Database Impact:** None (reuses `notifications`, `email_debounce_state`, `users.email_notifications_enabled`, and `audit_logs` under `reqora_app` DML grants).
- **Design / UI Impact:** None.

## 3. Proposed Breakdown & Ordering
- **Target Phase:** `FIXES` (`Bug Fixes & Maintenance` — two independent, surgically scoped bug fixes).

| Order | Kind | Proposed Title | Depends On | Objective & Key Criteria |
|---:|---|---|---|---|
| 1 | `fix` | Real-Time Project Visibility & Bidirectional Approval Sync | None | Fix stale-cache short-circuiting so client approval immediately surfaces the project on `/` and in the sidebar without manual refresh: add `realtime.BindInviteHooks` emitting `project.access_granted` (to approved client) and `access_request.updated` / `access_request.created` (to Owners & assigned Developers); handle approval, removal, and access-request sync directly in `realtimeStore` with forced fetches (`{ force: true }`); add monotonic `loadSeq` race guards to `projectsStore` and `invitesStore`; add `projectsStore` and `invitesStore` catch-up to `realtimeStore.runReconnectCatchUp()`; connect `realtimeStore` on `/invite/[token]` while pending to auto-navigate to `/projects/{projectId}` with a toast on approval (and flip to `declined` on decline); synchronize `/admin/approvals` and `ProjectMembersPanel` live across admin tabs; cover with Go + Vitest regression tests. |
| 2 | `fix` | Production HTTPS Email Delivery (Gmail API + SMTP), Retries & Observability | None | Resolve Render Free-Tier outbound SMTP port 25/465/587 blocking by adding a zero-dependency Go stdlib `GmailAPITransport` over HTTPS (port 443, narrow `gmail.send` scope, cached OAuth2 refresh-token exchange) behind `mailer.Transport` via `EMAIL_TRANSPORT=auto\|gmail_api\|smtp` while preserving `GoMailTransport` (`SMTP_*`) intact; add bounded transient retries with backoff and clean shutdown cancellation in `AsyncMailer`; emit secret-free structured delivery success, retry, failure, and skip logs; check `Enqueue` return values and prevent burning `email_debounce_state` slots on rejected enqueue; add a rate-limited Owner-only `POST /api/admin/email/test` endpoint for live synchronous delivery testing from Render; update docs/ADRs and verify actual inbox delivery from Render across both `/api/admin/email/test` and real notification triggers. |

*(Ordering rationale: Fix #1 is purely in-repo backend/frontend real-time sync with zero external credential steps and can ship immediately; Fix #2 pairs code hardening with configuring `GMAIL_REFRESH_TOKEN` on Render and verifying live end-to-end inbox delivery from the Render runtime.)*

## 4. Surgical Upstream Doc Deltas
Upon approval of `BATCH-003` (and/or during execution), apply surgical deltas (followed by `atool approve <artifact>` + `atool roadmap sync-hashes`) to:
- `docs/context/project-context.md`: Amend Sections 4.4, 5.1, and 6 to document dual free-tier email delivery (provider-agnostic `SMTP_*` via `wneessen/go-mail` **plus** zero-dependency HTTPS Gmail REST API transport on Render Free Tier where outbound SMTP ports 25/465/587 are blocked).
- `docs/operations/smtp-deliverability.md` & `.agentic/memory/decisions.md`: Document the Render Free-Tier SMTP port-blocking root cause, `ADR-010` (Gmail REST API over HTTPS on Render Free Tier alongside `GoMailTransport`), OAuth consent publishing note (Production vs 7-day Testing token expiry), and live Render delivery verification runbook.

## 5. Open Questions & Ambiguities
None — all ambiguities resolved.
