import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
	AUDIT_LOGS_PAGE_LIMIT,
	auditLogsStore,
	buildAuditLogsQueryString
} from './audit-logs.svelte';
import type { AuditLogEntry } from '$lib/types/domain';

function makeEntry(overrides: Partial<AuditLogEntry> = {}): AuditLogEntry {
	return {
		id: overrides.id ?? '01950000-0000-7000-8000-000000000001',
		event_type: overrides.event_type ?? 'auth.login_failure',
		actor_id: overrides.actor_id ?? null,
		actor_name: overrides.actor_name ?? null,
		actor_email: overrides.actor_email ?? null,
		actor_avatar_url: overrides.actor_avatar_url ?? null,
		actor_role: overrides.actor_role ?? null,
		project_id: overrides.project_id ?? null,
		project_name: overrides.project_name ?? null,
		target_type: overrides.target_type ?? null,
		target_id: overrides.target_id ?? null,
		ip_address: overrides.ip_address ?? '203.0.113.10',
		user_agent: overrides.user_agent ?? 'Mozilla/5.0',
		metadata: overrides.metadata ?? { reason: 'invalid_state' },
		created_at: overrides.created_at ?? '2026-12-22T10:15:00Z'
	};
}

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('auditLogsStore', () => {
	beforeEach(() => {
		auditLogsStore.resetForTests();
	});

	it('serializes filters and before cursor cleanly without empty keys', () => {
		const qs = buildAuditLogsQueryString(
			{
				event_type: ' security.rate_limit_exceeded ',
				project_id: '01950000-0000-7000-8000-0000000000aa',
				actor_id: '',
				from: '2026-12-20T00:00:00Z',
				to: '2026-12-22T23:59:59Z'
			},
			'01950000-0000-7000-8000-0000000000bb'
		);

		const params = new URLSearchParams(qs);
		expect(params.get('limit')).toBe(String(AUDIT_LOGS_PAGE_LIMIT));
		expect(params.get('event_type')).toBe('security.rate_limit_exceeded');
		expect(params.get('project_id')).toBe('01950000-0000-7000-8000-0000000000aa');
		expect(params.has('actor_id')).toBe(false);
		expect(params.get('from')).toBe('2026-12-20T00:00:00Z');
		expect(params.get('to')).toBe('2026-12-22T23:59:59Z');
		expect(params.get('before')).toBe('01950000-0000-7000-8000-0000000000bb');
	});

	it('fetches filtered audit logs and appends deduplicated older pages via before cursor', async () => {
		const row1 = makeEntry({ id: '01950000-0000-7000-8000-000000000003' });
		const row2 = makeEntry({ id: '01950000-0000-7000-8000-000000000002' });
		const row3 = makeEntry({ id: '01950000-0000-7000-8000-000000000001' });

		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				jsonResponse({
					audit_logs: [row1, row2],
					next_cursor: row2.id,
					has_more: true,
					server_time: '2026-12-22T10:20:00Z'
				})
			)
			.mockResolvedValueOnce(
				jsonResponse({
					audit_logs: [row2, row3],
					next_cursor: null,
					has_more: false,
					server_time: '2026-12-22T10:20:05Z'
				})
			);

		await auditLogsStore.fetchAuditLogs(
			{ event_type: 'auth.login_failure' },
			{ fetchImpl: fetchMock }
		);
		expect(auditLogsStore.entries.map((e) => e.id)).toEqual([row1.id, row2.id]);
		expect(auditLogsStore.hasMore).toBe(true);
		expect(auditLogsStore.nextCursor).toBe(row2.id);

		await auditLogsStore.loadMore({ fetchImpl: fetchMock });
		expect(auditLogsStore.entries.map((e) => e.id)).toEqual([row1.id, row2.id, row3.id]);
		expect(auditLogsStore.hasMore).toBe(false);
		expect(auditLogsStore.nextCursor).toBeNull();
		expect(fetchMock).toHaveBeenCalledTimes(2);
		expect(String(fetchMock.mock.calls[1]?.[0])).toContain(`before=${row2.id}`);
	});

	it('captures sanitized API errors cleanly', async () => {
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				jsonResponse({ error: { code: 'forbidden', message: 'Owner access required.' } }, 403)
			);

		await expect(auditLogsStore.fetchAuditLogs({}, { fetchImpl: fetchMock })).rejects.toThrow();
		expect(auditLogsStore.error).toBe('Owner access required.');
		expect(auditLogsStore.loading).toBe(false);
	});
});
