import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { requestsStore } from '$lib/stores/requests.svelte';
import type { ProjectRequest } from '$lib/types/domain';
import DeclineRequestDialog from './DeclineRequestDialog.svelte';

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: 'req-1',
		project_id: 'proj-1',
		submitted_by: 'client-1',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: '',
		title: 'Add custom PDF watermark',
		description: 'Watermark every exported invoice.',
		request_type: 'feature_request',
		reference_url: null,
		status: 'under_review',
		decline_reason: null,
		status_updated_by: null,
		status_updated_by_name: null,
		status_updated_at: null,
		withdrawn_at: null,
		comment_count: 0,
		can_edit: false,
		can_withdraw: false,
		created_at: '2026-12-22T01:00:00Z',
		updated_at: '2026-12-22T02:00:00Z',
		...overrides
	};
}

describe('DeclineRequestDialog', () => {
	beforeEach(() => {
		requestsStore.resetForTests();
		vi.restoreAllMocks();
	});

	it('requires a non-empty written explanation before allowing decline submission', async () => {
		const transitionSpy = vi.spyOn(requestsStore, 'transitionRequestStatus');
		render(DeclineRequestDialog, {
			open: true,
			projectId: 'proj-1',
			request: makeRequest()
		});

		const submitBtn = screen.getByRole('button', { name: 'Decline Request' }) as HTMLButtonElement;
		expect(submitBtn.disabled).toBe(true);

		const textarea = screen.getByLabelText(/reason for declining/i);
		await fireEvent.input(textarea, { target: { value: '    ' } });
		expect(submitBtn.disabled).toBe(true);
		expect(transitionSpy).not.toHaveBeenCalled();
	});

	it('submits trimmed decline_reason to transitionRequestStatus and invokes onDeclined', async () => {
		const updated = makeRequest({
			status: 'declined',
			decline_reason: 'PDF exports are handled externally in accounting.'
		});
		const transitionSpy = vi
			.spyOn(requestsStore, 'transitionRequestStatus')
			.mockResolvedValue(updated);
		const onDeclined = vi.fn();

		render(DeclineRequestDialog, {
			open: true,
			projectId: 'proj-1',
			request: makeRequest(),
			onDeclined
		});

		const textarea = screen.getByLabelText(/reason for declining/i);
		await fireEvent.input(textarea, {
			target: { value: '  PDF exports are handled externally in accounting.  ' }
		});

		const submitBtn = screen.getByRole('button', { name: 'Decline Request' }) as HTMLButtonElement;
		expect(submitBtn.disabled).toBe(false);
		await fireEvent.click(submitBtn);

		await waitFor(() => {
			expect(transitionSpy).toHaveBeenCalledWith('proj-1', 'req-1', {
				status: 'declined',
				decline_reason: 'PDF exports are handled externally in accounting.'
			});
			expect(onDeclined).toHaveBeenCalledWith(updated);
		});
	});
});
