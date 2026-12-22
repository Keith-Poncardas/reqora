---
artifact: batch
status: approved
version: 2
updated_at: '2026-12-22T17:49:53Z'
upstream_hashes:
  project_context: f6f394002d4a20803a802cc82145828b65f346b1dfb50c5289a1573bb15d2d2c
  database: 1e8ec21ca0ae5445b12940f4bf0fa83caa8a983886089a5a645655d5ef1592d8
  design: 32f7b8dc4adcd2da143a24b8f13a024e8a7214e9e6cca77c2ed47bc65706446f
---

# Batch Change Intake: BATCH-001 — Initial GitHub Release, Production MCP Infrastructure & Deployment

## 1. Verbatim Raw Request
> ## Initial GitHub Release and Production Deployment
>
> Let's commit all the current changes to both our local repository and the remote repository (`origin`). I have already uploaded the repository to GitHub and successfully connected it.
>
> What I want to do next is create a Git tag and publish the initial release of this web application. Once the initial release is complete, let's proceed directly with setting up the production environment and hosting infrastructure.
>
> ### Phase 1: Git Commit and Initial Release
>
> 1. Review all current changes and ensure everything is ready for the initial release.
> 2. Commit all changes to the local Git repository.
> 3. Push all commits to the remote repository (`origin`).
> 4. Create an appropriate Git tag for the initial version.
> 5. Publish the initial GitHub Release with proper release notes and version information.
> 6. Verify that the local and remote repositories are synchronized and that the release has been published successfully.
>
> ### Phase 2: Production Infrastructure and MCP Integrations
>
> Before hosting the application, we need to connect and configure all the MCP integrations for the services we will use in production.
>
> Set up the following integrations:
>
> **1. Vercel MCP**
> - Connect our Vercel account.
> - Configure access to the appropriate project and deployment resources.
> - Prepare the integration for production deployment.
>
> **2. Neon Database MCP**
> - Connect our Neon account.
> - Prepare a dedicated production PostgreSQL database.
> - Ensure we can manage and configure the production database through the MCP integration.
>
> **3. Render MCP**
> - Connect our Render account.
> - Prepare the necessary resources for hosting and backend services.
> - Ensure the integration can manage the required production resources.
>
> **4. Google Cloud Console MCP**
> - Connect our Google Cloud Console account.
> - Create a new, dedicated, production-ready OAuth 2.0 configuration specifically for this web application.
> - The OAuth application name must be **Reqora**.
> - Configure the necessary OAuth credentials, authorized origins, redirect URIs, and consent screen settings based on the actual production domain and authentication flow.
> - Keep this OAuth configuration dedicated to Reqora. Do not reuse credentials from other projects.
>
> ### Phase 3: Email and SMTP Configuration
>
> We also need to set up the application's email service or SMTP integration for production.
>
> My preferred email accounts for this setup are:
>
> - `poncardask03@gmail.com`
> - `keithponcardas03@gmail.com`
>
> Evaluate which option is more suitable for our production requirements.
>
> However, if there are alternative email service providers that offer a free tier or a more practical setup for this application, let's consider those as well.
>
> **Requirements:**
> - Evaluate available free-tier email providers and their limitations.
> - Consider whether Gmail SMTP is suitable for production or whether a dedicated transactional email provider would be a better option.
> - If the alternative provider requires an MCP integration for account setup, configuration, or management, let's consider connecting that MCP as well.
> - Ensure the email service supports the application's expected transactional emails, such as account verification, password resets, and system notifications.
> - Configure SPF, DKIM, and DMARC where applicable, especially if we use a custom domain.
> - Keep SMTP credentials, API keys, and other sensitive information in environment variables.
> - Avoid committing any email credentials or secrets to GitHub.
>
> ### Important Instructions
>
> - Complete and verify all MCP connections before proceeding with the actual infrastructure configuration.
> - Prefer free-tier services whenever practical, but prioritize reliability, security, and production suitability.
> - Use dedicated production resources and configurations for Reqora.
> - Never expose production credentials in the source code or commit them to GitHub.
> - Do not modify or interfere with unrelated projects or existing production deployments.
> - Do not proceed with the actual production deployment until the required infrastructure and integrations have been properly configured and verified.
>
> **Our immediate priority is to complete the GitHub initial release, followed by setting up all required MCP integrations, including the email service. Once everything is configured and verified, we can proceed with hosting and deploying Reqora to production.**

