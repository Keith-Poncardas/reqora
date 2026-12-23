import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	WAKEUP_EXTENDED_MESSAGE,
	WAKEUP_INITIAL_MESSAGE,
	WAKEUP_TIMEOUT_ERROR_MESSAGE,
	serverWakeupStore
} from '$lib/stores/server-wakeup.svelte';

function healthOkResponse(): Response {
	return new Response(JSON.stringify({ status: 'ok', database: 'ok' }), {
		status: 200,
		headers: { 'content-type': 'application/json', 'cache-control': 'no-store' }
	});
}

function healthDegradedResponse(status = 503): Response {
	return new Response(JSON.stringify({ status: 'degraded', database: 'unavailable' }), {
		status,
		headers: { 'content-type': 'application/json' }
	});
}

describe('serverWakeupStore', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date('2026-12-23T03:00:00Z'));
		serverWakeupStore.resetForTests({ nowFn: () => Date.now() });
	});

	afterEach(() => {
		serverWakeupStore.resetForTests();
		vi.useRealTimers();
	});

	it('skips probing immediately on the zero-delay fast path after markReady()', async () => {
		const fetchMock = vi.fn<typeof fetch>();
		serverWakeupStore.markReady();

		const result = await serverWakeupStore.ensureBackendReady({ fetchImpl: fetchMock });

		expect(result).toBe('ready');
		expect(serverWakeupStore.phase).toBe('ready');
		expect(fetchMock).not.toHaveBeenCalled();
	});

	it('resolves immediately without flashing waking state when /api/healthz responds fast', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValueOnce(healthOkResponse());

		const result = await serverWakeupStore.ensureBackendReady({ fetchImpl: fetchMock });

		expect(result).toBe('ready');
		expect(serverWakeupStore.phase).toBe('ready');
		expect(serverWakeupStore.attemptCount).toBe(1);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		const [url, init] = fetchMock.mock.calls[0];
		expect(url).toBe('/api/healthz');
		expect(init?.cache).toBe('no-store');
	});

	it('deduplicates concurrent ensureBackendReady calls into a single sequential polling loop', async () => {
		let callCount = 0;
		const fetchMock = vi.fn<typeof fetch>(() => {
			callCount++;
			if (callCount <= 2) {
				return Promise.resolve(healthDegradedResponse(503));
			}
			return Promise.resolve(healthOkResponse());
		});

		const p1 = serverWakeupStore.ensureBackendReady({
			startInWaking: true,
			fetchImpl: fetchMock
		});
		const p2 = serverWakeupStore.ensureBackendReady({ fetchImpl: fetchMock });
		const p3 = serverWakeupStore.ensureBackendReady({ fetchImpl: fetchMock });

		expect(serverWakeupStore.phase).toBe('waking');
		expect(serverWakeupStore.statusMessage).toBe(WAKEUP_INITIAL_MESSAGE);

		// Probe 1 runs immediately and fails -> schedules 2s delay.
		await vi.advanceTimersByTimeAsync(0);
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// At 1999ms, probe 2 must NOT have fired yet.
		await vi.advanceTimersByTimeAsync(1999);
		expect(fetchMock).toHaveBeenCalledTimes(1);

		// At 2000ms, probe 2 fires and fails -> schedules 3s delay.
		await vi.advanceTimersByTimeAsync(1);
		expect(fetchMock).toHaveBeenCalledTimes(2);

		// At 4999ms total (2999ms after probe 2), probe 3 must NOT have fired yet.
		await vi.advanceTimersByTimeAsync(2999);
		expect(fetchMock).toHaveBeenCalledTimes(2);

		// At 5000ms total, probe 3 fires and returns 200 OK.
		await vi.advanceTimersByTimeAsync(1);
		const results = await Promise.all([p1, p2, p3]);
		expect(results).toEqual(['ready', 'ready', 'ready']);
		expect(fetchMock).toHaveBeenCalledTimes(3);
		expect(serverWakeupStore.phase).toBe('ready');
	});

	it('shifts status copy to extended reassurance after 10 seconds and aborts hanging probes at 8 seconds', async () => {
		let attempt = 0;
		const fetchMock = vi.fn<typeof fetch>((_url, init) => {
			attempt++;
			if (attempt === 1) {
				// Hang until per-probe 8s AbortController timeout cancels it.
				return new Promise<Response>((_resolve, reject) => {
					init?.signal?.addEventListener('abort', () => {
						reject(new DOMException('Aborted', 'AbortError'));
					});
				});
			}
			if (attempt === 2) {
				return Promise.resolve(healthDegradedResponse(502));
			}
			return Promise.resolve(healthOkResponse());
		});

		const promise = serverWakeupStore.ensureBackendReady({
			startInWaking: true,
			fetchImpl: fetchMock
		});
		expect(serverWakeupStore.statusMessage).toBe(WAKEUP_INITIAL_MESSAGE);

		// 8000ms: probe 1 times out -> waits 2000ms before probe 2.
		await vi.advanceTimersByTimeAsync(8000);
		expect(fetchMock).toHaveBeenCalledTimes(1);
		expect(serverWakeupStore.phase).toBe('waking');

		// 10000ms: extended copy threshold reached and probe 2 fires (502 -> waits 3000ms).
		await vi.advanceTimersByTimeAsync(2000);
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(serverWakeupStore.statusMessage).toBe(WAKEUP_EXTENDED_MESSAGE);
		// Ensure zero infrastructure jargon leaks in user-facing copy.
		expect(serverWakeupStore.statusMessage.toLowerCase()).not.toContain('render');
		expect(serverWakeupStore.statusMessage.toLowerCase()).not.toContain('sleep');

		// 13000ms: probe 3 succeeds.
		await vi.advanceTimersByTimeAsync(3000);
		expect(await promise).toBe('ready');
		expect(serverWakeupStore.phase).toBe('ready');
	});

	it('respects 429 Retry-After headers during wake-up polling', async () => {
		let attempt = 0;
		const fetchMock = vi.fn<typeof fetch>(() => {
			attempt++;
			if (attempt === 1) {
				return Promise.resolve(
					new Response(
						JSON.stringify({
							error: { code: 'rate_limit_exceeded', message: 'Too many requests.' }
						}),
						{
							status: 429,
							headers: { 'content-type': 'application/json', 'retry-after': '6' }
						}
					)
				);
			}
			return Promise.resolve(healthOkResponse());
		});

		const promise = serverWakeupStore.ensureBackendReady({
			startInWaking: true,
			fetchImpl: fetchMock
		});

		await vi.advanceTimersByTimeAsync(5999);
		expect(fetchMock).toHaveBeenCalledTimes(1);

		await vi.advanceTimersByTimeAsync(1);
		expect(await promise).toBe('ready');
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});

	it('stops polling at 90s max wait budget, shows clean error state, and recovers on retry()', async () => {
		const alwaysFail = vi.fn<typeof fetch>().mockRejectedValue(new TypeError('Failed to fetch'));

		const promise = serverWakeupStore.ensureBackendReady({
			startInWaking: true,
			fetchImpl: alwaysFail
		});

		await vi.advanceTimersByTimeAsync(90000);
		expect(await promise).toBe('error');
		expect(serverWakeupStore.phase).toBe('error');
		expect(serverWakeupStore.errorMessage).toBe(WAKEUP_TIMEOUT_ERROR_MESSAGE);

		const callCountAtTimeout = alwaysFail.mock.calls.length;
		// Advance more time to confirm polling has completely stopped.
		await vi.advanceTimersByTimeAsync(20000);
		expect(alwaysFail).toHaveBeenCalledTimes(callCountAtTimeout);

		// Recovery via retry() succeeds immediately when server comes back.
		const recoveredFetch = vi.fn<typeof fetch>().mockResolvedValueOnce(healthOkResponse());
		const retryResult = await serverWakeupStore.retry({ fetchImpl: recoveredFetch });
		expect(retryResult).toBe('ready');
		expect(serverWakeupStore.phase).toBe('ready');
		expect(serverWakeupStore.errorMessage).toBeNull();
	});
});
