#!/usr/bin/env node
/**
 * Self-contained Playwright E2E harness for Reqora.
 *
 * Orchestrates:
 *   1. PostgreSQL schema reset (`cmd/migrate down -all` + `up`) and least-privilege
 *      `reqora_app` role setup (`backend/scripts/setup_roles.sql`).
 *   2. A loopback mock Cloudflare Turnstile Siteverify HTTP server
 *      (`TURNSTILE_VERIFY_URL`) so E2E tests verify pass/fail anti-bot behavior
 *      deterministically without contacting live Cloudflare.
 *   3. The compiled Go API server (`cmd/api`) running in `APP_ENV=test` with
 *      `ENABLE_TEST_OAUTH_STUB=true` connected as `reqora_app`.
 *   4. A loopback static SPA + HTTP/WebSocket reverse-proxy server serving
 *      `frontend/build` with `frontend/vercel.json`'s exact CSP & security headers.
 *
 * Usage:
 *   node scripts/e2e-harness.mjs
 */

import { spawn, spawnSync } from 'node:child_process';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import { extname, join, normalize, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const repoRoot = resolve(__filename, '..', '..');
const backendDir = join(repoRoot, 'backend');
const frontendDir = join(repoRoot, 'frontend');
const buildDir = join(frontendDir, 'build');
const binDir = join(backendDir, 'bin');

const isWindows = process.platform === 'win32';
const exeExt = isWindows ? '.exe' : '';

const WEB_PORT = Number.parseInt(process.env.E2E_WEB_PORT || '14173', 10);
const API_PORT = Number.parseInt(process.env.E2E_API_PORT || '18080', 10);
const TURNSTILE_PORT = Number.parseInt(process.env.E2E_TURNSTILE_PORT || '18081', 10);
const STUB_SECRET = process.env.E2E_STUB_SECRET || 'reqora-e2e-stub-secret-2026';
const OWNER_EMAIL = process.env.E2E_OWNER_EMAIL || 'owner@e2e.reqora.test';
const VALID_TURNSTILE_TOKEN = process.env.E2E_TURNSTILE_TOKEN || 'e2e-valid-turnstile-token';
/**
 * Reads the local `reqora_app` password from `backend/.env`'s `DATABASE_URL`
 * when available so local E2E runs reuse the developer's existing PostgreSQL
 * role password instead of overwriting it cluster-wide.
 *
 * @returns {string | null} Password string if `DATABASE_URL` uses `reqora_app`.
 */
function readLocalAppRolePassword() {
	const envFile = join(backendDir, '.env');
	if (!existsSync(envFile)) return null;
	for (const raw of readFileSync(envFile, 'utf8').split(/\r?\n/)) {
		const line = raw.trim();
		if (!line.startsWith('DATABASE_URL=')) continue;
		try {
			const parsed = new URL(line.slice('DATABASE_URL='.length).trim());
			if (parsed.username === 'reqora_app' && parsed.password) {
				return decodeURIComponent(parsed.password);
			}
		} catch {
			// Ignore malformed local entries.
		}
	}
	return null;
}

const APP_ROLE_PASSWORD =
	process.env.E2E_APP_ROLE_PASSWORD || readLocalAppRolePassword() || 'reqora_e2e_app_pass_2026';

/**
 * Finds a PostgreSQL client binary (psql, pg_dump, etc.) on PATH, via PG_BIN_DIR,
 * or under standard Windows PostgreSQL installation directories.
 *
 * @param {string} toolName Base tool name without `.exe`.
 * @returns {string} Resolved executable path.
 */
function resolvePostgresTool(toolName) {
	const binName = `${toolName}${exeExt}`;
	if (process.env.PG_BIN_DIR) {
		const explicit = join(process.env.PG_BIN_DIR, binName);
		if (existsSync(explicit)) return explicit;
	}

	const probe = spawnSync(binName, ['--version'], { stdio: 'ignore' });
	if (!probe.error && probe.status === 0) {
		return binName;
	}

	if (isWindows) {
		const pgBase = 'C:\\Program Files\\PostgreSQL';
		if (existsSync(pgBase)) {
			const versions = readdirSync(pgBase).sort().reverse();
			for (const ver of versions) {
				const candidate = join(pgBase, ver, 'bin', binName);
				if (existsSync(candidate)) return candidate;
			}
		}
	}

	throw new Error(
		`Unable to locate ${binName}. Add PostgreSQL bin directory to PATH or set PG_BIN_DIR.`
	);
}

/**
 * Resolves the migration-privileged PostgreSQL URL for the isolated E2E test DB.
 * Uses `E2E_DATABASE_URL` or `TEST_DATABASE_URL`, or derives `reqora_test` from
 * `backend/.env`'s `DATABASE_MIGRATION_URL` (never touching `reqora_dev`).
 *
 * @returns {string} PostgreSQL connection URL.
 */
function resolveMigrationURL() {
	const explicit = (process.env.E2E_DATABASE_URL || process.env.TEST_DATABASE_URL || '').trim();
	if (explicit) return explicit;

	const envFile = join(backendDir, '.env');
	if (existsSync(envFile)) {
		const lines = readFileSync(envFile, 'utf8').split(/\r?\n/);
		for (const raw of lines) {
			const line = raw.trim();
			if (line.startsWith('DATABASE_MIGRATION_URL=')) {
				const url = line.slice('DATABASE_MIGRATION_URL='.length).trim();
				if (url) {
					return url.replace(/\/reqora_dev(\?|$)/, '/reqora_test$1');
				}
			}
		}
	}

	throw new Error(
		'E2E_DATABASE_URL (or TEST_DATABASE_URL) must be set to an isolated PostgreSQL test database.'
	);
}

/**
 * Derives a least-privilege `reqora_app` runtime DSN from a migration DSN.
 *
 * @param {string} migrationUrl Admin/owner PostgreSQL URL.
 * @returns {string} Runtime `reqora_app` PostgreSQL URL.
 */
function deriveRuntimeAppURL(migrationUrl) {
	if (process.env.E2E_RUNTIME_DATABASE_URL) {
		return process.env.E2E_RUNTIME_DATABASE_URL.trim();
	}
	const parsed = new URL(migrationUrl);
	parsed.username = 'reqora_app';
	parsed.password = APP_ROLE_PASSWORD;
	return parsed.toString();
}

/**
 * Runs a command synchronously and throws a clear error on failure.
 *
 * @param {string} cmd Executable path.
 * @param {string[]} args Command arguments.
 * @param {import('node:child_process').SpawnSyncOptions} [opts] Extra options.
 */
function runSyncOrFail(cmd, args, opts = {}) {
	const res = spawnSync(cmd, args, {
		stdio: 'inherit',
		...opts
	});
	if (res.error) {
		throw new Error(`Failed to spawn ${cmd}: ${res.error.message}`);
	}
	if (res.status !== 0) {
		throw new Error(`Command failed (${res.status}): ${cmd} ${args.join(' ')}`);
	}
}

/**
 * Ensures the isolated test database exists, resets migrations cleanly, applies
 * `setup_roles.sql`, and configures `reqora_app` credentials for runtime testing.
 *
 * @param {string} migrationUrl Owner/migration PostgreSQL URL.
 */
function prepareDatabase(migrationUrl) {
	const psql = resolvePostgresTool('psql');
	const parsed = new URL(migrationUrl);
	const dbName = parsed.pathname.replace(/^\//, '');
	if (!dbName || dbName === 'postgres' || dbName === 'reqora_dev') {
		throw new Error(`Refusing to run destructive E2E DB reset on database "${dbName}".`);
	}

	const adminUrl = new URL(migrationUrl);
	adminUrl.pathname = '/postgres';
	const check = spawnSync(
		psql,
		[adminUrl.toString(), '-tAc', `SELECT 1 FROM pg_database WHERE datname='${dbName}'`],
		{ encoding: 'utf8' }
	);
	if (check.status === 0 && (check.stdout || '').trim() !== '1') {
		runSyncOrFail(psql, [adminUrl.toString(), '-c', `CREATE DATABASE "${dbName}";`]);
	}

	const migrateBin = join(binDir, `reqora-migrate${exeExt}`);
	const migrateEnv = {
		...process.env,
		APP_ENV: 'test',
		DATABASE_MIGRATION_URL: migrationUrl
	};
	runSyncOrFail(migrateBin, ['down', '-all'], { cwd: backendDir, env: migrateEnv });
	runSyncOrFail(migrateBin, ['up'], { cwd: backendDir, env: migrateEnv });

	const rolesScript = join(backendDir, 'scripts', 'setup_roles.sql');
	runSyncOrFail(psql, [migrationUrl, '-v', 'ON_ERROR_STOP=1', '-f', rolesScript]);
	if (!process.env.E2E_RUNTIME_DATABASE_URL) {
		runSyncOrFail(psql, [
			migrationUrl,
			'-v',
			'ON_ERROR_STOP=1',
			'-c',
			`ALTER ROLE reqora_app WITH PASSWORD '${APP_ROLE_PASSWORD}';`
		]);
	}
}

/**
 * Compiles the Go `cmd/migrate` and `cmd/api` binaries and builds `frontend/build`
 * when not already prepared.
 */
function ensureArtifactsBuilt() {
	if (process.env.E2E_SKIP_BUILD !== '1') {
		runSyncOrFail('go', ['-C', 'backend', 'build', '-o', `bin/reqora-migrate${exeExt}`, './cmd/migrate'], {
			cwd: repoRoot
		});
		runSyncOrFail('go', ['-C', 'backend', 'build', '-o', `bin/reqora-api${exeExt}`, './cmd/api'], {
			cwd: repoRoot
		});
	}

	if (!existsSync(join(buildDir, 'index.html')) || process.env.E2E_FORCE_BUILD === '1') {
		const pnpmCmd = isWindows ? 'pnpm.cmd' : 'pnpm';
		runSyncOrFail(pnpmCmd, ['--dir', 'frontend', 'build'], { cwd: repoRoot, shell: isWindows });
	}
}

/**
 * Starts the deterministic loopback mock Cloudflare Turnstile Siteverify server.
 *
 * @returns {Promise<http.Server>} Running mock HTTP server.
 */
function startTurnstileMock() {
	return new Promise((resolveServer, rejectServer) => {
		const srv = http.createServer((req, res) => {
			if (req.method !== 'POST' || req.url !== '/siteverify') {
				res.writeHead(404, { 'Content-Type': 'application/json' });
				res.end(JSON.stringify({ success: false }));
				return;
			}
			const chunks = [];
			req.on('data', (c) => chunks.push(c));
			req.on('end', () => {
				const form = new URLSearchParams(Buffer.concat(chunks).toString('utf8'));
				const token = (form.get('response') || '').trim();
				const ok = token === VALID_TURNSTILE_TOKEN;
				res.writeHead(200, { 'Content-Type': 'application/json' });
				res.end(
					JSON.stringify({
						success: ok,
						hostname: '127.0.0.1',
						'error-codes': ok ? [] : ['invalid-input-response']
					})
				);
			});
		});
		srv.on('error', rejectServer);
		srv.listen(TURNSTILE_PORT, '127.0.0.1', () => resolveServer(srv));
	});
}

/**
 * Reads security & CSP headers from `frontend/vercel.json`, removing HTTPS-only
 * directives (`upgrade-insecure-requests`, `Strict-Transport-Security`) for
 * loopback `http://127.0.0.1` execution while preserving strict `script-src`.
 *
 * @returns {Record<string, string>} Header map applied to static SPA responses.
 */
function loadSecurityHeaders() {
	const vercelCfg = JSON.parse(readFileSync(join(frontendDir, 'vercel.json'), 'utf8'));
	/** @type {Record<string, string>} */
	const headers = {};
	for (const rule of vercelCfg.headers || []) {
		for (const h of rule.headers || []) {
			if (h.key.toLowerCase() === 'strict-transport-security') continue;
			if (h.key.toLowerCase() === 'content-security-policy') {
				const parts = h.value
					.split(';')
					.map((p) => p.trim())
					.filter((p) => p && p.toLowerCase() !== 'upgrade-insecure-requests')
					.map((p) =>
						p.toLowerCase().startsWith('connect-src ') ? `${p} http://127.0.0.1:${WEB_PORT} ws://127.0.0.1:${WEB_PORT}` : p
					);
				headers[h.key] = parts.join('; ');
				continue;
			}
			headers[h.key] = h.value;
		}
	}
	return headers;
}

const MIME_TYPES = {
	'.html': 'text/html; charset=utf-8',
	'.js': 'application/javascript; charset=utf-8',
	'.mjs': 'application/javascript; charset=utf-8',
	'.css': 'text/css; charset=utf-8',
	'.json': 'application/json; charset=utf-8',
	'.svg': 'image/svg+xml',
	'.png': 'image/png',
	'.ico': 'image/x-icon',
	'.woff': 'font/woff',
	'.woff2': 'font/woff2',
	'.txt': 'text/plain; charset=utf-8'
};

/**
 * Starts the static SPA + `/api/*` HTTP & WebSocket reverse-proxy server
 * reproducing `frontend/vercel.json` routing and CSP headers locally.
 *
 * @returns {Promise<http.Server>} Running proxy/static server.
 */
function startWebProxyServer() {
	const securityHeaders = loadSecurityHeaders();

	return new Promise((resolveServer, rejectServer) => {
		const srv = http.createServer((req, res) => {
			const urlPath = (req.url || '/').split('?')[0];

			if (urlPath.startsWith('/api/')) {
				const proxyReq = http.request(
					{
						hostname: '127.0.0.1',
						port: API_PORT,
						path: req.url,
						method: req.method,
						headers: {
							...req.headers,
							host: `127.0.0.1:${WEB_PORT}`
						}
					},
					(proxyRes) => {
						res.writeHead(proxyRes.statusCode || 502, proxyRes.headers);
						proxyRes.pipe(res);
					}
				);
				proxyReq.on('error', () => {
					if (!res.headersSent) {
						res.writeHead(502, { 'Content-Type': 'application/json' });
					}
					res.end(JSON.stringify({ error: { code: 'bad_gateway', message: 'API unavailable' } }));
				});
				req.pipe(proxyReq);
				return;
			}

			// Serve built static asset if present, otherwise SPA fallback to index.html.
			const safeRel = normalize(decodeURIComponent(urlPath)).replace(/^(\.\.(\/|\\|$))+/, '');
			let filePath = join(buildDir, safeRel === '/' || safeRel === '\\' ? 'index.html' : safeRel);
			if (!filePath.startsWith(buildDir) || !existsSync(filePath) || statSync(filePath).isDirectory()) {
				filePath = join(buildDir, 'index.html');
			}

			const ext = extname(filePath).toLowerCase();
			const body = readFileSync(filePath);
			res.writeHead(200, {
				...securityHeaders,
				'Content-Type': MIME_TYPES[ext] || 'application/octet-stream',
				'Cache-Control': ext === '.html' ? 'no-cache' : 'public, max-age=3600'
			});
			res.end(body);
		});

		// Transparent TCP tunnel for same-origin WebSocket upgrades (/api/ws?ticket=...).
		srv.on('upgrade', (req, clientSocket, head) => {
			const upstream = net.connect(API_PORT, '127.0.0.1', () => {
				let rawReq = `${req.method} ${req.url} HTTP/${req.httpVersion}\r\n`;
				for (let i = 0; i < req.rawHeaders.length; i += 2) {
					rawReq += `${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}\r\n`;
				}
				rawReq += '\r\n';
				upstream.write(rawReq);
				if (head && head.length > 0) {
					upstream.write(head);
				}
				upstream.pipe(clientSocket);
				clientSocket.pipe(upstream);
			});
			upstream.on('error', () => clientSocket.destroy());
			clientSocket.on('error', () => upstream.destroy());
		});

		srv.on('error', rejectServer);
		srv.listen(WEB_PORT, '127.0.0.1', () => resolveServer(srv));
	});
}

/**
 * Polls `/api/healthz` until the Go API server is ready to accept traffic.
 *
 * @param {number} timeoutMs Maximum milliseconds to wait.
 */
async function waitForHealthz(timeoutMs = 20000) {
	const deadline = Date.now() + timeoutMs;
	while (Date.now() < deadline) {
		try {
			const res = await fetch(`http://127.0.0.1:${API_PORT}/api/healthz`);
			if (res.ok) return;
		} catch {
			// API still starting.
		}
		await new Promise((r) => setTimeout(r, 200));
	}
	throw new Error(`Timed out waiting for Go API /api/healthz on 127.0.0.1:${API_PORT}`);
}

async function main() {
	const migrationUrl = resolveMigrationURL();
	const runtimeUrl = deriveRuntimeAppURL(migrationUrl);

	ensureArtifactsBuilt();
	prepareDatabase(migrationUrl);

	const turnstileSrv = await startTurnstileMock();
	const apiBin = join(binDir, `reqora-api${exeExt}`);
	const origin = `http://127.0.0.1:${WEB_PORT}`;

	const apiProc = spawn(apiBin, [], {
		cwd: backendDir,
		stdio: 'inherit',
		env: {
			...process.env,
			APP_ENV: 'test',
			PORT: String(API_PORT),
			LOG_LEVEL: process.env.E2E_LOG_LEVEL || 'warn',
			DATABASE_URL: runtimeUrl,
			ALLOWED_ORIGINS: origin,
			TRUSTED_PROXY_HOPS: '0',
			APP_PUBLIC_URL: origin,
			GOOGLE_REDIRECT_URL: `${origin}/api/auth/google/callback`,
			OWNER_EMAIL,
			ENABLE_TEST_OAUTH_STUB: 'true',
			TEST_OAUTH_STUB_SECRET: STUB_SECRET,
			TURNSTILE_VERIFY_URL: `http://127.0.0.1:${TURNSTILE_PORT}/siteverify`,
			RATE_LIMIT_IP_PER_MIN: '1000',
			RATE_LIMIT_IP_BURST: '250',
			RATE_LIMIT_USER_PER_MIN: '1000',
			RATE_LIMIT_USER_BURST: '250',
			RATE_LIMIT_AUTH_IP_PER_MIN: '300',
			RATE_LIMIT_AUTH_IP_BURST: '100',
			RATE_LIMIT_INVITE_IP_PER_MIN: '300',
			RATE_LIMIT_INVITE_IP_BURST: '100',
			RATE_LIMIT_WS_TICKET_USER_PER_MIN: '300',
			RATE_LIMIT_WS_TICKET_USER_BURST: '100',
			SMTP_HOST: ''
		}
	});

	apiProc.on('exit', (code) => {
		if (code !== null && code !== 0) {
			console.error(`[e2e-harness] reqora-api exited unexpectedly with code ${code}`);
			process.exit(code);
		}
	});

	await waitForHealthz();
	const webSrv = await startWebProxyServer();

	console.log(`[e2e-harness] Ready on ${origin} (API :${API_PORT}, Turnstile mock :${TURNSTILE_PORT})`);

	let shuttingDown = false;
	const shutdown = () => {
		if (shuttingDown) return;
		shuttingDown = true;
		webSrv.close();
		turnstileSrv.close();
		if (!apiProc.killed) {
			apiProc.kill('SIGTERM');
		}
		setTimeout(() => process.exit(0), 250);
	};

	process.on('SIGINT', shutdown);
	process.on('SIGTERM', shutdown);
}

main().catch((err) => {
	console.error('[e2e-harness] Fatal:', err.message);
	process.exit(1);
});
