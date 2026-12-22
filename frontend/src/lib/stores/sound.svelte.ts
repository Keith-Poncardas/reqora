/**
 * Lightweight zero-asset Web Audio API notification sound store (`FEAT-002`).
 *
 * Responsibilities:
 * - Synthesizes two distinct, subtle, moderate-volume audio cues via Web Audio API
 *   (`chat`: soft two-note messaging pop; `notification`: gentle bell-like double chime)
 *   with zero external audio assets, zero network requests, and full CSP compatibility.
 * - Unlocks the shared singleton `AudioContext` lazily on the user's first gesture
 *   (`pointerdown`, `keydown`, `click`), silently dropping pre-interaction blocked
 *   events without console errors, unhandled rejections, or delayed stale replays.
 * - Prevents duplicate or overlapping playback via a FIFO-bounded seen-ID cache
 *   (`MAX_SEEN_SOUND_IDS = 200`) and a per-channel burst cooldown (`400ms`).
 * - Persists the client-side sound preference in `localStorage` (`reqora-notification-sounds`,
 *   defaulting to enabled) with cross-tab `storage` event synchronization.
 */

/** Supported notification audio cue categories. */
export type NotificationSoundKind = 'chat' | 'notification';

/** LocalStorage key storing the client-side notification sound preference. */
export const SOUND_STORAGE_KEY = 'reqora-notification-sounds';

/** Minimum interval (ms) between consecutive sounds on the same channel. */
export const SOUND_COOLDOWN_MS = 400;

/** Hard upper bound on remembered deduplication keys to keep memory flat. */
export const MAX_SEEN_SOUND_IDS = 200;

/** Minimal AudioParam subset used for click-free envelope ramping (enables clean Vitest fakes). */
export interface AudioParamLike {
	setValueAtTime(value: number, startTime: number): void;
	linearRampToValueAtTime(value: number, endTime: number): void;
	exponentialRampToValueAtTime(value: number, endTime: number): void;
}

/** Minimal GainNode subset used for scheduling smooth gain envelopes. */
export interface GainNodeLike {
	readonly gain: AudioParamLike;
	connect(destination: unknown): void;
	disconnect(): void;
}

/** Minimal OscillatorNode subset used for synthesizing subtle notification tones. */
export interface OscillatorNodeLike {
	type: OscillatorType;
	readonly frequency: AudioParamLike;
	onended: (() => void) | null;
	connect(destination: unknown): void;
	disconnect(): void;
	start(when?: number): void;
	stop(when?: number): void;
}

/** Minimal AudioContext contract shared by real browsers and deterministic unit-test doubles. */
export interface AudioContextLike {
	readonly state: AudioContextState;
	readonly currentTime: number;
	readonly destination: unknown;
	createOscillator(): OscillatorNodeLike;
	createGain(): GainNodeLike;
	resume(): Promise<void>;
	close?(): Promise<void>;
}

/** Factory signature creating a browser AudioContext or test double. */
export type AudioContextFactory = () => AudioContextLike | null;

/** Single tone segment definition for Web Audio cue synthesis. */
interface ToneStep {
	type: OscillatorType;
	frequencyHz: number;
	delaySec: number;
	attackSec: number;
	durationSec: number;
	peakGain: number;
}

/**
 * Distinct, subtle, non-disruptive acoustic profiles:
 * - `chat`: warm, short two-note pure sine messaging pop (D5 -> A5, ~165ms).
 * - `notification`: clearer, slightly longer bell-like alert double chime (E5 -> B5 + soft E6 shimmer, ~295ms).
 */
const SOUND_PROFILES: Record<NotificationSoundKind, readonly ToneStep[]> = {
	chat: [
		{
			type: 'sine',
			frequencyHz: 587.33,
			delaySec: 0,
			attackSec: 0.008,
			durationSec: 0.085,
			peakGain: 0.075
		},
		{
			type: 'sine',
			frequencyHz: 880.0,
			delaySec: 0.055,
			attackSec: 0.008,
			durationSec: 0.105,
			peakGain: 0.065
		}
	],
	notification: [
		{
			type: 'triangle',
			frequencyHz: 659.25,
			delaySec: 0,
			attackSec: 0.01,
			durationSec: 0.15,
			peakGain: 0.095
		},
		{
			type: 'sine',
			frequencyHz: 987.77,
			delaySec: 0.09,
			attackSec: 0.01,
			durationSec: 0.2,
			peakGain: 0.09
		},
		{
			type: 'sine',
			frequencyHz: 1318.51,
			delaySec: 0.09,
			attackSec: 0.01,
			durationSec: 0.15,
			peakGain: 0.025
		}
	]
};

/** Optional runtime dependency overrides used exclusively in unit tests. */
export interface SoundTestOptions {
	createAudioContext?: AudioContextFactory;
	nowFn?: () => number;
}

/**
 * Safely reads the saved sound preference from localStorage, defaulting to `true`
 * when unset, malformed, or blocked by browser privacy controls.
 *
 * @returns True unless explicitly persisted as `'false'`.
 */
