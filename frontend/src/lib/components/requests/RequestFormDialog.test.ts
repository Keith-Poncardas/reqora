import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { requestsStore } from '$lib/stores/requests.svelte';
import type { ProjectRequest } from '$lib/types/domain';
import RequestFormDialog from './RequestFormDialog.svelte';

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: 'req-1',
		project_id: 'proj-1',
		submitted_by: 'user-1',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: '',
		title: 'Existing bug',
		description: 'Initial **description**',
		request_type: 'bug_report',
		reference_url: 'https://app.example.com/page',
		status: 'submitted',
		decline_reason: null,
		status_updated_by: null,
		status_updated_at: null,
		withdrawn_at: null,
		comment_count: 0,
		can_edit: true,
		can_withdraw: true,
		created_at: '2026-12-22T03:00:00Z',
		updated_at: '2026-12-22T03:00:00Z',
		...overrides
	};
}

describe('RequestFormDialog', () => {
	beforeEach(() => {
		requestsStore.resetForTests();
		vi.restoreAllMocks();
	});

	it('renders all 6 request types with zero priority/urgency or file-upload controls', () => {
		render(RequestFormDialog, { open: true, projectId: 'proj-1' });

		expect(screen.getByRole('radio', { name: 'Bug Report' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Feature Request' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Quick Fix' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Improvement' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'General Concern' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Other' })).toBeInTheDocument();

		// Hard domain invariants: zero priority/urgency or file-upload controls.
		expect(screen.queryByLabelText(/priority|urgency|severity/i)).toBeNull();
		expect(document.querySelector('input[type="file"]')).toBeNull();
	});

	it('blocks invalid non-http(s) reference URLs inline and renders safe Markdown preview', async () => {
		const createSpy = vi.spyOn(requestsStore, 'createRequest');
		render(RequestFormDialog, { open: true, projectId: 'proj-1' });

		await fireEvent.input(screen.getByLabelText('Title'), {
			target: { value: 'Broken export' }
		});
		await fireEvent.input(screen.getByLabelText('Description'), {
			target: { value: '<script>alert(1)</script>Check **CSV** [bad](javascript:alert(1))' }
		});

		// Switch to Preview tab and assert XSS payload is stripped/neutralized.
		await fireEvent.click(screen.getByRole('tab', { name: 'Preview' }));
		expect(document.querySelector('script')).toBeNull();
		expect(screen.getByText('CSV').tagName).toBe('STRONG');
		expect(screen.queryByRole('link', { name: 'bad' })).toBeNull();

		await fireEvent.input(screen.getByLabelText('Reference URL (optional)'), {
			target: { value: 'javascript:alert(1)' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Submit Request' }));

		expect(screen.getByRole('alert')).toHaveTextContent(/http:\/\/ or https:\/\//i);
		expect(createSpy).not.toHaveBeenCalled();
	});

	it('submits create payload without priority fields and supports edit mode', async () => {
		const saved = makeRequest({ id: 'req-created', title: 'Add keyboard shortcut', request_type: 'feature_request' });
		const createSpy = vi.spyOn(requestsStore, 'createRequest').mockResolvedValue(saved);
		const onSaved = vi.fn();

		const { unmount } = render(RequestFormDialog, {
			open: true,
			projectId: 'proj-1',
			onSaved
		});

		await fireEvent.click(screen.getByRole('radio', { name: 'Feature Request' }));
		await fireEvent.input(screen.getByLabelText('Title'), {
			target: { value: 'Add keyboard shortcut' }
		});
		await fireEvent.input(screen.getByLabelText('Description'), {
			target: { value: 'Press `N` to create a request.' }
		});
		await fireEvent.input(screen.getByLabelText('Reference URL (optional)'), {
			target: { value: 'https://app.example.com/board' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Submit Request' }));

		await waitFor(() => expect(createSpy).toHaveBeenCalledOnce());
		expect(createSpy).toHaveBeenCalledWith('proj-1', {
			title: 'Add keyboard shortcut',
			description: 'Press `N` to create a request.',
			request_type: 'feature_request',
			reference_url: 'https://app.example.com/board'
		});
		expect(onSaved).toHaveBeenCalledWith(saved);
		unmount();

		// Edit mode hydrates fields and calls updateRequest.
		const existing = makeRequest();
		const updated = makeRequest({ title: 'Updated bug' });
		const updateSpy = vi.spyOn(requestsStore, 'updateRequest').mockResolvedValue(updated);

		render(RequestFormDialog, {
			open: true,
			projectId: 'proj-1',
			editingRequest: existing
		});

		expect(screen.getByDisplayValue('Existing bug')).toBeInTheDocument();
		await fireEvent.input(screen.getByLabelText('Title'), {
			target: { value: 'Updated bug' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		await waitFor(() => expect(updateSpy).toHaveBeenCalledOnce());
		expect(updateSpy).toHaveBeenCalledWith('proj-1', 'req-1', {
			title: 'Updated bug',
			description: 'Initial **description**',
			request_type: 'bug_report',
			reference_url: 'https://app.example.com/page'
		});
	});
});
