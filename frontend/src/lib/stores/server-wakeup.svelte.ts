/**
 * Singleton reactive Svelte 5 backend wake-up and readiness controller for Reqora.
 *
 * Automatically detects sleeping or temporarily unavailable Render free-tier
 * instances, deduplicates concurrent wake-up requests into a single sequential
 * `/api/healthz` polling loop (`2s -> 3s -> 4s` with `8s` per-probe timeouts),
 * surfaces calm, jargon-free progressive copy, and bounds total wait time at `90s`
 * before offering a clean manual retry state.
 *
 * When the backend is already awake (confirmed by any recent healthy response),
 * `ensureBackendReady()` resolves immediately with zero added latency or probes.
 */
import { ApiError, apiFetch } from '$lib/api/client';

/** Per-probe AbortController timeout in milliseconds for `GET /api/healthz`. */
export const WAKEUP_PROBE_TIMEOUT_MS = 8000;
/** Controlled sequential delay ladder (ms) between consecutive failed probes. */
export const WAKEUP_POLL_SCHEDULE_MS = [2000, 3000, 4000] as const;
/** Overall maximum wait budget (ms) before showing the recovery error state. */
export const WAKEUP_MAX_WAIT_MS = 90000;
/** Delay (ms) before a slow initial probe surfaces visible waking copy. */
export const WAKEUP_SLOW_THRESHOLD_MS = 1500;
/** Elapsed duration (ms) after which waking copy shifts to extended reassurance. */
export const WAKEUP_EXTENDED_COPY_MS = 10000;
/** Freshness window (ms) during which a recently healthy backend skips re-probing. */
export const WAKEUP_READY_FRESHNESS_MS = 30000;

/** Initial calm, jargon-free status copy displayed while waiting for readiness. */
export const WAKEUP_INITIAL_MESSAGE = 'Preparing your workspace…';
/** Extended reassurance copy displayed when backend startup takes longer than 10s. */
export const WAKEUP_EXTENDED_MESSAGE = 'Still getting things ready, almost there…';
/** Calm non-technical error copy displayed when the 90s readiness budget expires. */
export const WAKEUP_TIMEOUT_ERROR_MESSAGE =
	"We couldn't connect right now. Please try again in a moment.";

/** Lifecycle phases for the automatic backend wake-up controller. */
export type ServerWakeupPhase = 'idle' | 'ready' | 'waking' | 'error';

/** Terminal resolution returned by {@link ServerWakeupStore.ensureBackendReady}. */
export type ServerWakeupResult = 'ready' | 'error';

/** Sanitized JSON payload returned by `GET /api/healthz`. */
interface HealthzResponse {
	status?: string;
	database?: string;
}

/** Optional overrides accepted by `ensureBackendReady` and `retry`. */
export interface EnsureBackendReadyOptions {
	/** Force a live `/api/healthz` check even if recently marked ready. */
	force?: boolean;
	/** Immediately enter the `'waking'` UI phase (used after a wakeable API error). */
	startInWaking?: boolean;
	/** Custom fetch implementation for deterministic unit tests. */
	fetchImpl?: typeof fetch;
}

/** Optional timing and dependency overrides injected exclusively in unit tests. */
export interface ServerWakeupTestConfig {
	fetchImpl?: typeof fetch;
	nowFn?: () => number;
	scheduleMs?: readonly number[];
	perProbeTimeoutMs?: number;
	maxWaitMs?: number;
	slowThresholdMs?: number;
	extendedCopyMs?: number;
	readyFreshnessMs?: number;
}

/**
 * Waits for `ms` milliseconds unless `signal` aborts first.
 *
 * @param ms - Wait duration in milliseconds.
 * @param signal - AbortSignal cancelling the timer cleanly.
 */
function abortableDelay(ms: number, signal: AbortSignal): Promise<void> {
	if (ms <= 0 || signal.aborted) {
		return Promise.resolve();
	}
	return new Promise<void>((resolve) => {
		const onAbort = () => {
			clearTimeout(timer);
			resolve();
		};
		const timer = setTimeout(() => {
			signal.removeEventListener('abort', onAbort);
			resolve();
		}, ms);
		signal.addEventListener('abort', onAbort, { once: true });
	});
}