export function readStoredSoundEnabled(): boolean {
	if (typeof window === 'undefined') {
		return true;
	}
	try {
		return window.localStorage.getItem(SOUND_STORAGE_KEY) !== 'false';
	} catch {
		return true;
	}
}

/** Resolves and instantiates the browser's Web Audio `AudioContext`, if available. */
function defaultCreateAudioContext(): AudioContextLike | null {
	if (typeof window === 'undefined') {
		return null;
	}
	const win = window as Window & {
		AudioContext?: new () => AudioContextLike;
		webkitAudioContext?: new () => AudioContextLike;
	};
	const Ctor = win.AudioContext ?? win.webkitAudioContext;
	if (!Ctor) {
		return null;
	}
	try {
		return new Ctor();
	} catch {
		return null;
	}
}

/**
 * Schedules a synthesized tone profile onto a running `AudioContext` and
 * disconnects every node on completion to prevent audio graph memory leaks.
 *
 * @param ctx - Active, running AudioContext instance.
 * @param kind - Sound profile category (`'chat'` or `'notification'`).
 */
function scheduleSynthesizedSound(ctx: AudioContextLike, kind: NotificationSoundKind): void {
	const baseTime = ctx.currentTime;
	const steps = SOUND_PROFILES[kind];

	for (const step of steps) {
		const osc = ctx.createOscillator();
		const gain = ctx.createGain();
		const start = baseTime + step.delaySec;
		const peakAt = start + step.attackSec;
		const end = start + step.durationSec;

		osc.type = step.type;
		osc.frequency.setValueAtTime(step.frequencyHz, start);

		// Micro-attack + exponential decay prevents audible speaker pops/clicks.
		gain.gain.setValueAtTime(0.0001, start);
		gain.gain.linearRampToValueAtTime(step.peakGain, peakAt);
		gain.gain.exponentialRampToValueAtTime(0.0001, end);

		osc.connect(gain);
		gain.connect(ctx.destination);
		osc.onended = () => {
			osc.onended = null;
			try {
				osc.disconnect();
				gain.disconnect();
			} catch {
				// Ignore cleanup errors on already-closed contexts.
			}
		};

		osc.start(start);
		osc.stop(end + 0.008);
	}
}

/** Reactive singleton store coordinating notification sound synthesis and user preference. */
class SoundStore {
	/** Whether in-app notification sounds are enabled in this browser (defaults to true). */
	enabled = $state<boolean>(readStoredSoundEnabled());

	private audioCtx: AudioContextLike | null = null;
	private userHasInteracted = false;
	private unlockListenersBound = false;
	private seenEventIds = new Set<string>();
	private lastPlayedAt: Record<NotificationSoundKind, number> = {
		chat: -Infinity,
		notification: -Infinity
	};

	private createAudioContext: AudioContextFactory = defaultCreateAudioContext;
	private nowFn: () => number = () => Date.now();

	/**
	 * Hydrates the saved preference from `localStorage`, binds passive user-gesture
	 * listeners to unlock Web Audio playback on first interaction, and subscribes
	 * to cross-tab `storage` preference updates.
	 *
	 * @returns Idempotent cleanup function detaching all window listeners.
	 */
	init(): () => void {
		this.enabled = readStoredSoundEnabled();

		if (typeof window === 'undefined') {
			return () => {};
		}

		if (!this.isAudioReady()) {
			this.bindUnlockListeners();
		}

		const handleStorage = (event: StorageEvent) => {
			if (event.key !== SOUND_STORAGE_KEY) {
				return;
			}
			this.enabled = event.newValue !== 'false';
		};
		window.addEventListener('storage', handleStorage);

		let disposed = false;
		return () => {
			if (disposed) return;
			disposed = true;
			this.unbindUnlockListeners();
			window.removeEventListener('storage', handleStorage);
		};
	}

	/**
	 * Updates the client-side notification sound preference, persists it to
	 * `localStorage`, and unlocks Web Audio when re-enabled via user interaction.
	 *
	 * @param nextEnabled - Desired enabled state.
	 */
	setEnabled(nextEnabled: boolean): void {
		const normalized = Boolean(nextEnabled);
		this.enabled = normalized;

		if (typeof window !== 'undefined') {
			try {
				window.localStorage.setItem(SOUND_STORAGE_KEY, String(normalized));
			} catch {
				// Degrade gracefully to in-memory state when storage is unavailable.
			}
		}

		if (normalized) {
			this.unlock();
		}
	}

