/**
 * Local development runner for Reqora (backend Go API + frontend SvelteKit SPA).
 *
 * Used only for local developer convenience (`pnpm dev` / `npm run dev`,
 * `pnpm dev:api`, `pnpm dev:web`). Production deployments on Render (`backend/`)
 * and Vercel (`frontend/`) do not execute this script.
 *
 * Features:
 * - Auto-loads `backend/.env` without mutating or overriding existing shell variables.
 * - Auto-locates `go` on PATH or standard Windows/Unix install directories.
 * - Compiles the Go API to a temporary binary and runs it directly so port 8080 is
 *   cleanly released on restart and Ctrl+C (avoiding Windows `go run` orphan processes).
 * - Watches `backend/` for `.go`, `go.mod`, `go.sum`, and `.env` changes with debounce
 *   and automatically rebuilds and restarts the API server.
 */

import { spawn, spawnSync } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const ROOT_DIR = path.resolve(__dirname, '..');
const BACKEND_DIR = path.join(ROOT_DIR, 'backend');
const FRONTEND_DIR = path.join(ROOT_DIR, 'frontend');
const BACKEND_ENV_PATH = path.join(BACKEND_DIR, '.env');
const IS_WINDOWS = process.platform === 'win32';
const BINARY_EXT = IS_WINDOWS ? '.exe' : '';
const LOCAL_DB_PROBE_TIMEOUT_MS = 1000;
const LOCAL_DB_POLL_INTERVAL_MS = 3000;
const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '::1']);

const ANSI = {
	reset: '\x1b[0m',
	cyan: '\x1b[36m',
	magenta: '\x1b[35m',
	yellow: '\x1b[33m',
	red: '\x1b[31m',
	dim: '\x1b[2m'
};

/**
 * Formats and writes a prefixed log line to stdout or stderr.
 *
 * @param {'dev' | 'api' | 'web'} tag
 * @param {string} message
 * @param {boolean} [isError=false]
 */
function logLine(tag, message, isError = false) {
	const color =
		tag === 'api' ? ANSI.cyan : tag === 'web' ? ANSI.magenta : isError ? ANSI.red : ANSI.yellow;
	const prefix = `${color}[${tag}]${ANSI.reset}`;
	const stream = isError ? process.stderr : process.stdout;
	stream.write(`${prefix} ${message}\n`);
}

/**
 * Pipes a child process stream line-by-line with a colored service prefix.
 *
 * @param {import('node:stream').Readable | null} stream
 * @param {'api' | 'web'} tag
 * @param {boolean} [isError=false]
 */
function pipePrefixed(stream, tag, isError = false) {
	if (!stream) return;
	let buffer = '';
	stream.setEncoding('utf8');
	stream.on('data', (chunk) => {
		buffer += chunk;
		const lines = buffer.split(/\r?\n/);
		buffer = lines.pop() ?? '';
		for (const line of lines) {
			if (line.length > 0) {
				logLine(tag, line, isError);
			}
		}
	});
	stream.on('end', () => {
		if (buffer.length > 0) {
			logLine(tag, buffer, isError);
			buffer = '';
		}
	});
}

/**
 * Parses a `.env` file into key/value pairs without mutating `process.env`.
 *
 * @param {string} envPath
 * @returns {Record<string, string>}
 */
function parseEnvFile(envPath) {
	if (!fs.existsSync(envPath)) {
		return {};
	}
	const parsed = {};
	const raw = fs.readFileSync(envPath, 'utf8');
	for (const rawLine of raw.split(/\r?\n/)) {
		const line = rawLine.trim();
		if (!line || line.startsWith('#')) continue;
		const eqIdx = line.indexOf('=');
		if (eqIdx <= 0) continue;

		const key = line.slice(0, eqIdx).trim();
		let value = line.slice(eqIdx + 1).trim();

		if (
			(value.startsWith('"') && value.endsWith('"') && value.length >= 2) ||
			(value.startsWith("'") && value.endsWith("'") && value.length >= 2)
		) {
			value = value.slice(1, -1);
		}
		parsed[key] = value;
	}
	return parsed;
}

