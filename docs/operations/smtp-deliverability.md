# Reqora Production Transactional Email & Deliverability Runbook

This runbook documents Reqora's production transactional email architecture, why Render Free Tier requires HTTPS delivery (Gmail REST API over port 443), how to provision credentials safely, how to verify live delivery directly from Render, and how to cut over to a custom domain later.

---

## 1. Transport Architecture & Render Free-Tier Constraint (`ADR-010`)

Render Free Web Services **unconditionally block outbound TCP ports 25, 465, and 587** (only paid Render instances unblock 465 and 587; port 25 is always blocked). Direct SMTP connections such as `smtp.gmail.com:587` fail with `i/o timeout` from a Render Free instance even when they succeed from a local workstation.

To keep Reqora 100% free-tier compatible with zero third-party SDK lock-in, `backend/internal/mailer/` provides two transports behind the unified `mailer.Transport` interface selected by `EMAIL_TRANSPORT=auto|gmail_api|smtp|noop`:

| Transport | Protocol / Port | Render Free Tier | Daily Free Quota | Custom Domain Required? | Best Fit |
|---|---|---|---|---|---|
| **`gmail_api` (Selected for Render Free Tier)** | **HTTPS (Port 443)** via Go stdlib `net/http` (`gmail.googleapis.com`) | **Works natively (never blocked)** | **~500 emails/day** | **No** (native `gmail.com` SPF + DKIM + DMARC PASS) | Production on Render Free Tier before custom domain |
| **`smtp` (`GoMailTransport`, `wneessen/go-mail`)** | TCP 587 STARTTLS / 465 SSL | Blocked on Render Free (works on Render Paid / local / self-hosted) | Provider-dependent (Gmail ~500/day, Brevo 300/day) | Optional (recommended with Brevo/Resend) | Local development, Render Paid Starter+, or self-hosted VPS |

- **`EMAIL_TRANSPORT=auto` (default):** Automatically selects `gmail_api` when `GMAIL_REFRESH_TOKEN` is configured, falls back to `smtp` when `SMTP_HOST` is set, or runs cleanly in `noop` mode when unconfigured.
- **Retry & Observability Guarantees (`FIX-005`):**
  - `AsyncMailer` retries transient failures (network/timeout/`429`/`5xx`) up to `SMTP_MAX_RETRIES` attempts (default `3`) with bounded backoff (`1s → 3s`) while failing fast on permanent `4xx` / `invalid_grant` errors.
  - Emits secret-free structured JSON logs for every delivery (`email delivered`), retry (`email delivery attempt failed; retrying`), terminal failure (`email delivery failed permanently`), and rejected enqueue.
  - Releases freshly claimed `email_debounce_state` slots if async enqueueing fails so offline chat/comment digests are never silently burned.

---

## 2. Transactional Email Scope (Exclusive Google OAuth 2.0 Preserved)

Per `docs/context/project-context.md` Section 4.6, Reqora enforces **exclusive Google OAuth 2.0 authentication**—there are **no** local email/password accounts or password reset emails.

Production transactional email delivers Reqora's notification and security alerts only:

1. **Immediate High-Signal Notifications (`P4-S3`):**
   - New client request submitted (to Owner & assigned Developers)
   - Request status transitions and decline notifications with mandatory written explanation (to project Clients & submitter)
   - Project access request submitted via invite link (to Owner & assigned Developers)
   - Project access request approved or declined (to requesting Client)
   - Member removed from a project
2. **Offline-Only Debounced Notifications (`P4-S3`, 15-minute window via PostgreSQL `email_debounce_state`):**
   - Project group chat messages (sent only when the recipient has no active WebSocket session)
   - Per-request comments (sent only when offline)
   - Respects each user's per-user `email_notifications_enabled` mute toggle in User Settings
3. **Owner Security Anomaly Alerts (`P5-S1`):**
   - Sliding-window spike alerts (`auth_failures`, `rate_limit_burst`, `turnstile_failures`, `csrf_origin_failures`) delivered to Owners (`poncardask03@gmail.com`), bypassing routine email mute and rate-limited via PostgreSQL `email_debounce_state`.

---

## 3. Provisioning `GMAIL_REFRESH_TOKEN` for Render Free Tier

