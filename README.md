# Reqora

[![License: MIT](https://img.shields.io/badge/License-MIT-zinc.svg)](./LICENSE)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](./backend/go.mod)
[![SvelteKit SPA](https://img.shields.io/badge/SvelteKit-Svelte%205%20SPA-FF3E00?logo=svelte&logoColor=white)](./frontend/package.json)
[![Tailwind CSS v4](https://img.shields.io/badge/Tailwind%20CSS-v4-06B6D4?logo=tailwindcss&logoColor=white)](./frontend/package.json)
[![PostgreSQL](https://img.shields.io/badge/PostgreSQL-Neon%20Ready-4169E1?logo=postgresql&logoColor=white)](./docs/database/architecture.md)

**Reqora** is an open-source, self-hostable **Project Request and Management System** built for developers managing multiple client projects. It gives clients a clean, self-service portal to submit bug reports, feature requests, quick fixes, improvements, and general concerns, track progress visually on a real-time Kanban board, and collaborate with their project team in real time—while keeping triage, prioritization, and workflow control firmly in the developers' hands.

Released under the **[MIT License](./LICENSE)**—free to use, modify, self-host, and contribute to.

<p align="center">
  <img src="./docs/images/showcase-hero.png" alt="Reqora — Light and Dark Mode Kanban Board Showcase" width="100%" />
</p>

---

## Table of Contents

- [Interface Showcase](#interface-showcase)
- [Features](#features)
- [Roles & Access Control](#roles--access-control)
- [Tech Stack & Architecture](#tech-stack--architecture)
- [Repository Structure](#repository-structure)
- [Local Development Setup](#local-development-setup)
  - [1. Prerequisites](#1-prerequisites)
  - [2. Clone the Repository](#2-clone-the-repository)
  - [3. Install Dependencies](#3-install-dependencies)
  - [4. Set Up PostgreSQL (Local or Neon)](#4-set-up-postgresql-local-or-neon)
  - [5. Configure Google OAuth 2.0](#5-configure-google-oauth-20)
  - [6. Configure Environment Variables](#6-configure-environment-variables)
  - [7. Run Migrations & Provision the Runtime Role](#7-run-migrations--provision-the-runtime-role)
  - [8. Start the Application](#8-start-the-application)
  - [9. Verify & Bootstrap Your Owner Account](#9-verify--bootstrap-your-owner-account)
- [Environment Variables Reference](#environment-variables-reference)
- [Troubleshooting](#troubleshooting)
- [Testing & Quality Checks](#testing--quality-checks)
- [Production Deployment Overview](#production-deployment-overview)
- [Security & Responsible Disclosure](#security--responsible-disclosure)
- [Documentation](#documentation)
- [Contributing](#contributing)
- [License](#license)

---

## Interface Showcase

Every preview below is captured directly from Reqora's SvelteKit SPA in both **Light** and **Dark** themes. Click any image to inspect full resolution.

### 6-Column Real-Time Kanban Board

Track client requests across `Submitted`, `Under Review`, `In Progress`, `Ready for Testing`, `Completed`, and `Declined` with type filters, tactile drag-and-drop, and zero priority clutter.

| Light Mode | Dark Mode |
|---|---|
| ![Reqora Kanban Board — Light Mode](./docs/images/showcase-kanban-light.png) | ![Reqora Kanban Board — Dark Mode](./docs/images/showcase-kanban-dark.png) |

### Request Detail Sheet & Per-Request Comments

Inspect sanitized Markdown descriptions, external reference links, developer status controls, and scoped clarification threads inside a 560px slide-over drawer.

| Light Mode | Dark Mode |
|---|---|
| ![Reqora Request Detail Sheet — Light Mode](./docs/images/showcase-detail-light.png) | ![Reqora Request Detail Sheet — Dark Mode](./docs/images/showcase-detail-dark.png) |

### Real-Time Project Group Chat

Collaborate inside each isolated project workspace over a single multiplexed WebSocket with grouped bubbles, role badges, message editing, and read-receipt watermarks.

| Light Mode | Dark Mode |
|---|---|
| ![Reqora Project Group Chat — Light Mode](./docs/images/showcase-chat-light.png) | ![Reqora Project Group Chat — Dark Mode](./docs/images/showcase-chat-dark.png) |

### Multi-Project Workspace & Approval-Gated Access

Manage multiple isolated client workspaces (active and read-only archived) and review incoming Turnstile-protected client access requests in one place.

| Multi-Project Workspace (Light) | Multi-Project Workspace (Dark) |
|---|---|
| ![Reqora Workspace Overview — Light Mode](./docs/images/showcase-workspace-light.png) | ![Reqora Workspace Overview — Dark Mode](./docs/images/showcase-workspace-dark.png) |

| Access Requests Queue (Light) | Access Requests Queue (Dark) |
|---|---|
| ![Reqora Access Requests — Light Mode](./docs/images/showcase-approvals-light.png) | ![Reqora Access Requests — Dark Mode](./docs/images/showcase-approvals-dark.png) |

---

## Features

- **Isolated Multi-Project Workspaces:** Manage multiple client projects in one platform, each with strictly isolated members, requests, comments, notifications, and group chat. Supports archiving (read-only history preservation) and gated hard-deletion of archived projects.
- **Approval-Gated Client Onboarding:** Generate, copy, rotate, and revoke 256-bit shareable project invite links protected by **Cloudflare Turnstile**. Clients must be explicitly approved by the Owner or an assigned Developer before viewing any project data.
- **Client-Friendly Request Portal (Zero Priority Escalation):** Clients submit requests across 6 categories (*Bug Report*, *Feature Request*, *Quick Fix*, *Improvement*, *General Concern*, *Other*) with sanitized Markdown descriptions and optional inert `http(s)` reference URLs. Priority/urgency controls are intentionally excluded so developers manage triage independently. Submitters can edit or withdraw their own requests while in `Submitted`.
- **Shared 6-Column Tactile Kanban Board:** Real-time board across `Submitted`, `Under Review`, `In Progress`, `Ready for Testing`, `Completed`, and `Declined`. Developers drag and drop cards (with pointer-driven tilt/lift and keyboard status menus); moving a card to `Declined` requires a written explanation sent to the client. Clients see live progress read-only.
- **Per-Request Comment Threads:** Scoped clarification threads inside the Request Detail Sheet with composite-key project isolation and author soft-deletion.
- **Real-Time Project Group Chat:** Powered by a single multiplexed WebSocket per user session—featuring cursor-paginated history, message editing (`(edited)`), soft-deletion, ephemeral zero-DB typing indicators, and lightweight `O(members)` read-receipt watermarks.
- **Real-Time Notifications, Sounds & Free SMTP Emails:** Live in-app notification tray with unread badge, deep-linking, distinct zero-asset Web Audio notification sounds (with per-user mute toggle), and provider-agnostic SMTP delivery (`wneessen/go-mail`) compatible with Gmail SMTP or Brevo free tier—immediate emails for high-signal events and 15-minute offline-only debounced emails for chat/comments.
- **Defense-in-Depth Security & Owner Audit Logs:** Exclusive Google OAuth 2.0 (`state` + PKCE `S256`), SHA-256 hashed opaque session cookies and single-use WebSocket tickets, strict CSP/HSTS/anti-indexing headers, per-IP and per-user rate limiting, append-only PostgreSQL `audit_logs` (enforced via least-privilege `reqora_app` role), an Owner-only Audit Log viewer, and sliding-window SMTP security anomaly alerts.
- **Minimalist Design & Theme Support:** Built with `shadcn-svelte` and Tailwind CSS v4 in Light (default), Dark, and System themes with zero-FOUC theme persistence.

---

## Roles & Access Control

| Role | Capabilities |
|---|---|
| **Owner** | Bootstrapped automatically on first Google sign-in matching `OWNER_EMAIL`. Creates/edits/archives/deletes projects, promotes/assigns Developers, manages invite links, approves/declines client access requests, removes members, manages all requests/statuses, participates in chats, and views the append-only **Audit Logs**. |
| **Developer** | Accesses assigned projects only. Approves/declines client access requests on assigned projects, moves Kanban cards across all 6 statuses (with mandatory decline reasons), comments on requests, and participates in project group chats. Cannot create projects or manage global Developer roles. |
| **Client** | Accesses approved projects only. Views all non-withdrawn requests on the project board (read-only status), submits new requests, edits/withdraws their own requests while in `Submitted`, comments on requests, and participates in project group chats. |

---

## Tech Stack & Architecture

| Layer | Technology |
|---|---|
| **Frontend** | SvelteKit (pure SPA via `@sveltejs/adapter-static`, `ssr = false`), Svelte 5, TypeScript, Vite, Tailwind CSS v4, `shadcn-svelte` (`bits-ui`), `lucide-svelte`, self-hosted `Inter` & `JetBrains Mono` |
| **Backend** | Go (`go 1.26`), standard `net/http`, `pgx/v5/pgxpool`, `coder/websocket`, `goose/v3` embedded SQL migrations, `wneessen/go-mail` SMTP, UUIDv7 primary keys |
| **Database** | PostgreSQL (14-table relational schema, zero-Redis design using PostgreSQL `email_debounce_state` and in-memory token buckets, Neon PgBouncer `-pooler` ready) |
| **Auth & Bot Defense** | Google OAuth 2.0 (`state` + PKCE `S256` + OIDC verification) & Cloudflare Turnstile |
| **Testing & CI** | Go `testing` + `httptest` + OWASP security suite, Vitest + Testing Library, Playwright E2E, GitHub Actions (`govulncheck`, `gosec`, `pnpm audit`, Gitleaks, encrypted `pg_dump` restore drill) |
| **Hosting Targets** | Vercel (Static SPA + `/api/*` same-origin proxy), Render (Go API + WebSocket), Neon PostgreSQL |

```text
Browser (SvelteKit SPA)
  ├── Same-origin HTTPS /api/* ──▶ Vite Dev Proxy (local) / Vercel Rewrites (prod) ──▶ Go API (cmd/api)
  │     (HttpOnly, SameSite=Lax session cookie + CSRF header)                            │
  └── Direct WebSocket /ws?ticket=... ───────────────────────────────────────────────────┤
        (30s single-use SHA-256 hashed ticket from POST /api/auth/ws-ticket)             ▼
                                                                              PostgreSQL (reqora_app)
```

---

## Repository Structure

```text
reqora/
├── backend/
│   ├── cmd/
│   │   ├── api/                 # Go HTTP + multiplexed WebSocket API server
│   │   └── migrate/             # Embedded Goose SQL migration CLI (up | down | status)
│   ├── internal/                # Domain & infrastructure packages (auth, projects, invites,
│   │                            # requests, chat, notifications, realtime, mailer, audit,
│   │                            # auditapi, security, securitysuite, database, config, ...)
│   ├── migrations/              # Embedded PostgreSQL schema migrations
│   ├── scripts/setup_roles.sql  # Least-privilege `reqora_app` DB role setup
│   ├── .env.example             # Backend environment template
│   └── go.mod
├── frontend/
│   ├── src/                     # SvelteKit pure SPA routes, components, stores & unit tests
│   ├── e2e/                     # Playwright end-to-end test suite
│   ├── static/                  # Static assets (robots.txt, favicon.svg, theme-init.js)
│   ├── .env.example             # Frontend public environment template
│   ├── vercel.json              # Vercel SPA fallback, /api/* rewrites & strict CSP headers
│   └── package.json
├── scripts/
│   ├── dev.mjs                  # Local dev runner (auto-rebuilds Go API + runs Vite SPA)
│   ├── e2e-harness.mjs          # Self-contained Playwright E2E orchestrator
│   └── backup-restore-drill.mjs # Encrypted pg_dump + age + pg_restore verification drill
├── docs/
│   ├── context/                 # Project context & requirements
│   ├── database/                # Database architecture & Mermaid ERD
│   ├── design/                  # UI/UX design system & design tokens
│   ├── images/                  # README interface showcase mockups (Light & Dark)
│   └── operations/              # Production secrets, encrypted backups & DR runbook
├── .github/workflows/           # CI/CD release gate (ci.yml) & daily encrypted backup (db-backup.yml)
├── package.json                 # Root local developer convenience scripts
└── LICENSE                      # MIT License
```

---

## Local Development Setup

Follow these steps in order to run Reqora locally on **Windows**, **macOS**, or **Linux**.

### 1. Prerequisites

Ensure the following tools are installed on your machine:

| Tool | Recommended Version | Check Command |
|---|---|---|
| **Git** | Latest | `git --version` |
| **Go** | `1.26+` (matches [`backend/go.mod`](./backend/go.mod)) | `go version` |
| **Node.js** | `22+` (LTS) | `node --version` |
| **pnpm** | `10+` (`corepack enable` or `npm i -g pnpm`) | `pnpm --version` |
| **PostgreSQL** | `16+` / `17+` **with `psql` CLI** — *or* a free [Neon](https://neon.tech) account + `psql` | `psql --version` |
| **Google Cloud Account** | Free — needed to create local Google OAuth 2.0 credentials | — |

### 2. Clone the Repository

```bash
git clone https://github.com/<your-username>/reqora.git
cd reqora
```

*(If you forked the repository, replace `<your-username>` with your GitHub username.)*

### 3. Install Dependencies

Install frontend packages and download Go modules:

```bash
# Install frontend dependencies
pnpm --dir frontend install

# Download Go backend modules
go -C backend mod download
```

*(The root `package.json` contains only Node.js runner scripts and has no root `node_modules` to install.)*

### 4. Set Up PostgreSQL (Local or Neon)

Reqora intentionally separates **migration/owner privileges** (`DATABASE_MIGRATION_URL`) from **least-privilege runtime privileges** (`DATABASE_URL`, connecting as `reqora_app` with `SELECT`/`INSERT`-only access on `audit_logs`).

Choose **Option A (Local PostgreSQL)** or **Option B (Neon Free Dev Branch)**:

#### Option A: Local PostgreSQL (Windows / macOS / Linux)

1. **Make sure your local PostgreSQL service is running:**
   - **Windows (Elevated PowerShell):**
     ```powershell
     Get-Service postgresql*
     Start-Service postgresql-x64-18   # replace with your installed PostgreSQL service name
     ```
   - **macOS (Homebrew):**
     ```bash
     brew services start postgresql@17
     ```
   - **Linux (systemd):**
     ```bash
     sudo systemctl enable --now postgresql
     ```
2. **Create the `reqora_dev` database** (replace `postgres` with your local PostgreSQL superuser if different):
   ```bash
   psql -U postgres -h localhost -c "CREATE DATABASE reqora_dev;"
   ```
   *(You will run migrations and create the `reqora_app` role in [Step 7](#7-run-migrations--provision-the-runtime-role).)*

#### Option B: Neon PostgreSQL (Free Dev Branch)

1. Create a free project in the [Neon Console](https://console.neon.tech) (for example, database name `reqora_dev`).
2. Copy **two** connection strings from the Neon dashboard:
   - **Direct (non-`-pooler`) owner URL** → for `DATABASE_MIGRATION_URL` (used for running migrations and `setup_roles.sql`).
   - **Pooled (`-pooler`) URL** → you will point this at the `reqora_app` role for `DATABASE_URL` (ensure `?sslmode=require` is present).
3. In the Neon Console (or via `psql` in Step 7), create the `reqora_app` role and note its password.

### 5. Configure Google OAuth 2.0

Reqora uses **Google OAuth 2.0 exclusively** (there are no email/password forms). Setting up local OAuth credentials takes ~2 minutes:

1. Open the [Google Cloud Console](https://console.cloud.google.com/) and create or select a project.
2. Navigate to **APIs & Services → OAuth consent screen** (or **Google Auth Platform → Branding / Audience**):
   - Choose **External** (or Internal for Google Workspace).
   - Fill in an App Name (e.g., `Reqora Local`) and your support/developer email.
   - Add your personal Google email under **Test users** (required while the app is in Testing status).
3. Navigate to **Clients → Create Client** (or **Credentials → Create Credentials → OAuth client ID**):
   - **Application type:** `Web application`
   - **Authorized JavaScript origins:**
     ```text
     http://localhost:5173
     ```
   - **Authorized redirect URIs:**
     ```text
     http://localhost:5173/api/auth/google/callback
     ```
4. Copy the generated **Client ID** and **Client Secret** for Step 6.

### 6. Configure Environment Variables

Copy both example environment templates:

**macOS / Linux (bash/zsh):**
```bash
cp backend/.env.example backend/.env
cp frontend/.env.example frontend/.env
```

**Windows (PowerShell):**
```powershell
Copy-Item backend\.env.example backend\.env
Copy-Item frontend\.env.example frontend\.env
```

Now edit `backend/.env` and set the **required local values**:

```dotenv
APP_ENV=development
PORT=8080

# Option A (Local PostgreSQL): replace passwords with your own local passwords
DATABASE_URL=postgres://reqora_app:YOUR_APP_ROLE_PASSWORD@localhost:5432/reqora_dev?sslmode=disable
DATABASE_MIGRATION_URL=postgres://postgres:YOUR_POSTGRES_PASSWORD@localhost:5432/reqora_dev?sslmode=disable

# Option B (Neon): use -pooler with reqora_app for DATABASE_URL, direct owner URL for DATABASE_MIGRATION_URL (sslmode=require)

ALLOWED_ORIGINS=http://localhost:5173,http://localhost:8080

# From Step 5 (Google Cloud Console)
GOOGLE_CLIENT_ID=your-client-id.apps.googleusercontent.com
GOOGLE_CLIENT_SECRET=your-client-secret
GOOGLE_REDIRECT_URL=http://localhost:5173/api/auth/google/callback

# Generate a random >= 32 character secret (see command below)
OAUTH_STATE_SECRET=replace_with_at_least_32_char_random_secret

# Your Google account email — automatically promoted to Owner on first sign-in
OWNER_EMAIL=you@gmail.com
```

Generate a strong `OAUTH_STATE_SECRET` in one command:

```bash
node -e "console.log(require('node:crypto').randomBytes(32).toString('hex'))"
```

> **Good to know for local development:**
> - **Cloudflare Turnstile:** `backend/.env.example` already includes Cloudflare's always-pass local test keys (`1x00000000000000000000AA`). Leave `VITE_TURNSTILE_SITE_KEY` empty (or set it to `1x00000000000000000000AA`) in `frontend/.env`.
> - **SMTP Email:** Leaving `SMTP_HOST=` empty runs the mailer cleanly in no-op mode locally. Add Gmail App Password or Brevo free SMTP credentials later if you want to test real outbound emails.
> - **`frontend/.env`:** The defaults in [`frontend/.env.example`](./frontend/.env.example) (`VITE_API_PROXY_TARGET=http://localhost:8080`, `VITE_WS_URL=ws://localhost:8080/ws`) already work out of the box for local dev.

### 7. Run Migrations & Provision the Runtime Role

`cmd/migrate` reads `DATABASE_MIGRATION_URL` directly from your shell environment (it does not auto-load `backend/.env`), so export it for this one-time setup step.

**macOS / Linux (bash/zsh):**
```bash
export DATABASE_MIGRATION_URL="postgres://postgres:YOUR_POSTGRES_PASSWORD@localhost:5432/reqora_dev?sslmode=disable"

# 1. Apply all versioned PostgreSQL schema migrations (14 tables + indexes + constraints)
go -C backend run ./cmd/migrate up

# 2. Provision the least-privilege `reqora_app` runtime role
psql "$DATABASE_MIGRATION_URL" -f backend/scripts/setup_roles.sql

# 3. Set the `reqora_app` password to match `DATABASE_URL` in backend/.env
psql "$DATABASE_MIGRATION_URL" -c "ALTER ROLE reqora_app WITH PASSWORD 'YOUR_APP_ROLE_PASSWORD';"
```

**Windows (PowerShell):**
```powershell
$env:DATABASE_MIGRATION_URL = "postgres://postgres:YOUR_POSTGRES_PASSWORD@localhost:5432/reqora_dev?sslmode=disable"

# 1. Apply all versioned PostgreSQL schema migrations (14 tables + indexes + constraints)
go -C backend run ./cmd/migrate up

# 2. Provision the least-privilege `reqora_app` runtime role
psql $env:DATABASE_MIGRATION_URL -f backend/scripts/setup_roles.sql

# 3. Set the `reqora_app` password to match `DATABASE_URL` in backend/.env
psql $env:DATABASE_MIGRATION_URL -c "ALTER ROLE reqora_app WITH PASSWORD 'YOUR_APP_ROLE_PASSWORD';"
```

*(For Neon, substitute your direct Neon URL with `?sslmode=require` as `DATABASE_MIGRATION_URL`. If you already created `reqora_app` in the Neon Console with a managed password, skip step 3 above.)*

You can inspect migration state at any time with:

```bash
go -C backend run ./cmd/migrate status
```

### 8. Start the Application

From the repository root, start both the Go API (`:8080`) and SvelteKit SPA (`:5173`) together:

```bash
npm run dev
# or: pnpm dev
```

`scripts/dev.mjs` automatically:
- Loads `backend/.env` for the Go API without overriding shell variables.
- Verifies local PostgreSQL TCP reachability (with helpful startup hints and automatic 3-second retry if your local DB service is stopped).
- Compiles and runs the Go backend binary with automatic rebuild/restart whenever `.go`, `go.mod`, `go.sum`, or `backend/.env` changes.
- Starts the Vite dev server on `http://localhost:5173`, proxying `/api/*` same-origin to `http://localhost:8080`.

You can also run either service independently:

```bash
npm run dev:api   # Go API only (http://localhost:8080)
npm run dev:web   # SvelteKit SPA only (http://localhost:5173)
```

### 9. Verify & Bootstrap Your Owner Account

1. **Check the backend health endpoint:**
   ```bash
   curl http://localhost:8080/api/healthz
   ```
   A healthy response returns HTTP `200 OK` confirming PostgreSQL connectivity.
2. **Open the web app:** Visit [http://localhost:5173](http://localhost:5173).
3. **Sign in as Owner:** Click **Continue with Google** using the Google account matching `OWNER_EMAIL` in `backend/.env`. Your account is automatically bootstrapped with the `owner` role, unlocking project creation, Developer management, invite links, and Audit Logs.

---

## Environment Variables Reference

> **Security Warning:** Never commit `.env` files, database passwords, OAuth secrets, or SMTP credentials to Git. Never place any secret inside a `VITE_*` variable—every `VITE_*` variable is bundled into public client JavaScript.

### Backend (`backend/.env`)

See [`backend/.env.example`](./backend/.env.example) for full comments and defaults.

| Variable | Required Locally? | Default / Example | Purpose |
|---|---|---|---|
| `APP_ENV` | Recommended | `development` | Runtime mode: `development`, `test`, or `production` |
| `PORT` | Optional | `8080` | HTTP listen port (injected automatically on Render) |
| `LOG_LEVEL` | Optional | `info` | Structured JSON log level (`debug`, `info`, `warn`, `error`) |
| `DATABASE_URL` | **Yes** | `postgres://reqora_app:...@localhost:5432/reqora_dev?sslmode=disable` | Runtime connection for `cmd/api` (`sslmode=require` mandatory in prod) |
| `DATABASE_MIGRATION_URL` | **Yes** *(for CLI)* | `postgres://postgres:...@localhost:5432/reqora_dev?sslmode=disable` | Direct owner connection for `cmd/migrate` only (never expose to runtime API in prod) |
| `ALLOWED_ORIGINS` | **Yes** | `http://localhost:5173,http://localhost:8080` | Comma-separated allowed browser origins (`https://` mandatory in prod) |
| `GOOGLE_CLIENT_ID` | **Yes** | `*.apps.googleusercontent.com` | Google OAuth 2.0 Web Client ID |
| `GOOGLE_CLIENT_SECRET` | **Yes** | *(secret)* | Google OAuth 2.0 Web Client Secret |
| `GOOGLE_REDIRECT_URL` | **Yes** | `http://localhost:5173/api/auth/google/callback` | Same-origin OAuth callback registered in Google Cloud Console |
| `OAUTH_STATE_SECRET` | **Yes** | `>= 32` random chars | AES-256-GCM key sealing short-lived OAuth `state`/PKCE/`nonce` cookies |
| `OWNER_EMAIL` | **Yes** | `owner@example.com` | Email automatically bootstrapped as platform `owner` on first sign-in |
| `APP_PUBLIC_URL` | Optional | `http://localhost:5173` | Public frontend URL used for deep-links in transactional emails |
| `TURNSTILE_SITE_KEY` / `TURNSTILE_SECRET_KEY` | Optional locally *(Required in prod)* | Cloudflare always-pass test keys | Anti-bot verification on shareable project invite requests |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | Optional | Empty (no-op mode locally) | Provider-agnostic SMTP relay (e.g., Gmail App Password or Brevo free SMTP) |
| `SMTP_TLS_MODE` / `SMTP_DEBOUNCE_WINDOW` | Optional | `starttls` / `15m` | SMTP transport security and offline chat/comment digest debounce window |
| `DB_MIN_CONNS` / `DB_MAX_CONNS` / `DB_QUERY_EXEC_MODE` | Optional | `0` / `8` / `cache_describe` | Neon serverless auto-suspend and PgBouncer transaction pooler settings |
| `RATE_LIMIT_*` / `SECURITY_ALERT_*` | Optional | See `.env.example` | Per-IP/per-user rate-limit buckets and Owner security alert thresholds |
| `ENABLE_TEST_OAUTH_STUB` / `TEST_OAUTH_STUB_SECRET` | Optional (CI/E2E only) | `false` / empty | Strictly non-production OAuth stub for Playwright E2E (blocked in `production`) |
| `TEST_DATABASE_URL` | Optional (Tests only) | Unset | Dedicated test PostgreSQL database for Go DB integration/security tests |

### Frontend (`frontend/.env`)

See [`frontend/.env.example`](./frontend/.env.example). Public, non-secret values only:

| Variable | Default | Purpose |
|---|---|---|
| `VITE_API_PROXY_TARGET` | `http://localhost:8080` | Vite dev server proxy target for `/api/*` |
| `VITE_WS_URL` | `ws://localhost:8080/ws` | Direct WebSocket endpoint (`wss://` in production) |
| `VITE_TURNSTILE_SITE_KEY` | Empty (uses dev fallback) | Public Cloudflare Turnstile site key rendered on `/invite/[token]` |

---

## Troubleshooting

- **`Local PostgreSQL at localhost:5432 is not accepting connections`:**
  Start your local PostgreSQL service (see [Step 4](#option-a-local-postgresql-windows--macos--linux)). `scripts/dev.mjs` automatically retries every 3 seconds and launches the API as soon as PostgreSQL comes online.
- **`permission denied for table ...` when starting the API or signing in:**
  Re-run `backend/scripts/setup_roles.sql` using `DATABASE_MIGRATION_URL` (after `cmd/migrate up`) and verify the `reqora_app` password in `backend/.env` matches `ALTER ROLE reqora_app`.
- **Google OAuth `redirect_uri_mismatch` error:**
  Confirm that `GOOGLE_REDIRECT_URL` in `backend/.env` is `http://localhost:5173/api/auth/google/callback` (port `5173`, **not** `8080`, because Vite proxies `/api/*` same-origin) and matches the exact Authorized Redirect URI in Google Cloud Console.
- **Google OAuth `Access blocked: app has not completed verification`:**
  In Google Cloud Console → OAuth consent screen → **Test users**, add the Google email address you are signing in with.
- **Database connection fails against Neon:**
  Ensure `?sslmode=require` is appended to both Neon URLs, `DATABASE_MIGRATION_URL` uses Neon's **direct** endpoint (no `-pooler`), and `DATABASE_URL` uses the **`-pooler`** endpoint.
- **`go` or `psql` not found on Windows:**
  Ensure Go and PostgreSQL's `bin` directory (e.g., `C:\Program Files\PostgreSQL\18\bin`) are on your `PATH`, or pass `PG_BIN_DIR` when running scripts such as `e2e-harness.mjs` or `backup-restore-drill.mjs`.

---

## Testing & Quality Checks

Reqora maintains automated unit, integration, security, and end-to-end tests matching [`.github/workflows/ci.yml`](./.github/workflows/ci.yml):

```bash
# Backend formatting, vetting & unit tests
gofmt -l backend
go -C backend vet ./...
go -C backend test ./...

# Backend full unit + PostgreSQL integration + OWASP security suite
# (requires an empty test database with owner privileges)
TEST_DATABASE_URL="postgres://postgres:PASSWORD@localhost:5432/reqora_test?sslmode=disable" go -C backend test -race ./...

# Frontend typecheck, unit tests & production SPA build
pnpm --dir frontend check
pnpm --dir frontend test
pnpm --dir frontend build

# Backend production binary build (strips test OAuth stub at compile time)
go -C backend build -tags production ./...
```

### Playwright End-to-End Suite

Playwright runs against a self-contained local harness (`scripts/e2e-harness.mjs`) that resets a dedicated test DB, starts a local mock Turnstile server, runs the Go API in `APP_ENV=test`, and serves the built SPA with `frontend/vercel.json`'s exact CSP headers:

```bash
# First-time browser install
pnpm --dir frontend exec playwright install chromium

# Run E2E suite (requires a disposable test PostgreSQL DB)
TEST_DATABASE_URL="postgres://postgres:PASSWORD@localhost:5432/reqora_test?sslmode=disable" npm run test:e2e
```

### Encrypted Backup & Restore Drill

Verify `pg_dump` → `age` encryption → decryption → `pg_restore` → `setup_roles.sql` end-to-end locally (requires `pg_dump`, `pg_restore`, `psql`, and `age`):

```bash
DRILL_DATABASE_URL="postgres://postgres:PASSWORD@localhost:5432/postgres?sslmode=disable" npm run drill:backup
```

---

## Production Deployment Overview

Reqora is designed to deploy cleanly on free-tier cloud infrastructure without vendor lock-in:

1. **Database — Neon PostgreSQL:**
   - Run `go -C backend run ./cmd/migrate up` against Neon's **direct** endpoint (`DATABASE_MIGRATION_URL`).
   - Run `backend/scripts/setup_roles.sql` to harden the least-privilege `reqora_app` runtime role.
   - Give the runtime API **only** Neon's **pooled (`-pooler`)** `DATABASE_URL` using `reqora_app` and `sslmode=require`.
2. **Backend — Render (Go Web Service):**
   - **Build command:**
     ```bash
     go -C backend build -tags production -o bin/reqora-api ./cmd/api
     ```
     Compiling with `-tags production` strips the non-production E2E OAuth stub at compile time in addition to `APP_ENV=production` runtime checks.
   - **Start command:** `./backend/bin/reqora-api`
   - Configure production env vars (`APP_ENV=production`, pooled `DATABASE_URL`, `ALLOWED_ORIGINS=https://<your-domain>`, Google OAuth prod credentials, `OAUTH_STATE_SECRET`, `OWNER_EMAIL`, real non-dummy Cloudflare Turnstile keys, `SMTP_*`, `APP_PUBLIC_URL=https://<your-domain>`, `ENABLE_TEST_OAUTH_STUB=false`).
3. **Frontend — Vercel (Static SPA):**
   - Set Root Directory to `frontend` and configure public env vars (`VITE_WS_URL=wss://<your-render-service>/ws`, `VITE_TURNSTILE_SITE_KEY`).
   - Update the `/api/:path*` rewrite destination in [`frontend/vercel.json`](./frontend/vercel.json) to point at your Render backend URL (or shared custom domain) so session cookies stay strictly same-origin (`HttpOnly`, `Secure`, `SameSite=Lax`).
4. **CI/CD & Daily Encrypted Backups — GitHub Actions:**
   - [`.github/workflows/ci.yml`](./.github/workflows/ci.yml) gates production deploys behind formatting, `go vet`, `svelte-check`, `govulncheck`, `gosec`, `pnpm audit`, Gitleaks secret scanning, backend/frontend tests, Playwright E2E, and the backup restore drill.
   - [`.github/workflows/db-backup.yml`](./.github/workflows/db-backup.yml) runs a daily `age`-encrypted `pg_dump` off-Neon backup.

For the full GitHub Actions secrets table, `age` keypair generation, and disaster recovery steps, see **[`docs/operations/backup-and-restore-runbook.md`](./docs/operations/backup-and-restore-runbook.md)**.

---

## Security & Responsible Disclosure

- **Security by Design:** Reqora enforces OWASP-aligned controls including OAuth 2.0 `state` + PKCE (`S256`), SHA-256 hashed session/WS tokens at rest, strict server-side RBAC and project isolation, parameterized `pgx` queries, Markdown/URL sanitization, strict CSP/HSTS/anti-indexing headers, Cloudflare Turnstile on invites, rate limiting, and append-only `audit_logs`.
- **Reporting a Vulnerability:** Please **do not** open a public GitHub issue for security vulnerabilities. Report suspected vulnerabilities privately to the repository maintainer via GitHub Security Advisories (or private contact) with reproduction steps and impact details so a fix can be coordinated before disclosure.

---

## Documentation

| Document | Description |
|---|---|
| [`docs/context/project-context.md`](./docs/context/project-context.md) | Vision, user roles, business rules, and security/testing requirements |
| [`docs/database/architecture.md`](./docs/database/architecture.md) | 14-table PostgreSQL schema, constraints, indexes, and Neon pooling design |
| [`docs/database/erd.md`](./docs/database/erd.md) | Mermaid Entity-Relationship Diagram |
| [`docs/design/design-system.md`](./docs/design/design-system.md) | `shadcn-svelte` monochrome design system, status tokens, and accessibility rules |
| [`docs/operations/backup-and-restore-runbook.md`](./docs/operations/backup-and-restore-runbook.md) | Production deployment checklist, GitHub Actions secrets, `age` backups & DR runbook |

---

## Contributing

Contributions, bug reports, and feature ideas are welcome!

1. **Fork the repository** and create a feature or fix branch from `main`:
   ```bash
   git checkout -b feat/your-change
   ```
2. **Follow project conventions:**
   - Keep changes focused, modular, and readable (KISS, SOLID, DRY).
   - Document exported and internal functions clearly in plain English (idiomatic Go doc comments on backend; JSDoc comments on frontend).
   - Preserve core product invariants (no priority/urgency controls, exclusive Google OAuth, no file/avatar uploads in v1, strict project isolation).
   - Add or update unit/integration/E2E tests covering your changes.
3. **Run all local verification checks before opening a PR:**
   ```bash
   gofmt -l backend
   go -C backend vet ./...
   go -C backend test ./...
   pnpm --dir frontend check
   pnpm --dir frontend test
   pnpm --dir frontend build
   ```
4. **Open a Pull Request** describing *what* changed, *why*, and how you verified it.

---

## License

This project is open-source software licensed under the **[MIT License](./LICENSE)**.

You are free to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of Reqora under the terms of the [LICENSE](./LICENSE) file.