/**
 * Extracts non-secret host and port information from `DATABASE_URL` strictly
 * when it targets a local loopback PostgreSQL instance (`localhost`,
 * `127.0.0.1`, or `::1`). Remote databases (such as Neon) return `null` so
 * local preflight checks never interfere with cloud connections.
 *
 * @param {string | undefined} databaseUrl
 * @returns {{ host: string, port: number, displayHostPort: string } | null}
 */
export function parseLoopbackDatabaseTarget(databaseUrl) {
	const raw = (databaseUrl ?? '').trim();
	if (!raw) return null;

	let parsed;
	try {
		parsed = new URL(raw);
	} catch {
		return null;
	}

	const protocol = parsed.protocol.toLowerCase();
	if (protocol !== 'postgres:' && protocol !== 'postgresql:') {
		return null;
	}

	const host = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '');
	if (!LOOPBACK_HOSTS.has(host)) {
		return null;
	}

	const port = parsed.port ? Number.parseInt(parsed.port, 10) : 5432;
	if (!Number.isInteger(port) || port < 1 || port > 65535) {
		return null;
	}

	const displayHostPort = host.includes(':') ? `[${host}]:${port}` : `${host}:${port}`;
	return { host, port, displayHostPort };
}

/**
 * Probes whether a TCP listener is accepting connections on `host:port` within
 * `timeoutMs` without sending application data or logging credentials.
 *
 * @param {string} host
 * @param {number} port
 * @param {number} [timeoutMs=LOCAL_DB_PROBE_TIMEOUT_MS]
 * @returns {Promise<boolean>}
 */
export function probeTcpPort(host, port, timeoutMs = LOCAL_DB_PROBE_TIMEOUT_MS) {
	return new Promise((resolve) => {
		let settled = false;
		const socket = net.createConnection({ host, port });

		const finish = (reachable) => {
			if (settled) return;
			settled = true;
			clearTimeout(timer);
			socket.removeAllListeners();
			socket.destroy();
			resolve(reachable);
		};

		const timer = setTimeout(() => finish(false), timeoutMs);
		socket.once('connect', () => finish(true));
		socket.once('error', () => finish(false));
	});
}

/**
 * Resolves the Go binary path, checking PATH first and common install locations second.
 *
 * @returns {{ bin: string, binDir: string | null } | null}
 */
function resolveGoBinary() {
	const direct = spawnSync('go', ['version'], { stdio: 'ignore', shell: false });
	if (direct.status === 0) {
		return { bin: 'go', binDir: null };
	}

	const candidates = IS_WINDOWS
		? [
				process.env.GOROOT ? path.join(process.env.GOROOT, 'bin', 'go.exe') : null,
				'C:\\Program Files\\Go\\bin\\go.exe',
				'C:\\Go\\bin\\go.exe',
				path.join(os.homedir(), 'go', 'bin', 'go.exe')
			]
		: [
				process.env.GOROOT ? path.join(process.env.GOROOT, 'bin', 'go') : null,
				'/usr/local/go/bin/go',
				'/opt/homebrew/bin/go',
				'/usr/bin/go'
			];

	for (const candidate of candidates) {
		if (candidate && fs.existsSync(candidate)) {
			return { bin: candidate, binDir: path.dirname(candidate) };
		}
	}
	return null;
}

/**
 * Resolves the package manager command for the frontend workspace (`pnpm` preferred, `npm` fallback).
 *
 * @returns {{ cmd: string, args: string[] }}
 */
function resolveFrontendCommand() {
	const checkPnpm = spawnSync(IS_WINDOWS ? 'pnpm.cmd' : 'pnpm', ['--version'], {
		stdio: 'ignore',
		shell: IS_WINDOWS
	});
	if (checkPnpm.status === 0) {
		return {
			cmd: IS_WINDOWS ? 'pnpm.cmd' : 'pnpm',
			args: ['--dir', FRONTEND_DIR, 'dev']
		};
	}
	return {
		cmd: IS_WINDOWS ? 'npm.cmd' : 'npm',
		args: ['--prefix', FRONTEND_DIR, 'run', 'dev']
	};
}

