# Architectural Decision Records (ADRs)

> Git-tracked project memory for durable architectural decisions.
> Add entries via `atool memory add decisions --title "..." --body "..."`.

## ADR-001: Project Access, Request Visibility, and Kanban Rules

- **Date:** 2026-12-21

Shareable project invite links require manual approval (Owner or assigned Developers). Owner creates projects and manages Developers; initial Owner bootstrapped via OWNER_EMAIL. Approved clients see all requests in their project and may edit/withdraw their own requests only while in Submitted. Requests support basic Markdown description, optional reference URL, and per-request comments, with no file uploads in v1 (avoiding external storage on Render ephemeral disk). Kanban uses 6 statuses with free developer transitions, mandatory written decline explanation, developer-only completion, and automatic sorting.

## ADR-002: Real-Time WebSocket, Free SMTP, and Same-Origin Auth Architecture

- **Date:** 2026-12-21

Use provider-agnostic Go SMTP (wneessen/go-mail via SMTP_* env vars) with immediate emails for high-signal events, 15-min debounced offline-only emails for chat/comments, and a per-user email mute toggle. Use a single multiplexed WebSocket per user session for chat, live Kanban board updates, and in-app notifications, with exponential-backoff reconnect, REST catch-up, and subtle waking/reconnecting banner for Render free-tier sleep. Route /api/* through Vercel rewrites for same-origin HttpOnly Secure SameSite=Lax cookies and authenticate direct Render WebSocket connections via short-lived single-use tickets (POST /api/auth/ws-ticket).

## ADR-003: Full-Featured Lightweight Chat, Project Lifecycle, SvelteKit SPA, and CI/CD Strategy

- **Date:** 2026-12-21

Project group chat includes author message editing, soft deletion, ephemeral WebSocket typing indicators (no DB writes), and lightweight per-user/per-project read-receipt watermarks. Owner manages project editing, invite link rotation/revocation, archive/unarchive (read-only preserved history), explicit hard-delete only on archived projects, and immediate member removal with history preservation. Frontend uses SvelteKit in pure SPA mode (Vite + adapter-static, ssr=false) for first-class shadcn-svelte and Vercel support. GitHub Actions gates all deployments using a strictly non-production Google OAuth test stub for Playwright E2E. Product brand is Reqora with minimalist geometric logo/favicon and shadcn/ui neutral monochrome palette.

## ADR-004: Enterprise Defense-in-Depth Security Controls on Free-Tier Stack

- **Date:** 2026-12-21

Align with OWASP Top 10 and ASVS: OAuth 2.0 state+PKCE (S256) with hashed opaque session/WS tokens at rest in Postgres, strict RBAC/project isolation with non-enumerable UUIDs, parameterized pgx queries, Markdown sanitization + strict CSP/HSTS/security headers, CSRF Origin+header guards, Go per-IP/per-user rate limiting, robots.txt/X-Robots-Tag anti-crawling, Cloudflare Turnstile on project access requests via invite links (plus optional Cloudflare Free proxy on custom domain), append-only audit_logs table with Owner-only viewer and rate-limited SMTP security alert emails, CI govulncheck/gosec/audit scanning, and Neon PITR plus daily GitHub Actions age/GPG-encrypted pg_dump backups.

## ADR-005: Reqora Design System, Tokens, and Accessibility Standards

- **Date:** 2026-12-21

Standardize on minimalist shadcn-svelte Zinc monochrome design system with Light (default), Dark, and System themes (pre-paint FOUC guard), self-hosted Inter font (CSP-clean) + JetBrains Mono, custom 24x24 geometric Reqora R monogram SVG mark/favicon, 6 WCAG AA status pill tokens, neutral request-type chips, keyboard-accessible Kanban status menus alongside drag-and-drop, 560px Request Detail Sheet, non-intrusive Render cold-start reconnecting banner, and strict anti-patterns (no priority/urgency UI, no email/password forms, no avatar/file uploads in v1).

## ADR-006: Neon PostgreSQL Relational Schema, UUIDv7 Keys, and Zero-Redis Design

- **Date:** 2026-12-21

Adopted 14-table relational PostgreSQL schema on Neon using Go-generated UUIDv7 primary keys (non-enumerable and B-tree/keyset-friendly), SHA-256 hashed sessions and single-use WS tickets, separate project_access_requests and soft-removed project_members, database CHECK constraints enforcing mandatory decline_reason, submission-only withdrawal, http(s) reference_url, and zero priority column, composite FK (request_id, project_id) on request_comments, O(members) chat_read_receipts watermarks, zero-DB ephemeral typing indicators, Postgres email_debounce_state replacing Redis, least-privilege append-only audit_logs (SELECT/INSERT only for reqora_app), and Neon PgBouncer -pooler with MinConns=0.

## ADR-007: Initial v1.0.0 Release, Singapore Hosting, Hybrid MCP & Brevo Free SMTP

- **Date:** 2026-12-22

Production launch uses free provider domains first (*.vercel.app + *.onrender.com), co-locating Neon PostgreSQL (reqora-prod) and Render Go API (reqora-api) in Singapore (ap-southeast-1) with Vercel SPA (reqora). Operational/Owner email is poncardask03@gmail.com (OWNER_EMAIL, Google Cloud OAuth consent contact, and Brevo verified sender). Transactional emails use Brevo Free SMTP (smtp-relay.brevo.com:587, starttls, 300/day, delivery logs) for P4-S3/P5-S1 notifications only (exclusive Google OAuth 2.0 preserved). MCP strategy combines vercel-plugin MCP, official remote Neon/Render MCP servers, and guided Google Cloud Console setup for the dedicated Reqora OAuth 2.0 Web Client. GitHub Actions ci.yml is the sole gated production deploy path (Render/Vercel git auto-deploy disabled) with daily age-encrypted db-backup.yml using 30-day GitHub Actions artifact storage. DRAFT.md is gitignored locally while SDD docs/adapters are committed and tagged v1.0.0 after CI passes green.

## ADR-008: Gmail SMTP App Password for Initial Free-Domain Launch

- **Date:** 2026-12-22
- **Tags:** smtp, operations, release

Amended ADR-007 SMTP provider for initial free-domain launch from Brevo Free SMTP to Gmail SMTP App Password (smtp.gmail.com:587, starttls, poncardask03@gmail.com) after Brevo SMS OTP failed on PH carrier. Provides ~500 emails/day free, zero SMS onboarding friction, native gmail.com SPF/DKIM/DMARC PASS alignment, and zero code changes to wneessen/go-mail when upgrading to Brevo/Resend after a custom domain is attached.

## ADR-009: Automatic Server Wake-Up Readiness Gate & Zero-Dependency Client Onboarding Tour

- **Date:** 2026-12-23
- **Tags:** wakeup, onboarding, ux, architecture

Protect all Reqora entry routes (/login, /invite/[token], /, /projects/*, /admin/*) with a singleton automatic backend readiness gate polling GET /api/healthz (Cache-Control: no-store, Neon DB ping, polling-safe per-IP rate limit) on a sequential non-overlapping 2s->3s->4s schedule with 8s per-probe AbortController timeouts, zero-delay fast path when awake, 90s max wait budget before Retry UI, and jargon-free progressive copy on PageLoader while keeping 32px ConnectionBanner for mid-session WebSocket drops. Implement client-only (global_role=client) interactive onboarding as a zero-dependency Svelte 5 spotlight tour persisted in PostgreSQL (00002_client_onboarding.sql backfilling existing users as completed), strictly preserving Reqora invariants (no priority/urgency fields, read-only Google profile), auto-launching on first active non-archived project entry with non-skippable core steps (non-destructive RequestFormDialog walkthrough), individually skippable optional settings steps, completion locked once required steps finish, and a manual Replay Guided Tour option.

## ADR-010: Dual Free-Tier Email Transport (Gmail REST API over HTTPS + GoMail SMTP)

- **Date:** 2026-12-23
- **Tags:** email, smtp, gmail-api, render, operations

Live Render production logs confirmed Render Free Web Services block outbound TCP ports 25, 465, and 587 (100% dial i/o timeout to smtp.gmail.com:587). Added a zero-dependency Go stdlib net/http Gmail REST API transport over HTTPS (port 443, narrow gmail.send OAuth2 refresh-token scope, ~500 emails/day free, native gmail.com SPF/DKIM/DMARC alignment without a custom domain) behind the existing mailer.Transport interface via EMAIL_TRANSPORT=auto|gmail_api|smtp, while preserving provider-agnostic GoMailTransport (SMTP_*) for local dev, paid Render instances, and self-hosted SMTP relays. Paired with bounded transient retries, secret-free structured delivery/failure/skip logging, safe debounce handling, and a rate-limited Owner-only POST /api/admin/email/test synchronous verification endpoint.
