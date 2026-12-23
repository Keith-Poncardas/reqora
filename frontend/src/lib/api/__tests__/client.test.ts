import { describe, expect, it, vi } from 'vitest';
import {
	ApiError,
	CSRF_HEADER_NAME,
	GENERIC_API_ERROR_MESSAGE,
	apiFetch,
	isWakeableBackendError,
	normalizeApiPath
} from '$lib/api/client';

describe('apiFetch & normalizeApiPath', () => {
	it('normalizes relative endpoints under /api/* and rejects absolute external URLs', () => {
		expect(normalizeApiPath('/api/healthz')).toBe('/api/healthz');
		expect(normalizeApiPath('/healthz')).toBe('/api/healthz');
		expect(normalizeApiPath('projects')).toBe('/api/projects');
		expect(() => normalizeApiPath('https://evil.example/api/steal')).toThrow(ApiError);
		expect(() => normalizeApiPath('//evil.example/api/steal')).toThrow(ApiError);
	});

	it('sends same-origin credentials, JSON body, and X-CSRF-Token header', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(JSON.stringify({ status: 'ok' }), {
				status: 200,
				headers: { 'content-type': 'application/json' }
			})
		);

		const result = await apiFetch<{ status: string }>('/api/healthz', {
			method: 'POST',
			json: { ping: true },
			csrfToken: 'csrf-token-value',
			fetchImpl: fetchMock
		});

		expect(result).toEqual({ status: 'ok' });
		expect(fetchMock).toHaveBeenCalledTimes(1);

		const [calledUrl, calledInit] = fetchMock.mock.calls[0];
		expect(calledUrl).toBe('/api/healthz');
		expect(calledInit?.credentials).toBe('same-origin');
		expect(calledInit?.body).toBe(JSON.stringify({ ping: true }));

		const headers = new Headers(calledInit?.headers);
		expect(headers.get('Accept')).toBe('application/json');
		expect(headers.get('Content-Type')).toBe('application/json');
		expect(headers.get(CSRF_HEADER_NAME)).toBe('csrf-token-value');
	});

	it('parses canonical Go backend APIError envelopes', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					error: {
						code: 'csrf_validation_failed',
						message: 'Invalid or missing CSRF token.'
					}
				}),
				{
					status: 403,
					headers: { 'content-type': 'application/json' }
				}
			)
		);

		await expect(apiFetch('/api/projects', { method: 'POST', fetchImpl: fetchMock })).rejects.toMatchObject(
			{
				name: 'ApiError',
				status: 403,
				code: 'csrf_validation_failed',
				message: 'Invalid or missing CSRF token.'
			}
		);
	});

	it('sanitizes non-JSON server errors and network failures', async () => {
		const htmlErrorFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response('<html><body>Internal stack trace postgres://secret</body></html>', {
				status: 500,
				headers: { 'content-type': 'text/html' }
			})
		);

		await expect(apiFetch('/api/projects', { fetchImpl: htmlErrorFetch })).rejects.toMatchObject({
			status: 500,
			code: 'http_error',
			message: GENERIC_API_ERROR_MESSAGE
		});

		const networkFailFetch = vi.fn<typeof fetch>().mockRejectedValue(new TypeError('Failed to fetch'));
		await expect(apiFetch('/api/healthz', { fetchImpl: networkFailFetch })).rejects.toMatchObject({
			status: 0,
			code: 'network_error'
		});
	});

	it('handles 204 No Content cleanly', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(null, { status: 204 }));
		const result = await apiFetch('/api/auth/logout', { method: 'POST', fetchImpl: fetchMock });
		expect(result).toBeUndefined();
	});

	it('aborts hanging requests with request_timeout when timeoutMs expires', async () => {
		vi.useFakeTimers();
		try {
			const hangingFetch = vi.fn<typeof fetch>((_input, init) => {
				return new Promise<Response>((_resolve, reject) => {
					init?.signal?.addEventListener('abort', () => {
						reject(new DOMException('Aborted', 'AbortError'));
					});
				});
			});

			const promise = apiFetch('/api/healthz', { timeoutMs: 250, fetchImpl: hangingFetch });
			const settled = expect(promise).rejects.toMatchObject({
				name: 'ApiError',
				status: 0,
				code: 'request_timeout'
			});

			await vi.advanceTimersByTimeAsync(250);
			await settled;
		} finally {
			vi.useRealTimers();
		}
	});

	it('preserves caller AbortError as non-wakeable request_aborted and parses Retry-After on 429', async () => {
		const controller = new AbortController();
		const abortableFetch = vi.fn<typeof fetch>((_input, init) => {
			return new Promise<Response>((_resolve, reject) => {
				init?.signal?.addEventListener('abort', () => {
					reject(new DOMException('Aborted', 'AbortError'));
				});
			});
		});

		const abortPromise = apiFetch('/api/healthz', {
			timeoutMs: 5000,
			signal: controller.signal,
			fetchImpl: abortableFetch
		});
		controller.abort();

		await expect(abortPromise).rejects.toMatchObject({
			status: 0,
			code: 'request_aborted'
		});

		const rateLimitedFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					error: { code: 'rate_limit_exceeded', message: 'Too many requests.' }
				}),
				{
					status: 429,
					headers: { 'content-type': 'application/json', 'retry-after': '7' }
				}
			)
		);

		await expect(apiFetch('/api/healthz', { fetchImpl: rateLimitedFetch })).rejects.toMatchObject({
			status: 429,
			code: 'rate_limit_exceeded',
			retryAfterSeconds: 7
		});
	});

	it('classifies only sleeping/unavailable transport and gateway errors as wakeable', () => {
		expect(isWakeableBackendError(new ApiError(0, 'network_error', 'offline'))).toBe(true);
		expect(isWakeableBackendError(new ApiError(0, 'request_timeout', 'timeout'))).toBe(true);
		expect(isWakeableBackendError(new ApiError(502, 'http_error', 'bad gateway'))).toBe(true);
		expect(isWakeableBackendError(new ApiError(503, 'http_error', 'unavailable'))).toBe(true);
		expect(isWakeableBackendError(new ApiError(504, 'http_error', 'gateway timeout'))).toBe(true);

		expect(isWakeableBackendError(new ApiError(0, 'request_aborted', 'cancelled'))).toBe(false);
		expect(isWakeableBackendError(new ApiError(400, 'bad_request', 'invalid'))).toBe(false);
		expect(isWakeableBackendError(new ApiError(401, 'unauthorized', 'auth required'))).toBe(false);
		expect(isWakeableBackendError(new ApiError(403, 'forbidden', 'forbidden'))).toBe(false);
		expect(isWakeableBackendError(new ApiError(404, 'not_found', 'missing'))).toBe(false);
		expect(isWakeableBackendError(new ApiError(500, 'internal_error', 'boom'))).toBe(false);
		expect(isWakeableBackendError(new Error('plain error'))).toBe(false);
	});
});