/**
 * Terminates a child process and its descendant tree reliably across Windows and Unix.
 *
 * @param {import('node:child_process').ChildProcess | null} child
 * @returns {Promise<void>}
 */
function stopChildTree(child) {
	return new Promise((resolve) => {
		if (!child || child.exitCode !== null || child.signalCode !== null) {
			resolve();
			return;
		}

		let settled = false;
		const finish = () => {
			if (!settled) {
				settled = true;
				resolve();
			}
		};

		child.once('exit', finish);
		child.once('error', finish);

		if (IS_WINDOWS && child.pid) {
			const killer = spawn('taskkill', ['/PID', String(child.pid), '/T', '/F'], {
				stdio: 'ignore',
				windowsHide: true
			});
			killer.once('exit', () => setTimeout(finish, 150));
			killer.once('error', () => {
				try {
					child.kill('SIGKILL');
				} catch {
					// Ignore already-exited child.
				}
				setTimeout(finish, 150);
			});
		} else {
			try {
				child.kill('SIGTERM');
			} catch {
				finish();
				return;
			}
			setTimeout(() => {
				if (!settled) {
					try {
						child.kill('SIGKILL');
					} catch {
						// Ignore already-exited child.
					}
					setTimeout(finish, 150);
				}
			}, 3000);
		}
	});
}

/**
 * Removes a temporary compiled Go binary if it exists.
 *
 * @param {string | null} filePath
 */
function safeUnlink(filePath) {
	if (!filePath) return;
	try {
		if (fs.existsSync(filePath)) {
			fs.unlinkSync(filePath);
		}
	} catch {
		// Ignore temporary file lock race during shutdown.
	}
}

/**
 * Manages building, running, and auto-restarting the Go API backend on file changes.
 */
