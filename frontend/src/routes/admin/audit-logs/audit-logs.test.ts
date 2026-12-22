import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { auditLogsStore } from '$lib/stores/audit-logs.svelte';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { notificationsStore } from '$lib/stores/notifications.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { AuditLogEntry } from '$lib/types/domain';

const mockSearchParams = { value: '' };

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

vi.mock('$app/state', () => ({
	page: {
		get url() {
			return new URL(`http://localhost:5173/admin/audit-logs${mockSearchParams.value}`);
		}
	}
}));

import AuditLogsPage from './+page.svelte';

const ENTRY_SECURITY: AuditLogEntry = {
	id: '01950000-0000-7000-8000-000000000010',
	event_type: 'security.rate_limit_exceeded',
	actor_id: null,
	actor_name: null,
	actor_email: null,
	actor_avatar_url: null,
	actor_role: null,
	project_id: null,
	project_name: null,
	target_type: 'endpoint',
	target_id: null,
	ip_address: '203.0.113.42',
	user_agent: 'curl/8.5.0',
	metadata: { policy: 'global_ip', path: '/api/auth/google/start', csrf_token: '[REDACTED]' },
	created_at: '2026-12-22T10:15:00Z'
};

const ENTRY_PROJECT: AuditLogEntry = {
	id: '01950000-0000-7000-8000-000000000009',
	event_type: 'project.created',
	actor_id: '01950000-0000-7000-8000-000000000001',
	actor_name: 'Alex Owner',
	actor_email: 'owner@reqora.test',
	actor_avatar_url: '',
	actor_role: 'owner',
	project_id: '01950000-0000-7000-8000-0000000000aa',
	project_name: 'Inventory System',
	target_type: 'project',
	target_id: '01950000-0000-7000-8000-0000000000aa',
	ip_address: '198.51.100.5',
	user_agent: 'Mozilla/5.0',
	metadata: { name: 'Inventory System' },
	created_at: '2026-12-22T10:00:00Z'
};

describe('Owner Audit Logs page (/admin/audit-logs)', () => {
	beforeEach(() => {
		mockSearchParams.value = '';
		authStore.resetForTests();
		projectsStore.resetForTests();
		invitesStore.resetForTests();
		notificationsStore.reset();
		auditLogsStore.resetForTests();
		projectsStore.loaded = true;
		invitesStore.pendingLoaded = true;
		vi.spyOn(notificationsStore, 'loadUnreadCount').mockResolvedValue(0);
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('blocks non-owner users (Developer/Client) without calling /api/admin/audit-logs', async () => {
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-dev',
			email: 'maya@reqora.test',
			full_name: 'Maya Dev',
			avatar_url: '',
			global_role: 'developer',
			email_notifications_enabled: true,
			created_at: '2026-12-21T14:05:00Z'
		};
		const fetchSpy = vi.spyOn(auditLogsStore, 'fetchAuditLogs');

		render(AuditLogsPage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Owner access required' })).toBeInTheDocument();
		});
		expect(fetchSpy).not.toHaveBeenCalled();
	});

	it('hydrates URL query filters, expands sanitized metadata, filters, and loads older pages', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		mockSearchParams.value = '?event_type=security.rate_limit_exceeded';

		authStore.status = 'authenticated';
		authStore.user = {
			id: '01950000-0000-7000-8000-000000000001',
			email: 'owner@reqora.test',
			full_name: 'Alex Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-21T14:00:00Z'
		};

		vi.spyOn(projectsStore, 'fetchPlatformUsers').mockResolvedValue([]);
		const fetchSpy = vi.spyOn(auditLogsStore, 'fetchAuditLogs').mockImplementation(async (f) => {
			auditLogsStore.activeFilter = f ?? {};
			auditLogsStore.entries = [ENTRY_SECURITY];
			auditLogsStore.hasMore = true;
			auditLogsStore.nextCursor = ENTRY_SECURITY.id;
			auditLogsStore.loaded = true;
			auditLogsStore.loading = false;
			return auditLogsStore.entries;
		});
		const loadMoreSpy = vi.spyOn(auditLogsStore, 'loadMore').mockImplementation(async () => {
			auditLogsStore.entries = [ENTRY_SECURITY, ENTRY_PROJECT];
			auditLogsStore.hasMore = false;
			auditLogsStore.nextCursor = null;
			return auditLogsStore.entries;
		});

		render(AuditLogsPage);

		await vi.waitFor(() => {
			expect(fetchSpy).toHaveBeenCalledWith(
				expect.objectContaining({ event_type: 'security.rate_limit_exceeded' })
			);
		});

		// Verify zero native <select> or native date/datetime inputs are rendered.
		expect(document.querySelectorAll('select').length).toBe(0);
		expect(document.querySelectorAll('input[type="date"], input[type="datetime-local"]').length).toBe(
			0
		);
		expect(document.querySelectorAll('[data-slot="select-trigger"]').length).toBe(3);
		expect(document.querySelectorAll('[data-slot="date-picker-trigger"]').length).toBe(2);

		expect(screen.getByText('System / Anonymous')).toBeInTheDocument();
		expect(screen.getByText('203.0.113.42')).toBeInTheDocument();

		// Open From date picker popover and click Today.
		const fromTrigger = screen.getByRole('button', { name: /From date/i });
		await user.click(fromTrigger);
		const todayBtn = screen.getByText('Today').closest('button');
		expect(todayBtn).not.toBeNull();
		await user.click(todayBtn!);
		expect(fetchSpy).toHaveBeenCalledWith(
			expect.objectContaining({ from: expect.any(String) })
		);

		// Expand sanitized metadata viewer.
		const expandBtn = screen.getByRole('button', { name: /Metadata/i });
		await user.click(expandBtn);
		expect(screen.getByText('Sanitized Metadata')).toBeInTheDocument();
		expect(screen.getByText(/\[REDACTED\]/)).toBeInTheDocument();
		expect(screen.getByText('curl/8.5.0')).toBeInTheDocument();

		// Load older events via keyset cursor.
		await user.click(screen.getByRole('button', { name: 'Load older events' }));
		expect(loadMoreSpy).toHaveBeenCalledTimes(1);
		await vi.waitFor(() => {
			expect(screen.getByText('Inventory System')).toBeInTheDocument();
		});

		// Clear filters reloads unfiltered view.
		await user.click(screen.getByRole('button', { name: 'Clear filters' }));
		expect(fetchSpy).toHaveBeenLastCalledWith(
			expect.objectContaining({ event_type: undefined, from: undefined })
		);
	});
});
