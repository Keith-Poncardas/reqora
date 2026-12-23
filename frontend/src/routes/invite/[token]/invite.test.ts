import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import { realtimeStore, type WSEventListener } from '$lib/stores/realtime.svelte';
import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';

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
		projectsStore.resetForTests();
		realtimeStore.resetForTests();
		serverWakeupStore.resetForTests();
		mockGoto.mockReset();
		mockParams.token = 'a'.repeat(43);
		delete (window as unknown as { turnstile?: unknown }).turnstile;
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
		realtimeStore.resetForTests();
		projectsStore.resetForTests();
		serverWakeupStore.resetForTests();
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
		vi.spyOn(realtimeStore, 'connect').mockImplementation(() => {});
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
			name: 'Request Access'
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

	it('automatically wakes a sleeping backend on 503 invite load and retries seamlessly', async () => {
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('unauthenticated');
		const previewSpy = vi
			.spyOn(invitesStore, 'fetchInvitePreview')
			.mockRejectedValueOnce(new ApiError(503, 'http_error', 'Service unavailable'))
			.mockResolvedValueOnce({
				project_name: 'Inventory System',
				project_archived: false,
				turnstile_site_key: '1x00000000000000000000AA',
				viewer_state: 'unauthenticated',
				project_id: null
			});
		const wakeupSpy = vi
			.spyOn(serverWakeupStore, 'ensureBackendReady')
			.mockResolvedValue('ready');

		render(InvitePage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Join Inventory System' })).toBeInTheDocument();
		});
		expect(wakeupSpy).toHaveBeenCalledWith({ startInWaking: true });
		expect(previewSpy).toHaveBeenCalledTimes(2);
	});

	it('connects realtimeStore while pending and auto-navigates to the project on real-time approval', async () => {
		const listeners = new Map<string, Set<WSEventListener>>();
		const connectSpy = vi.spyOn(realtimeStore, 'connect').mockImplementation(() => {});
		vi.spyOn(realtimeStore, 'onEvent').mockImplementation((eventType, listener) => {
			let set = listeners.get(eventType);
			if (!set) {
				set = new Set();
				listeners.set(eventType, set);
			}
			set.add(listener);
			return () => {
				set?.delete(listener);
			};
		});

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
		vi.spyOn(invitesStore, 'fetchInvitePreview')
			.mockResolvedValueOnce({
				project_name: 'Inventory System',
				project_archived: false,
				turnstile_site_key: '1x00000000000000000000AA',
				viewer_state: 'pending',
				project_id: null
			})
			.mockResolvedValueOnce({
				project_name: 'Inventory System',
				project_archived: false,
				turnstile_site_key: '1x00000000000000000000AA',
				viewer_state: 'member',
				project_id: 'proj-live-1'
			});
		const loadProjectsSpy = vi.spyOn(projectsStore, 'loadProjects').mockResolvedValue([]);

		render(InvitePage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Access Requested' })).toBeInTheDocument();
		});
		expect(connectSpy).toHaveBeenCalledTimes(1);

		// Simulate real-time project.access_granted pushed from server.
		for (const fn of listeners.get('project.access_granted') ?? []) {
			fn({
				type: 'project.access_granted',
				project_id: 'proj-live-1',
				timestamp: '2026-12-23T05:05:00Z',
				payload: {
					project_id: 'proj-live-1',
					project_name: 'Inventory System',
					request_id: 'ar-1'
				}
			});
		}

		await vi.waitFor(() => {
			expect(loadProjectsSpy).toHaveBeenCalledWith({ force: true });
			expect(mockGoto).toHaveBeenCalledWith('/projects/proj-live-1', { replaceState: true });
		});
	});

	it('updates the pending invite card in place when declined in real time', async () => {
		const listeners = new Map<string, Set<WSEventListener>>();
		vi.spyOn(realtimeStore, 'connect').mockImplementation(() => {});
		vi.spyOn(realtimeStore, 'onEvent').mockImplementation((eventType, listener) => {
			let set = listeners.get(eventType);
			if (!set) {
				set = new Set();
				listeners.set(eventType, set);
			}
			set.add(listener);
			return () => {
				set?.delete(listener);
			};
		});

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
		vi.spyOn(invitesStore, 'fetchInvitePreview')
			.mockResolvedValueOnce({
				project_name: 'Inventory System',
				project_archived: false,
				turnstile_site_key: '1x00000000000000000000AA',
				viewer_state: 'pending',
				project_id: null
			})
			.mockResolvedValueOnce({
				project_name: 'Inventory System',
				project_archived: false,
				turnstile_site_key: '1x00000000000000000000AA',
				viewer_state: 'declined',
				project_id: null
			});

		render(InvitePage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Access Requested' })).toBeInTheDocument();
		});

		for (const fn of listeners.get('access_request.updated') ?? []) {
			fn({
				type: 'access_request.updated',
				project_id: 'proj-live-1',
				timestamp: '2026-12-23T05:06:00Z',
				payload: {
					request_id: 'ar-1',
					project_id: 'proj-live-1',
					project_name: 'Inventory System',
					user_id: 'u-client',
					status: 'declined'
				}
			});
		}

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Access Not Approved' })).toBeInTheDocument();
		});
		expect(mockGoto).not.toHaveBeenCalled();
	});

	it('uses static "Request Access" label and responsive wrapping for long project titles across invite states', async () => {
		const longProjectName = 'Unilevel Membership & Direct-Selling E-Commerce Platform';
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
			project_name: longProjectName,
			project_archived: false,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'eligible',
			project_id: null
		});
		(window as unknown as { turnstile?: unknown }).turnstile = {
			render: () => 'widget-long',
			reset: vi.fn(),
			remove: vi.fn()
		};

		render(InvitePage);

		const heading = await screen.findByRole('heading', {
			name: `Request access to ${longProjectName}`
		});
		expect(heading).toHaveClass('break-words');

		const submitBtn = screen.getByRole('button', { name: 'Request Access' });
		expect(submitBtn.textContent?.trim()).toBe('Request Access');
		expect(submitBtn.textContent).not.toContain(longProjectName);
		expect(submitBtn).toHaveClass('h-auto', 'min-h-10', 'w-full', 'whitespace-normal', 'text-center');
		expect(submitBtn).not.toHaveClass('whitespace-nowrap');
		expect(submitBtn).not.toHaveClass('h-10');

		cleanup();

		// Unauthenticated state preserves full title in heading with break-words and safe CTA wrapping.
		vi.spyOn(authStore, 'hydrateSession').mockResolvedValue('unauthenticated');
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockResolvedValue({
			project_name: longProjectName,
			project_archived: false,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'unauthenticated',
			project_id: null
		});

		render(InvitePage);

		const joinHeading = await screen.findByRole('heading', {
			name: `Join ${longProjectName}`
		});
		expect(joinHeading).toHaveClass('break-words');

		const googleCta = screen.getByRole('link', {
			name: /continue with google to request access/i
		});
		expect(googleCta).toHaveClass('h-auto', 'min-h-10', 'w-full', 'whitespace-normal', 'text-center');
		expect(googleCta).not.toHaveClass('whitespace-nowrap');

		cleanup();

		// Archived state heading wraps cleanly for long project names.
		vi.spyOn(invitesStore, 'fetchInvitePreview').mockResolvedValue({
			project_name: longProjectName,
			project_archived: true,
			turnstile_site_key: '1x00000000000000000000AA',
			viewer_state: 'project_archived',
			project_id: null
		});

		render(InvitePage);

		const archivedHeading = await screen.findByRole('heading', {
			name: longProjectName
		});
		expect(archivedHeading).toHaveClass('break-words');
	});
});
