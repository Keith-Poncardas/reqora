import { render, screen, waitFor } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import NotificationBellPopover from './NotificationBellPopover.svelte';
import { notificationsStore } from '$lib/stores/notifications.svelte';
import type { NotificationItem } from '$lib/types/domain';

function sampleNotification(overrides: Partial<NotificationItem> = {}): NotificationItem {
	return {
		id: '019c0000-0000-7000-8000-000000000010',
		project_id: '019c0000-0000-7000-8000-000000000100',
		project_name: 'Inventory System',
		actor_id: '019c0000-0000-7000-8000-000000000200',
		actor_name: 'Maya Chen',
		actor_avatar_url: 'https://example.com/maya.png',
		type: 'request_status_changed',
		title: 'Request declined in Inventory System',
		body: 'Maya Chen declined "Export CSV": Not planned for v1.',
		entity_type: 'request',
		entity_id: '019c0000-0000-7000-8000-000000000300',
		read_at: null,
		created_at: new Date().toISOString(),
		...overrides
	};
}

describe('NotificationBellPopover', () => {
	beforeEach(() => {
		notificationsStore.reset();
	});

	afterEach(() => {
		notificationsStore.reset();
		vi.restoreAllMocks();
	});

	it('caps the unread badge at 9+ and updates accessible aria-label', () => {
		notificationsStore.unreadCount = 14;
		render(NotificationBellPopover);

		const trigger = screen.getByRole('button', { name: 'Notifications (14 unread)' });
		expect(trigger).toBeInTheDocument();
		expect(screen.getByText('9+')).toBeInTheDocument();
	});

	it('opens popover, renders notification with decline reason, marks read, and deep-links on click', async () => {
		const user = userEvent.setup();
		const item = sampleNotification();
		const onSelect = vi.fn();

		vi.spyOn(notificationsStore, 'loadNotifications').mockImplementation(async (filter = 'all') => {
			notificationsStore.filter = filter;
			notificationsStore.items = [item];
			notificationsStore.unreadCount = 1;
			notificationsStore.loaded = true;
			notificationsStore.loading = false;
		});
		const markReadSpy = vi.spyOn(notificationsStore, 'markRead').mockResolvedValue();

		notificationsStore.unreadCount = 1;
		render(NotificationBellPopover, { onSelectNotification: onSelect });

		await user.click(screen.getByRole('button', { name: 'Notifications (1 unread)' }));

		await waitFor(() => {
			expect(screen.getByText('Request declined in Inventory System')).toBeInTheDocument();
		});
		expect(
			screen.getByText('Maya Chen declined "Export CSV": Not planned for v1.')
		).toBeInTheDocument();

		await user.click(screen.getByText('Request declined in Inventory System'));

		expect(markReadSpy).toHaveBeenCalledWith(item.id);
		expect(onSelect).toHaveBeenCalledWith(item);
	});

	it('renders clean empty state, disables Mark all as read when 0 unread, and triggers Mark all as read when unread exist', async () => {
		const user = userEvent.setup();
		const loadSpy = vi
			.spyOn(notificationsStore, 'loadNotifications')
			.mockImplementation(async (filter = 'all') => {
				notificationsStore.filter = filter;
				notificationsStore.items = [];
				notificationsStore.unreadCount = 0;
				notificationsStore.loaded = true;
				notificationsStore.loading = false;
			});

		render(NotificationBellPopover);

		await user.click(screen.getByRole('button', { name: 'Notifications' }));

		await waitFor(() => {
			expect(screen.getByText("You're all caught up")).toBeInTheDocument();
		});
		const markAllBtn = screen.getByText('Mark all as read').closest('button');
		expect(markAllBtn).toBeDisabled();

		// Switch to Unread filter pill.
		await user.click(screen.getByText('Unread'));
		expect(loadSpy).toHaveBeenCalledWith('unread');

		// When unread items arrive, Mark all as read becomes enabled and calls markAllRead().
		const markAllSpy = vi.spyOn(notificationsStore, 'markAllRead').mockResolvedValue();
		notificationsStore.unreadCount = 2;
		await waitFor(() => {
			expect(markAllBtn).not.toBeDisabled();
		});
		await user.click(markAllBtn!);
		expect(markAllSpy).toHaveBeenCalledTimes(1);
	});
});
