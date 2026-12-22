import { fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { commentsStore } from '$lib/stores/comments.svelte';
import type { ProjectRequest } from '$lib/types/domain';
import RequestDetailSheet from './RequestDetailSheet.svelte';

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: 'req-detail-1',
		project_id: 'proj-1',
		submitted_by: 'client-1',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: 'https://lh3.googleusercontent.com/sam',
		title: 'Fix mobile checkout alignment',
		description: 'Buttons overlap on **iOS Safari**. See [docs](https://example.com/checkout).',
		request_type: 'bug_report',
		reference_url: 'https://app.example.com/checkout',
		status: 'submitted',
		decline_reason: null,
		status_updated_by: null,
		status_updated_by_name: null,
		status_updated_at: null,
		withdrawn_at: null,
		comment_count: 3,
		can_edit: true,
		can_withdraw: true,
		created_at: '2026-12-22T01:00:00Z',
		updated_at: '2026-12-22T02:00:00Z',
		...overrides
	};
}

describe('RequestDetailSheet', () => {
	beforeEach(() => {
		commentsStore.resetForTests();
		vi.spyOn(commentsStore, 'loadComments').mockImplementation(async (pid, rid) => {
			commentsStore.activeProjectId = pid;
			commentsStore.activeRequestId = rid;
			commentsStore.comments = [];
			commentsStore.loaded = false;
			commentsStore.loading = false;
			return [];
		});
	});

	afterEach(() => {
		vi.restoreAllMocks();
	});

	it('renders static StatusBadge for Clients with submitter-only Edit/Withdraw while Submitted, safe Markdown, inert URL, and comments slot', async () => {
		const req = makeRequest();
		const onEdit = vi.fn();
		const onWithdraw = vi.fn();

		render(RequestDetailSheet, {
			open: true,
			request: req,
			canManageStatus: false,
			isArchived: false,
			onEditRequest: onEdit,
			onWithdrawRequest: onWithdraw,
			onRequestStatusChange: vi.fn()
		});

		expect(screen.getByText('Fix mobile checkout alignment')).toBeTruthy();
		expect(document.querySelector('[data-slot="detail-status-trigger"]')).toBeNull();
		expect(document.querySelector('[data-slot="status-badge"]')?.textContent).toContain('Submitted');

		// Safe Markdown and inert Reference URL rendered safely.
		const refLink = document.querySelector('[data-slot="detail-reference-url"]') as HTMLAnchorElement;
		expect(refLink).not.toBeNull();
		expect(refLink.getAttribute('href')).toBe('https://app.example.com/checkout');
		expect(refLink.getAttribute('rel')).toContain('noopener');
		expect(refLink.getAttribute('rel')).toContain('noreferrer');

		// Comments section placeholder ready for P3-S3 with comment count.
		const commentsSection = document.querySelector('[data-slot="detail-comments-section"]');
		expect(commentsSection?.textContent).toContain('Comments');
		expect(commentsSection?.textContent).toContain('3');

		// Submitter-only Edit / Withdraw callbacks fire cleanly.
		await fireEvent.click(screen.getByRole('button', { name: /edit request:/i }));
		expect(onEdit).toHaveBeenCalledWith(req);
		await fireEvent.click(screen.getByRole('button', { name: /withdraw request:/i }));
		expect(onWithdraw).toHaveBeenCalledWith(req);
	});

	it('renders interactive status dropdown for Developers/Owner and displays Declined explanation callout safely', () => {
		const declinedReq = makeRequest({
			status: 'declined',
			decline_reason: '<script>alert(1)</script> Out of scope for v1.',
			status_updated_by: 'dev-1',
			status_updated_by_name: 'Maya Dev',
			status_updated_at: '2026-12-22T03:00:00Z',
			can_edit: false,
			can_withdraw: false
		});

		render(RequestDetailSheet, {
			open: true,
			request: declinedReq,
			canManageStatus: true,
			isArchived: false,
			onEditRequest: vi.fn(),
			onWithdrawRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		expect(document.querySelector('[data-slot="detail-status-trigger"]')).not.toBeNull();
		expect(screen.queryByRole('button', { name: /edit request:/i })).toBeNull();
		expect(screen.queryByRole('button', { name: /withdraw request:/i })).toBeNull();

		const callout = document.querySelector('[data-slot="declined-explanation-callout"]') as HTMLElement;
		expect(callout).not.toBeNull();
		// Script tag is rendered strictly as literal escaped text, never executable HTML.
		expect(callout.querySelector('script')).toBeNull();
		expect(callout.textContent).toContain('Out of scope for v1.');
		expect(document.body.textContent).toContain('Maya Dev');
	});
});
