import { cleanup, render, screen } from '@testing-library/svelte';
import { tick } from 'svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import LoginPage from './+page.svelte';

describe('/login page', () => {
	beforeEach(() => {
		authStore.resetForTests();
		authStore.status = 'unauthenticated';
	});

	afterEach(() => {
		cleanup();
		authStore.resetForTests();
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
});
