import { beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import type { ProjectRequest } from '$lib/types/domain';
import { requestsStore } from './requests.svelte';

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: '0194b201-0000-7000-8000-000000000001',
		project_id: '0194b1a2-0000-7000-8000-000000000001',
		submitted_by: '0194b1a9-0000-7000-8000-000000000001',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: 'https://lh3.googleusercontent.com/sam',
		title: 'Fix Safari export button',
		description: 'Clicking **Export** freezes.',
		request_type: 'bug_report',
		reference_url: 'https://app.example.com/reports',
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

describe('requestsStore', () => {
	beforeEach(() => {
		requestsStore.resetForTests();
		authStore.resetForTests();
		authStore.csrfToken = 'csrf-token-123';
	});

	it('loads project requests sorted by updated_at DESC and forwards optional filters', async () => {
		const older = makeRequest({ id: 'req-1', updated_at: '2026-12-22T01:00:00Z' });
		const newer = makeRequest({ id: 'req-2', updated_at: '2026-12-22T02:00:00Z' });
		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(JSON.stringify({ requests: [older, newer] }), {
				status: 200,
				headers: { 'Content-Type': 'application/json' }
			})
		);

		const loaded = await requestsStore.loadRequests(
			'proj-1',
			{ type: 'bug_report', status: 'submitted' },
			{ fetchImpl: fetchMock }
		);

		expect(fetchMock).toHaveBeenCalledWith(
			'/api/projects/proj-1/requests?status=submitted&type=bug_report',
			expect.objectContaining({ method: 'GET' })
		);
		expect(loaded.map((r) => r.id)).toEqual(['req-2', 'req-1']);
		expect(requestsStore.loaded).toBe(true);
	});

	it('creates, updates, and withdraws requests with X-CSRF-Token and updates local state', async () => {
		requestsStore.activeProjectId = 'proj-1';
		const created = makeRequest({ id: 'req-new', project_id: 'proj-1' });
		const updated = makeRequest({
			id: 'req-new',
			project_id: 'proj-1',
			title: 'Updated title',
			updated_at: '2026-12-22T04:00:00Z'
		});
		const withdrawn = makeRequest({
			id: 'req-new',
			project_id: 'proj-1',
			withdrawn_at: '2026-12-22T05:00:00Z'
		});

		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				new Response(JSON.stringify({ request: created }), {
					status: 201,
					headers: { 'Content-Type': 'application/json' }
				})
			)
			.mockResolvedValueOnce(
				new Response(JSON.stringify({ request: updated }), {
					status: 200,
					headers: { 'Content-Type': 'application/json' }
				})
			)
			.mockResolvedValueOnce(
				new Response(JSON.stringify({ request: withdrawn }), {
					status: 200,
					headers: { 'Content-Type': 'application/json' }
				})
			);

		await requestsStore.createRequest(
			'proj-1',
			{ title: created.title, description: created.description, request_type: 'bug_report' },
			{ fetchImpl: fetchMock }
		);
		expect(requestsStore.requests).toHaveLength(1);
		expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get('X-CSRF-Token')).toBe(
			'csrf-token-123'
		);

		await requestsStore.updateRequest(
			'proj-1',
			'req-new',
			{ title: 'Updated title' },
			{ fetchImpl: fetchMock }
		);
		expect(requestsStore.requests[0]?.title).toBe('Updated title');

		await requestsStore.withdrawRequest('proj-1', 'req-new', { fetchImpl: fetchMock });
		expect(requestsStore.requests).toHaveLength(0);
	});

	it('transitions request status with X-CSRF-Token and re-sorts automatically by updated_at DESC', async () => {
		requestsStore.activeProjectId = 'proj-1';
		const older = makeRequest({
			id: 'req-1',
			project_id: 'proj-1',
			status: 'submitted',
			updated_at: '2026-12-22T01:00:00Z'
		});
		const newer = makeRequest({
			id: 'req-2',
			project_id: 'proj-1',
			status: 'declined',
			decline_reason: 'Duplicate',
			updated_at: '2026-12-22T02:00:00Z'
		});
		requestsStore.requests = [newer, older];

		const transitioned = makeRequest({
			...older,
			status: 'declined',
			decline_reason: 'Out of scope for v1.',
			status_updated_by: 'dev-1',
			status_updated_by_name: 'Maya Dev',
			status_updated_at: '2026-12-22T05:00:00Z',
			updated_at: '2026-12-22T05:00:00Z',
			can_edit: false,
			can_withdraw: false
		});

		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(JSON.stringify({ request: transitioned }), {
				status: 200,
				headers: { 'Content-Type': 'application/json' }
			})
		);

		const res = await requestsStore.transitionRequestStatus(
			'proj-1',
			'req-1',
			{ status: 'declined', decline_reason: 'Out of scope for v1.' },
			{ fetchImpl: fetchMock }
		);

		expect(fetchMock).toHaveBeenCalledWith(
			'/api/projects/proj-1/requests/req-1/status',
			expect.objectContaining({ method: 'PATCH' })
		);
		expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get('X-CSRF-Token')).toBe(
			'csrf-token-123'
		);
		expect(res.status).toBe('declined');
		expect(requestsStore.requests.map((r) => r.id)).toEqual(['req-1', 'req-2']);
		expect(requestsStore.movingIds['req-1']).toBeUndefined();
	});

	it('applies optimistic status placement immediately and reconciles or rolls back on API failure', async () => {
		requestsStore.activeProjectId = 'proj-1';
		const older = makeRequest({
			id: 'req-opt-1',
			project_id: 'proj-1',
			status: 'declined',
			decline_reason: 'Previous decline note',
			updated_at: '2026-12-22T01:00:00Z'
		});
		const newer = makeRequest({
			id: 'req-opt-2',
			project_id: 'proj-1',
			status: 'in_progress',
			updated_at: '2026-12-22T08:00:00Z'
		});
		requestsStore.requests = [newer, older];

		let resolveSuccess!: (res: Response) => void;
		const pendingFetch = vi.fn<typeof fetch>().mockImplementation(
			() =>
				new Promise<Response>((resolve) => {
					resolveSuccess = resolve;
				})
		);

		const promise = requestsStore.transitionRequestStatus(
			'proj-1',
			'req-opt-1',
			{ status: 'in_progress' },
			{ fetchImpl: pendingFetch, optimistic: true }
		);

		// Immediately placed at the top of in_progress with cleared decline_reason while PATCH is in flight.
		expect(requestsStore.requests[0]?.id).toBe('req-opt-1');
		expect(requestsStore.requests[0]?.status).toBe('in_progress');
		expect(requestsStore.requests[0]?.decline_reason).toBeNull();
		expect(requestsStore.movingIds['req-opt-1']).toBe(true);

		resolveSuccess(
			new Response(
				JSON.stringify({
					request: makeRequest({
						...older,
						status: 'in_progress',
						decline_reason: null,
						updated_at: '2026-12-22T09:00:00Z'
					})
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			)
		);
		await promise;
		expect(requestsStore.requests[0]?.updated_at).toBe('2026-12-22T09:00:00Z');
		expect(requestsStore.movingIds['req-opt-1']).toBeUndefined();

		// Now simulate a failing optimistic move and confirm exact snapshot rollback.
		const snapshotBeforeFail = { ...requestsStore.requests[0]! };
		const failingFetch = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(JSON.stringify({ error: { code: 'internal_error', message: 'Server error' } }), {
				status: 500,
				headers: { 'Content-Type': 'application/json' }
			})
		);

		await expect(
			requestsStore.transitionRequestStatus(
				'proj-1',
				'req-opt-1',
				{ status: 'completed' },
				{ fetchImpl: failingFetch, optimistic: true }
			)
		).rejects.toThrow();

		expect(requestsStore.requests[0]?.status).toBe(snapshotBeforeFail.status);
		expect(requestsStore.requests[0]?.updated_at).toBe(snapshotBeforeFail.updated_at);
		expect(requestsStore.movingIds['req-opt-1']).toBeUndefined();
	});

	it('reconciles incremental ?since= catch-up by upserting updates and pruning withdrawn_ids', async () => {
		requestsStore.activeProjectId = 'proj-1';
		const req1 = makeRequest({ id: 'req-1', project_id: 'proj-1', updated_at: '2026-12-22T01:00:00Z' });
		const req2 = makeRequest({ id: 'req-2', project_id: 'proj-1', updated_at: '2026-12-22T02:00:00Z' });
		requestsStore.requests = [req2, req1];

		const req1Updated = makeRequest({
			...req1,
			status: 'in_progress',
			updated_at: '2026-12-22T04:00:00Z'
		});
		const req3New = makeRequest({
			id: 'req-3',
			project_id: 'proj-1',
			title: 'New catch-up card',
			updated_at: '2026-12-22T05:00:00Z'
		});

		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					requests: [req3New, req1Updated],
					withdrawn_ids: ['req-2'],
					server_time: '2026-12-22T05:00:05Z'
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			)
		);

		const merged = await requestsStore.syncRequestsSince('proj-1', '2026-12-22T03:00:00Z', {
			fetchImpl: fetchMock
		});

		expect(fetchMock).toHaveBeenCalledWith(
			'/api/projects/proj-1/requests?since=2026-12-22T03%3A00%3A00Z',
			expect.objectContaining({ method: 'GET' })
		);
		expect(merged.map((r) => r.id)).toEqual(['req-3', 'req-1']);
		expect(requestsStore.lastSyncedAt).toBe('2026-12-22T05:00:05Z');
	});

	it('updates request comment_count and updated_at in place and re-sorts automatically', () => {
		requestsStore.activeProjectId = 'proj-1';
		const req1 = makeRequest({
			id: 'req-1',
			project_id: 'proj-1',
			comment_count: 0,
			updated_at: '2026-12-22T01:00:00Z'
		});
		const req2 = makeRequest({
			id: 'req-2',
			project_id: 'proj-1',
			comment_count: 1,
			updated_at: '2026-12-22T02:00:00Z'
		});
		requestsStore.requests = [req2, req1];

		requestsStore.updateRequestCommentSummary('proj-1', 'req-1', 2, '2026-12-22T06:00:00Z');
		expect(requestsStore.requests.map((r) => r.id)).toEqual(['req-1', 'req-2']);
		expect(requestsStore.requests[0]?.comment_count).toBe(2);
		expect(requestsStore.requests[0]?.updated_at).toBe('2026-12-22T06:00:00Z');

		// Cross-project summary updates are safely ignored.
		requestsStore.updateRequestCommentSummary('proj-other', 'req-1', 99, '2026-12-22T09:00:00Z');
		expect(requestsStore.requests[0]?.comment_count).toBe(2);
	});

	it('applies live WS upserts with viewer-scoped permissions, deduplication, 600ms pulse, and withdrawal', () => {
		vi.useFakeTimers();
		try {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [];

			// Submitter is another user ("client-other"), viewer is "client-me" -> can_edit/can_withdraw must be false.
			requestsStore.applyRealtimeRequestUpsert(
				{
					id: 'req-live-1',
					project_id: 'proj-1',
					submitted_by: 'client-other',
					submitted_by_name: 'Other Client',
					submitted_by_avatar_url: '',
					title: 'Live incoming bug',
					description: 'Details',
					request_type: 'bug_report',
					reference_url: null,
					status: 'submitted',
					decline_reason: null,
					status_updated_by: null,
					status_updated_at: null,
					comment_count: 0,
					created_at: '2026-12-22T06:00:00Z',
					updated_at: '2026-12-22T06:00:00Z'
				},
				'client-me',
				false,
				{ pulse: true }
			);

			expect(requestsStore.requests).toHaveLength(1);
			expect(requestsStore.requests[0]?.can_edit).toBe(false);
			expect(requestsStore.requests[0]?.can_withdraw).toBe(false);
			expect(requestsStore.recentlyUpdatedIds['req-live-1']).toBe(true);
			expect(requestsStore.lastSyncedAt).toBe('2026-12-22T06:00:00Z');

			vi.advanceTimersByTime(650);
			expect(requestsStore.recentlyUpdatedIds['req-live-1']).toBeUndefined();

			// Upserting the same ID updates in place (no duplicates) and grants can_edit when viewer is submitter in Submitted.
			requestsStore.applyRealtimeRequestUpsert(
				{
					id: 'req-live-1',
					project_id: 'proj-1',
					submitted_by: 'client-me',
					submitted_by_name: 'Me',
					submitted_by_avatar_url: '',
					title: 'Edited title',
					description: 'Details',
					request_type: 'bug_report',
					reference_url: null,
					status: 'submitted',
					decline_reason: null,
					status_updated_by: null,
					status_updated_at: null,
					comment_count: 0,
					created_at: '2026-12-22T06:00:00Z',
					updated_at: '2026-12-22T06:05:00Z'
				},
				'client-me',
				false
			);
			expect(requestsStore.requests).toHaveLength(1);
			expect(requestsStore.requests[0]?.title).toBe('Edited title');
			expect(requestsStore.requests[0]?.can_edit).toBe(true);

			// Live withdrawal removes the card immediately.
			expect(requestsStore.applyRealtimeRequestWithdrawn('proj-1', 'req-live-1')).toBe(true);
			expect(requestsStore.requests).toHaveLength(0);
		} finally {
			vi.useRealTimers();
		}
	});
});
