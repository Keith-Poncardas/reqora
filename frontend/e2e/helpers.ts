import { expect, type BrowserContext, type Page } from '@playwright/test';

/** Shared non-production stub secret matching `scripts/e2e-harness.mjs`. */
export const E2E_STUB_SECRET = process.env.E2E_STUB_SECRET || 'reqora-e2e-stub-secret-2026';

/** Owner bootstrap email configured in `scripts/e2e-harness.mjs`. */
export const E2E_OWNER_EMAIL = process.env.E2E_OWNER_EMAIL || 'owner@e2e.reqora.test';

/** Stable synthetic Google subject ID for the single E2E Owner account. */
export const E2E_OWNER_SUB = 'reqora-e2e-owner-sub';

/** Deterministic mock Cloudflare Turnstile token accepted by `scripts/e2e-harness.mjs`. */
export const E2E_VALID_TURNSTILE_TOKEN =
	process.env.E2E_TURNSTILE_TOKEN || 'e2e-valid-turnstile-token';

/** Synthetic Google OAuth identity payload accepted by `POST /api/auth/test/login`. */
export interface StubIdentity {
	google_sub: string;
	email: string;
	full_name: string;
	avatar_url?: string;
}

/** Authenticated user payload returned by the non-prod OAuth stub. */
export interface StubSession {
	user: {
		id: string;
		email: string;
		full_name: string;
		global_role: 'owner' | 'developer' | 'client';
		onboarding?: {
			status: 'not_started' | 'in_progress' | 'completed';
			current_step: string | null;
			tour_version: number;
			completed_at: string | null;
		};
	};
	csrf_token: string;
}

/**
 * Marks a client account's required onboarding as completed via the real
 * authenticated `PATCH /api/users/me/onboarding` endpoint so unrelated E2E
 * suites testing returning-client workflows are not interrupted by the
 * first-time guided tour.
 */
export async function completeClientOnboarding(
	context: BrowserContext,
	csrfToken: string
): Promise<void> {
	const res = await apiMutation(context, csrfToken, 'PATCH', '/api/users/me/onboarding', {
		status: 'completed',
		tour_version: 1
	});
	expect(res.status(), 'completeClientOnboarding failed').toBe(200);
}

/**
 * Authenticates a Playwright browser context via the strictly non-production
 * `POST /api/auth/test/login` endpoint so session and CSRF cookies are stored
 * natively inside the browser context jar.
 */
export async function loginViaStub(
	context: BrowserContext,
	identity: StubIdentity
): Promise<StubSession> {
	const baseURL = `http://127.0.0.1:${process.env.E2E_WEB_PORT || '14173'}`;
	const res = await context.request.post(`${baseURL}/api/auth/test/login`, {
		headers: {
			Origin: baseURL,
			'Content-Type': 'application/json',
			'X-Test-Auth-Secret': E2E_STUB_SECRET
		},
		data: {
			google_sub: identity.google_sub,
			email: identity.email,
			full_name: identity.full_name,
			avatar_url: identity.avatar_url || 'https://lh3.googleusercontent.com/a/reqora-e2e-avatar'
		}
	});
	expect(res.status(), `stub login failed for ${identity.email}`).toBe(200);
	return (await res.json()) as StubSession;
}

/**
 * Executes an authenticated JSON API call using the browser context's cookies
 * and explicit CSRF header for fast test fixture setup without mocking domain APIs.
 */
export async function apiMutation(
	context: BrowserContext,
	csrfToken: string,
	method: 'POST' | 'PATCH' | 'PUT' | 'DELETE',
	path: string,
	data?: unknown
) {
	const baseURL = `http://127.0.0.1:${process.env.E2E_WEB_PORT || '14173'}`;
	const res = await context.request.fetch(`${baseURL}${path}`, {
		method,
		headers: {
			Origin: baseURL,
			'Content-Type': 'application/json',
			'X-CSRF-Token': csrfToken
		},
		data
	});
	return res;
}

/**
 * Intercepts external Cloudflare Turnstile script loading on `/invite/[token]`
 * and serves a deterministic local test implementation of `window.turnstile`
 * that immediately emits `token` through `options.callback(token)`.
 */
export async function installTurnstileMock(
	page: Page,
	token: string = E2E_VALID_TURNSTILE_TOKEN
): Promise<void> {
	await page.route('https://challenges.cloudflare.com/turnstile/v0/api.js*', async (route) => {
		const scriptBody = `
			window.turnstile = {
				render: function(container, options) {
					var el = document.createElement('div');
					el.setAttribute('data-testid', 'mock-turnstile-verified');
					el.textContent = 'Verified (E2E Turnstile Mock)';
					container.innerHTML = '';
					container.appendChild(el);
					setTimeout(function() {
						if (options && typeof options.callback === 'function') {
							options.callback(${JSON.stringify(token)});
						}
					}, 25);
					return 'mock-widget-1';
				},
				reset: function() {},
				remove: function() {}
			};
		`;
		await route.fulfill({
			status: 200,
			contentType: 'application/javascript; charset=utf-8',
			body: scriptBody
		});
	});
}

/**
 * Attaches CSP violation and uncaught page-error listeners to `page`, returning
 * an assertion callback that fails the test if any CSP or runtime errors occurred.
 */
export function attachRuntimeGuards(page: Page): () => void {
	const errors: string[] = [];

	page.on('pageerror', (err) => {
		errors.push(`pageerror: ${err.message}`);
	});
	page.on('console', (msg) => {
		if (msg.type() === 'error') {
			const text = msg.text();
			if (text.toLowerCase().includes('content security policy') || text.includes('Refused to')) {
				errors.push(`csp: ${text}`);
			}
		}
	});

	return () => {
		expect(errors, `Unexpected runtime/CSP errors:\n${errors.join('\n')}`).toEqual([]);
	};
}

/** Generates a short unique suffix to keep E2E test entities isolated across specs. */
export function uniqueSuffix(prefix: string): string {
	return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
}