class GoApiRunner {
	/**
	 * @param {{ bin: string, binDir: string | null }} goInfo
	 */
	constructor(goInfo) {
		this.goInfo = goInfo;
		this.tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'reqora-api-dev-'));
		this.buildSeq = 0;
		this.isBuilding = false;
		this.pendingRebuild = false;
		this.shuttingDown = false;
		/** @type {import('node:child_process').ChildProcess | null} */
		this.buildProc = null;
		/** @type {import('node:child_process').ChildProcess | null} */
		this.apiProc = null;
		/** @type {string | null} */
		this.activeBinary = null;
		/** @type {string | null} */
		this.waitingBinary = null;
		/** @type {NodeJS.Timeout | null} */
		this.dbWaitTimer = null;
		/** @type {fs.FSWatcher | null} */
		this.watcher = null;
		/** @type {NodeJS.Timeout | null} */
		this.debounceTimer = null;
		/** @type {Map<string, number>} */
		this.fileMtimes = new Map();
	}

	/**
	 * Cancels any pending local-PostgreSQL auto-retry timer and deletes its staged
	 * binary if it has not been launched.
	 */
	clearDbWait() {
		if (this.dbWaitTimer) {
			clearTimeout(this.dbWaitTimer);
			this.dbWaitTimer = null;
		}
		if (this.waitingBinary && this.waitingBinary !== this.activeBinary) {
			safeUnlink(this.waitingBinary);
		}
		this.waitingBinary = null;
	}

	/**
	 * Spawns a compiled Go API binary and wires stdout/stderr logging and exit handling.
	 *
	 * @param {string} binaryPath
	 * @param {NodeJS.ProcessEnv} env
	 */
	launchApiBinary(binaryPath, env) {
		if (this.shuttingDown) {
			safeUnlink(binaryPath);
			return;
		}

		const apiProc = spawn(binaryPath, [], {
			cwd: BACKEND_DIR,
			env,
			stdio: ['ignore', 'pipe', 'pipe'],
			windowsHide: true
		});
		this.apiProc = apiProc;
		this.activeBinary = binaryPath;

		pipePrefixed(apiProc.stdout, 'api', false);
		pipePrefixed(apiProc.stderr, 'api', true);

		apiProc.once('exit', (code, signal) => {
			if (this.apiProc === apiProc && !this.shuttingDown) {
				this.apiProc = null;
				logLine(
					'api',
					`Server exited unexpectedly (code=${code ?? 'null'}, signal=${signal ?? 'none'}). Save a file in backend/ to restart.`,
					true
				);
			}
		});
	}

	/**
	 * Polls a local loopback PostgreSQL port every 3 seconds and automatically
	 * launches `binaryPath` as soon as the port begins accepting connections.
	 *
	 * @param {string} binaryPath
	 * @param {NodeJS.ProcessEnv} env
	 * @param {{ host: string, port: number, displayHostPort: string }} localDb
	 */
	scheduleDbWait(binaryPath, env, localDb) {
		if (this.shuttingDown || this.waitingBinary !== binaryPath) return;

		this.dbWaitTimer = setTimeout(async () => {
			this.dbWaitTimer = null;
			if (this.shuttingDown || this.waitingBinary !== binaryPath) return;

			const reachable = await probeTcpPort(localDb.host, localDb.port);
			if (this.shuttingDown || this.waitingBinary !== binaryPath) return;

			if (!reachable) {
				this.scheduleDbWait(binaryPath, env, localDb);
				return;
			}

			this.waitingBinary = null;
			logLine('dev', `Local PostgreSQL at ${localDb.displayHostPort} is now reachable. Starting Go API...`);
			this.launchApiBinary(binaryPath, env);
		}, LOCAL_DB_POLL_INTERVAL_MS);
	}

	/**
	 * Builds the environment map for Go build and API runtime processes.
	 *
	 * @returns {NodeJS.ProcessEnv}
	 */
	buildEnv() {
		const envFromFile = parseEnvFile(BACKEND_ENV_PATH);
		const merged = { ...envFromFile, ...process.env };
		if (this.goInfo.binDir) {
			const pathKey = Object.keys(merged).find((k) => k.toLowerCase() === 'path') ?? 'PATH';
			const currentPath = merged[pathKey] ?? '';
			if (!currentPath.toLowerCase().includes(this.goInfo.binDir.toLowerCase())) {
				merged[pathKey] = `${this.goInfo.binDir}${path.delimiter}${currentPath}`;
			}
		}
		return merged;
	}

	/**
	 * Starts initial build/run and begins watching `backend/` for relevant edits.
	 */
	async start() {
		if (!fs.existsSync(BACKEND_ENV_PATH)) {
			logLine(
				'dev',
				'Warning: backend/.env not found. Copy backend/.env.example to backend/.env if required env vars are not set in your shell.',
				true
			);
		}
		await this.rebuildAndRestart('initial startup');
		this.seedFileMtimes(BACKEND_DIR);
		this.startWatcher();
	}

	/**
	 * Checks whether a relative path under `backend/` should trigger an API restart.
	 *
	 * @param {string} normalized
	 * @returns {boolean}
	 */
	isRelevantFile(normalized) {
		if (
			normalized.startsWith('.git/') ||
			normalized.includes('/.git/') ||
			normalized.endsWith('_test.go')
		) {
			return false;
		}
		return (
			normalized === '.env' ||
			normalized.endsWith('.go') ||
			normalized === 'go.mod' ||
			normalized === 'go.sum'
		);
	}

	/**
	 * Records initial modification times so OneDrive/antivirus metadata events do not trigger false restarts.
	 *
	 * @param {string} dir
	 */
	seedFileMtimes(dir) {
		let entries;
		try {
			entries = fs.readdirSync(dir, { withFileTypes: true });
		} catch {
			return;
		}
		for (const entry of entries) {
			if (entry.name === '.git') continue;
			const fullPath = path.join(dir, entry.name);
			if (entry.isDirectory()) {
				this.seedFileMtimes(fullPath);
			} else {
				const rel = path.relative(BACKEND_DIR, fullPath).replace(/\\/g, '/');
				if (!this.isRelevantFile(rel)) continue;
				try {
					this.fileMtimes.set(rel, fs.statSync(fullPath).mtimeMs);
				} catch {
					// Ignore transient stat failure.
				}
			}
		}
	}

	/**
	 * Watches `backend/` recursively for `.go`, `go.mod`, `go.sum`, and `.env` changes.
	 */
	startWatcher() {
		try {
			this.watcher = fs.watch(BACKEND_DIR, { recursive: true }, (_eventType, filename) => {
				if (this.shuttingDown || !filename) return;
				const normalized = filename.replace(/\\/g, '/');
				if (!this.isRelevantFile(normalized)) return;

				const fullPath = path.join(BACKEND_DIR, normalized);
				try {
					const stat = fs.statSync(fullPath);
					const prevMtime = this.fileMtimes.get(normalized);
					if (prevMtime !== undefined && prevMtime === stat.mtimeMs) {
						return;
					}
					this.fileMtimes.set(normalized, stat.mtimeMs);
				} catch {
					// File deleted or temporarily unavailable — allow rebuild to reflect deletion.
					this.fileMtimes.delete(normalized);
				}

				if (this.debounceTimer) clearTimeout(this.debounceTimer);
				this.debounceTimer = setTimeout(() => {
					this.debounceTimer = null;
					void this.rebuildAndRestart(`change in backend/${normalized}`);
				}, 250);
			});
			logLine('dev', 'Watching backend/ for Go & .env changes (auto-restart enabled)');
		} catch (err) {
			logLine(
				'dev',
				`File watcher unavailable (${err instanceof Error ? err.message : String(err)}); API will still run without auto-restart.`,
				true
			);
		}
	}

	/**
	 * Compiles `./cmd/api` to a fresh temporary binary and swaps the live API process.
	 *
	 * @param {string} reason
	 */
	async rebuildAndRestart(reason) {
		if (this.shuttingDown) return;
		if (this.isBuilding) {
			this.pendingRebuild = true;
			return;
		}
		this.isBuilding = true;
		this.pendingRebuild = false;
		this.clearDbWait();

		const seq = ++this.buildSeq;
		const nextBinary = path.join(this.tempDir, `api-${seq}${BINARY_EXT}`);
		const env = this.buildEnv();

		logLine('dev', `Building Go API (${reason})...`);

		const buildSucceeded = await new Promise((resolve) => {
			const proc = spawn(this.goInfo.bin, ['build', '-o', nextBinary, './cmd/api'], {
				cwd: BACKEND_DIR,
				env,
				stdio: ['ignore', 'pipe', 'pipe'],
				windowsHide: true
			});
			this.buildProc = proc;
			pipePrefixed(proc.stdout, 'api', false);
			pipePrefixed(proc.stderr, 'api', true);
			proc.once('exit', (code) => {
				this.buildProc = null;
				resolve(code === 0);
			});
			proc.once('error', (err) => {
				this.buildProc = null;
				logLine('api', `Failed to run go build: ${err.message}`, true);
				resolve(false);
			});
		});

		if (this.shuttingDown) {
			safeUnlink(nextBinary);
			this.isBuilding = false;
			return;
		}

		if (!buildSucceeded) {
			safeUnlink(nextBinary);
			logLine('api', 'Build failed — fix the error and save to retry automatically.', true);
			this.isBuilding = false;
			if (this.pendingRebuild) {
				this.pendingRebuild = false;
				void this.rebuildAndRestart('queued file change');
			}
			return;
		}

		const prevProc = this.apiProc;
		const prevBinary = this.activeBinary;
		this.apiProc = null;
		this.activeBinary = null;

		if (prevProc) {
			logLine('dev', 'Restarting Go API server...');
			await stopChildTree(prevProc);
		}
		safeUnlink(prevBinary);

		if (this.shuttingDown) {
			safeUnlink(nextBinary);
			this.isBuilding = false;
			return;
		}

		const localDb = parseLoopbackDatabaseTarget(env.DATABASE_URL);
		if (localDb) {
			const reachable = await probeTcpPort(localDb.host, localDb.port);
			if (this.shuttingDown) {
				safeUnlink(nextBinary);
				this.isBuilding = false;
				return;
			}
			if (!reachable) {
				this.waitingBinary = nextBinary;
				const serviceHint = IS_WINDOWS
					? 'Start your local PostgreSQL service (e.g. elevated PowerShell: Start-Service postgresql-x64-18, or Services.msc)'
					: 'Start your local PostgreSQL service (or Docker container)';
				logLine(
					'dev',
					`Local PostgreSQL at ${localDb.displayHostPort} is not accepting connections. ${serviceHint} — auto-retrying every ${LOCAL_DB_POLL_INTERVAL_MS / 1000}s...`,
					true
				);
				this.isBuilding = false;
				if (this.pendingRebuild) {
					this.pendingRebuild = false;
					void this.rebuildAndRestart('queued file change');
					return;
				}
				this.scheduleDbWait(nextBinary, env, localDb);
				return;
			}
		}

		this.launchApiBinary(nextBinary, env);

		this.isBuilding = false;

		if (this.pendingRebuild) {
			this.pendingRebuild = false;
			void this.rebuildAndRestart('queued file change');
		}
	}

	/**
	 * Stops watcher, build process, and running API binary, then cleans up temp files.
	 */
	async stop() {
		this.shuttingDown = true;
		if (this.debounceTimer) {
			clearTimeout(this.debounceTimer);
			this.debounceTimer = null;
		}
		this.clearDbWait();
		if (this.watcher) {
			this.watcher.close();
			this.watcher = null;
		}
		await Promise.all([stopChildTree(this.buildProc), stopChildTree(this.apiProc)]);
		this.buildProc = null;
		this.apiProc = null;
		safeUnlink(this.activeBinary);
		this.activeBinary = null;
		try {
			fs.rmSync(this.tempDir, { recursive: true, force: true });
		} catch {
			// Ignore temp cleanup race on Windows.
		}
	}
}

