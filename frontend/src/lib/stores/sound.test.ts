import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	MAX_SEEN_SOUND_IDS,
	SOUND_COOLDOWN_MS,
	SOUND_STORAGE_KEY,
	soundStore,
	type AudioContextLike,
	type AudioParamLike,
	type GainNodeLike,
	type OscillatorNodeLike
} from '$lib/stores/sound.svelte';

interface RecordedOscillator {
	type: OscillatorType;
	frequencies: Array<{ value: number; time: number }>;
	startedAt: number | null;
	stoppedAt: number | null;
	disconnected: boolean;
	gainDisconnected: boolean;
	peakGains: number[];
	triggerEnded: () => void;
}

/** Deterministic Web Audio fake recording scheduled tones and AudioContext lifecycle. */
class FakeAudioContext implements AudioContextLike {
	state: AudioContextState;
	currentTime = 1.0;
	readonly destination = {};
	readonly oscillators: RecordedOscillator[] = [];
	resumeCalls = 0;
	resumeImpl: () => Promise<void>;

	constructor(initialState: AudioContextState = 'running') {
		this.state = initialState;
		this.resumeImpl = async () => {
			this.state = 'running';
		};
	}

	createOscillator(): OscillatorNodeLike {
		const rec: RecordedOscillator = {
			type: 'sine',
			frequencies: [],
			startedAt: null,
			stoppedAt: null,
			disconnected: false,
			gainDisconnected: false,
			peakGains: [],
			triggerEnded: () => {}
		};
		this.oscillators.push(rec);

		const freqParam: AudioParamLike = {
			setValueAtTime: (value, time) => rec.frequencies.push({ value, time }),
			linearRampToValueAtTime: () => {},
			exponentialRampToValueAtTime: () => {}
		};

		let attachedGainRec: { markDisconnected: () => void } | null = null;
		const node: OscillatorNodeLike = {
			get type() {
				return rec.type;
			},
			set type(val: OscillatorType) {
				rec.type = val;
			},
			frequency: freqParam,
			onended: null,
			connect: (dest) => {
				if (dest && typeof dest === 'object' && '__markDisconnected' in dest) {
					attachedGainRec = {
						markDisconnected: () => {
							rec.gainDisconnected = true;
						}
					};
				}
			},
			disconnect: () => {
				rec.disconnected = true;
			},
			start: (when = 0) => {
				rec.startedAt = when;
			},
			stop: (when = 0) => {
				rec.stoppedAt = when;
			}
		};

		rec.triggerEnded = () => {
			node.onended?.();
			if (attachedGainRec && rec.disconnected) {
				// Gain disconnect is tracked via the gain node itself below.
			}
		};

		return node;
	}

	createGain(): GainNodeLike {
		const latestOsc = this.oscillators[this.oscillators.length - 1];
		const gainParam: AudioParamLike = {
			setValueAtTime: () => {},
			linearRampToValueAtTime: (value) => {
				latestOsc?.peakGains.push(value);
			},
			exponentialRampToValueAtTime: () => {}
		};
		return {
			gain: gainParam,
			connect: () => {},
			disconnect: () => {
				if (latestOsc) {
					latestOsc.gainDisconnected = true;
				}
			}
		};
	}

	resume(): Promise<void> {
		this.resumeCalls++;
		return this.resumeImpl();
	}
}

