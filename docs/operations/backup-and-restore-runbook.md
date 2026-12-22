# Reqora Operations: Backup, Restore & Production Deployment Runbook

This runbook documents Reqora's zero-paid-SaaS backup architecture (Neon PostgreSQL PITR + daily `age`-encrypted off-Neon `pg_dump` archives), GitHub Actions secrets, and disaster recovery restore drill procedures.

---

## 1. Backup Architecture (Defense-in-Depth)

| Layer | Mechanism | Purpose |
|---|---|---|
| **Primary (Managed)** | **Neon PostgreSQL Point-in-Time Restore (PITR)** | Rapid rollback within Neon's retention window for accidental data edits or bad migrations. |
| **Secondary (Off-Neon Encrypted)** | **Daily GitHub Actions `db-backup.yml` (`03:00 UTC`)** | Runs `pg_dump --format=custom --no-owner --no-privileges` over Neon's direct TLS endpoint, encrypts using asymmetric **`age`** public-key encryption, computes a `.sha256` checksum, and stores encrypted `.dump.age` archives off-Neon in private **Cloudflare R2** (when configured) and as a **30-day encrypted GitHub Actions artifact**. |

### Why Asymmetric `age` Public-Key Encryption?
GitHub Actions holds **only the public key (`age1...`)**. Even if CI secrets were ever exposed, an attacker cannot decrypt historical backups because the **`AGE-SECRET-KEY-1...` private decryption key never touches GitHub Actions** and is stored offline by the Owner (e.g., encrypted password manager + offline recovery sheet).

---

## 2. One-Time `age` Keypair Generation

Generate a fresh keypair on a trusted local workstation (never in CI):

```bash
# Using installed age-keygen (or via Go: go run filippo.io/age/cmd/age-keygen@v1.2.1 -o reqora-backup.age.key)
age-keygen -o reqora-backup.age.key
```

1. Copy the printed `public key: age1...` value into the GitHub repository secret **`BACKUP_AGE_PUBLIC_KEY`**.
2. Store `reqora-backup.age.key` (containing `AGE-SECRET-KEY-1...`) securely offline in the Owner's password manager / encrypted vault.
3. Delete `reqora-backup.age.key` from the repository working tree immediately (`*.age.key` is gitignored as a safety net).

---

## 3. Required GitHub Actions Secrets

Configure the following secrets in **GitHub Repository Settings → Secrets and variables → Actions** (or the `production` GitHub Environment for deployment secrets):

| Secret | Workflow | Description |
|---|---|---|
| `DATABASE_MIGRATION_URL` | `ci.yml` (`deploy`) | Neon **direct** (non-`-pooler`) PostgreSQL URL with migration-owner privileges (`sslmode=require`). Never expose this to Render's runtime API service. |
| `RENDER_DEPLOY_HOOK_URL` | `ci.yml` (`deploy`) | Private Render Deploy Hook URL for Reqora's Go backend service (disable Render auto-deploy on git push so CI gates every release). |
| `VERCEL_TOKEN` | `ci.yml` (`deploy`) | Vercel personal/team API token for `vercel deploy --prebuilt --prod`. |
| `VERCEL_ORG_ID` | `ci.yml` (`deploy`) | Vercel organization/team ID. |
| `VERCEL_PROJECT_ID` | `ci.yml` (`deploy`) | Vercel project ID for the Reqora SPA (disable Vercel Git auto-deploy on `main` if gating exclusively through GitHub Actions). |
| `NEON_DIRECT_DATABASE_URL` | `db-backup.yml` | Neon **direct** (non-`-pooler`) PostgreSQL URL (`sslmode=require`) used by `pg_dump`. |
| `BACKUP_AGE_PUBLIC_KEY` | `db-backup.yml` | `age1...` public recipient key encrypting daily dumps. |
| `R2_ENDPOINT` *(optional)* | `db-backup.yml` | Cloudflare R2 S3-compatible endpoint (`https://<account-id>.r2.cloudflarestorage.com`). |
| `R2_BUCKET` *(optional)* | `db-backup.yml` | Private Cloudflare R2 bucket name (configure an R2 bucket lifecycle rule, e.g., 30–90 day expiration). |
| `R2_ACCESS_KEY_ID` *(optional)* | `db-backup.yml` | Scoped R2 API token access key (write-only to the backup bucket). |
| `R2_SECRET_ACCESS_KEY` *(optional)* | `db-backup.yml` | Scoped R2 API token secret key. |

