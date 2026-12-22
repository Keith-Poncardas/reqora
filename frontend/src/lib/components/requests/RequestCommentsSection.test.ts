import { fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { commentsStore } from '$lib/stores/comments.svelte';
import type { RequestComment } from '$lib/types/domain';
import RequestCommentsSection from './RequestCommentsSection.svelte';

function makeComment(overrides: Partial<RequestComment> = {}): RequestComment {
	return {
		id: 'c-1',
		request_id: 'req-1',
		project_id: 'proj-1',
		author_id: 'client-1',
		author_name: 'Sam Client',
		author_avatar_url: 'https://lh3.googleusercontent.com/sam',
		author_role: 'client',
		body: 'Steps reproduced on **Chrome**.',
		can_delete: true,
		created_at: '2026-12-22T05:00:00Z',
		updated_at: '2026-12-22T05:00:00Z',
		...overrides
	};
}

describe('RequestCommentsSection', () => {
	beforeEach(() => {
		commentsStore.resetForTests();
	});

	afterEach(() => {
		vi.restoreAllMocks();
	});

	it('renders chronological comments with Google avatars, role tags, XSS-safe Markdown, and author-only delete confirmation', async () => {
		const comments: RequestComment[] = [
			makeComment({
				id: 'c-1',
				author_name: 'Sam Client',
				author_role: 'client',
				can_delete: true,
				body: '<script>alert(1)</script>Please check [docs](https://example.com/repro).'
			}),
			makeComment({
				id: 'c-2',
				author_id: 'dev-1',
				author_name: 'Maya Dev',
				author_avatar_url: '',
				author_role: 'developer',
				can_delete: false,
				body: 'Investigating this now.'
			}),
			makeComment({
				id: 'c-3',
				author_id: 'owner-1',
				author_name: 'Alex Owner',
				author_role: 'owner',
				can_delete: false,
				body: 'Target next patch.'
			})
		];

		vi.spyOn(commentsStore, 'loadComments').mockImplementation(async (pid, rid) => {
			commentsStore.activeProjectId = pid;
			commentsStore.activeRequestId = rid;
			commentsStore.comments = comments;
			commentsStore.loaded = true;
			commentsStore.loading = false;
			return comments;
		});
		const deleteSpy = vi.spyOn(commentsStore, 'deleteComment').mockImplementation(async (_p, _r, cid) => {
			commentsStore.comments = commentsStore.comments.filter((c) => c.id !== cid);
			return {
				deleted_comment_id: cid,
				comment_count: commentsStore.comments.length,
				request_updated_at: '2026-12-22T06:00:00Z'
			};
		});

		render(RequestCommentsSection, {
			projectId: 'proj-1',
			requestId: 'req-1',
			commentCount: 3,
			open: true,
			isArchived: false
		});

		await waitFor(() => {
			expect(document.querySelectorAll('[data-slot="comment-item"]').length).toBe(3);
		});

		// Chronological order & RoleBadges rendered for Client, Developer, Owner.
		const items = Array.from(document.querySelectorAll('[data-slot="comment-item"]'));
		expect(items.map((el) => el.getAttribute('data-comment-id'))).toEqual(['c-1', 'c-2', 'c-3']);
		expect(document.querySelectorAll('[data-slot="role-badge"]').length).toBe(3);
		expect(screen.getByText('Client')).toBeTruthy();
		expect(screen.getByText('Developer')).toBeTruthy();
		expect(screen.getByText('Owner')).toBeTruthy();

		// Zero executable script tags and zero file/priority inputs.
		expect(document.querySelector('script')).toBeNull();
		expect(document.querySelector('input[type="file"]')).toBeNull();
		expect(document.body.textContent).not.toMatch(/\bpriority\b/i);

		// Only the author's own comment exposes a Delete button.
		const deleteButtons = document.querySelectorAll('[data-slot="comment-delete-btn"]');
		expect(deleteButtons.length).toBe(1);

		await fireEvent.click(deleteButtons[0]!);
		expect(screen.getByText('Delete comment?')).toBeTruthy();

		await fireEvent.click(screen.getByRole('button', { name: /^delete$/i }));
		await waitFor(() => {
			expect(deleteSpy).toHaveBeenCalledWith('proj-1', 'req-1', 'c-1');
		});
		expect(document.querySelectorAll('[data-slot="comment-item"]').length).toBe(2);
	});

	it('posts a new comment via composer and clears draft after submission', async () => {
		vi.spyOn(commentsStore, 'loadComments').mockImplementation(async (pid, rid) => {
			commentsStore.activeProjectId = pid;
			commentsStore.activeRequestId = rid;
			commentsStore.comments = [];
			commentsStore.loaded = true;
			commentsStore.loading = false;
			return [];
		});
		const createSpy = vi.spyOn(commentsStore, 'createComment').mockImplementation(async (pid, rid, body) => {
			const created = makeComment({ id: 'c-posted', project_id: pid, request_id: rid, body });
			commentsStore.comments = [...commentsStore.comments, created];
			return created;
		});

		render(RequestCommentsSection, {
			projectId: 'proj-1',
			requestId: 'req-1',
			commentCount: 0,
			open: true,
			isArchived: false
		});

		await waitFor(() => {
			expect(document.querySelector('[data-slot="comments-empty-state"]')).not.toBeNull();
		});

		const textarea = screen.getByLabelText('Add a comment') as HTMLTextAreaElement;
		const postBtn = screen.getByRole('button', { name: /post comment/i }) as HTMLButtonElement;
		expect(postBtn.disabled).toBe(true);

		await fireEvent.input(textarea, { target: { value: 'Confirmed fixed on staging.' } });
		expect(postBtn.disabled).toBe(false);

		await fireEvent.click(postBtn);
		await waitFor(() => {
			expect(createSpy).toHaveBeenCalledWith('proj-1', 'req-1', 'Confirmed fixed on staging.');
		});
		expect(textarea.value).toBe('');
		expect(document.querySelector('[data-slot="comments-count-badge"]')?.textContent?.trim()).toBe('1');
	});

	it('keeps existing comments readable while hiding composer and delete buttons on archived projects', async () => {
		const archivedComment = makeComment({ id: 'c-arch', can_delete: false, body: 'Historical note.' });
		vi.spyOn(commentsStore, 'loadComments').mockImplementation(async (pid, rid) => {
			commentsStore.activeProjectId = pid;
			commentsStore.activeRequestId = rid;
			commentsStore.comments = [archivedComment];
			commentsStore.loaded = true;
			commentsStore.loading = false;
			return [archivedComment];
		});

		render(RequestCommentsSection, {
			projectId: 'proj-1',
			requestId: 'req-1',
			commentCount: 1,
			open: true,
			isArchived: true
		});

		await waitFor(() => {
			expect(screen.getByText('Historical note.')).toBeTruthy();
		});
		expect(document.querySelector('[data-slot="comment-composer-form"]')).toBeNull();
		expect(document.querySelector('[data-slot="comment-delete-btn"]')).toBeNull();
		expect(document.querySelector('[data-slot="comments-archived-notice"]')?.textContent).toContain(
			'archived and read-only'
		);
	});
});