## 2. Context Impact Scan
- **Project Context Alignment:**
  - Aligns with `docs/context/project-context.md` Sections 4.4, 4.6, 5.2, 6, 7.1, and 7.3 (Vercel SPA + Render Go API + Neon PostgreSQL + Google OAuth 2.0 + Cloudflare Turnstile + provider-agnostic free SMTP via `wneessen/go-mail` + GitHub Actions gated CI/CD & daily encrypted backups).
  - **Important Context Clarification (Auth & Email Types):** `docs/context/project-context.md` Section 4.6 mandates **exclusive Google OAuth 2.0** (no email/password login, no password resets, and no manual registration/email verification flows). Reqora's implemented transactional emails (`P4-S3`, `P5-S1`) cover new request notifications, request status/decline updates, project access request/approval/decline emails, 15-minute debounced offline chat/comment alerts, and rate-limited Owner security anomaly alerts.
- **Database Impact:**
  - No schema changes required (`docs/database/architecture.md` v2 and all 14 tables in `backend/migrations/` are already implemented).
  - Production provisioning requires executing `cmd/migrate up` against Neon's **direct** (non-`-pooler`) endpoint, running `backend/scripts/setup_roles.sql` to harden the least-privilege `reqora_app` role (append-only `SELECT`/`INSERT` on `audit_logs`, zero DDL), and wiring Neon's **pooled (`-pooler`)** `sslmode=require` URL into Render's `DATABASE_URL`.
- **Design / UI Impact:**
  - None (no UI/design-system changes requested).
- **Related Specs, Configs & Real Environment Findings:**
  - **Git & Release State:** Local branch `main` has 1 commit (`5fae8d5 Initial commit`), `origin` points to `https://github.com/Keith-Poncardas/reqora.git`, zero tags exist, and `gh` CLI is installed and authenticated as `Keith-Poncardas` (`repo`, `workflow` scopes). Working tree contains modified `.gitignore` and `README.md` plus untracked `backend/`, `frontend/`, `docs/`, `specs/`, `scripts/`, `.github/`, `package.json`, `DRAFT.md`, `.agentic/`, `.agents/`, `.claude/`, `AGENTS.md`, `CLAUDE.md`. `backend/.env` is properly ignored by `.gitignore`. `.agentic/config.yaml` currently has `workflow.git.enabled: false`.
  - **Existing CI/CD & Operations Artifacts (`P5-S2`):**
    - `.github/workflows/ci.yml` runs lint, security scans (`govulncheck`, `gosec`, `pnpm audit`, Gitleaks), backend/frontend tests, Playwright E2E, backup-restore drill, `-tags production` build check, and a gated `deploy` job on `push` to `main` (gracefully skipping Neon/Render/Vercel deploy steps while `DATABASE_MIGRATION_URL`, `RENDER_DEPLOY_HOOK_URL`, and `VERCEL_*` secrets are unset).
    - `.github/workflows/db-backup.yml` & `docs/operations/backup-and-restore-runbook.md` define daily `age`-encrypted `pg_dump` backups requiring `NEON_DIRECT_DATABASE_URL`, `BACKUP_AGE_PUBLIC_KEY`, and optional Cloudflare R2 secrets.
    - `frontend/vercel.json` currently hardcodes `"destination": "https://reqora-api.onrender.com/api/:path*"` for `/api/:path*` rewrites; this must match the actual production Render backend URL (or custom API domain).
    - `backend/internal/config/config.go` **hard-requires** the following when `APP_ENV=production` (server refuses startup if missing/invalid): `DATABASE_URL` (`sslmode=require`), `ALLOWED_ORIGINS` (`https://`), `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL` (`https://.../api/auth/google/callback`), `OAUTH_STATE_SECRET` (>= 32 chars), `OWNER_EMAIL`, **real non-dummy `TURNSTILE_SITE_KEY` & `TURNSTILE_SECRET_KEY`** (plus `VITE_TURNSTILE_SITE_KEY` on Vercel), `ENABLE_TEST_OAUTH_STUB=false`, `SMTP_TLS_MODE` (`starttls` or `ssl`), and `APP_PUBLIC_URL` (`https://`).
  - **Current MCP Server Inventory (Gap Check):**
    - Active MCP servers in this workspace right now: `dokploy`, `hostinger-vps` (unrelated to Reqora).
    - Installed plugin awaiting user sign-in: `vercel-plugin` (`vercel-plugin_vercel` MCP server).
    - **Not currently installed/connected:** Neon Database MCP, Render MCP, Google Cloud Console MCP (Marketplace offers `google-cloud-developer` for `gcloud` CLI/docs, not full Google OAuth 2.0 Web Client / Consent Screen provisioning), and any email provider MCP (e.g., Resend).

