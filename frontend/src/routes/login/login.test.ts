import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { tick } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';
import LoginPage from './+page.svelte';

describe('/login page', () => {
	beforeEach(() => {
		authStore.resetForTests();
		serverWakeupStore.resetForTests();
		authStore.status = 'unauthenticated';
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
		authStore.resetForTests();
		serverWakeupStore.resetForTests();
	});

	it('renders minimal sign-in card with logo, heading, 1-line subtitle, Google CTA, and zero footer or password inputs', () => {
		const { container } = render(LoginPage, {
			props: { initialSearch: '?next=%2Finvite%2Fproject-abc' }
		});

		expect(container.querySelector('[data-slot="reqora-logo"]')).not.toBeNull();
		expect(screen.getByRole('heading', { level: 1, name: 'Sign in to Reqora' })).toBeInTheDocument();
		expect(screen.getByText('Continue to your project workspace.')).toBeInTheDocument();
		const googleLink = screen.getByRole('link', { name: /continue with google/i });
		expect(googleLink).toHaveAttribute('href', '/api/auth/google/start?next=%2Finvite%2Fproject-abc');

		// Footer OAuth disclaimer and verbose multi-line subtitle must remain removed (FIX-002).
		expect(screen.queryByText(/access is granted exclusively/i)).toBeNull();
		expect(screen.queryByText(/sync automatically from google/i)).toBeNull();
		expect(screen.queryByText(/track project requests, kanban progress/i)).toBeNull();

		// Hard invariants: zero password, email, or file inputs on /login.
		expect(container.querySelector('input[type="password"]')).toBeNull();
		expect(container.querySelector('input[type="email"]')).toBeNull();
		expect(container.querySelector('input[type="file"]')).toBeNull();
	});

	it('maps allowlisted error codes safely and ignores arbitrary reflected query values', () => {
		render(LoginPage, {
			props: { initialSearch: '?error=oauth_cancelled&next=https://evil.example.com' }
		});

		const alert = screen.getByRole('alert');
		expect(alert).toHaveTextContent(/google sign-in was cancelled/i);
		expect(screen.getByRole('link', { name: /continue with google/i })).toHaveAttribute(
			'href',
			'/api/auth/google/start'
		);

		cleanup();

		render(LoginPage, {
			props: { initialSearch: '?error=<script>alert(1)</script>' }
		});
		expect(screen.queryByRole('alert')).toBeNull();
	});

	it('redirects already-authenticated users to the sanitized next path', async () => {
		const onNavigate = vi.fn();
		authStore.status = 'authenticated';
		authStore.user = {
			id: '0194b1a2-0000-7000-8000-000000000001',
			email: 'owner@reqora.test',
			full_name: 'Keith Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-21T12:00:00Z'
		};

		render(LoginPage, {
			props: { initialSearch: '?next=%2Fprojects%2F123', onNavigate }
		});
		await tick();

		expect(onNavigate).toHaveBeenCalledWith('/projects/123');
	});

	it('wakes the backend before redirecting when clicking Continue with Google on an unconfirmed/cold instance', async () => {
		const user = userEvent.setup();
		const onGoogleRedirect = vi.fn();
		const ensureSpy = vi
			.spyOn(serverWakeupStore, 'ensureBackendReady')
			.mockResolvedValue('ready');

		render(LoginPage, {
			props: { initialSearch: '?next=%2Fprojects%2F123', onGoogleRedirect }
		});

		await user.click(screen.getByRole('link', { name: /continue with google/i }));
		expect(ensureSpy).toHaveBeenCalledTimes(1);
		await vi.waitFor(() => {
			expect(onGoogleRedirect).toHaveBeenCalledWith('/api/auth/google/start?next=%2Fprojects%2F123');
		});
	});

	it('automatically wakes a sleeping backend on /login initial hydration error and reveals sign-in card once ready', async () => {
		authStore.resetForTests(); // status = 'loading'
		let authCalls = 0;
		const fetchMock = vi.fn<typeof fetch>((input) => {
			const url = String(input);
			if (url === '/api/auth/me') {
				authCalls++;
				if (authCalls === 1) {
					return Promise.resolve(new Response('Bad Gateway', { status: 502 }));
				}
				return Promise.resolve(
					new Response(
						JSON.stringify({ error: { code: 'unauthorized', message: 'Auth required.' } }),
						{ status: 401, headers: { 'content-type': 'application/json' } }
					)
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
			return Promise.reject(new Error(`Unexpected URL: ${url}`));
		});

		const origFetch = globalThis.fetch;
		globalThis.fetch = fetchMock;
		try {
			render(LoginPage, { props: { initialSearch: '' } });
			await vi.waitFor(() => {
				expect(authCalls).toBe(2);
				expect(serverWakeupStore.isRecentlyReady()).toBe(true);
			});
			expect(
				screen.getByRole('heading', { level: 1, name: 'Sign in to Reqora' })
			).toBeInTheDocument();
		} finally {
			globalThis.fetch = origFetch;
		}
	});

	it('stops cleanly on /login error state if /api/healthz is 200 while /api/auth/me keeps returning 503', async () => {
		authStore.resetForTests();
		let authCalls = 0;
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
			render(LoginPage, { props: { initialSearch: '' } });
			await vi.waitFor(() => {
				expect(
					screen.getByRole('heading', { name: 'Connection unavailable' })
				).toBeInTheDocument();
			});
			await tick();
			expect(authCalls).toBe(2);
		} finally {
			globalThis.fetch = origFetch;
		}
	});
});
