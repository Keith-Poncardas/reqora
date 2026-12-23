import { cleanup, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { AccessRequest } from '$lib/types/domain';

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

import ApprovalsPage from './+page.svelte';

const PENDING_ITEM: AccessRequest = {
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
};

describe('Cross-project Access Requests page (/admin/approvals)', () => {
	beforeEach(() => {
		authStore.resetForTests();
		projectsStore.resetForTests();
		invitesStore.resetForTests();
		projectsStore.loaded = true;
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('blocks Clients with Developer or Owner access required state', async () => {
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
		const loadSpy = vi.spyOn(invitesStore, 'loadPendingApprovals');

		render(ApprovalsPage);

		await vi.waitFor(() => {
			expect(
				screen.getByRole('heading', { name: 'Developer or Owner access required' })
			).toBeInTheDocument();
		});
		expect(loadSpy).not.toHaveBeenCalled();
	});

	it('allows assigned Developers to approve pending requests across projects', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-dev',
			email: 'maya@reqora.test',
			full_name: 'Maya Dev',
			avatar_url: '',
			global_role: 'developer',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};

		vi.spyOn(invitesStore, 'loadPendingApprovals').mockImplementation(async () => {
			invitesStore.pendingRequests = [PENDING_ITEM];
			invitesStore.pendingCount = 1;
			invitesStore.pendingLoaded = true;
			return [PENDING_ITEM];
		});
		const approveSpy = vi
			.spyOn(invitesStore, 'approveAccessRequest')
			.mockImplementation(async () => {
				invitesStore.pendingRequests = [];
				invitesStore.pendingCount = 0;
				return { ...PENDING_ITEM, status: 'approved' };
			});

		render(ApprovalsPage);

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});

		await user.click(screen.getByRole('button', { name: 'Approve Sam Client' }));
		expect(approveSpy).toHaveBeenCalledWith('proj-1', 'ar-1');
	});

	it('marks the Access Requests sidebar navigation item as active on /admin/approvals', async () => {
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-owner',
			email: 'owner@reqora.test',
			full_name: 'Sam Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};

		vi.spyOn(invitesStore, 'loadPendingApprovals').mockImplementation(async () => {
			invitesStore.pendingRequests = [PENDING_ITEM];
			invitesStore.pendingCount = 1;
			invitesStore.pendingLoaded = true;
			return [PENDING_ITEM];
		});

		const { container } = render(ApprovalsPage);

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});

		const desktopSidebar = container.querySelector('[data-slot="desktop-sidebar"]') as HTMLElement;
		expect(desktopSidebar).not.toBeNull();

		const approvalsNav = within(desktopSidebar).getByRole('button', { name: /Access Requests/i });
		expect(approvalsNav).toHaveAttribute('aria-current', 'page');
		expect(approvalsNav).toHaveClass('bg-muted', 'font-medium', 'text-foreground');

		expect(
			within(desktopSidebar).getByRole('button', { name: 'Team & Developers' })
		).not.toHaveAttribute('aria-current');
		expect(
			within(desktopSidebar).getByRole('button', { name: 'Audit Logs' })
		).not.toHaveAttribute('aria-current');
	});
});
