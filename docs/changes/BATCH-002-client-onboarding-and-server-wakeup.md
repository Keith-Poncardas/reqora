---
artifact: batch
status: approved
version: 2
updated_at: '2026-12-23T03:31:20Z'
upstream_hashes:
  project_context: f6f394002d4a20803a802cc82145828b65f346b1dfb50c5289a1573bb15d2d2c
  database: 1e8ec21ca0ae5445b12940f4bf0fa83caa8a983886089a5a645655d5ef1592d8
  design: 32f7b8dc4adcd2da143a24b8f13a024e8a7214e9e6cca77c2ed47bc65706446f
---

# Batch Change Intake: BATCH-002 — Automatic Server Wake-Up Experience & Interactive Client Onboarding Tour

## 1. Verbatim Raw Request
> ## 1. Implement an Interactive Guided Onboarding Tour for New Clients
>
> Add a guided onboarding feature to help newly registered clients learn how to use the web system, especially those who are not familiar with modern software applications or need more time to adapt to new tools.
>
> The goal is to make the onboarding experience as simple, interactive, and easy to follow as possible.
>
> ### Guided Tour Behavior
>
> - Automatically start the guided onboarding tour when a new client signs in for the first time.
> - Use an interactive spotlight or product-tour approach similar to what modern SaaS applications use.
> - Highlight the specific UI element that the client needs to interact with at each step.
> - Blur or dim the rest of the interface so the client's attention stays focused on the current instruction.
> - Display a clear instructional tooltip or dialog explaining what the highlighted element does and what action the client needs to perform.
> - Include smooth transitions, subtle animations, and polished visual effects when moving between steps.
> - Make the experience responsive and ensure it works properly on both desktop and mobile devices.
>
> ### Required and Optional Onboarding Steps
>
> The onboarding process must distinguish between essential system workflows and optional features.
>
> **Required steps:**
>
> These cover the core functionality that every client must understand before using the system independently.
>
> For example:
> 1. Introduce the client to the dashboard and explain its purpose.
> 2. Explain how to navigate the system.
> 3. Guide the client through creating their first project request.
> 4. Explain how to select the appropriate request category.
> 5. Explain how to set the request priority.
> 6. Show the client how to provide a detailed description of their request.
> 7. Guide them through submitting the request.
> 8. Explain where they can monitor the status and progress of their submitted requests.
> 9. Explain how to view updates and communicate regarding their requests.
>
> These are examples of the core workflow. Review the actual application and identify all essential client-facing features that should be included in the onboarding process.
>
> **Important:** Required onboarding steps must not have a Skip button. New members must complete the essential guided steps so they understand how to use the main functionality of the system.
>
> **Optional steps:**
>
> For secondary features, such as exploring settings, profile customization, and other non-essential functionality, allow clients to skip the individual steps if they prefer.
>
> ### Onboarding Completion and Persistence
>
> - Once a client completes the required onboarding process, mark their onboarding as completed.
> - Do not automatically show the same onboarding tour again on subsequent logins.
> - Persist onboarding progress using the appropriate backend mechanism so it remains consistent across sessions and devices.
> - If a client closes their browser or loses their connection during onboarding, their progress should be handled appropriately. They should be able to resume the unfinished required steps instead of unnecessarily starting over.
> - Ensure that existing clients who have already been using the system are not unexpectedly forced into the onboarding experience.
> - Keep the onboarding implementation maintainable so additional guided steps can be introduced when new features are added in future releases.
>
> ### Instructional Content and UX
>
> Write all onboarding instructions in simple, natural English.
>
> Assume that some clients have little to no experience using this type of software. Avoid complicated technical terminology.
>
> Every instruction should clearly explain:
> - What the highlighted element is.
> - What it is used for.
> - What the client needs to do.
> - What happens after completing the action.
>
> Keep each instruction short, understandable, and easy to follow.
>
> The overall experience should feel like someone is personally guiding the client through the application rather than simply displaying a series of informational pop-ups.
>
> ---
>
> ## 2. Fix the Render Free-Tier Server Wake-Up Experience
>
> Improve the application's server wake-up mechanism because the backend is currently hosted on Render's free tier, which can put the server to sleep after a period of inactivity.
>
> Currently, users may need to retry their actions or manually wait for the backend to become available. I want this process to be automatic and seamless.
>
> ### Expected Behavior
>
> - Automatically detect when the backend server is sleeping or temporarily unavailable.
> - Automatically initiate the necessary request to wake up the Render server.
> - Display a clean, modern loading screen or loading indicator while waiting for the backend to become available.
> - Keep the loading indicator active until the backend successfully responds and is ready to handle application requests.
> - Automatically proceed to the application once the backend is fully operational.
> - Users should not need to manually refresh the page, retry their requests, or click anything to wake up the server.
>
> ### Important Implementation Details
>
> - Implement a proper backend health-check mechanism to determine whether the server is actually ready.
> - Handle temporary connection failures, request timeouts, and server startup delays gracefully.
> - Use controlled polling with reasonable intervals and appropriate timeout handling instead of continuously sending requests.
> - Prevent unnecessary duplicate wake-up requests.
> - Ensure that the loading experience does not become stuck indefinitely if the backend fails to start.
> - Provide an appropriate error state and recovery option if the server cannot become available after a reasonable waiting period.
> - Make sure this mechanism does not interfere with normal application behavior when the backend is already awake.
>
> **The intended user experience is simple:**
>
> When a client opens the application and the Render backend is asleep, the application should automatically wake up the server, display a loading indicator, wait until the backend is ready, and then proceed normally.
>
> The client should not have to understand anything about Render, server sleeping, backend initialization, or infrastructure limitations.
>
> ---
>
> ## General Implementation Requirements
>
> Before implementing anything, inspect the existing codebase and understand the current application architecture, authentication flow, client dashboard, routing, and backend communication.
>
> - Reuse existing components and infrastructure whenever practical.
> - Avoid introducing unnecessary dependencies.
> - Keep the implementation clean, modular, and maintainable.
> - Ensure that the onboarding feature does not interfere with existing authentication, project requests, or other application functionality.
> - Follow the existing design system and maintain visual consistency.
> - Test both features against realistic scenarios, including first-time sign-ins, returning clients, interrupted onboarding sessions, sleeping servers, and already-active servers.
>
> **Priority:** Both features should be implemented as polished, production-ready improvements rather than temporary UI workarounds. The primary objective is to make the application easier to use for new clients and eliminate unnecessary friction when accessing the system.

