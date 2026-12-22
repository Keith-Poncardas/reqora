import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { requestsStore } from '$lib/stores/requests.svelte';
import type { ProjectRequest } from '$lib/types/domain';
import WithdrawRequestDialog from './WithdrawRequestDialog.svelte';

const SAMPLE_REQUEST: ProjectRequest = {
	id: 'req-wd-1',
	project_id: 'proj-1',
	submitted_by: 'user-1',
	submitted_by_name: 'Sam Client',
	submitted_by_avatar_url: '',
	title: 'Remove duplicate banner',
	description: 'Banner renders twice.',
	request_type: 'quick_fix',
	reference_url: null,
	status: 'submitted',
	decline_reason: null,
	status_updated_by: null,
	status_updated_at: null,
	withdrawn_at: null,
	comment_count: 0,
	can_edit: true,
	can_withdraw: true,
	created_at: '2026-12-22T03:00:00Z',
	updated_at: '2026-12-22T03:00:00Z'
};

describe('WithdrawRequestDialog', () => {
	beforeEach(() => {
		requestsStore.resetForTests();
		vi.restoreAllMocks();
	});

	it('confirms withdrawal via requestsStore.withdrawRequest and invokes onWithdrawn', async () => {
		const withdrawSpy = vi
			.spyOn(requestsStore, 'withdrawRequest')
			.mockResolvedValue({ ...SAMPLE_REQUEST, withdrawn_at: '2026-12-22T04:00:00Z' });
		const onWithdrawn = vi.fn();

		render(WithdrawRequestDialog, {
			open: true,
			projectId: 'proj-1',
			request: SAMPLE_REQUEST,
			onWithdrawn
		});

		expect(screen.getByText(/Remove duplicate banner/)).toBeInTheDocument();
		await fireEvent.click(screen.getByRole('button', { name: 'Withdraw Request' }));

		await waitFor(() => expect(withdrawSpy).toHaveBeenCalledWith('proj-1', 'req-wd-1'));
		expect(onWithdrawn).toHaveBeenCalledWith('req-wd-1');
	});
});