1. **Enable the Gmail API** in your existing Google Cloud Console project (the same project hosting Reqora's Google OAuth 2.0 Web Client):
   - Go to **APIs & Services → Library → Gmail API → Enable**.
2. **Publish OAuth Consent Screen to Production (Important!):**
   - In **APIs & Services → OAuth consent screen**, ensure **Publishing status** is **In production** (if left in *Testing* mode, Google automatically expires OAuth2 refresh tokens after **7 days**).
3. **Generate a Narrow Send-Only Refresh Token (`gmail.send` scope only):**
   - Open Google's official [OAuth 2.0 Playground](https://developers.google.com/oauthplayground/).
   - Click the top-right **gear icon (Settings)** → check **Use your own OAuth credentials** → enter Reqora's `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` (ensure `https://developers.google.com/oauthplayground` is temporarily listed under Authorized redirect URIs on your OAuth Web Client, then remove it afterward).
   - Under **Step 1 (Select & authorize APIs)**, enter the narrow send-only scope:
     `https://www.googleapis.com/auth/gmail.send`
   - Authorize as `poncardask03@gmail.com` → click **Exchange authorization code for tokens** → copy the **`refresh_token`** (`1//0...`).
   - Remove `https://developers.google.com/oauthplayground` from Authorized redirect URIs after copying the token.
4. **Configure Render Environment Variables (`reqora-api`):**
   All secrets live **exclusively** in Render Dashboard environment variables (never committed to Git or `.env`):

| Variable | Value / Source | Notes |
|---|---|---|
| `EMAIL_TRANSPORT` | `auto` (or `gmail_api`) | `auto` selects `gmail_api` automatically when `GMAIL_REFRESH_TOKEN` is set |
| `GMAIL_REFRESH_TOKEN` | `1//0...` refresh token | Stored as secret in Render; never logged |
| `SMTP_FROM` | `poncardask03@gmail.com` | Must match the authorized Gmail account for native SPF/DKIM/DMARC alignment |
| `SMTP_FROM_NAME` | `Reqora` | Formatted as `"Reqora" <poncardask03@gmail.com>` |
| `SMTP_MAX_RETRIES` | `3` | Optional (`1..5` total attempts) |
| `APP_PUBLIC_URL` | `https://reqora-sage.vercel.app` | Base URL for deep-links inside transactional emails |

*(Note: `GMAIL_CLIENT_ID` and `GMAIL_CLIENT_SECRET` automatically reuse `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET` unless overridden.)*

---

## 4. Live End-to-End Delivery Verification from Render

After deploying `reqora-api` with `GMAIL_REFRESH_TOKEN` set:

1. **Startup Check:** Inspect Render logs for `"email_transport":"gmail_api","gmail_api_configured":true`.
2. **Synchronous Owner Delivery Self-Test (`POST /api/admin/email/test`):**
   - While signed in as the platform Owner (`poncardask03@gmail.com`) in the browser DevTools console on `https://reqora-sage.vercel.app` (or via authenticated session with CSRF header):
     ```js
     const csrf = document.cookie.match(/(?:^|;\s*)reqora_csrf=([^;]+)/)?.[1];
     const res = await fetch('/api/admin/email/test', {
       method: 'POST',
       headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': decodeURIComponent(csrf) },
       body: JSON.stringify({})
     });
     console.log(res.status, await res.json());
     ```
   - Expect `200 OK` with `{"delivered":true,"transport":"gmail_api","recipient":"poncardask03@gmail.com","duration_ms":...}`, a matching `admin.email_test` row in `/admin/audit-logs`, an `INFO` `"email delivered"` log line in Render, and receipt of **`[Reqora] Transactional Email Verification Test`** in the `poncardask03@gmail.com` inbox.
3. **Real Trigger End-to-End Check:**
   - Trigger an immediate notification event (e.g., submit a client request or change a request status on the Kanban board) and verify both Render `"email delivered"` logs (`category: "request_created"` / `"request_status_changed"`) and actual inbox receipt.

---

## 5. Future Custom-Domain SPF, DKIM & DMARC Cutover Checklist

When you attach a custom domain (e.g., `reqora.app`) and optionally upgrade Render to a paid plan or switch to Brevo/Resend SMTP:

1. **Authenticate Domain at Your Transactional Provider:** Add your custom domain (or sending subdomain such as `mail.yourdomain.com`).
2. **Publish DNS Records:** Configure DKIM selector records, a single `v=spf1 ...` record including your relay, and `_dmarc.<yourdomain>` (`p=none` → `p=quarantine` → `p=reject`).
3. **Switch Env Vars (Zero Code Changes):** Set `EMAIL_TRANSPORT=smtp`, `SMTP_HOST`, `SMTP_PORT=587`, `SMTP_USER`, `SMTP_PASS`, and `SMTP_FROM=notifications@yourdomain.com` on Render (paid plan), then verify via `POST /api/admin/email/test` and Gmail **Show original** (`SPF: PASS`, `DKIM: PASS`, `DMARC: PASS`).
