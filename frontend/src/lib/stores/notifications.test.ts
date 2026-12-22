import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CSRF_HEADER_NAME } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import {
	MAX_TRAY_NOTIFICATIONS,
	notificationsStore
} from '$lib/stores/notifications.svelte';
import type { NotificationItem } from '$lib/types/domain';

function makeNotification(overrides: Partial<NotificationItem> = {}): NotificationItem {
	return {
		id: '019c0000-0000-7000-8000-000000000001',
		project_id: '019c0000-0000-7000-8000-000000000100',
		project_name: 'Inventory System',
		actor_id: '019c0000-0000-7000-8000-000000000200',
		actor_name: 'Maya Chen',
		actor_avatar_url: 'https://example.com/maya.png',
		type: 'request_status_changed',
		title: 'Request declined in Inventory System',
		body: 'Maya Chen declined "Export CSV": Out of scope for v1.',
		entity_type: 'request',
		entity_id: '019c0000-0000-7000-8000-000000000300',
		read_at: null,
		created_at: '2026-12-22T09:30:00Z',
		...overrides
	};
}

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('notificationsStore', () => {
	beforeEach(() => {
		authStore.resetForTests();
		authStore.csrfToken = 'csrf-notif-token';
		notificationsStore.reset();
	});

	afterEach(() => {
		authStore.resetForTests();
		notificationsStore.reset();
		vi.restoreAllMocks();
	});

	it('hydrates unread count, paginates with before cursor, and caps memory at 100 items', async () => {
		const fetchMock = vi.fn<typeof fetch>(async (input) => {
			const url = String(input);
			if (url === '/api/notifications/unread-count') {
				return jsonResponse({ unread_count: 5, server_time: '2026-12-22T09:31:00Z' });
			}
			if (url.includes('before=cursor-1')) {
				return jsonResponse({
					notifications: [makeNotification({ id: 'n-older', title: 'Older item' })],
					unread_count: 5,
					next_cursor: null,
					has_more: false,
					server_time: '2026-12-22T09:31:00Z'
				});
			}
			return jsonResponse({
				notifications: [makeNotification({ id: 'n-newest', title: 'Newest item' })],
				unread_count: 5,
				next_cursor: 'cursor-1',
				has_more: true,
				server_time: '2026-12-22T09:31:00Z'
			});
		});

		const count = await notificationsStore.loadUnreadCount({ fetchImpl: fetchMock });
		expect(count).toBe(5);
		expect(notificationsStore.unreadCount).toBe(5);

		await notificationsStore.loadNotifications('all', { fetchImpl: fetchMock });
		expect(notificationsStore.items).toHaveLength(1);
		expect(notificationsStore.hasMore).toBe(true);
		expect(notificationsStore.nextCursor).toBe('cursor-1');

		await notificationsStore.loadOlder({ fetchImpl: fetchMock });
		expect(notificationsStore.items.map((i) => i.id)).toEqual(['n-newest', 'n-older']);
		expect(notificationsStore.hasMore).toBe(false);

		// Burst of live notifications never exceeds MAX_TRAY_NOTIFICATIONS.
		for (let i = 0; i < MAX_TRAY_NOTIFICATIONS + 15; i++) {
			notificationsStore.applyRealtimeCreated({
				notification: makeNotification({ id: `burst-${i}` }),
				unread_count: i + 1
			});
		}
		expect(notificationsStore.items).toHaveLength(MAX_TRAY_NOTIFICATIONS);
	});

	it('marks individual and all notifications read optimistically and syncs multi-tab WS events', async () => {
		const n1 = makeNotification({ id: 'n-1', read_at: null });
		const n2 = makeNotification({ id: 'n-2', read_at: null });
		notificationsStore.items = [n1, n2];
		notificationsStore.unreadCount = 2;

		const fetchMock = vi.fn<typeof fetch>(async (input) => {
			const url = String(input);
			if (url.endsWith('/n-1/read')) {
				return jsonResponse({
					notification: { ...n1, read_at: '2026-12-22T10:00:00Z' },
					unread_count: 1
				});
			}
			if (url.endsWith('/read-all')) {
				return jsonResponse({ marked_count: 1, unread_count: 0 });
			}
			return jsonResponse({}, 404);
		});

		await notificationsStore.markRead('n-1', { fetchImpl: fetchMock });
		expect(notificationsStore.unreadCount).toBe(1);
		expect(notificationsStore.items.find((n) => n.id === 'n-1')?.read_at).toBe(
			'2026-12-22T10:00:00Z'
		);
		const markReadHeaders = new Headers(fetchMock.mock.calls[0]?.[1]?.headers);
		expect(markReadHeaders.get(CSRF_HEADER_NAME)).toBe('csrf-notif-token');

		await notificationsStore.markAllRead({ fetchImpl: fetchMock });
		expect(notificationsStore.unreadCount).toBe(0);
		expect(notificationsStore.items.every((n) => n.read_at !== null)).toBe(true);
		const markAllHeaders = new Headers(fetchMock.mock.calls[1]?.[1]?.headers);
		expect(markAllHeaders.get(CSRF_HEADER_NAME)).toBe('csrf-notif-token');

		// Multi-tab WS notification.read_all and notification.read sync cleanly.
		notificationsStore.applyRealtimeCreated({
			notification: makeNotification({ id: 'n-3', read_at: null }),
			unread_count: 1
		});
		expect(notificationsStore.unreadCount).toBe(1);

		notificationsStore.applyRealtimeRead({
			notification_id: 'n-3',
			read_at: '2026-12-22T10:05:00Z',
			unread_count: 0
		});
		expect(notificationsStore.unreadCount).toBe(0);
		expect(notificationsStore.items.find((n) => n.id === 'n-3')?.read_at).toBe(
			'2026-12-22T10:05:00Z'
		);
	});

	it('suppresses chat toasts strictly when the user is viewing that project chat tab', () => {
		const seen: Array<{ id: string; suppressToast: boolean }> = [];
		const off = notificationsStore.onIncoming((item, opts) => {
			seen.push({ id: item.id, suppressToast: opts.suppressToast });
		});

		notificationsStore.setActiveChatContext('proj-1', true);

		notificationsStore.applyRealtimeCreated({
			notification: makeNotification({
				id: 'chat-same-proj',
				type: 'chat_message',
				project_id: 'proj-1'
			}),
			unread_count: 1
		});
		notificationsStore.applyRealtimeCreated({
			notification: makeNotification({
				id: 'chat-other-proj',
				type: 'chat_message',
				project_id: 'proj-2'
			}),
			unread_count: 2
		});
		notificationsStore.applyRealtimeCreated({
			notification: makeNotification({
				id: 'status-same-proj',
				type: 'request_status_changed',
				project_id: 'proj-1'
			}),
			unread_count: 3
		});

		off();

		expect(seen).toEqual([
			{ id: 'chat-same-proj', suppressToast: true },
			{ id: 'chat-other-proj', suppressToast: false },
			{ id: 'status-same-proj', suppressToast: false }
		]);
	});
});
