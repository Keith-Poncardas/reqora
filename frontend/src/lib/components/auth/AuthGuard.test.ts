import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { createRawSnippet, tick } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';
import AuthGuard from './AuthGuard.svelte';

const protectedSnippet = createRawSnippet(() => ({
	render: () => '<div data-testid="protected-content">Secret Workspace</div>'
}));

const SAMPLE_USER = {
	id: '0194b1a2-0000-7000-8000-000000000001',
	email: 'dev@reqora.test',
	full_name: 'Maya Dev',
	avatar_url: '',
	global_role: 'developer' as const,
	email_notifications_enabled: true,
	created_at: '2026-12-21T12:00:00Z'
};

describe('AuthGuard', () => {
	beforeEach(() => {
		authStore.resetForTests();
		serverWakeupStore.resetForTests();
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
		authStore.resetForTests();
		serverWakeupStore.resetForTests();
	});

	it('renders the unified minimal monochrome Reqora page loader while session hydration is in progress', () => {
		const hydrateSpy = vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('loading');

		const { container } = render(AuthGuard, {
			props: { children: protectedSnippet }
		});

		const loader = screen.getByLabelText('Loading Reqora workspace');
		expect(loader).toBeInTheDocument();
		expect(loader).toHaveAttribute('aria-busy', 'true');
		expect(loader).toHaveAttribute('data-slot', 'auth-loading-loader');
		expect(container.querySelector('[data-slot="reqora-logo"]')).not.toBeNull();
		expect(container.querySelector('.reqora-loader-bar')).not.toBeNull();
		expect(container.querySelector('[data-slot="auth-loading-skeleton"]')).toBeNull();
		expect(screen.queryByText(/loading reqora/i)).toBeNull();
		expect(screen.queryByTestId('protected-content')).toBeNull();
		hydrateSpy.mockRestore();
	});

	it('redirects unauthenticated visitors to /login?next=<encodedPath>', async () => {
		const onNavigate = vi.fn();
		authStore.status = 'unauthenticated';

		render(AuthGuard, {
			props: {
				currentPath: '/projects/abc?tab=board',
				onNavigate,
				children: protectedSnippet
			}
		});
		await tick();

		expect(onNavigate).toHaveBeenCalledWith('/login?next=%2Fprojects%2Fabc%3Ftab%3Dboard');
		expect(screen.queryByTestId('protected-content')).toBeNull();
	});

	it('automatically wakes a sleeping backend via serverWakeupStore and enters workspace with zero clicks', async () => {
		let authCalls = 0;
		const fetchMock = vi.fn<typeof fetch>((input) => {
			const url = String(input);
			if (url === '/api/auth/me') {
				authCalls++;
				if (authCalls === 1) {
					return Promise.reject(new TypeError('Failed to fetch'));
				}
				return Promise.resolve(
					new Response(JSON.stringify({ user: SAMPLE_USER, csrf_token: 'csrf-ready' }), {
						status: 200,
						headers: { 'content-type': 'application/json' }
					})
				);
			}
			if (url === '/api/healthz') {
				return Promise.resolve(
					new Response(JSON.stringify({ status: 'ok', database: 'ok' }), {
						status: 200,
						headers: { 'content-type': 'application/json' }
					})
				);
			}
			return Promise.reject(new Error(`Unexpected fetch URL: ${url}`));
		});

		const origFetch = globalThis.fetch;
		globalThis.fetch = fetchMock;
		try {
			render(AuthGuard, {
				props: { children: protectedSnippet }
			});

			await vi.waitFor(() => {
				expect(screen.getByTestId('protected-content')).toHaveTextContent('Secret Workspace');
			});
			expect(authCalls).toBe(2);
			expect(
				fetchMock.mock.calls.filter(([url]) => String(url) === '/api/healthz').length
			).toBe(1);
		} finally {
			globalThis.fetch = origFetch;
		}
	});

	it('displays calm recovery error UI after wake-up timeout and retries automatically on Try Again', async () => {
		const user = userEvent.setup();
		const ensureSpy = vi
			.spyOn(serverWakeupStore, 'ensureBackendReady')
			.mockImplementation(async () => {
				serverWakeupStore.phase = 'error';
				serverWakeupStore.errorMessage =
					"We couldn't connect right now. Please try again in a moment.";
				return 'error';
			});
		const retrySpy = vi.spyOn(serverWakeupStore, 'retry').mockImplementation(async () => {
			serverWakeupStore.phase = 'ready';
			serverWakeupStore.errorMessage = null;
			return 'ready';
		});

		let authCalls = 0;
		const fetchMock = vi.fn<typeof fetch>((input) => {
			if (String(input) === '/api/auth/me') {
				authCalls++;
				if (authCalls === 1) {
					return Promise.reject(new TypeError('Failed to fetch'));
				}
				return Promise.resolve(
					new Response(JSON.stringify({ user: SAMPLE_USER, csrf_token: 'csrf-ok' }), {
						status: 200,
						headers: { 'content-type': 'application/json' }
					})
				);
			}
			return Promise.reject(new Error('Unexpected fetch'));
		});

		const origFetch = globalThis.fetch;
		globalThis.fetch = fetchMock;
		try {
			render(AuthGuard, {
				props: { children: protectedSnippet }
			});

			await vi.waitFor(() => {
				expect(
					screen.getByRole('heading', { name: 'Connection unavailable' })
				).toBeInTheDocument();
			});
			expect(ensureSpy).toHaveBeenCalledTimes(1);

			await user.click(screen.getByRole('button', { name: /try again/i }));
			expect(retrySpy).toHaveBeenCalledTimes(1);

			await vi.waitFor(() => {
				expect(screen.getByTestId('protected-content')).toHaveTextContent('Secret Workspace');
			});
		} finally {
			globalThis.fetch = origFetch;
		}
	});

	it('stops after a single wake-up re-hydration attempt when /api/healthz is 200 but /api/auth/me stays 503 (prevents 429 retry loop)', async () => {
		let authCalls = 0;
		let healthCalls = 0;
		const fetchMock = vi.fn<typeof fetch>((input) => {
			const url = String(input);
			if (url === '/api/auth/me') {
				authCalls++;
				return Promise.resolve(
					new Response(
						JSON.stringify({
							error: {
								code: 'service_unavailable',
								message: 'Authentication service is temporarily unavailable. Please try again.'
							}
						}),
						{ status: 503, headers: { 'content-type': 'application/json' } }
					)
				);
			}
			if (url === '/api/healthz') {
				healthCalls++;
				return Promise.resolve(
					new Response(JSON.stringify({ status: 'ok', database: 'ok' }), {
						status: 200,
						headers: { 'content-type': 'application/json' }
					})
				);
			}
			return Promise.reject(new Error(`Unexpected URL: ${url}`));
		});

		const origFetch = globalThis.fetch;
		globalThis.fetch = fetchMock;
		try {
			render(AuthGuard, {
				props: { children: protectedSnippet }
			});

			await vi.waitFor(() => {
				expect(
					screen.getByRole('heading', { name: 'Connection unavailable' })
				).toBeInTheDocument();
			});
			await tick();
			expect(authCalls).toBe(2);
			expect(healthCalls).toBe(1);
			expect(
				screen.getByText(/authentication service is temporarily unavailable/i)
			).toBeInTheDocument();
		} finally {
			globalThis.fetch = origFetch;
		}
	});

	it('renders protected children once authenticated', async () => {
		authStore.status = 'authenticated';
		authStore.user = SAMPLE_USER;

		render(AuthGuard, {
			props: { children: protectedSnippet }
		});
		await tick();

		expect(screen.getByTestId('protected-content')).toHaveTextContent('Secret Workspace');
	});
});
