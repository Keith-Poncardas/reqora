---
artifact: project-context
status: approved
version: 4
updated_at: '2026-12-23T11:02:00Z'
---

# Project Context

## 1. Vision & Purpose
**Reqora** is a centralized, web-based **Project Request and Management System** built for developers managing multiple client projects. It gives clients a clean, self-service portal to submit bug reports, feature requests, quick fixes, improvements, and general concerns, track progress visually on a Kanban board, and communicate with their project team in real time—while keeping triage, prioritization, and workflow control firmly in the developers' hands.

The platform is intended to be real-world, production-ready, lightweight, maintainable by developers of varying experience levels, and deployable on free-tier cloud infrastructure without locking out future migration to paid tiers.

## 2. Problem Statement & Proposed Solution
- **Problem:** Managing requests, bug reports, status updates, and client communication across multiple client projects becomes fragmented and hard to track when handled ad hoc. Clients also tend to over-escalate issues ("Urgent", "ASAP") when exposed to priority controls, and non-technical clients can be overwhelmed by complex engineering issue trackers.
- **Proposed Solution:** Provide a single multi-project platform with:
  1. **Isolated project workspaces** where each project maintains its own members, requests, notifications, and group chat.
  2. **Approval-gated client onboarding** via project sharing/invitations so unauthorized users cannot access project data.
  3. **Client-friendly Kanban request tracking** (shared board view, developer-only drag-and-drop status updates, zero priority/urgency fields).
  4. **Real-time in-app and free SMTP email notifications** for key project activities without relying on basic polling.
  5. **Project-based real-time group chat** for authorized developers and clients.
  6. **Exclusive Google OAuth authentication** with simple Role-Based Access Control (RBAC) supporting multiple developers and clients.

## 3. Target Users & Roles
The system uses a simple, maintainable RBAC model with strict project-level access enforcement:

| Role | Scope & Permissions |
|---|---|
| **Owner / Super Admin** | Complete control over the platform: creates projects, promotes/manages Developers and project assignments, generates/rotates project invite links, approves/declines client access requests, manages requests/statuses, participates in project chats, and manages system-wide configurations. Initial Owner is bootstrapped via an environment variable (`OWNER_EMAIL`) on first Google sign-in. |
| **Developer** | Accesses assigned projects, approves/declines client access requests for assigned projects, manages requests, updates request statuses (drag-and-drop), collaborates with other developers, and participates in project group chats and request comments. Cannot create top-level projects or manage global Developer accounts. |
| **Client** | Accesses approved projects only, submits requests, edits or withdraws their own requests while in `Submitted`, views all requests and statuses in their approved projects (read-only status), comments on requests, and participates in project group chats. |

- Multi-developer and multi-client participation per project is required (e.g., multiple developers and multiple clients collaborating within the same project).
- Users must only access projects and resources they are explicitly authorized to access.

## 4. Core Features & Business Rules

### 4.1 Multi-Project Management & Client Access Control
- Support multiple distinct projects within one platform.
- **Owner / Super Admin** creates projects, assigns Developers to projects, and manages shareable project invite links (e.g., sharing an "Inventory System" project). Project names are automatically normalized to strict Title Case across both the frontend inputs and backend API (`POST`/`PATCH`) while existing stored records remain untouched until edited.
- Clients open a project's shareable invite link, sign in with Google, and submit a project access request.
- **Approval Gate:** Client access **must require explicit approval** before the client can join and view project resources. Both the **Owner / Super Admin** and **Developers assigned to that project** can approve or decline client access requests.
- Each project isolates its own members, requests, notifications, and group chat.
- Once approved, clients can access their approved project(s) and submit requests.
- **Project Lifecycle & Member Management:**
  - Owner can edit project details, rotate/revoke invite links, and **archive/unarchive** projects (archived projects remain read-only with full request and chat history preserved; no new requests, comments, or messages can be added).
  - Hard-deletion is disallowed on active projects and requires explicit confirmation on an already-archived project.
  - Owner can remove members from a project, immediately revoking their API and WebSocket access while preserving historical requests, comments, and chat messages attributed to them.

### 4.2 Client Request Management
- Supported request types:
  - **Bug Reports**
  - **Feature Requests**
  - **Quick Fixes**
  - **Improvements**
  - **General Concerns**
  - **Other** project-related requests