## 2. Context Impact Scan
- **Project Context Alignment:**
  - Both features align with `docs/context/project-context.md` (non-technical client friendliness in Sections 1–2, Render free-tier resilience in Sections 5.1–5.2, zero unnecessary dependencies in Section 7.2, and mandatory unit/integration/E2E testing in Section 7.3).
  - **Hard Domain Invariant Conflicts Identified Against Example Steps in the Raw Prompt:**
    1. **No Priority / Urgency Controls (`project-context.md` Section 4.2, `design-system.md` Section 9, `requests` schema):** The raw prompt lists *"5. Explain how to set the request priority"* as an example step, while explicitly instructing us to review the actual application. Reqora **strictly forbids** priority/urgency fields. The actual client request form (`frontend/src/lib/components/requests/RequestFormDialog.svelte`) consists of: **Request Type** (6 canonical types: Bug Report, Feature Request, Quick Fix, Improvement, General Concern, Other), **Title**, **Description** (basic Markdown with Write/Preview toggle), **Reference URL (optional)** (inert `http(s)` only; zero file uploads in v1), and **Submit Request**.
    2. **Read-Only Google Profile — No Profile Customization (`project-context.md` Section 4.6, `UserSettingsDialog.svelte`):** The raw prompt mentions *"profile customization"* as an example optional step. Reqora enforces exclusive Google OAuth with read-only name, email, and Google avatar (zero upload/edit controls). The actual optional/secondary client controls are **Appearance / Theme switching** (Light / Dark / System in the sidebar account menu and Settings), **Email notifications mute toggle**, **Notification sounds toggle**, and **Sidebar collapse**.
  - **Approval-Gated Client Lifecycle Constraint (`project-context.md` Section 4.1):** Newly registered clients who sign in via Google OAuth have **zero approved projects** until an Owner or assigned Developer approves their access request (submitted via `/invite/[token]`). On `/` (`frontend/src/routes/+page.svelte`), a client with 0 approved projects only sees a welcome empty state (`"You have no approved projects yet..."`)—the Kanban board, `+ New Request` form, per-request comments, and Project Group Chat only exist once the client enters an approved project workspace (`/projects/[projectId]`).