/**
 * Waits while the browser is offline until either the `online` event fires,
 * `maxWaitMs` elapses, or `signal` aborts.
 *
 * @param maxWaitMs - Remaining wait budget in milliseconds.
 * @param signal - AbortSignal cancelling the listener cleanly.
 */
function waitForOnlineOrBudget(maxWaitMs: number, signal: AbortSignal): Promise<void> {
	if (maxWaitMs <= 0 || signal.aborted || typeof window === 'undefined') {
		return Promise.resolve();
	}
	return new Promise<void>((resolve) => {
		const cleanup = () => {
			clearTimeout(timer);
			window.removeEventListener('online', onOnline);
			signal.removeEventListener('abort', onAbort);
		};
		const onOnline = () => {
			cleanup();
			resolve();
		};
		const onAbort = () => {
			cleanup();
			resolve();
		};
		const timer = setTimeout(() => {
			cleanup();
			resolve();
		}, maxWaitMs);

		window.addEventListener('online', onOnline, { once: true });
		signal.addEventListener('abort', onAbort, { once: true });
	});
}

/** Internal reactive singleton coordinating automatic Render wake-up across routes. */
class ServerWakeupStore {
	/** Current readiness lifecycle phase driving PageLoader and ServerWakeupScreen. */
	phase = $state<ServerWakeupPhase>('idle');
	/** Elapsed milliseconds in the active or most recent wake-up cycle. */
	elapsedMs = $state(0);
	/** Number of `/api/healthz` probes attempted in the current wake-up cycle. */
	attemptCount = $state(0);
	/** Safe non-technical recovery message populated only when `phase === 'error'`. */
	errorMessage = $state<string | null>(null);

	private lastReadyAt: number | null = null;
	private inflightWakeup: Promise<ServerWakeupResult> | null = null;
	private cycleController: AbortController | null = null;
	private slowTimer: ReturnType<typeof setTimeout> | null = null;
	private extendedCopyTimer: ReturnType<typeof setTimeout> | null = null;
	private seq = 0;

	private testConfig: ServerWakeupTestConfig = {};

	/** Calm, jargon-free progressive reassurance copy derived from elapsed wait time. */
	readonly statusMessage = $derived(
		this.elapsedMs >= this.getExtendedCopyMs()
			? WAKEUP_EXTENDED_MESSAGE
			: WAKEUP_INITIAL_MESSAGE
	);

	/**
	 * Marks the backend as confirmed awake and operational right now (called by
	 * normal API hydration flows on responsive 200/401/404 responses so awake
	 * sessions skip unnecessary `/api/healthz` probes).
	 */
	markReady(): void {
		this.lastReadyAt = this.now();
		if (!this.inflightWakeup) {
			this.phase = 'ready';
			this.errorMessage = null;
		}
	}

	/**
	 * Reports whether the backend was confirmed healthy within the freshness
	 * window (default `30s`) and no error state is active.
	 *
	 * @returns True when entry routes can proceed on the zero-delay fast path.
	 */
	isRecentlyReady(): boolean {
		if (this.lastReadyAt === null || this.phase === 'error') {
			return false;
		}
		return this.now() - this.lastReadyAt <= this.getReadyFreshnessMs();
	}

	/**
	 * Ensures the backend and database are operational via `GET /api/healthz`.
	 *
	 * - Resolves `'ready'` immediately when recently confirmed awake (unless `force: true`).
	 * - Deduplicates concurrent callers into a single sequential polling loop.
	 * - Bounds total wait time to `90s` before resolving `'error'` with recovery UI state.
	 *
	 * @param options - Optional force, startInWaking, and fetch overrides.
	 * @returns `'ready'` once operational or `'error'` if the wait budget expires.
	 */
	async ensureBackendReady(options?: EnsureBackendReadyOptions): Promise<ServerWakeupResult> {
		const force = options?.force ?? false;

		if (!force && this.isRecentlyReady()) {
			this.phase = 'ready';
			this.errorMessage = null;
			return 'ready';
		}

		if (this.inflightWakeup) {
			if (options?.startInWaking && this.phase !== 'waking') {
				this.phase = 'waking';
			}
			return this.inflightWakeup;
		}

		const runId = ++this.seq;
		const controller = new AbortController();
		this.cycleController = controller;
		this.elapsedMs = 0;
		this.attemptCount = 0;
		this.errorMessage = null;

		if (options?.startInWaking) {
			this.phase = 'waking';
		} else {
			this.armSlowTimer(runId);
		}
		this.armExtendedCopyTimer(runId);

		const run = this.runWakeupCycle(runId, controller, options?.fetchImpl);
		this.inflightWakeup = run;
		return run;
	}