- **Request Fields:** Title, rich-text-authored description (composed via a minimal client-friendly Rich Text Editor with Headings, Normal text, Bold, Bulleted/Numbered lists, and `http(s)` Links, stored and rendered as sanitized basic Markdown), request type (with an inline plain-language help guide), optional reference URL/page, and **per-request comments** for request-specific clarification (in addition to the project-wide group chat).
- **No File Uploads in v1:** Screenshot/file attachments are intentionally excluded from v1 to keep architecture lightweight and avoid third-party object storage dependencies on Render's ephemeral filesystem (clients can paste reference URLs if needed).
- **Visibility & Editing Rules:**
  - All approved clients in a project can view **all** requests on that project's Kanban board (preventing duplicate submissions across team members).
  - The submitting client can **edit or withdraw** their own request only while its status is `Submitted`. Once a developer moves it beyond `Submitted`, the request fields become read-only for clients (discussion continues via per-request comments or project group chat).
- **Hard Invariant — No Priority / Urgency Controls:** Priority or urgency fields (e.g., Urgent, ASAP, High Priority) **must not exist** in the UI or submission flow. Developers independently evaluate and manage work order.

### 4.3 Request Tracking Board (Trello-Like Kanban)
- Shared Kanban board view accessible to both authorized developers and clients for each project.
- **Role-Differentiated Actions:**
  - Developers (and Owner) can drag and drop requests freely between any of the 6 status columns.
  - Clients can view all project request statuses but **cannot** move cards or alter statuses. Only developers/Owner can move requests to `Completed`.
- **Mandatory Decline Explanation:** Moving a request to `Declined` requires a written explanation from the developer before the status transition is saved; the explanation is visible on the request and included in the client notification.
- **Card Ordering:** No manual intra-column drag ordering; cards within each column are sorted automatically (e.g., most recently updated / newest first) to keep drag-and-drop and persistence simple.
- Every request status change **must trigger a notification** to the client.
- **Finalized Workflow Statuses (6 columns):**
  1. **Submitted** — Request has been successfully submitted (editable/withdrawable by submitter).
  2. **Under Review** — Developer is reviewing the request.
  3. **In Progress** — Developer is actively working on it.
  4. **Ready for Testing** — Implementation is complete and ready for verification.
  5. **Completed** — Request is completed (developer-moved).
  6. **Declined** — Request will not be implemented, with a mandatory written explanation.