### Production Build & Runtime Checklist (Render + Vercel)
- **Render Go API Build Command:**
  ```bash
  go -C backend build -tags production -o bin/reqora-api ./cmd/api
  ```
  Compiling with `-tags production` strips `POST /api/auth/test/login` at compile time in addition to `APP_ENV=production` runtime enforcement.
- **Render Runtime Env:** Uses Neon's **pooled (`-pooler`)** `DATABASE_URL` connected as least-privilege `reqora_app` (`sslmode=require`), `APP_ENV=production`, real non-dummy Cloudflare Turnstile keys, `ENABLE_TEST_OAUTH_STUB=false`, and `SMTP_*` credentials.
- **Vercel SPA:** Update `frontend/vercel.json`'s `/api/:path*` rewrite destination to your production Render URL (or shared custom domain).

---

## 4. Automated Restore Drill (CI & Local)

Reqora includes an automated, non-destructive restore drill script that runs in CI (`ci.yml` → `backup-restore-drill`) and can be executed locally at any time:

```bash
# Against local PostgreSQL or a disposable staging branch:
DRILL_DATABASE_URL="postgres://<owner>:<pass>@localhost:5432/postgres?sslmode=disable" npm run drill:backup
```

The drill verifies:
1. `cmd/migrate up` + representative seed data across `users`, `projects`, `requests`, `chat_messages`, and `audit_logs`.
2. `pg_dump --format=custom --no-owner --no-privileges`.
3. `age --encrypt` (confirming ciphertext never contains plaintext) and `age --decrypt` (byte-for-byte SHA-256 parity).
4. `pg_restore --exit-on-error` into a clean target database.
5. Re-applying `backend/scripts/setup_roles.sql` and verifying `reqora_app` can `SELECT`/`INSERT` on `audit_logs` while receiving PostgreSQL `42501 insufficient_privilege` on `DELETE`.

---

## 5. Manual Disaster Recovery Procedure

When restoring an encrypted archive (`reqora-pg-<TIMESTAMP>.dump.age`) to a fresh Neon branch or PostgreSQL instance:

1. **Download the archive and checksum** from Cloudflare R2 (`s3://<R2_BUCKET>/reqora/daily/`) or the GitHub Actions `db-backup.yml` artifact.
2. **Verify integrity before decrypting:**
   ```bash
   sha256sum -c reqora-pg-<TIMESTAMP>.dump.age.sha256
   ```
3. **Decrypt using your offline private key:**
   ```bash
   age --decrypt -i /secure/path/reqora-backup.age.key \
     -o reqora-restored.dump \
     reqora-pg-<TIMESTAMP>.dump.age
   ```
4. **Restore into a clean target database (direct Neon endpoint, NOT `-pooler`):**
   ```bash
   pg_restore \
     --no-owner \
     --no-privileges \
     --exit-on-error \
     --dbname "$TARGET_DIRECT_DATABASE_URL" \
     reqora-restored.dump
   ```
5. **Re-apply least-privilege runtime permissions (`reqora_app`):**
   ```bash
   psql "$TARGET_DIRECT_DATABASE_URL" -v ON_ERROR_STOP=1 -f backend/scripts/setup_roles.sql
   psql "$TARGET_DIRECT_DATABASE_URL" -c "ALTER ROLE reqora_app WITH PASSWORD '<strong-random-password>';"
   ```
6. **Run sanity checks and wipe temporary plaintext dump:**
   ```bash
   psql "$TARGET_DIRECT_DATABASE_URL" -c "SELECT COUNT(*) AS users FROM users; SELECT COUNT(*) AS projects FROM projects; SELECT COUNT(*) AS audit_logs FROM audit_logs;"
   shred -u reqora-restored.dump 2>/dev/null || rm -f reqora-restored.dump
   ```
7. **Cut over** Render's `DATABASE_URL` (pooled `-pooler` endpoint for the restored branch) and verify `/api/healthz` returns `200 OK`.
