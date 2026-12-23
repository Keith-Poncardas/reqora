import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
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

	afterEach(() => {
		cleanup();
	});

	it('renders all 6 request types, minimal 6-tool Rich Text Editor without Write/Preview tabs, and zero priority or file-upload controls', () => {
		render(RequestFormDialog, { open: true, projectId: 'proj-1' });

		expect(screen.getByRole('radio', { name: 'Bug Report' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Feature Request' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Quick Fix' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Improvement' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'General Concern' })).toBeInTheDocument();
		expect(screen.getByRole('radio', { name: 'Other' })).toBeInTheDocument();

		// Write / Preview tabs removed in favor of inline Rich Text Editor.
		expect(screen.queryByRole('tab', { name: 'Write' })).toBeNull();
		expect(screen.queryByRole('tab', { name: 'Preview' })).toBeNull();

		const toolbar = screen.getByRole('toolbar', { name: 'Text formatting' });
		expect(within(toolbar).getAllByRole('button')).toHaveLength(6);
		expect(screen.getByRole('textbox', { name: 'Description' })).toHaveAttribute(
			'id',
			'request-form-description'
		);

		// Hard domain invariants: zero priority/urgency or file-upload controls.
		expect(screen.queryByLabelText(/priority|urgency|severity/i)).toBeNull();
		expect(document.querySelector('input[type="file"]')).toBeNull();
	});

	it('opens the Request Type help Popover on hover and click with everyday explanations for all 6 categories', async () => {
		render(RequestFormDialog, { open: true, projectId: 'proj-1' });

		const helpBtn = screen.getByRole('button', { name: /what do the request types mean/i });
		expect(helpBtn).toBeInTheDocument();

		// Hover opens the popover via pointerenter.
		await fireEvent.pointerEnter(helpBtn, { pointerType: 'mouse' });
		const hoverPopover = await waitFor(() => {
			const el = document.querySelector('[data-slot="popover-content"]') as HTMLElement | null;
			expect(el).not.toBeNull();
			return el!;
		});

		expect(
			within(hoverPopover).getByText(
				"Something isn't working properly, looks broken, or shows an error."
			)
		).toBeInTheDocument();
		expect(
			within(hoverPopover).getByText(
				"A brand-new capability or page you'd like added to the project."
			)
		).toBeInTheDocument();
		expect(
			within(hoverPopover).getByText(
				'A small, fast adjustment like fixing a typo, label, or minor detail.'
			)
		).toBeInTheDocument();
		expect(
			within(hoverPopover).getByText('Making an existing feature easier, faster, or better to use.')
		).toBeInTheDocument();
		expect(
			within(hoverPopover).getByText(
				"A question, worry, or feedback that isn't a specific bug or new feature."
			)
		).toBeInTheDocument();
		expect(
			within(hoverPopover).getByText("Anything else that doesn't neatly fit the categories above.")
		).toBeInTheDocument();

		// Clicking pins it open, clicking again closes it cleanly.
		await fireEvent.click(helpBtn);
		expect(document.querySelector('[data-slot="popover-content"]')).not.toBeNull();

		await fireEvent.click(helpBtn);
		await waitFor(() => {
			expect(document.querySelector('[data-slot="popover-content"]')).toBeNull();
		});
	});

	it('blocks invalid non-http(s) reference URLs inline and neutralizes unsafe content on Edit hydration', async () => {
		const createSpy = vi.spyOn(requestsStore, 'createRequest');
		render(RequestFormDialog, {
			open: true,
			projectId: 'proj-1',
			editingRequest: makeRequest({
				description: '<script>alert(1)</script>Check **CSV** [bad](javascript:alert(1))'
			})
		});

		const editor = screen.getByRole('textbox', { name: 'Description' });
		expect(document.querySelector('script')).toBeNull();
		expect(within(editor).getByText('CSV').tagName).toBe('STRONG');
		expect(editor.querySelector('a')).toBeNull();

		await fireEvent.input(screen.getByLabelText('Reference URL (optional)'), {
			target: { value: 'javascript:alert(1)' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }));

		expect(screen.getByRole('alert')).toHaveTextContent(/http:\/\/ or https:\/\//i);
		expect(createSpy).not.toHaveBeenCalled();
	});

	it('submits formatted Rich Text Editor content as canonical Markdown and preserves Edit mode hydration', async () => {
		const saved = makeRequest({
			id: 'req-created',
			title: 'Add keyboard shortcut',
			request_type: 'feature_request'
		});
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

		const editor = screen.getByRole('textbox', { name: 'Description' });
		const p = document.createElement('p');
		p.appendChild(document.createTextNode('Press '));
		const strong = document.createElement('strong');
		strong.textContent = 'N';
		p.appendChild(strong);
		p.appendChild(document.createTextNode(' to create a request.'));
		editor.replaceChildren(p);
		await fireEvent.input(editor);

		await fireEvent.input(screen.getByLabelText('Reference URL (optional)'), {
			target: { value: 'https://app.example.com/board' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Submit Request' }));

		await waitFor(() => expect(createSpy).toHaveBeenCalledOnce());
		expect(createSpy).toHaveBeenCalledWith('proj-1', {
			title: 'Add keyboard shortcut',
			description: 'Press **N** to create a request.',
			request_type: 'feature_request',
			reference_url: 'https://app.example.com/board'
		});
		expect(onSaved).toHaveBeenCalledWith(saved);
		unmount();

		// Edit mode hydrates formatted Markdown and calls updateRequest cleanly.
		const existing = makeRequest();
		const updated = makeRequest({ title: 'Updated bug' });
		const updateSpy = vi.spyOn(requestsStore, 'updateRequest').mockResolvedValue(updated);

		render(RequestFormDialog, {
			open: true,
			projectId: 'proj-1',
			editingRequest: existing
		});

		expect(screen.getByDisplayValue('Existing bug')).toBeInTheDocument();
		const editSurface = screen.getByRole('textbox', { name: 'Description' });
		expect(within(editSurface).getByText('description').tagName).toBe('STRONG');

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
