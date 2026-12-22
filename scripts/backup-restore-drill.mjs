#!/usr/bin/env node
/**
 * Automated PostgreSQL Encrypted Backup & Restore Verification Drill for Reqora.
 *
 * Exercises the exact off-Neon disaster-recovery path end-to-end against a
 * PostgreSQL server:
 *   1. Creates two isolated temporary databases (`reqora_drill_src_*` and
 *      `reqora_drill_dst_*`) — never mutating `reqora_dev` or `reqora_test`.
 *   2. Applies all embedded migrations (`cmd/migrate up`) and seeds realistic
 *      rows across `users`, `projects`, `requests`, `chat_messages`, and
 *      `audit_logs` with a unique sentinel marker.
 *   3. Dumps the source database via `pg_dump --format=custom --no-owner --no-privileges`.
 *   4. Generates an ephemeral `age` keypair, encrypts the dump using ONLY the
 *      public key (`age --encrypt -r <pub>`), asserts the ciphertext does NOT
 *      contain plaintext sentinel data, decrypts via `-i <key>`, and verifies
 *      SHA-256 byte-for-byte parity.
 *   5. Restores into the clean target database via `pg_restore`, applies
 *      `backend/scripts/setup_roles.sql`, and verifies table row counts and
 *      `reqora_app` append-only `audit_logs` permissions (`42501` on DELETE).
 *   6. Drops both temporary databases and deletes all temporary files in `finally`.
 *
 * Usage:
 *   node scripts/backup-restore-drill.mjs
 */

import { spawnSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import {
	existsSync,
	mkdtempSync,
	readFileSync,
	readdirSync,
	rmSync,
	writeFileSync
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const repoRoot = resolve(__filename, '..', '..');
const backendDir = join(repoRoot, 'backend');
const isWindows = process.platform === 'win32';
const exeExt = isWindows ? '.exe' : '';
const AGE_GO_VERSION = 'v1.2.1';

/**
 * Resolves a PostgreSQL CLI binary (`psql`, `pg_dump`, `pg_restore`).
 *
 * @param {string} toolName Tool name without `.exe`.
 * @returns {string} Executable command or full path.
 */
function resolvePostgresTool(toolName) {
	const binName = `${toolName}${exeExt}`;
	if (process.env.PG_BIN_DIR) {
		const explicit = join(process.env.PG_BIN_DIR, binName);
		if (existsSync(explicit)) return explicit;
	}
	const probe = spawnSync(binName, ['--version'], { stdio: 'ignore' });
	if (!probe.error && probe.status === 0) return binName;

	if (isWindows) {
		const pgBase = 'C:\\Program Files\\PostgreSQL';
		if (existsSync(pgBase)) {
			for (const ver of readdirSync(pgBase).sort().reverse()) {
				const candidate = join(pgBase, ver, 'bin', binName);
				if (existsSync(candidate)) return candidate;
			}
		}
	}
	throw new Error(`Unable to locate ${binName}. Add PostgreSQL bin to PATH or set PG_BIN_DIR.`);
}

/**
 * Resolves `age` and `age-keygen` executables, falling back cleanly to pinned
 * `go run filippo.io/age/cmd/...` when `age` is not preinstalled locally.
 *
 * @param {'age' | 'age-keygen'} toolName Age CLI binary name.
 * @returns {{ cmd: string; prefixArgs: string[] }} Invocation descriptor.
 */
function resolveAgeTool(toolName) {
	const binName = `${toolName}${exeExt}`;
	if (process.env.AGE_BIN_DIR) {
		const explicit = join(process.env.AGE_BIN_DIR, binName);
		if (existsSync(explicit)) return { cmd: explicit, prefixArgs: [] };
	}
	const probe = spawnSync(binName, ['--version'], { stdio: 'ignore' });
	if (!probe.error && probe.status === 0) {
		return { cmd: binName, prefixArgs: [] };
	}
	return {
		cmd: 'go',
		prefixArgs: ['run', `filippo.io/age/cmd/${toolName}@${AGE_GO_VERSION}`]
	};
}

/**
 * Resolves an admin PostgreSQL URL capable of creating/dropping isolated drill
 * databases (defaults to `DRILL_DATABASE_URL`, `TEST_DATABASE_URL`, or
 * `backend/.env`'s `DATABASE_MIGRATION_URL`).
 *
 * @returns {string} PostgreSQL URL pointing to the `postgres` maintenance DB.
 */
function resolveAdminURL() {
	let raw = (process.env.DRILL_DATABASE_URL || process.env.TEST_DATABASE_URL || '').trim();
	if (!raw) {
		const envFile = join(backendDir, '.env');
		if (existsSync(envFile)) {
			for (const line of readFileSync(envFile, 'utf8').split(/\r?\n/)) {
				const trimmed = line.trim();
				if (trimmed.startsWith('DATABASE_MIGRATION_URL=')) {
					raw = trimmed.slice('DATABASE_MIGRATION_URL='.length).trim();
					break;
				}
			}
		}
	}
	if (!raw) {
		throw new Error(
			'DRILL_DATABASE_URL or TEST_DATABASE_URL must be set to run the backup-restore drill.'
		);
	}
	const parsed = new URL(raw);
	parsed.pathname = '/postgres';
	return parsed.toString();
}

/**
 * Returns a copy of `adminUrl` targeting `dbName`.
 *
 * @param {string} adminUrl Maintenance DB URL.
 * @param {string} dbName Target database name.
 * @returns {string} Database-specific PostgreSQL URL.
 */
function withDatabaseName(adminUrl, dbName) {
	const parsed = new URL(adminUrl);
	parsed.pathname = `/${dbName}`;
	return parsed.toString();
}

/**
 * Executes a command synchronously, returning trimmed stdout or throwing on error.
 *
 * @param {string} cmd Executable path.
 * @param {string[]} args Arguments.
 * @param {import('node:child_process').SpawnSyncOptions} [opts] Extra options.
 * @returns {string} Trimmed stdout.
 */
function runOrFail(cmd, args, opts = {}) {
	const res = spawnSync(cmd, args, {
		encoding: 'utf8',
		...opts
	});
	if (res.error) {
		throw new Error(`Failed to spawn ${cmd}: ${res.error.message}`);
	}
	if (res.status !== 0) {
		const stderr = (res.stderr || '').trim();
		throw new Error(`Command failed (${res.status}): ${cmd}\n${stderr}`);
	}
	return (res.stdout || '').trim();
}

/**
 * Computes the SHA-256 hex digest of a file on disk.
 *
 * @param {string} filePath Absolute file path.
 * @returns {string} Lowercase SHA-256 hex digest.
 */
function sha256File(filePath) {
	return createHash('sha256').update(readFileSync(filePath)).digest('hex');
}

function main() {
	const psql = resolvePostgresTool('psql');
	const pgDump = resolvePostgresTool('pg_dump');
	const pgRestore = resolvePostgresTool('pg_restore');
	const age = resolveAgeTool('age');
	const ageKeygen = resolveAgeTool('age-keygen');
	const adminUrl = resolveAdminURL();

	const suffix = randomBytes(4).toString('hex');
	const srcDb = `reqora_drill_src_${suffix}`;
	const dstDb = `reqora_drill_dst_${suffix}`;
	const srcUrl = withDatabaseName(adminUrl, srcDb);
	const dstUrl = withDatabaseName(adminUrl, dstDb);
	const sentinel = `REQORA_BACKUP_SENTINEL_${suffix}`;

	const workDir = mkdtempSync(join(tmpdir(), 'reqora-backup-drill-'));
	const keyFile = join(workDir, 'drill.age.key');
	const plainDump = join(workDir, 'reqora.dump');
	const encryptedDump = join(workDir, 'reqora.dump.age');
	const decryptedDump = join(workDir, 'reqora.decrypted.dump');
	const migrateBin = join(workDir, `reqora-migrate${exeExt}`);

	console.log(`[backup-drill] Starting encrypted backup & restore drill (${suffix})...`);

	try {
		// 1. Build migration CLI cleanly in temp dir.
		runOrFail('go', ['-C', 'backend', 'build', '-o', migrateBin, './cmd/migrate'], {
			cwd: repoRoot
		});

		// 2. Create isolated source and restore databases.
		runOrFail(psql, [adminUrl, '-v', 'ON_ERROR_STOP=1', '-c', `CREATE DATABASE "${srcDb}";`]);
		runOrFail(psql, [adminUrl, '-v', 'ON_ERROR_STOP=1', '-c', `CREATE DATABASE "${dstDb}";`]);

		// 3. Migrate source database and seed representative domain + audit rows.
		runOrFail(migrateBin, ['up'], {
			cwd: backendDir,
			env: { ...process.env, APP_ENV: 'test', DATABASE_MIGRATION_URL: srcUrl }
		});

		const seedSQL = `
			INSERT INTO users (id, google_sub, email, full_name, avatar_url, global_role)
			VALUES (
				'01950000-0000-7000-8000-000000000001',
				'drill-sub-${suffix}',
				'owner@drill.reqora.test',
				'Drill Owner',
				'https://lh3.googleusercontent.com/a/drill',
				'owner'
			);
			INSERT INTO projects (id, name, description, created_by)
			VALUES (
				'01950000-0000-7000-8000-000000000002',
				'Drill Project ${suffix}',
				'${sentinel}',
				'01950000-0000-7000-8000-000000000001'
			);
			INSERT INTO requests (id, project_id, submitted_by, title, description, request_type, status)
			VALUES (
				'01950000-0000-7000-8000-000000000003',
				'01950000-0000-7000-8000-000000000002',
				'01950000-0000-7000-8000-000000000001',
				'Drill Request',
				'Backup verification payload ${sentinel}',
				'bug_report',
				'submitted'
			);
			INSERT INTO chat_messages (id, project_id, sender_id, body)
			VALUES (
				'01950000-0000-7000-8000-000000000004',
				'01950000-0000-7000-8000-000000000002',
				'01950000-0000-7000-8000-000000000001',
				'Chat sentinel ${sentinel}'
			);
			INSERT INTO audit_logs (id, actor_id, project_id, event_type, metadata)
			VALUES (
				'01950000-0000-7000-8000-000000000005',
				'01950000-0000-7000-8000-000000000001',
				'01950000-0000-7000-8000-000000000002',
				'project.created',
				jsonb_build_object('sentinel', '${sentinel}')
			);
		`;
		runOrFail(psql, [srcUrl, '-v', 'ON_ERROR_STOP=1', '-c', seedSQL]);

		// 4. Execute pg_dump in PostgreSQL custom compressed format.
		runOrFail(pgDump, [
			'--format=custom',
			'--no-owner',
			'--no-privileges',
			'--file',
			plainDump,
			srcUrl
		]);
		const originalSha = sha256File(plainDump);

		// 5. Generate ephemeral age keypair & encrypt with public recipient key ONLY.
		const keygenOut = runOrFail(ageKeygen.cmd, [...ageKeygen.prefixArgs, '-o', keyFile], {
			cwd: backendDir
		});
		const keyFileText = readFileSync(keyFile, 'utf8');
		const pubMatch =
			(keygenOut + '\n' + keyFileText).match(/public key:\s*(age1[0-9a-z]+)/i);
		if (!pubMatch) {
			throw new Error('Failed to extract age public key from age-keygen output.');
		}
		const publicKey = pubMatch[1];

		runOrFail(
			age.cmd,
			[...age.prefixArgs, '--encrypt', '-r', publicKey, '-o', encryptedDump, plainDump],
			{ cwd: backendDir }
		);

		// Assert ciphertext does not contain plaintext sentinel.
		const ciphertextBuf = readFileSync(encryptedDump);
		if (ciphertextBuf.includes(Buffer.from(sentinel, 'utf8'))) {
			throw new Error('Encryption check failed: plaintext sentinel appeared in encrypted dump!');
		}

		// 6. Decrypt archive and assert byte-for-byte SHA-256 match.
		runOrFail(
			age.cmd,
			[...age.prefixArgs, '--decrypt', '-i', keyFile, '-o', decryptedDump, encryptedDump],
			{ cwd: backendDir }
		);
		const decryptedSha = sha256File(decryptedDump);
		if (decryptedSha !== originalSha) {
			throw new Error(
				`SHA-256 mismatch after decrypt: expected ${originalSha}, got ${decryptedSha}`
			);
		}

		// 7. Restore into clean destination database & re-apply least-privilege roles.
		runOrFail(pgRestore, [
			'--no-owner',
			'--no-privileges',
			'--exit-on-error',
			'--dbname',
			dstUrl,
			decryptedDump
		]);
		const rolesScript = join(backendDir, 'scripts', 'setup_roles.sql');
		runOrFail(psql, [dstUrl, '-v', 'ON_ERROR_STOP=1', '-f', rolesScript]);

		// 8. Verify restored row counts, sentinel data, and reqora_app append-only audit_logs.
		const verifyCounts = runOrFail(psql, [
			dstUrl,
			'-v',
			'ON_ERROR_STOP=1',
			'-tAc',
			`SELECT (SELECT COUNT(*) FROM users) || ',' ||
			        (SELECT COUNT(*) FROM projects WHERE description = '${sentinel}') || ',' ||
			        (SELECT COUNT(*) FROM requests) || ',' ||
			        (SELECT COUNT(*) FROM chat_messages) || ',' ||
			        (SELECT COUNT(*) FROM audit_logs WHERE metadata->>'sentinel' = '${sentinel}');`
		]);
		if (verifyCounts !== '1,1,1,1,1') {
			throw new Error(`Restored row count verification failed: got "${verifyCounts}", want "1,1,1,1,1"`);
		}

		const privCheckSQL = `
			BEGIN;
			SET LOCAL ROLE reqora_app;
			SELECT COUNT(*) FROM audit_logs;
			DO $$
			BEGIN
				BEGIN
					DELETE FROM audit_logs;
					RAISE EXCEPTION 'reqora_app unexpectedly succeeded on DELETE audit_logs';
				EXCEPTION WHEN insufficient_privilege THEN
					-- Expected 42501 append-only enforcement.
					NULL;
				END;
			END $$;
			COMMIT;
		`;
		const privFile = join(workDir, 'verify_privs.sql');
		writeFileSync(privFile, privCheckSQL, 'utf8');
		runOrFail(psql, [dstUrl, '-v', 'ON_ERROR_STOP=1', '-f', privFile]);

		console.log(
			`[backup-drill] SUCCESS: pg_dump -> age encrypt/decrypt (SHA-256 ${decryptedSha.slice(0, 12)}...) -> pg_restore -> setup_roles & audit_logs append-only verified.`
		);
	} finally {
		// Always drop temporary databases and remove temporary files/keys.
		for (const db of [srcDb, dstDb]) {
			spawnSync(psql, [adminUrl, '-c', `DROP DATABASE IF EXISTS "${db}" WITH (FORCE);`], {
				stdio: 'ignore'
			});
		}
		rmSync(workDir, { recursive: true, force: true });
	}
}

try {
	main();
} catch (err) {
	console.error('[backup-drill] FAILED:', err instanceof Error ? err.message : String(err));
	process.exit(1);
}