	/**
	 * Unlocks or resumes the singleton `AudioContext` inside a user gesture handler.
	 * Safe to call repeatedly; catches and ignores autoplay/NotAllowedError rejections.
	 */
	unlock(): void {
		this.userHasInteracted = true;

		if (!this.audioCtx || this.audioCtx.state === 'closed') {
			this.audioCtx = this.createAudioContext();
		}
		const ctx = this.audioCtx;
		if (!ctx) {
			this.unbindUnlockListeners();
			return;
		}

		if (ctx.state === 'running') {
			this.unbindUnlockListeners();
			return;
		}

		if (ctx.state === 'suspended') {
			try {
				const promise = ctx.resume();
				if (promise && typeof promise.then === 'function') {
					promise
						.then(() => {
							if (this.audioCtx === ctx && ctx.state === 'running') {
								this.unbindUnlockListeners();
							}
						})
						.catch(() => {
							// Keep gesture listeners attached so a subsequent gesture can retry.
						});
				}
			} catch {
				// Ignore synchronous resume failures on restricted browsers.
			}
		}
	}

	/**
	 * Plays the requested notification sound cue if enabled, not previously seen,
	 * outside its per-channel burst cooldown, and unlocked by browser audio policy.
	 *
	 * Pre-interaction blocked events are dropped silently (returning `false`) so
	 * stale chimes never replay retroactively on the user's first click.
	 *
	 * @param kind - Distinct sound profile (`'chat'` or `'notification'`).
	 * @param dedupKey - Optional stable event key (e.g. `'chat:<messageId>'`).
	 * @returns True when audio synthesis was scheduled; false when skipped/blocked.
	 */
	play(kind: NotificationSoundKind, dedupKey?: string): boolean {
		if (!this.enabled) {
			return false;
		}

		if (dedupKey) {
			if (this.seenEventIds.has(dedupKey)) {
				return false;
			}
			this.rememberSeenId(dedupKey);
		}

		const now = this.nowFn();
		if (now - this.lastPlayedAt[kind] < SOUND_COOLDOWN_MS) {
			return false;
		}

		if (!this.userHasInteracted) {
			return false;
		}

		if (!this.audioCtx || this.audioCtx.state === 'closed') {
			this.audioCtx = this.createAudioContext();
		}
		const ctx = this.audioCtx;
		if (!ctx || ctx.state !== 'running') {
			// Context is suspended or unavailable — drop silently without queueing stale audio.
			if (ctx && ctx.state === 'suspended') {
				this.bindUnlockListeners();
			}
			return false;
		}

		try {
			scheduleSynthesizedSound(ctx, kind);
			this.lastPlayedAt[kind] = now;
			return true;
		} catch {
			return false;
		}
	}

	/**
	 * Clears transient session deduplication keys and burst cooldowns on sign-out
	 * or WebSocket disconnect while preserving the user's persisted preference.
	 */
	clearSessionState(): void {
		this.seenEventIds.clear();
		this.lastPlayedAt = {
			chat: -Infinity,
			notification: -Infinity
		};
	}

	/**
	 * Resets all state, timers, listeners, and test doubles cleanly between Vitest runs.
	 *
	 * @param opts - Optional AudioContext factory and deterministic clock overrides.
	 */
	resetForTests(opts?: SoundTestOptions): void {
		this.unbindUnlockListeners();
		if (this.audioCtx && typeof this.audioCtx.close === 'function') {
			try {
				void this.audioCtx.close()?.catch?.(() => {});
			} catch {
				// Ignore close errors in tests.
			}
		}
		this.audioCtx = null;
		this.userHasInteracted = false;
		this.clearSessionState();
		this.createAudioContext = opts?.createAudioContext ?? defaultCreateAudioContext;
		this.nowFn = opts?.nowFn ?? (() => Date.now());
		this.enabled = readStoredSoundEnabled();
	}

	private isAudioReady(): boolean {
		return Boolean(this.userHasInteracted && this.audioCtx && this.audioCtx.state === 'running');
	}

	private rememberSeenId(key: string): void {
		if (this.seenEventIds.size >= MAX_SEEN_SOUND_IDS) {
			const oldest = this.seenEventIds.values().next().value;
			if (oldest !== undefined) {
				this.seenEventIds.delete(oldest);
			}
		}
		this.seenEventIds.add(key);
	}

	private readonly handleUserGesture = (): void => {
		this.unlock();
	};

	private bindUnlockListeners(): void {
		if (this.unlockListenersBound || typeof window === 'undefined') {
			return;
		}
		const opts: AddEventListenerOptions = { capture: true, passive: true };
		window.addEventListener('pointerdown', this.handleUserGesture, opts);
		window.addEventListener('keydown', this.handleUserGesture, opts);
		window.addEventListener('click', this.handleUserGesture, opts);
		this.unlockListenersBound = true;
	}

	private unbindUnlockListeners(): void {
		if (!this.unlockListenersBound || typeof window === 'undefined') {
			return;
		}
		const opts: EventListenerOptions = { capture: true };
		window.removeEventListener('pointerdown', this.handleUserGesture, opts);
		window.removeEventListener('keydown', this.handleUserGesture, opts);
		window.removeEventListener('click', this.handleUserGesture, opts);
		this.unlockListenersBound = false;
	}
}

/** Singleton reactive notification sound store shared across the Reqora SPA. */
export const soundStore = new SoundStore();
