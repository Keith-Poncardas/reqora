import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import type { AccessRequest } from '$lib/types/domain';

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

const SAMPLE_REQUEST: AccessRequest = {
	id: 'ar-1',
	project_id: 'proj-1',
	project_name: 'Inventory System',
	user_id: 'user-client-1',
	email: 'sam@reqora.test',
	full_name: 'Sam Client',
	avatar_url: '',
	status: 'pending',
	reviewed_by: null,
	reviewed_at: null,
	created_at: '2026-12-22T00:10:00Z'
};

describe('invitesStore', () => {
	beforeEach(() => {
		authStore.resetForTests();
		invitesStore.resetForTests();
		authStore.csrfToken = 'csrf-invites-123';
	});

	afterEach(() => {
		authStore.resetForTests();
		invitesStore.resetForTests();
	});

	it('sends X-CSRF-Token on invite create, rotate, revoke, and Turnstile access request', async () => {
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				jsonResponse(
					{
						invite: {
							id: 'inv-1',
							project_id: 'proj-1',
							token: 'a'.repeat(43),
							created_by: 'u-owner',
							created_at: '2026-12-22T00:00:00Z'
						}
					},
					201
				)
			)
			.mockResolvedValueOnce(
				jsonResponse(
					{
						invite: {
							id: 'inv-2',
							project_id: 'proj-1',
							token: 'b'.repeat(43),
							created_by: 'u-owner',
							created_at: '2026-12-22T00:05:00Z'
						}
					},
					200
				)
			)
			.mockResolvedValueOnce(new Response(null, { status: 204 }))
			.mockResolvedValueOnce(jsonResponse({ access_request: SAMPLE_REQUEST }, 201));

		const created = await invitesStore.createProjectInvite('proj-1', { fetchImpl: fetchMock });
		expect(created.id).toBe('inv-1');

		const rotated = await invitesStore.rotateProjectInvite('proj-1', { fetchImpl: fetchMock });
		expect(rotated.id).toBe('inv-2');

		await invitesStore.revokeProjectInvite('proj-1', { fetchImpl: fetchMock });

		const submitted = await invitesStore.submitAccessRequest('b'.repeat(43), 'cf-token-xyz', {
			fetchImpl: fetchMock
		});
		expect(submitted.status).toBe('pending');
		expect(fetchMock.mock.calls[3][1]?.body).toBe(
			JSON.stringify({ turnstile_token: 'cf-token-xyz' })
		);

		for (const call of fetchMock.mock.calls) {
			const headers = new Headers(call[1]?.headers);
			expect(headers.get('X-CSRF-Token')).toBe('csrf-invites-123');
		}
	});

	it('loads pending approvals count and decrements local state on approve/decline', async () => {
		const secondReq: AccessRequest = { ...SAMPLE_REQUEST, id: 'ar-2', full_name: 'Pat Client' };
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				jsonResponse({ access_requests: [SAMPLE_REQUEST, secondReq], total_count: 2 })
			)
			.mockResolvedValueOnce(
				jsonResponse({ access_request: { ...SAMPLE_REQUEST, status: 'approved' } })
			)
			.mockResolvedValueOnce(
				jsonResponse({ access_request: { ...secondReq, status: 'declined' } })
			);

		await invitesStore.loadPendingApprovals({ fetchImpl: fetchMock });
		expect(invitesStore.pendingCount).toBe(2);
		expect(invitesStore.pendingRequests).toHaveLength(2);

		await invitesStore.approveAccessRequest('proj-1', 'ar-1', { fetchImpl: fetchMock });
		expect(invitesStore.pendingCount).toBe(1);
		expect(invitesStore.pendingRequests.map((r) => r.id)).toEqual(['ar-2']);

		await invitesStore.declineAccessRequest('proj-1', 'ar-2', { fetchImpl: fetchMock });
		expect(invitesStore.pendingCount).toBe(0);
		expect(invitesStore.pendingRequests).toHaveLength(0);
	});

	it('bypasses pendingLoaded cache on force refresh and ignores stale out-of-order responses', async () => {
		let resolveStale!: (res: Response) => void;
		let resolveFresh!: (res: Response) => void;
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockImplementationOnce(
				() =>
					new Promise<Response>((resolve) => {
						resolveStale = resolve;
					})
			)
			.mockImplementationOnce(
				() =>
					new Promise<Response>((resolve) => {
						resolveFresh = resolve;
					})
			);

		const staleLoad = invitesStore.loadPendingApprovals({ fetchImpl: fetchMock });
		const freshLoad = invitesStore.loadPendingApprovals({ force: true, fetchImpl: fetchMock });

		resolveFresh(jsonResponse({ access_requests: [SAMPLE_REQUEST], total_count: 1 }));
		await freshLoad;
		expect(invitesStore.pendingCount).toBe(1);
		expect(invitesStore.pendingRequests.map((r) => r.id)).toEqual(['ar-1']);

		resolveStale(jsonResponse({ access_requests: [], total_count: 0 }));
		await staleLoad;
		expect(invitesStore.pendingCount).toBe(1);
		expect(invitesStore.pendingRequests.map((r) => r.id)).toEqual(['ar-1']);
	});
});