describe('soundStore', () => {
	let nowMs: number;
	let fakeCtx: FakeAudioContext;
	let createCalls: number;
	let cleanupInit: (() => void) | null = null;

	beforeEach(() => {
		window.localStorage.clear();
		nowMs = 10_000;
		createCalls = 0;
		fakeCtx = new FakeAudioContext('running');
		soundStore.resetForTests({
			createAudioContext: () => {
				createCalls++;
				return fakeCtx;
			},
			nowFn: () => nowMs
		});
	});

	afterEach(() => {
		cleanupInit?.();
		cleanupInit = null;
		soundStore.resetForTests();
	});

	it('silently drops pre-interaction events without constructing AudioContext, then unlocks on first gesture', () => {
		cleanupInit = soundStore.init();

		// Before any user interaction: drops silently and never constructs AudioContext prematurely.
		expect(soundStore.play('chat', 'chat:msg-pre')).toBe(false);
		expect(createCalls).toBe(0);
		expect(fakeCtx.oscillators).toHaveLength(0);

		// First user gesture unlocks Web Audio without replaying the stale dropped event.
		window.dispatchEvent(new Event('pointerdown'));
		expect(createCalls).toBe(1);
		expect(fakeCtx.oscillators).toHaveLength(0);

		// Subsequent live event plays immediately.
		expect(soundStore.play('chat', 'chat:msg-live')).toBe(true);
		expect(fakeCtx.oscillators).toHaveLength(2);
	});

	it('handles suspended AudioContext and NotAllowedError rejections gracefully without throwing', async () => {
		fakeCtx = new FakeAudioContext('suspended');
		fakeCtx.resumeImpl = vi.fn().mockRejectedValueOnce(new DOMException('blocked', 'NotAllowedError'));

		soundStore.resetForTests({
			createAudioContext: () => {
				createCalls++;
				return fakeCtx;
			},
			nowFn: () => nowMs
		});
		cleanupInit = soundStore.init();

		// First gesture hits NotAllowedError -> remains suspended, no uncaught error.
		window.dispatchEvent(new Event('click'));
		await Promise.resolve();
		expect(fakeCtx.resumeCalls).toBe(1);
		expect(soundStore.play('notification', 'notification:n1')).toBe(false);

		// Subsequent gesture succeeds and resumes context cleanly.
		fakeCtx.resumeImpl = async () => {
			fakeCtx.state = 'running';
		};
		window.dispatchEvent(new Event('keydown'));
		await Promise.resolve();
		expect(fakeCtx.state).toBe('running');

		expect(soundStore.play('notification', 'notification:n2')).toBe(true);
		expect(fakeCtx.oscillators).toHaveLength(3);
	});

	it('synthesizes audibly distinct, gentle profiles for chat vs notification and disconnects nodes onended', () => {
		soundStore.unlock();

		expect(soundStore.play('chat', 'chat:m1')).toBe(true);
		const chatOscs = fakeCtx.oscillators.slice();
		expect(chatOscs).toHaveLength(2);
		expect(chatOscs.map((o) => o.frequencies[0]?.value)).toEqual([587.33, 880]);
		expect(chatOscs.every((o) => (o.peakGains[0] ?? 1) <= 0.1)).toBe(true);

		expect(soundStore.play('notification', 'notification:n1')).toBe(true);
		const notifOscs = fakeCtx.oscillators.slice(2);
		expect(notifOscs).toHaveLength(3);
		expect(notifOscs.map((o) => o.frequencies[0]?.value)).toEqual([659.25, 987.77, 1318.51]);
		expect(notifOscs[0]?.type).toBe('triangle');
		expect(notifOscs.every((o) => (o.peakGains[0] ?? 1) <= 0.12)).toBe(true);

		// Firing onended disconnects both oscillator and gain nodes to avoid graph leaks.
		for (const osc of fakeCtx.oscillators) {
			osc.triggerEnded();
			expect(osc.disconnected).toBe(true);
			expect(osc.gainDisconnected).toBe(true);
		}
	});

	it('deduplicates repeated event keys within bounded FIFO capacity and allows replay after clearSessionState()', () => {
		soundStore.unlock();

		expect(soundStore.play('chat', 'chat:msg-1')).toBe(true);
		nowMs += SOUND_COOLDOWN_MS + 50;
		// Duplicate key never replays.
		expect(soundStore.play('chat', 'chat:msg-1')).toBe(false);

		// Evict oldest key once FIFO cap (200) is exceeded.
		for (let i = 0; i < MAX_SEEN_SOUND_IDS; i++) {
			nowMs += SOUND_COOLDOWN_MS + 10;
			soundStore.play('chat', `chat:fill-${i}`);
		}
		nowMs += SOUND_COOLDOWN_MS + 10;
		expect(soundStore.play('chat', 'chat:msg-1')).toBe(true);

		// clearSessionState resets dedup & cooldown state without altering persisted enabled flag.
		soundStore.clearSessionState();
		expect(soundStore.play('chat', 'chat:msg-1')).toBe(true);
	});

	it('applies independent 400ms burst cooldown per channel', () => {
		soundStore.unlock();

		expect(soundStore.play('chat', 'chat:1')).toBe(true);
		nowMs += 100;
		// Same channel within 400ms is throttled.
		expect(soundStore.play('chat', 'chat:2')).toBe(false);
		// Different channel ('notification') is NOT blocked by chat's cooldown.
		expect(soundStore.play('notification', 'notification:1')).toBe(true);

		nowMs += 100;
		expect(soundStore.play('notification', 'notification:2')).toBe(false);

		// Once 400ms elapses from chat:1, chat plays again cleanly.
		nowMs += SOUND_COOLDOWN_MS;
		expect(soundStore.play('chat', 'chat:3')).toBe(true);
	});

	it('persists mute preference in localStorage, silences playback when muted, and syncs across tabs', () => {
		cleanupInit = soundStore.init();
		soundStore.unlock();

		expect(soundStore.enabled).toBe(true);
		soundStore.setEnabled(false);
		expect(soundStore.enabled).toBe(false);
		expect(window.localStorage.getItem(SOUND_STORAGE_KEY)).toBe('false');
		expect(soundStore.play('chat', 'chat:muted-1')).toBe(false);
		expect(soundStore.play('notification', 'notification:muted-1')).toBe(false);

		// Cross-tab storage event re-enables sound reactively.
		window.dispatchEvent(
			new StorageEvent('storage', {
				key: SOUND_STORAGE_KEY,
				newValue: 'true'
			})
		);
		expect(soundStore.enabled).toBe(true);
		expect(soundStore.play('notification', 'notification:after-unmute')).toBe(true);
	});

	it('degrades silently when AudioContext is unavailable in the environment', () => {
		soundStore.resetForTests({
			createAudioContext: () => null,
			nowFn: () => nowMs
		});
		soundStore.unlock();
		expect(soundStore.play('chat', 'chat:no-audio')).toBe(false);
		expect(soundStore.play('notification', 'notification:no-audio')).toBe(false);
	});
});