- **Database Impact:**
  - **Server Wake-Up Feature:** No schema changes required; `GET /api/healthz` already validates Neon PostgreSQL connectivity via `database.CheckHealth` (`backend/internal/httpserver/health.go`).
  - **Client Onboarding Tour:** Requires a new Goose SQL migration (`backend/migrations/00002_client_onboarding.sql`) to persist per-user onboarding status, progress (`current_step` / completed steps), tour version, and completion timestamp in PostgreSQL—and to **backfill all existing users as completed** during migration so returning clients are never forced into the tour. Surgical updates needed in `docs/database/architecture.md` and `docs/database/erd.md`.
- **Design / UI Impact:**
  - Follows `docs/design/design-system.md` (Zinc monochrome tokens, Light/Dark/System theme parity, `PageLoader.svelte`, WCAG AA contrast, `prefers-reduced-motion` safety, responsive `< 768px` mobile layout, zero inline scripts under `frontend/vercel.json` strict CSP).
  - **Server Wake-Up UI:** Reuses/extends `PageLoader.svelte` (`frontend/src/lib/components/layout/PageLoader.svelte`) with calm, non-technical status copy (no mention of Render, sleeping servers, or cold starts) and a clean retry/error card only if the max wait budget expires. Preserves `ConnectionBanner.svelte` for non-disruptive mid-session WebSocket reconnects.
  - **Onboarding Tour UI:** Introduces a lightweight, responsive spotlight overlay + backdrop dim/blur + anchored floating instruction card (`shadcn-svelte` styling, keyboard-accessible, mobile-safe bottom/anchored positioning, smooth step transitions respecting `prefers-reduced-motion`) using zero heavy third-party tour libraries. Surgical updates needed in `docs/design/design-system.md`.
- **Related Specs & Code:**
  - **Server Wake-Up Touchpoints:**
    - `backend/internal/httpserver/health.go` & `server.go`: `GET /api/healthz` currently lacks `Cache-Control: no-store` (risking cached stale 503/200 during wake-up) and runs behind the global IP rate limiter (`global_ip`).
    - `frontend/src/lib/api/client.ts`: `apiFetch` currently has no request timeout (`AbortController`) or wakeable-failure classification (`0`, `502`, `503`, `504`).
    - `frontend/src/lib/stores/auth.svelte.ts` & `frontend/src/lib/components/auth/AuthGuard.svelte`: Currently drops immediately to a manual `"Waking server — Retry connection"` screen (`auth-retry-screen`) on the first transient 5xx/network failure instead of automatically polling `/api/healthz` and resuming.
    - `frontend/src/routes/login/+page.svelte` & `frontend/src/routes/invite/[token]/+page.svelte`: `/login` links directly to `/api/auth/google/start` (full-page redirect that can hit a Vercel proxy 502/504 if Render is asleep), and `/invite/[token]` drops to a manual Retry error on cold-start failure.
    - `frontend/src/lib/stores/realtime.svelte.ts` & `ConnectionBanner.svelte`: Already handles mid-session WebSocket drops with exponential backoff and REST catch-up.
  - **Client Onboarding Touchpoints:**
    - `backend/internal/auth/{models,repository,service,handlers}.go`: `GET /api/auth/me` (`UserDTO`) and `PATCH /api/users/me/settings` (plus new dedicated onboarding progress endpoint or nested onboarding resource).
    - `frontend/src/lib/types/domain.ts`, `frontend/src/lib/stores/auth.svelte.ts`, and a new dedicated `onboarding.svelte.ts` store + declarative step registry.
    - Client-facing UI targets for spotlight anchoring (`data-tour` attributes):
      - `frontend/src/routes/+page.svelte` (Workspace overview / approved projects list)
      - `frontend/src/lib/components/layout/{AppSidebar,AppHeader,AppShell}.svelte` (Navigation sidebar / mobile drawer, workspace tabs `Board` / `Chat`, `+ New Request` button, account popover)
      - `frontend/src/routes/projects/[projectId]/+page.svelte` (Project workspace tabs, request lifecycle)
      - `frontend/src/lib/components/requests/{KanbanBoard,RequestFormDialog,RequestDetailSheet,RequestCommentsSection}.svelte` (6-column Kanban board, type filter, request creation fields, detail drawer & comments)
      - `frontend/src/lib/components/chat/ProjectChatPanel.svelte` (Project Group Chat)
      - `frontend/src/lib/components/notifications/NotificationBellPopover.svelte` (Real-time notification bell)
      - `frontend/src/lib/components/settings/UserSettingsDialog.svelte` (Theme, Email mute, Notification sounds, optional Replay Tour trigger)

