import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { invitesStore } from '$lib/stores/invites.svelte';
import type { AccessRequest, Project } from '$lib/types/domain';
import PendingAccessRequestsCard from './PendingAccessRequestsCard.svelte';

const ACTIVE_PROJECT: Project = {
	id: 'proj-1',
	name: 'Inventory System',
	description: '',
	created_by: 'u-owner',
	archived_at: null,
	created_at: '2026-12-22T00:00:00Z',
	updated_at: '2026-12-22T00:00:00Z',
	my_role: 'developer',
	member_count: 2
};

const PENDING_FIXTURE: AccessRequest[] = [
	{
		id: 'ar-1',
		project_id: 'proj-1',
		project_name: 'Inventory System',
		user_id: 'u-c1',
		email: 'sam@reqora.test',
		full_name: 'Sam Client',
		avatar_url: '',
		status: 'pending',
		reviewed_by: null,
		reviewed_at: null,
		created_at: '2026-12-22T00:05:00Z'
	},
	{
		id: 'ar-2',
		project_id: 'proj-1',
		project_name: 'Inventory System',
		user_id: 'u-c2',
		email: 'pat@reqora.test',
		full_name: 'Pat Client',
		avatar_url: '',
		status: 'pending',
		reviewed_by: null,
		reviewed_at: null,
		created_at: '2026-12-22T00:06:00Z'
	}
];

describe('PendingAccessRequestsCard', () => {
	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('approves and declines pending requests and notifies parent on approval', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		vi.spyOn(invitesStore, 'fetchProjectAccessRequests').mockResolvedValue(PENDING_FIXTURE);
		const approveSpy = vi
			.spyOn(invitesStore, 'approveAccessRequest')
			.mockResolvedValue({ ...PENDING_FIXTURE[0], status: 'approved' });
		const declineSpy = vi
			.spyOn(invitesStore, 'declineAccessRequest')
			.mockResolvedValue({ ...PENDING_FIXTURE[1], status: 'declined' });
		const onApproved = vi.fn();

		render(PendingAccessRequestsCard, {
			props: { project: ACTIVE_PROJECT, onApproved }
		});

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
			expect(screen.getByText('Pat Client')).toBeInTheDocument();
		});

		await user.click(screen.getByRole('button', { name: 'Approve Sam Client' }));
		expect(approveSpy).toHaveBeenCalledWith('proj-1', 'ar-1');
		expect(onApproved).toHaveBeenCalledTimes(1);
		await vi.waitFor(() => {
			expect(screen.queryByText('Sam Client')).toBeNull();
		});

		await user.click(screen.getByRole('button', { name: 'Decline Pat Client' }));
		expect(declineSpy).toHaveBeenCalledWith('proj-1', 'ar-2');
		await vi.waitFor(() => {
			expect(screen.queryByText('Pat Client')).toBeNull();
		});
	});
});
