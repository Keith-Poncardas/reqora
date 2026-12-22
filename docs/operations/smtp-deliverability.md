# Reqora Production Transactional SMTP & Deliverability Runbook

This runbook documents Reqora's production transactional email configuration, provider evaluation, OAuth-only email scope, and future custom-domain SPF/DKIM/DMARC authentication steps.

---

## 1. Free-Tier SMTP Provider Evaluation

Reqora uses a provider-agnostic Go SMTP engine (`backend/internal/mailer/mailer.go`, powered by `github.com/wneessen/go-mail`) configured exclusively via standard `SMTP_*` environment variables—zero vendor SDK lock-in and zero code changes when switching providers.

| Provider | Free Tier Limit | Custom Domain Required? | `@gmail.com` SPF/DKIM/DMARC | Production Fit for Reqora |
|---|---|---|---|---|
| **Gmail SMTP (App Password)** *(Selected for initial free-domain launch)* | **~500 emails/day** | **No** | **Native PASS** (`gmail.com` SPF + DKIM + DMARC aligned) | **Best fit before custom domain** — zero SMS onboarding friction, instant native inbox placement for `poncardask03@gmail.com`, and drop-in swap via Render env vars later. |
| **Brevo Free SMTP** | 300 emails/day | No (custom domain recommended) | Shared IP / unaligned DMARC warning on `@gmail.com` | Strong upgrade path **after** attaching a custom domain (adds delivery/bounce dashboard logs); SMS OTP activation can be unreliable on some PH carriers. |
| **Resend Free Tier** | 100 emails/day (3,000/month) | **Yes** (arbitrary client recipients require verified domain) | N/A (custom domain only) | Strong alternative **after** attaching a custom domain. |

**Selected Operational Email:** `poncardask03@gmail.com` (consistent across `OWNER_EMAIL`, Google Cloud OAuth consent contact, and production `SMTP_FROM` with display name `Reqora`).

---

## 2. Transactional Email Scope (Exclusive Google OAuth 2.0 Preserved)

Per `docs/context/project-context.md` Section 4.6, Reqora enforces **exclusive Google OAuth 2.0 authentication**—there are **no** local email/password accounts, password reset links, or manual email verification workflows.

Production SMTP delivers Reqora's implemented notification and security alerts only:

1. **Immediate High-Signal Notifications (`P4-S3`):**
   - New client request submitted (to Owner & assigned Developers)
   - Request status transitions and decline notifications with mandatory written explanation (to submitter / relevant project members)
   - Project access request submitted via invite link (to Owner & assigned Developers)
   - Project access request approved or declined (to requesting Client)
   - Member added/assigned or removed from a project
2. **Offline-Only Debounced Notifications (`P4-S3`, 15-minute window via PostgreSQL `email_debounce_state`):**
   - Unread project group chat messages (sent only when the recipient has no active WebSocket session)
   - New per-request comments (sent only when offline)
   - Respects each user's per-user `email_notifications_enabled` toggle in User Settings
3. **Owner Security Anomaly Alerts (`P5-S1`):**
   - Sliding-window spike alerts (`auth_failures`, `rate_limit_burst`, `turnstile_failures`, `csrf_origin_failures`) delivered to `OWNER_EMAIL` (`poncardask03@gmail.com`), bypassing routine email mute and rate-limited via PostgreSQL `email_debounce_state`.

---

## 3. Production Render Environment Variables (`reqora-api`)

All SMTP settings live **exclusively** in Render service `reqora-api` environment variables (never committed to Git or `.env`):

| Variable | Value / Source | Notes |
|---|---|---|
| `SMTP_HOST` | `smtp.gmail.com` | Bare hostname (no scheme or port) |
| `SMTP_PORT` | `587` | Standard submission port |
| `SMTP_TLS_MODE` | `starttls` | Mandatory TLS (`none` is rejected by `config.LoadAPI` in `APP_ENV=production`) |
| `SMTP_USER` | `poncardask03@gmail.com` | Gmail account with 2-Step Verification enabled |
| `SMTP_PASS` | 16-char Google App Password (no spaces) | Dedicated to `Reqora Production`; stored as secret in Render Dashboard |
| `SMTP_FROM` | `poncardask03@gmail.com` | Matches authenticated Gmail account for native SPF/DKIM/DMARC alignment |
| `SMTP_FROM_NAME` | `Reqora` | Display name formatted as `Reqora <poncardask03@gmail.com>` |
| `APP_PUBLIC_URL` | `https://reqora-sage.vercel.app` | Base URL for deep-links inside transactional emails |

---

## 4. Future Custom-Domain SPF, DKIM & DMARC Cutover Checklist

When you attach a custom domain (e.g., `reqora.app` or `yourdomain.com`) to Reqora and optionally switch to a dedicated relay (Brevo / Resend / Postmark):

1. **Authenticate Domain at Your Transactional Provider:**
   - Add your custom domain (or sending subdomain such as `mail.yourdomain.com`) in your chosen provider's dashboard.
2. **Publish DNS Records (at Cloudflare or your DNS registrar):**
   - **DKIM (CNAME or TXT records):** Add the provider's exact DKIM selector records to cryptographically sign all outbound messages.
   - **SPF (TXT record on root or sending subdomain):**
     - Add the provider's `include:` mechanism (e.g., `v=spf1 include:spf.brevo.com ~all` or `include:amazonses.com` for Resend). Never create two separate `v=spf1` TXT records on the same host.
   - **DMARC (TXT record at `_dmarc.<yourdomain>`):**
     - Start in monitoring mode: `v=DMARC1; p=none; rua=mailto:poncardask03@gmail.com; pct=100; adkim=r; aspf=r`
     - After confirming 100% DKIM/SPF alignment over 7–14 days, tighten to `p=quarantine` and finally `p=reject`.
3. **Swap Render `SMTP_*` Env Vars (Zero Code Changes):**
   - Update `SMTP_HOST`, `SMTP_USER`, `SMTP_PASS`, and `SMTP_FROM` (e.g., `notifications@yourdomain.com`) in Render (`reqora-api`).
   - Update `ALLOWED_ORIGINS`, `APP_PUBLIC_URL`, `GOOGLE_REDIRECT_URL`, `TURNSTILE_ALLOWED_HOSTNAMES`, and Google OAuth / Cloudflare Turnstile hostnames to match your custom domain.
4. **Verify Deliverability:**
   - Trigger a test notification email and inspect raw headers in Gmail (**Show original**) to confirm `SPF: PASS`, `DKIM: PASS`, and `DMARC: PASS`.
