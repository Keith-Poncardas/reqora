import type { ApiErrorEnvelope } from '$lib/types/domain';

/** Canonical CSRF header expected by the Go backend security middleware (P1-S2). */
export const CSRF_HEADER_NAME = 'X-CSRF-Token';

/** Fallback error message used whenever the API fails without a valid JSON error envelope. */
export const GENERIC_API_ERROR_MESSAGE =
	'Something went wrong while communicating with Reqora. Please try again.';

/**
 * Typed HTTP error representing a sanitized failure returned by the Reqora API
 * or a client-side transport error. Never exposes raw HTML dumps or stack traces.
 */
export class ApiError extends Error {
	/** HTTP status code (0 for network/offline failures). */
	readonly status: number;
	/** Machine-readable backend error code (e.g. "csrf_validation_failed", "rate_limit_exceeded"). */
	readonly code: string;

	/**
	 * Constructs a sanitized ApiError instance.
	 *
	 * @param status - HTTP status code or 0 for network failures.
	 * @param code - Machine-readable error code.
	 * @param message - Safe user-facing error message.
	 */
	constructor(status: number, code: string, message: string) {
		super(message);
		this.name = 'ApiError';
		this.status = status;
		this.code = code;
	}
}

/** Options accepted by {@link apiFetch}. */
export interface ApiFetchOptions extends Omit<RequestInit, 'body' | 'credentials'> {
	/** Optional JSON-serializable payload automatically encoded with application/json. */
	json?: unknown;
	/** Raw RequestInit body used when json is not supplied. */
	body?: BodyInit | null;
	/** Optional session-bound CSRF token attached via X-CSRF-Token header. */
	csrfToken?: string | null;
	/** Custom fetch implementation for dependency injection in tests. */
	fetchImpl?: typeof fetch;
}

/**
 * Validates that a parsed JSON object conforms to the canonical Go backend
 * error envelope `{"error":{"code":"...","message":"..."}}`.
 *
 * @param payload - Parsed JSON response payload.
 * @returns True when payload carries non-empty code and message strings.
 */
function isApiErrorEnvelope(payload: unknown): payload is ApiErrorEnvelope {
	if (!payload || typeof payload !== 'object') {
		return false;
	}
	const err = (payload as Record<string, unknown>).error;
	if (!err || typeof err !== 'object') {
		return false;
	}
	const record = err as Record<string, unknown>;
	return (
		typeof record.code === 'string' &&
		record.code.trim().length > 0 &&
		typeof record.message === 'string' &&
		record.message.trim().length > 0
	);
}

/**
 * Normalizes a relative API path so all backend calls stay strictly same-origin
 * under the `/api/*` rewrite prefix.
 *
 * @param path - Endpoint path such as "/api/healthz" or "/healthz".
 * @returns Same-origin `/api/...` path.
 * @throws {ApiError} If an external absolute URL is passed.
 */
export function normalizeApiPath(path: string): string {
	const trimmed = path.trim();
	if (/^https?:\/\//i.test(trimmed) || trimmed.startsWith('//')) {
		throw new ApiError(0, 'invalid_api_path', 'API requests must use relative same-origin paths.');
	}
	if (trimmed === '/api' || trimmed.startsWith('/api/')) {
		return trimmed;
	}
	const leading = trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
	return `/api${leading}`;
}

/**
 * Executes a same-origin JSON request against the Reqora `/api/*` backend,
 * enforcing `credentials: 'same-origin'`, attaching `X-CSRF-Token` when supplied,
 * and translating HTTP/network errors into sanitized {@link ApiError} instances.
 *
 * @template T - Expected decoded JSON response type.
 * @param path - Relative API endpoint path (e.g. "/api/healthz" or "/auth/me").
 * @param options - Request options, optional JSON payload, and optional CSRF token.
 * @returns Parsed JSON response (or undefined for 204 No Content).
 * @throws {ApiError} On non-2xx responses or transport failures.
 */
export async function apiFetch<T = unknown>(
	path: string,
	options: ApiFetchOptions = {}
): Promise<T> {
	const { json, body, csrfToken, fetchImpl = fetch, headers: initHeaders, ...rest } = options;
	const url = normalizeApiPath(path);

	const headers = new Headers(initHeaders);
	if (!headers.has('Accept')) {
		headers.set('Accept', 'application/json');
	}

	let requestBody: BodyInit | null | undefined = body;
	if (json !== undefined) {
		headers.set('Content-Type', 'application/json');
		requestBody = JSON.stringify(json);
	}

	if (csrfToken && csrfToken.trim().length > 0) {
		headers.set(CSRF_HEADER_NAME, csrfToken.trim());
	}

	let response: Response;
	try {
		response = await fetchImpl(url, {
			...rest,
			headers,
			body: requestBody,
			credentials: 'same-origin'
		});
	} catch {
		throw new ApiError(0, 'network_error', 'Unable to reach Reqora right now. Please try again.');
	}

	if (!response.ok) {
		const contentType = response.headers.get('content-type') || '';
		if (contentType.includes('application/json')) {
			try {
				const parsed: unknown = await response.json();
				if (isApiErrorEnvelope(parsed)) {
					throw new ApiError(response.status, parsed.error.code, parsed.error.message);
				}
			} catch (err) {
				if (err instanceof ApiError) {
					throw err;
				}
			}
		}
		throw new ApiError(response.status, 'http_error', GENERIC_API_ERROR_MESSAGE);
	}

	if (response.status === 204) {
		return undefined as T;
	}

	const contentType = response.headers.get('content-type') || '';
	if (!contentType.includes('application/json')) {
		return undefined as T;
	}

	try {
		return (await response.json()) as T;
	} catch {
		throw new ApiError(response.status, 'invalid_json', GENERIC_API_ERROR_MESSAGE);
	}
}
