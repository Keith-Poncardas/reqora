import { cleanup, render, screen } from '@testing-library/svelte';
import { createRawSnippet, tick } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import AuthGuard from './AuthGuard.svelte';

const protectedSnippet = createRawSnippet(() => ({
	render: () => '<div data-testid="protected-content">Secret Workspace</div>'
}));

describe('AuthGuard', () => {
	beforeEach(() => {
		authStore.resetForTests();
	});

	afterEach(() => {
		cleanup();
		authStore.resetForTests();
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

	it('shows a non-destructive Waking server retry UI on transient 5xx/network errors without polling loop', async () => {
		const fetchFail = vi.fn<typeof fetch>().mockRejectedValue(new TypeError('Failed to fetch'));
		const origFetch = globalThis.fetch;
		globalThis.fetch = fetchFail;
		try {
			render(AuthGuard, {
				props: { children: protectedSnippet }
			});
			await vi.waitFor(() => {
				expect(screen.getByRole('heading', { name: 'Waking server' })).toBeInTheDocument();
			});
			await tick();
			// Must attempt hydration exactly once on mount, not re-trigger in an infinite loop on error.
			expect(fetchFail).toHaveBeenCalledTimes(1);
			expect(screen.getByRole('button', { name: /retry connection/i })).toBeInTheDocument();
		} finally {
			globalThis.fetch = origFetch;
		}
	});

	it('renders protected children once authenticated', async () => {
		authStore.status = 'authenticated';
		authStore.user = {
			id: '0194b1a2-0000-7000-8000-000000000001',
			email: 'dev@reqora.test',
			full_name: 'Maya Dev',
			avatar_url: '',
			global_role: 'developer',
			email_notifications_enabled: true,
			created_at: '2026-12-21T12:00:00Z'
		};

		render(AuthGuard, {
			props: { children: protectedSnippet }
		});
		await tick();

		expect(screen.getByTestId('protected-content')).toHaveTextContent('Secret Workspace');
	});
});