## 3. Proposed Breakdown & Ordering
- **Target Phase:** Custom phase `--phase RELEASE-1 --phase-title "Initial Release & Production Deployment"` (cohesive production launch epic spanning Git release, MCP/infrastructure provisioning, email/SMTP setup, and gated production cutover).

| Order | Kind | Proposed Title | Depends On | Objective & Key Criteria |
|---:|---|---|---|---|
| 1 | `feature` | Initial Git Release & Repository Publishing | None | Add `DRAFT.md` to `.gitignore` (keeping it locally, committing SDD docs/specs & AI adapters), audit working tree for zero secrets, commit to `main`, push to `origin`, verify `.github/workflows/ci.yml` passes green on `main`, create annotated tag `v1.0.0`, and publish the full `v1.0.0` GitHub Release (keeping `workflow.git.enabled: false`). |
| 2 | `feature` | Production MCP Connections & Core Infrastructure Setup | `#1` | Sign into `vercel-plugin` MCP, connect official remote Neon & Render MCP servers, and follow guided Google Cloud Console setup for a dedicated **Reqora** OAuth 2.0 Web Client + consent screen (`poncardask03@gmail.com` support/contact); co-locate Neon (`reqora-prod`) and Render (`reqora-api`) in Singapore (`ap-southeast-1`) plus Vercel (`reqora`) on free provider domains (`*.vercel.app` + `*.onrender.com`); apply migrations + `reqora_app` least-privilege role; set `OWNER_EMAIL=poncardask03@gmail.com`; provision free Cloudflare Turnstile production keys; generate offline `age` backup keypair for `db-backup.yml` (30-day GitHub Actions artifact storage). |
| 3 | `feature` | Production Transactional SMTP & Deliverability Configuration | `#2` | Configure **Brevo Free SMTP** (`smtp-relay.brevo.com:587`, `SMTP_TLS_MODE=starttls`, 300 emails/day, delivery/bounce logs, no extra MCP required) with verified sender `poncardask03@gmail.com` (`SMTP_FROM_NAME=Reqora`); keep exclusive Google OAuth 2.0 scope (`P4-S3` notifications + `P5-S1` Owner security alerts only, no password resets/verification flows); inject `SMTP_*` env vars into Render (never committed to Git); document future custom-domain SPF/DKIM/DMARC upgrade steps; verify live transactional email delivery. |
| 4 | `feature` | Production Deployment Cutover & End-to-End Verification | `#3` | Update `frontend/vercel.json` `/api/:path*` rewrite target if Render URL differs from `reqora-api.onrender.com`, disable Render/Vercel git auto-deploy so GitHub Actions `ci.yml` is the sole gated deploy path, wire all `production` & `db-backup.yml` GitHub Actions secrets, execute gated production deploy, and verify live `/api/healthz`, Google OAuth login, Owner bootstrap, Turnstile invite flow, WebSocket chat/board sync, SMTP email delivery, and manual `db-backup.yml` dispatch. |

## 4. Surgical Upstream Doc Deltas
- None required in `docs/context/project-context.md`, `docs/database/architecture.md`, or `docs/design/design-system.md` (all decisions align 100% with approved canonical docs). Record the production infrastructure & Brevo SMTP selection in `.agentic/memory/decisions.md` upon batch approval.

## 5. Open Questions & Ambiguities
None — all ambiguities resolved.