## 3. Proposed Breakdown & Ordering
- **Target Phase:** `FEATURES` (`Post-MVP Features & Enhancements` — two distinct, independently verifiable product enhancements).

| Order | Kind | Proposed Title | Depends On | Objective & Key Criteria |
|---:|---|---|---|---|
| 1 | `feature` | Automatic Render Free-Tier Server Wake-Up & Readiness Gate | None | Harden `GET /api/healthz` (`Cache-Control: no-store`, Neon DB readiness ping, polling-safe per-IP rate-limit allowance) and build a singleton frontend wake-up/readiness controller protecting all entry routes (`/login`, `/invite/[token]`, `/`, `/projects/*`, `/admin/*`) with a zero-delay fast path when awake, sequential non-overlapping `2s → 3s → 4s` polling, `8s` per-probe `AbortController` timeouts, `90s` max wait budget before recovery Retry UI, monochrome `PageLoader` with calm progressive jargon-free copy (`"Preparing your workspace..."` → `"Still getting things ready, almost there..."`), and preserved 32px `ConnectionBanner` for mid-session WebSocket reconnects. |
| 2 | `feature` | Interactive Guided Onboarding Tour for New Clients | None | Persist client onboarding progress and completion in PostgreSQL (`00002_client_onboarding.sql`, backfilling existing users as completed) and build a maintainable, zero-dependency, responsive Svelte 5 spotlight product tour strictly for `global_role=client` aligned with Reqora's invariants (zero priority controls; read-only Google profile). Show a brief non-blocking orientation tip on `/` when the client has 0 approved projects and auto-launch the full tour on first entry to an active (non-archived) approved project (deferring on archived-only projects). Required non-skippable steps cover: (1) Workspace overview, (2) Navigation (sidebar/mobile drawer & workspace tabs), (3) opening the real `RequestFormDialog` to spotlight `Request Type`, `Title`, `Description + Write/Preview`, `Optional Reference URL`, and `Submit` (letting the client either submit a genuine request or click `"Got it / Next"` without forcing dummy data), (4) 6-column Kanban board & request type filter, (5) Request Details, edit/withdraw while `Submitted`, and Per-Request Comments, and (6) Project Group Chat & Notification Bell. Optional individually skippable steps cover: (7) Appearance/Theme switcher and (8) Account Settings (Email mute & Notification sounds). Mark onboarding completed once all required steps finish (resumable across sessions/devices if interrupted mid-required steps) and provide a manual `"Replay Guided Tour"` action in Settings/account menu. |

*(Ordering rationale: Implementing Server Wake-Up `#1` before Client Onboarding `#2` ensures first-time clients arriving on a sleeping Render backend transition seamlessly into the app and onboarding tour without manual retries, while keeping both specifications cleanly decoupled and independently verifiable.)*

## 4. Surgical Upstream Doc Deltas
Upon approval of `BATCH-002` and implementation of the queued features, apply surgical deltas (followed by `atool approve <artifact>` + `atool roadmap sync-hashes`) to:
- `docs/context/project-context.md`: Document the automatic initial-load backend readiness wake-up behavior across all entry routes (Section 5.1) and the client-only interactive onboarding tour + persistence & replay model (Section 4).
- `docs/database/architecture.md` & `docs/database/erd.md`: Document the new client onboarding persistence columns/table added in `00002_client_onboarding.sql` (including existing-user completion backfill).
- `docs/design/design-system.md`: Document the non-technical progressive server wake-up loading state on `PageLoader` (Section 6.2) and the zero-dependency Reqora monochrome spotlight onboarding overlay pattern (Sections 6.1 & 8).

## 5. Open Questions & Ambiguities
None — all ambiguities resolved.