	/**
	 * Starts a fresh automatic wake-up cycle after a timeout error (wired to the
	 * recovery screen's `"Try Again"` button).
	 *
	 * @param options - Optional fetch override for tests.
	 * @returns Resulting {@link ServerWakeupResult}.
	 */
	retry(options?: Pick<EnsureBackendReadyOptions, 'fetchImpl'>): Promise<ServerWakeupResult> {
		this.cancel();
		return this.ensureBackendReady({
			force: true,
			startInWaking: true,
			fetchImpl: options?.fetchImpl
		});
	}

	/** Cancels any active wake-up probe loop and clears internal timers cleanly. */
	cancel(): void {
		this.seq++;
		this.clearTimers();
		if (this.cycleController) {
			this.cycleController.abort();
			this.cycleController = null;
		}
		this.inflightWakeup = null;
	}

	/**
	 * Resets all reactive state, timers, and freshness markers for isolated Vitest
	 * runs, optionally injecting deterministic clock/schedule/fetch overrides.
	 *
	 * @param config - Optional test configuration overrides.
	 */
	resetForTests(config?: ServerWakeupTestConfig): void {
		this.cancel();
		this.phase = 'idle';
		this.elapsedMs = 0;
		this.attemptCount = 0;
		this.errorMessage = null;
		this.lastReadyAt = null;
		this.testConfig = config ?? {};
	}

	/** Executes the controlled sequential `/api/healthz` polling loop. */
	private async runWakeupCycle(
		runId: number,
		controller: AbortController,
		fetchOverride?: typeof fetch
	): Promise<ServerWakeupResult> {
		const startedAt = this.now();
		const maxWaitMs = this.getMaxWaitMs();
		const perProbeTimeoutMs = this.getPerProbeTimeoutMs();
		const scheduleMs = this.getScheduleMs();
		const fetchImpl = fetchOverride ?? this.testConfig.fetchImpl;

		try {
			while (runId === this.seq && !controller.signal.aborted) {
				const elapsedBefore = Math.max(0, this.now() - startedAt);
				const remainingBefore = maxWaitMs - elapsedBefore;
				if (remainingBefore <= 0) {
					return this.finishError(runId, elapsedBefore);
				}

				if (typeof navigator !== 'undefined' && navigator.onLine === false) {
					this.clearSlowTimer();
					this.phase = 'waking';
					await waitForOnlineOrBudget(remainingBefore, controller.signal);
					if (runId !== this.seq || controller.signal.aborted) {
						return 'error';
					}
					const elapsedAfterOffline = Math.max(0, this.now() - startedAt);
					if (maxWaitMs - elapsedAfterOffline <= 0) {
						return this.finishError(runId, elapsedAfterOffline);
					}
				}

				const probeBudget = Math.max(1, maxWaitMs - Math.max(0, this.now() - startedAt));
				const probeTimeout = Math.min(perProbeTimeoutMs, probeBudget);
				this.attemptCount += 1;

				let probeErr: unknown = null;
				try {
					const payload = await apiFetch<HealthzResponse>('/api/healthz', {
						method: 'GET',
						cache: 'no-store',
						timeoutMs: probeTimeout,
						signal: controller.signal,
						fetchImpl
					});
					if (runId !== this.seq || controller.signal.aborted) {
						return 'error';
					}
					if (payload && payload.status === 'ok') {
						this.clearTimers();
						this.lastReadyAt = this.now();
						this.elapsedMs = Math.max(0, this.now() - startedAt);
						this.phase = 'ready';
						this.errorMessage = null;
						return 'ready';
					}
					probeErr = new ApiError(503, 'service_unavailable', 'Backend is still starting.');
				} catch (err) {
					if (runId !== this.seq || controller.signal.aborted) {
						return 'error';
					}
					probeErr = err;
				}

				// Probe failed or returned degraded status; surface waking screen immediately.
				this.clearSlowTimer();
				this.phase = 'waking';
				const elapsedAfterProbe = Math.max(0, this.now() - startedAt);
				this.elapsedMs = elapsedAfterProbe;

				const remainingAfterProbe = maxWaitMs - elapsedAfterProbe;
				if (remainingAfterProbe <= 0) {
					return this.finishError(runId, elapsedAfterProbe);
				}

				const baseDelay =
					scheduleMs[Math.min(this.attemptCount - 1, scheduleMs.length - 1)] ?? 4000;
				let nextDelay = baseDelay;
				if (
					probeErr instanceof ApiError &&
					probeErr.status === 429 &&
					typeof probeErr.retryAfterSeconds === 'number' &&
					probeErr.retryAfterSeconds > 0
				) {
					nextDelay = Math.max(baseDelay, probeErr.retryAfterSeconds * 1000);
				}

				if (nextDelay >= remainingAfterProbe) {
					await abortableDelay(remainingAfterProbe, controller.signal);
					if (runId !== this.seq || controller.signal.aborted) {
						return 'error';
					}
					return this.finishError(runId, Math.max(0, this.now() - startedAt));
				}

				await abortableDelay(nextDelay, controller.signal);
			}

			return 'error';
		} finally {
			if (runId === this.seq) {
				this.clearTimers();
				this.cycleController = null;
				this.inflightWakeup = null;
			}
		}
	}