/**
 * Entry point: parses requested mode (`all`, `api`, `web`) and coordinates graceful shutdown.
 */
async function main() {
	const mode = process.argv[2] ?? 'all';
	if (!['all', 'api', 'web'].includes(mode)) {
		logLine('dev', `Unknown mode "${mode}". Expected one of: all, api, web.`, true);
		process.exit(1);
	}

	const runApi = mode === 'all' || mode === 'api';
	const runWeb = mode === 'all' || mode === 'web';

	/** @type {GoApiRunner | null} */
	let apiRunner = null;
	/** @type {import('node:child_process').ChildProcess | null} */
	let webProc = null;
	let shuttingDown = false;

	const shutdown = async (signal) => {
		if (shuttingDown) return;
		shuttingDown = true;
		logLine('dev', `Shutting down (${signal})...`);
		await Promise.all([apiRunner ? apiRunner.stop() : Promise.resolve(), stopChildTree(webProc)]);
		process.exit(0);
	};

	process.on('SIGINT', () => void shutdown('SIGINT'));
	process.on('SIGTERM', () => void shutdown('SIGTERM'));

	if (runApi) {
		const goInfo = resolveGoBinary();
		if (!goInfo) {
			logLine(
				'dev',
				'Go binary not found on PATH or standard install locations. Install Go or add it to PATH.',
				true
			);
			process.exit(1);
		}
		apiRunner = new GoApiRunner(goInfo);
		await apiRunner.start();
	}

	if (runWeb) {
		const { cmd, args } = resolveFrontendCommand();
		logLine('dev', `Starting frontend dev server (${cmd} ${args.join(' ')})...`);
		webProc = spawn(cmd, args, {
			cwd: ROOT_DIR,
			env: process.env,
			stdio: ['ignore', 'pipe', 'pipe'],
			shell: IS_WINDOWS,
			windowsHide: true
		});
		pipePrefixed(webProc.stdout, 'web', false);
		pipePrefixed(webProc.stderr, 'web', true);
		webProc.once('exit', (code) => {
			if (!shuttingDown && mode === 'web') {
				process.exit(code ?? 0);
			} else if (!shuttingDown && code && code !== 0) {
				logLine('web', `Frontend dev server exited with code ${code}.`, true);
			}
		});
	}
}

const isMain = process.argv[1] && path.resolve(process.argv[1]) === __filename;
if (isMain) {
	void main();
}