### 4.4 Real-Time & Email Notifications
- Dual delivery channels: **real-time in-app notifications** (delivered over the user's multiplexed WebSocket, with unread badge count, mark-as-read, and mark-all-as-read) and **transactional email notifications**.
- **Developer Triggers:**
  - Client submits a new request.
  - New member requests access to a project.
  - Client sends a new chat message or request comment.
  - Other important project activities.
- **Client Triggers:**
  - Request status changes (including mandatory explanation when `Declined`).
  - Developer sends a chat message or comments on a request.
  - Project access request is approved or declined.
  - Other relevant project activities.
- **Email Volume Control & Preferences:**
  - **Immediate email** for high-signal events: new request submitted, request status changed, project access request submitted, and access request approved/declined.
  - **Debounced offline-only email** for chat messages and per-request comments (e.g., at most 1 digest/alert email per project per 15 minutes when the recipient has no active WebSocket session) to prevent spam and stay within free SMTP daily quotas (typically 300–500/day).
  - Users can toggle **per-user email notifications on/off** (mute toggle) in their settings.
- **Free Email Delivery (SMTP + HTTPS Free-Tier Fallback):** Provider-agnostic Go email delivery behind a unified `mailer.Transport` interface—supporting standard `SMTP_*` relays via `wneessen/go-mail` (Gmail SMTP App Password, Brevo, self-hosted/paid hosts) **and** a zero-dependency Go stdlib `net/http` Gmail REST API transport over HTTPS (port 443, narrow `gmail.send` OAuth2 refresh-token scope) for Render Free-Tier deployments where outbound TCP ports 25, 465, and 587 are blocked—with zero paid email SaaS lock-in.

### 4.5 Project-Based Group Chat
- Every project has its own group conversation shared among all authorized project members (multiple developers and multiple clients).
- Displays sender's **name** and **Google profile avatar**.
- Real-time message delivery over the shared multiplexed WebSocket (no basic polling).
- Persists cursor-paginated message history with accurate timestamps.
- **Full-Featured Lightweight Chat Controls:**
  - **Message Editing:** Senders can edit their own text messages (displaying an `"edited"` indicator with update timestamp).
  - **Message Deletion:** Senders can delete their own messages (soft-deleted cleanly to preserve conversation continuity).
  - **Typing Indicators:** Real-time ephemeral typing indicators broadcast over WebSocket (in-memory only, zero database writes, throttled client-side).
  - **Read Receipts:** Lightweight per-user, per-project read watermark (`last_read_message_id` / `last_read_at`) synced over WebSocket to show who has read up to the latest message without creating per-message N×M rows.
- Strictly restricted to authorized members of that project (read-only when a project is archived).

### 4.6 Authentication & User Profiles
- **Google OAuth exclusively** — no traditional email/password login and no manual registration forms.
- Automatically reuses the user's Google profile metadata (name, email) and Google profile avatar.
- **Hard Invariant:** Users **cannot** upload or customize profile pictures.
- **Cross-Origin Session Architecture (Vercel SPA + Render Go API):**
  - REST API traffic (`/api/*`) is routed same-origin via **Vercel rewrites** proxying to Render (and seamlessly supports a shared custom domain in the future), enabling hardened **`HttpOnly`, `Secure`, `SameSite=Lax` session cookies** without third-party cookie blocking.
  - Direct WebSocket connections to Render authenticate via a **short-lived, single-use WebSocket ticket** issued by an authenticated REST endpoint (`POST /api/auth/ws-ticket`).

### 4.7 UI/UX Design & Branding
- **Product Identity:** **Reqora** with a custom, distinctive, minimal geometric logo and favicon (avoiding generic AI-generated aesthetics).
- **Visual Language:** Inspired by **shadcn/ui**—minimalist, modern, clean, professional, lightweight, easy to navigate, and consistent across all pages—anchored on a crisp neutral monochrome palette (`zinc`/`slate`) with subtle accent highlights.
- **Theme Support:**
  1. **Light Mode** (default)
  2. **Dark Mode**
  3. **System Default** (tracks OS appearance preference)
  - Theme selection must apply dynamically and persist across sessions.

## 5. Technology Stack & Architectural Constraints

> **Guiding Principle:** Prefer the latest stable versions at implementation time, but evaluate every technology against stack compatibility and hosting constraints—prefer simpler, more reliable alternatives over blindly following proposed tools if a conflict arises.

### 5.1 Application Stack
- **Frontend:** **SvelteKit in pure SPA mode** (Vite + `@sveltejs/adapter-static` with `ssr = false` and SPA fallback) for first-class `shadcn-svelte` and Vercel SPA compatibility (SEO is not required), styled with **Tailwind CSS** and **`shadcn-svelte`**.
- **Backend:** Go (Golang) REST API + **single multiplexed WebSocket per user session** (handling project group chat, typing indicators, read receipts, live Kanban board updates, and real-time in-app notifications without basic polling).
  - **Render Free-Tier Resilience:** The SPA handles Render cold starts and connection drops with automatic exponential-backoff reconnection, missed-event catch-up via REST upon reconnect, and a non-intrusive `"Waking server / Reconnecting..."` status banner.
- **Database:** PostgreSQL hosted on **Neon PostgreSQL**.
- **Email:** Dual free-tier Go delivery engine behind `mailer.Transport`: provider-agnostic Go SMTP (`wneessen/go-mail` via `SMTP_*` env vars) plus zero-dependency Go stdlib HTTPS Gmail REST API (`EMAIL_TRANSPORT=auto|gmail_api|smtp`) for Render Free-Tier hosts blocking outbound SMTP ports 25/465/587 (zero paid email SaaS).

### 5.2 Hosting & Deployment Targets
| Component | Target Provider | Key Constraints to Design Around |
|---|---|---|
| Frontend (SPA) | **Vercel** | Static/SPA build compatibility, SPA client-side routing fallbacks, free-tier bandwidth/build limits. |
| Backend (Go API + Real-Time) | **Render** | Free-tier instance sleep/cold starts, memory/CPU caps, connection limits, WebSocket/SSE compatibility, ephemeral filesystem. |
| Database | **Neon PostgreSQL** | Serverless compute auto-suspend, connection limits, connection pooling requirements, free-tier storage/compute quotas. |

- Architecture must remain portable and adaptable if migrated from free-tier hosting to paid infrastructure in the future.

### 5.3 Engineering & Code Quality Standards
- Principles: **KISS**, **SOLID**, **DRY**, Separation of Concerns, Reusable Components, Modular Architecture.
- **Readability:** Codebase must remain approachable for less-experienced developers; avoid overengineering and unjustified abstractions.
- **Documentation:** Every function and method must have clear, plain-English documentation explaining purpose, behavior, relevant inputs/outputs, and module relationships (JSDoc on frontend; idiomatic Go doc comments on backend).

## 6. External Integrations & Interfaces
- **Google OAuth 2.0:** Exclusive identity provider for authentication and profile data (name, email, Google avatar URL).
- **Cloudflare Turnstile (Free Tier):** Privacy-friendly anti-bot verification on project access requests submitted via shareable invite links (verified server-side by the Go API, with optional Cloudflare Free proxy/WAF when fronted by a custom domain).
- **Free Transactional Email Delivery:** Outbound transactional email and rate-limited security alerts via provider-agnostic Go SMTP (`wneessen/go-mail` + `SMTP_*` env vars) or zero-dependency HTTPS Gmail REST API (`gmail.googleapis.com`, narrow `gmail.send` scope, port 443) on Render Free Tier where outbound SMTP ports 25/465/587 are blocked.
- **Client-Server Interfaces:**
  - Same-origin RESTful JSON API (`/api/*` proxied via Vercel rewrites to Render, or shared custom domain) with `HttpOnly`, `Secure`, `SameSite=Lax` session cookies.
  - Direct multiplexed WebSocket to Render authenticated via short-lived, single-use ticket (`POST /api/auth/ws-ticket`) for group chat, in-app notifications, and live Kanban board updates.
- **CI/CD, Security Scanning & Backup Automation:** **GitHub Actions** pipeline gating deployments to Vercel and Render only after all mandatory quality, security, and test checks pass (using a strictly non-production test-only Google OAuth stub for Playwright E2E), plus a scheduled daily encrypted PostgreSQL backup workflow.

## 7. Non-Functional Requirements

### 7.1 Security & Data Isolation (Enterprise-Grade, Defense-in-Depth)
Security is engineered by design from day one, aligned with **OWASP Top 10** and **OWASP ASVS** guidelines, applying **defense-in-depth**, **least privilege**, strict separation of development and production configurations, and measurable controls (never claiming a system is "unhackable").

- **Authentication & Session Security:**
  - Exclusive Google OAuth 2.0 with `state` + PKCE (`S256`) and strict ID-token/nonce validation (no local passwords exist; password policies/hashing do not apply to accounts).
  - Cryptographically random opaque session tokens and one-time WebSocket tickets **hashed at rest** (`SHA-256`/`HMAC-SHA-256`) in PostgreSQL so a database leak cannot hijack active sessions.
  - Hardened `HttpOnly`, `Secure`, `SameSite=Lax` cookies, bounded idle/absolute session lifetimes, session revocation on logout/removal, and account-abuse throttling.
- **Authorization, RBAC & Anti-Enumeration (IDOR/BOLA Protection):**
  - Strict role-based and project-level access control enforced server-side on every REST endpoint, database query, and WebSocket subscription/message.
  - Non-enumerable identifiers (UUIDs / high-entropy invite tokens) across projects, requests, messages, and invite links to prevent sequential ID harvesting.
- **OWASP Web & API Security:**
  - **SQL Injection:** Strict parameterized queries (`pgx`) and safe transaction handling; zero string-interpolated SQL.
  - **XSS:** Context-aware output encoding, strict server- and client-side Markdown sanitization (safe allowlist, no raw HTML/JS URLs), and strict CSP.
  - **CSRF:** `SameSite=Lax` cookies paired with server-side `Origin`/`Referer` enforcement and CSRF token / custom header validation on state-changing requests.
  - **SSRF & Command Injection:** Optional request reference URLs are validated (`http`/`https` only) and stored as inert links—never fetched server-side; zero OS shell command execution on user input.
  - **Input Validation & Payload Limits:** Strict server-side schema/length/type validation, request body size limits, and safe error responses that never leak stack traces, internal details, credentials, or private project data.
- **HTTP Security Headers:** Enforce `Content-Security-Policy` (CSP), `Strict-Transport-Security` (HSTS), `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy`, and `X-Frame-Options: DENY` (`frame-ancestors 'none'`) across frontend and API responses.
- **DDoS, Rate Limiting & Abuse Throttling:**
  - Infrastructure-level DDoS protection via Vercel and Render edge layers (and optional WAF/proxy if a custom domain is used).
  - Application-level rate limiting and throttling in Go (per-IP and per-user limits across auth, invite/access-request, REST mutation, and WebSocket connection/message/typing channels) plus connection caps and slow-client timeouts.
- **Bot, Crawling & Scraping Protection:**
  - Prevent search engine indexing and automated scraping via `robots.txt` (`Disallow: /`), `X-Robots-Tag: noindex, nofollow, noarchive` headers, strict authentication on all private routes/APIs, and non-enumerable UUIDs/tokens.
  - **Cloudflare Turnstile** (free, invisible/non-intrusive anti-bot challenge, verified server-side) protects project access requests via invite links; supports optional **Cloudflare Free proxy/WAF** when using a custom domain.
- **Data Protection & Database Security:**
  - TLS 1.2+/1.3 encryption in transit (HTTPS/WSS and Neon `sslmode=require`); encryption at rest provided by Neon PostgreSQL.
  - Least-privilege application database role, strict secret management via hosting environment variables (never committed to Git), and safe handling of PII.
- **File Upload Security (Future-Proofing Guard):**
  - File/image uploads remain disabled in v1; if introduced in any future version, strict server-side extension/MIME/magic-byte content validation, size caps, randomized storage keys, private access authorization, and malware/content-disposition safeguards are mandatory.
- **Audit Logging & Security Monitoring:**
  - Append-only PostgreSQL `audit_logs` table recording authentication attempts/failures, role and permission changes, invite link creations/rotations, project access approvals/declines, member removals, project archive/delete actions, and rate-limit/suspicious-activity events.
  - **Owner-only in-app Audit Log viewer**, structured JSON security logs, and **rate-limited SMTP security alert emails to the Owner** on suspicious activity spikes (e.g., repeated auth failures or rate-limit bursts)—requiring zero paid observability SaaS.
- **Dependency, Supply Chain & Infrastructure Security:**
  - Automated CI vulnerability and static security scanning (`govulncheck`, `gosec`, `npm`/`pnpm audit`, secret scanning), pinned lockfiles, and automated dependency security updates (e.g., Dependabot).
  - Hardened production configs, environment separation, and protected CI/CD deployment gates.
- **Backup & Recovery:**
  - **Neon PostgreSQL built-in point-in-time restore (PITR)** supplemented by a **scheduled daily GitHub Actions job** executing `pg_dump`, encrypting dumps with `age`/GPG, storing encrypted backups off-Neon (e.g., encrypted retention artifact or free private Cloudflare R2 bucket), and maintaining a documented restore drill.

### 7.2 Performance & Resource Efficiency
- Optimized SQL queries, effective database indexing, and proper connection pooling for Neon PostgreSQL.
- Minimize unnecessary API requests, frontend bundle size, third-party dependencies, and real-time connection/memory overhead.
- Lightweight, resource-conscious notifications and messaging suitable for free-tier backend limits.
- Caching where genuinely beneficial without adding unnecessary complexity.

### 7.3 Testing & Release Quality Gates
Testing is **mandatory** before any feature reaches production:
- **Unit Testing:** Frontend (`Vitest` + `Testing Library`) and backend (`Go testing`).
- **Integration Testing:** Frontend-backend API communication, database operations, authentication, project membership/RBAC, request management, notification delivery, and real-time messaging (`httptest` + DB/integration suites).
- **End-to-End Testing:** `Playwright` covering Google OAuth login, project creation/sharing, client access requests & approval, request submission, developer management, drag-and-drop status changes, real-time notifications, project group chat, and RBAC enforcement.
- **Security Testing:** Auth/authz, project isolation, API access control, unauthorized access attempts, input validation, and session/token security.
- **Automated CI/CD Pipeline (GitHub Actions):** Code quality checks → formatting & linting → unit tests → integration tests → Playwright E2E tests (using a strictly non-production test-only Google OAuth stub) → production builds → deploy only if all required checks pass. Stability, reliability, and security take priority over deployment speed.

## 8. Open Questions & Ambiguities
None — all ambiguities resolved.
