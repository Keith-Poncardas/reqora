import { afterEach, describe, expect, it, vi } from 'vitest';
import { CSRF_HEADER_NAME } from '$lib/api/client';
import { authStore, toShellUserSummary } from '$lib/stores/auth.svelte';
import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';
import type { AuthenticatedUser } from '$lib/types/domain';
import {
	buildGoogleStartHref,
	buildLoginRedirectPath,
	sanitizeNextPath
} from '$lib/utils/redirect';

const SAMPLE_OWNER: AuthenticatedUser = {
	id: '0194b1a2-0000-7000-8000-000000000001',
	email: 'owner@reqora.test',
	full_name: 'Keith Owner',
	avatar_url: 'https://lh3.googleusercontent.com/a/owner',
	global_role: 'owner',
	email_notifications_enabled: true,
	created_at: '2026-12-21T12:00:00Z'
};

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('redirect sanitization helpers', () => {
	it('accepts safe relative in-app paths and blocks open-redirect vectors', () => {
		expect(sanitizeNextPath('/invite/token-123')).toBe('/invite/token-123');
		expect(sanitizeNextPath('/projects/abc?tab=chat')).toBe('/projects/abc?tab=chat');
		expect(sanitizeNextPath('https://evil.example.com')).toBe('/');
		expect(sanitizeNextPath('//evil.example.com/phish')).toBe('/');
		expect(sanitizeNextPath('/\\evil.example.com')).toBe('/');
		expect(sanitizeNextPath('/api/auth/me')).toBe('/');
		expect(sanitizeNextPath('/bad\r\nheader')).toBe('/');
	});

	it('builds safe login redirect and google start URLs', () => {
		expect(buildLoginRedirectPath('/')).toBe('/login');
		expect(buildLoginRedirectPath('/login?error=oauth_failed')).toBe('/login');
		expect(buildLoginRedirectPath('/invite/abc')).toBe('/login?next=%2Finvite%2Fabc');
		expect(buildGoogleStartHref('/')).toBe('/api/auth/google/start');
		expect(buildGoogleStartHref('/invite/abc')).toBe('/api/auth/google/start?next=%2Finvite%2Fabc');
		expect(buildGoogleStartHref('https://evil.example.com')).toBe('/api/auth/google/start');
	});
});

describe('authStore', () => {
	afterEach(() => {
		authStore.resetForTests();
		serverWakeupStore.resetForTests();
	});

	it('hydrates authenticated session and maps shell summary', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ user: SAMPLE_OWNER, csrf_token: 'csrf-token-123' })
		);

		const status = await authStore.hydrateSession({ force: true, fetchImpl: fetchMock });

		expect(status).toBe('authenticated');
		expect(authStore.status).toBe('authenticated');
		expect(authStore.user?.email).toBe('owner@reqora.test');
		expect(authStore.csrfToken).toBe('csrf-token-123');
		expect(toShellUserSummary(authStore.user)).toEqual({
			name: 'Keith Owner',
			email: 'owner@reqora.test',
			avatarUrl: 'https://lh3.googleusercontent.com/a/owner',
			role: 'owner'
		});
	});

	it('transitions to unauthenticated on 401 and preserves error state on 503 cold starts', async () => {
		const fetch401 = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ error: { code: 'unauthorized', message: 'Authentication is required.' } }, 401)
		);
		expect(await authStore.hydrateSession({ force: true, fetchImpl: fetch401 })).toBe(
			'unauthenticated'
		);
		expect(authStore.user).toBeNull();
		expect(authStore.lastErrorWakeable).toBe(false);
		expect(serverWakeupStore.isRecentlyReady()).toBe(true);

		const fetch503 = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse(
				{ error: { code: 'service_unavailable', message: 'Waking database.' } },
				503
			)
		);
		expect(await authStore.hydrateSession({ force: true, fetchImpl: fetch503 })).toBe('error');
		expect(authStore.lastErrorWakeable).toBe(true);
		expect(authStore.errorMessage).toContain('Waking database');
	});

	it('sends X-CSRF-Token on updateEmailNotifications and signOut', async () => {
		const fetchHydrate = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ user: SAMPLE_OWNER, csrf_token: 'csrf-abc-999' })
		);
		await authStore.hydrateSession({ force: true, fetchImpl: fetchHydrate });

		const fetchPatch = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ user: { ...SAMPLE_OWNER, email_notifications_enabled: false } })
		);
		const updated = await authStore.updateEmailNotifications(false, { fetchImpl: fetchPatch });
		expect(updated.email_notifications_enabled).toBe(false);
		const patchInit = fetchPatch.mock.calls[0]?.[1];
		expect(new Headers(patchInit?.headers).get(CSRF_HEADER_NAME)).toBe('csrf-abc-999');

		const fetchLogout = vi.fn<typeof fetch>().mockResolvedValueOnce(new Response(null, { status: 204 }));
		await authStore.signOut({ fetchImpl: fetchLogout });
		expect(authStore.status).toBe('unauthenticated');
		expect(authStore.user).toBeNull();
		expect(authStore.csrfToken).toBeNull();
		const logoutInit = fetchLogout.mock.calls[0]?.[1];
		expect(new Headers(logoutInit?.headers).get(CSRF_HEADER_NAME)).toBe('csrf-abc-999');
	});

	it('sends X-CSRF-Token on updateOnboarding and updates reactive user profile', async () => {
		const clientUser = {
			...SAMPLE_OWNER,
			global_role: 'client' as const,
			onboarding: {
				status: 'not_started' as const,
				current_step: null,
				tour_version: 1,
				completed_at: null
			}
		};
		const fetchHydrate = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ user: clientUser, csrf_token: 'csrf-onboard-123' })
		);
		await authStore.hydrateSession({ force: true, fetchImpl: fetchHydrate });

		const completedUser = {
			...clientUser,
			onboarding: {
				status: 'completed' as const,
				current_step: null,
				tour_version: 1,
				completed_at: '2026-12-23T05:00:00Z'
			}
		};
		const fetchPatch = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ user: completedUser })
		);
		const updated = await authStore.updateOnboarding(
			{ status: 'completed', tour_version: 1 },
			{ fetchImpl: fetchPatch }
		);
		expect(updated.onboarding?.status).toBe('completed');
		expect(authStore.user?.onboarding?.status).toBe('completed');
		const patchInit = fetchPatch.mock.calls[0]?.[1];
		expect(new Headers(patchInit?.headers).get(CSRF_HEADER_NAME)).toBe('csrf-onboard-123');
	});
});