	/** Transitions cleanly into the bounded timeout error state for the active run. */
	private finishError(runId: number, elapsed: number): ServerWakeupResult {
		if (runId === this.seq) {
			this.clearTimers();
			this.elapsedMs = elapsed;
			this.phase = 'error';
			this.errorMessage = WAKEUP_TIMEOUT_ERROR_MESSAGE;
		}
		return 'error';
	}

	/** Escalates to `'waking'` if the initial probe exceeds the slow threshold. */
	private armSlowTimer(runId: number): void {
		this.clearSlowTimer();
		const delay = this.getSlowThresholdMs();
		this.slowTimer = setTimeout(() => {
			this.slowTimer = null;
			if (runId === this.seq && this.inflightWakeup && this.phase !== 'ready') {
				this.phase = 'waking';
			}
		}, delay);
	}

	/** Shifts calm waking copy to extended reassurance after `WAKEUP_EXTENDED_COPY_MS`. */
	private armExtendedCopyTimer(runId: number): void {
		this.clearExtendedCopyTimer();
		const delay = this.getExtendedCopyMs();
		this.extendedCopyTimer = setTimeout(() => {
			this.extendedCopyTimer = null;
			if (runId === this.seq && this.inflightWakeup && this.phase === 'waking') {
				this.elapsedMs = Math.max(this.elapsedMs, delay);
			}
		}, delay);
	}

	private clearSlowTimer(): void {
		if (this.slowTimer !== null) {
			clearTimeout(this.slowTimer);
			this.slowTimer = null;
		}
	}

	private clearExtendedCopyTimer(): void {
		if (this.extendedCopyTimer !== null) {
			clearTimeout(this.extendedCopyTimer);
			this.extendedCopyTimer = null;
		}
	}

	private clearTimers(): void {
		this.clearSlowTimer();
		this.clearExtendedCopyTimer();
	}

	private now(): number {
		return this.testConfig.nowFn ? this.testConfig.nowFn() : Date.now();
	}

	private getScheduleMs(): readonly number[] {
		return this.testConfig.scheduleMs ?? WAKEUP_POLL_SCHEDULE_MS;
	}

	private getPerProbeTimeoutMs(): number {
		return this.testConfig.perProbeTimeoutMs ?? WAKEUP_PROBE_TIMEOUT_MS;
	}

	private getMaxWaitMs(): number {
		return this.testConfig.maxWaitMs ?? WAKEUP_MAX_WAIT_MS;
	}

	private getSlowThresholdMs(): number {
		return this.testConfig.slowThresholdMs ?? WAKEUP_SLOW_THRESHOLD_MS;
	}

	private getExtendedCopyMs(): number {
		return this.testConfig.extendedCopyMs ?? WAKEUP_EXTENDED_COPY_MS;
	}

	private getReadyFreshnessMs(): number {
		return this.testConfig.readyFreshnessMs ?? WAKEUP_READY_FRESHNESS_MS;
	}
}

/** Singleton reactive server wake-up store shared across all Reqora SPA entry routes. */
export const serverWakeupStore = new ServerWakeupStore();
