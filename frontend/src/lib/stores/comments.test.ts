import { beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { commentsStore } from '$lib/stores/comments.svelte';
import { requestsStore } from '$lib/stores/requests.svelte';
import type { ProjectRequest, RequestComment } from '$lib/types/domain';

function makeComment(overrides: Partial<RequestComment> = {}): RequestComment {
	return {
		id: 'comment-1',
		request_id: 'req-1',
		project_id: 'proj-1',
		author_id: 'user-1',
		author_name: 'Sam Client',
		author_avatar_url: 'https://lh3.googleusercontent.com/sam',
		author_role: 'client',
		body: 'Can we check Safari 18?',
		can_delete: true,
		created_at: '2026-12-22T05:00:00Z',
		updated_at: '2026-12-22T05:00:00Z',
		...overrides
	};
}

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: 'req-1',
		project_id: 'proj-1',
		submitted_by: 'user-1',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: '',
		title: 'Fix Safari export',
		description: 'Broken CSV download',
		request_type: 'bug_report',
		reference_url: null,
		status: 'in_progress',
		decline_reason: null,
		status_updated_by: null,
		status_updated_by_name: null,
		status_updated_at: null,
		withdrawn_at: null,
		comment_count: 1,
		can_edit: false,
		can_withdraw: false,
		created_at: '2026-12-22T01:00:00Z',
		updated_at: '2026-12-22T02:00:00Z',
		...overrides
	};
}

describe('commentsStore', () => {
	beforeEach(() => {
		commentsStore.resetForTests();
		requestsStore.resetForTests();
		authStore.resetForTests();
		authStore.csrfToken = 'csrf-comments-123';
	});

	it('loads chronological comments and drops stale responses when switching requests', async () => {
		let resolveFirst!: (res: Response) => void;
		const firstFetch = vi.fn<typeof fetch>(
			() =>
				new Promise<Response>((resolve) => {
					resolveFirst = resolve;
				})
		);
		const secondFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					comments: [makeComment({ id: 'c-req2', request_id: 'req-2', body: 'Second request thread' })]
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			)
		);

		const p1 = commentsStore.loadComments('proj-1', 'req-1', { fetchImpl: firstFetch });
		const p2 = commentsStore.loadComments('proj-1', 'req-2', { fetchImpl: secondFetch });
		await p2;

		resolveFirst(
			new Response(
				JSON.stringify({
					comments: [makeComment({ id: 'c-stale', request_id: 'req-1', body: 'Stale response' })]
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			)
		);
		await p1;

		expect(commentsStore.activeRequestId).toBe('req-2');
		expect(commentsStore.comments.map((c) => c.id)).toEqual(['c-req2']);
	});

	it('creates and soft-deletes comments while syncing requestsStore comment_count and updated_at', async () => {
		requestsStore.activeProjectId = 'proj-1';
		requestsStore.requests = [makeRequest({ id: 'req-1', comment_count: 0 })];
		commentsStore.activeProjectId = 'proj-1';
		commentsStore.activeRequestId = 'req-1';
		commentsStore.loaded = true;

		const created = makeComment({ id: 'c-new', body: 'Added clarification details.' });
		const postFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					comment: created,
					comment_count: 1,
					request_updated_at: '2026-12-22T06:00:00Z'
				}),
				{ status: 201, headers: { 'Content-Type': 'application/json' } }
			)
		);

		const res = await commentsStore.createComment('proj-1', 'req-1', created.body, {
			fetchImpl: postFetch
		});

		expect(postFetch).toHaveBeenCalledWith(
			'/api/projects/proj-1/requests/req-1/comments',
			expect.objectContaining({ method: 'POST' })
		);
		expect(new Headers(postFetch.mock.calls[0]?.[1]?.headers).get('X-CSRF-Token')).toBe(
			'csrf-comments-123'
		);
		expect(res.id).toBe('c-new');
		expect(commentsStore.comments.map((c) => c.id)).toEqual(['c-new']);
		expect(requestsStore.requests[0]?.comment_count).toBe(1);
		expect(requestsStore.requests[0]?.updated_at).toBe('2026-12-22T06:00:00Z');

		const deleteFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					deleted_comment_id: 'c-new',
					comment_count: 0,
					request_updated_at: '2026-12-22T06:05:00Z'
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			)
		);

		await commentsStore.deleteComment('proj-1', 'req-1', 'c-new', { fetchImpl: deleteFetch });
		expect(deleteFetch).toHaveBeenCalledWith(
			'/api/projects/proj-1/requests/req-1/comments/c-new',
			expect.objectContaining({ method: 'DELETE' })
		);
		expect(commentsStore.comments).toEqual([]);
		expect(requestsStore.requests[0]?.comment_count).toBe(0);
		expect(requestsStore.requests[0]?.updated_at).toBe('2026-12-22T06:05:00Z');
		expect(commentsStore.deletingIds['c-new']).toBeUndefined();
	});

	it('captures sanitized user-facing error when loading fails', async () => {
		const failFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(JSON.stringify({ error: { code: 'request_not_found', message: 'Request not found.' } }), {
				status: 404,
				headers: { 'Content-Type': 'application/json' }
			})
		);

		await expect(
			commentsStore.loadComments('proj-1', 'missing-req', { fetchImpl: failFetch })
		).rejects.toThrow('Request not found.');
		expect(commentsStore.error).toBe('Request not found.');
		expect(commentsStore.loading).toBe(false);
	});

	it('applies live WS comment_created and comment_deleted without duplicates while syncing card count', () => {
		requestsStore.activeProjectId = 'proj-1';
		requestsStore.requests = [makeRequest({ id: 'req-1', comment_count: 0 })];
		commentsStore.activeProjectId = 'proj-1';
		commentsStore.activeRequestId = 'req-1';
		commentsStore.loaded = true;

		const dto = {
			id: 'c-live-1',
			request_id: 'req-1',
			project_id: 'proj-1',
			author_id: 'dev-1',
			author_name: 'Maya Dev',
			author_avatar_url: '',
			author_role: 'developer' as const,
			body: 'Live update from developer.',
			created_at: '2026-12-22T07:00:00Z',
			updated_at: '2026-12-22T07:00:00Z'
		};

		// First delivery appends comment with can_delete=false for another viewer and bumps card count.
		commentsStore.applyRealtimeCommentCreated(
			'proj-1',
			dto,
			1,
			'2026-12-22T07:00:00Z',
			'client-1',
			false
		);
		expect(commentsStore.comments).toHaveLength(1);
		expect(commentsStore.comments[0]?.can_delete).toBe(false);
		expect(requestsStore.requests[0]?.comment_count).toBe(1);

		// Duplicate self-echo delivery with same ID does not create a duplicate row.
		commentsStore.applyRealtimeCommentCreated(
			'proj-1',
			dto,
			1,
			'2026-12-22T07:00:00Z',
			'dev-1',
			false
		);
		expect(commentsStore.comments).toHaveLength(1);

		// Live delete removes the comment and decrements the card badge.
		commentsStore.applyRealtimeCommentDeleted(
			'proj-1',
			'req-1',
			'c-live-1',
			0,
			'2026-12-22T07:02:00Z'
		);
		expect(commentsStore.comments).toHaveLength(0);
		expect(requestsStore.requests[0]?.comment_count).toBe(0);
	});
});
