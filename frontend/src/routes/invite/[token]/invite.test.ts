import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';

const mockGoto = vi.fn();
vi.mock('$app/navigation', () => ({
	goto: (...args: unknown[]) => mockGoto(...args)
}));

const mockParams = { token: 'a'.repeat(43) };
vi.mock('$app/state', () => ({
	page: {
		get params() {
			return mockParams;
		}
	}
}));

import InvitePage from './+page.svelte';

describe('/invite/[token] onboarding page', () => {
	beforeEach(() => {
		authStore.resetForTests();
		invitesStore.resetForTests();
		mockGoto.mockReset();
		mockParams.token = 'a'.repeat(43);
		delete (window as unknown as { turnstile?: unknown }).turnstile;
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
		delete (window as unknown as { turnstile?: unknown }).turnstile;
	});

	it('shows Google OAuth CTA preserving ?next=/invite/<token> for unauthenticated visitors with zero password fields', async () => {
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('unauthenticated');
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockResolvedValue({
			project_name: 'Inventory System',
			project_archived: false,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'unauthenticated',
			project_id: null
		});

		render(InvitePage);

		const cta = await screen.findByRole('link', {
			name: /continue with google to request access/i
		});
		expect(cta).toHaveAttribute(
			'href',
			`/api/auth/google/start?next=${encodeURIComponent(`/invite/${mockParams.token}`)}`
		);
		expect(document.querySelector('input[type="password"]')).toBeNull();
	});

	it('renders invalid/revoked invite state cleanly on 404', async () => {
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('unauthenticated');
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockRejectedValue(
			new ApiError(404, 'invite_not_found', 'Invalid invite')
		);

		render(InvitePage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Invite link unavailable' })).toBeInTheDocument();
		});
	});

	it('redirects approved members immediately to /projects/{project_id}', async () => {
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('authenticated');
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockResolvedValue({
			project_name: 'Inventory System',
			project_archived: false,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'member',
			project_id: 'proj-approved-1'
		});

		render(InvitePage);

		await vi.waitFor(() => {
			expect(mockGoto).toHaveBeenCalledWith('/projects/proj-approved-1', { replaceState: true });
		});
	});

	it('enforces Cloudflare Turnstile verification before enabling Request Access and transitions to Pending', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-client',
			email: 'sam@reqora.test',
			full_name: 'Sam Client',
			avatar_url: '',
			global_role: 'client',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('authenticated');
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockResolvedValue({
			project_name: 'Inventory System',
			project_archived: false,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'eligible',
			project_id: null
		});
		const submitSpy = vi.spyOn(invitesStore, 'submitAccessRequest').mockResolvedValue({
			id: 'ar-1',
			project_id: 'proj-1',
			project_name: 'Inventory System',
			user_id: 'u-client',
			email: 'sam@reqora.test',
			full_name: 'Sam Client',
			avatar_url: '',
			status: 'pending',
			reviewed_by: null,
			reviewed_at: null,
			created_at: '2026-12-22T00:05:00Z'
		});

		let verifyCallback: ((tok: string) => void) | undefined;
		(window as unknown as { turnstile?: unknown }).turnstile = {
			render: (_el: HTMLElement, opts: { callback?: (tok: string) => void }) => {
				verifyCallback = opts.callback;
				return 'widget-1';
			},
			reset: vi.fn(),
			remove: vi.fn()
		};

		render(InvitePage);

		const submitBtn = await screen.findByRole('button', {
			name: 'Request Access to Inventory System'
		});
		// Must stay disabled until Cloudflare Turnstile emits a verified token.
		expect(submitBtn).toBeDisabled();

		verifyCallback?.('turnstile-verified-token');
		await vi.waitFor(() => {
			expect(submitBtn).toBeEnabled();
		});

		await user.click(submitBtn);
		expect(submitSpy).toHaveBeenCalledWith(mockParams.token, 'turnstile-verified-token');

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Access Requested' })).toBeInTheDocument();
		});
	});
});
