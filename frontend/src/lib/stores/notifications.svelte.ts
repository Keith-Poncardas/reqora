/**
 * Singleton reactive Svelte 5 notification store managing Reqora's real-time
 * in-app notification bell badge, cursor-paginated notification tray (bounded
 * to <= 100 items in memory), optimistic mark-read / mark-all-as-read,
 * multi-tab WebSocket synchronization, and Render reconnect catch-up.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	MarkAllNotificationsReadResponse,
	MarkNotificationReadResponse,
	NotificationFilter,
	NotificationItem,
	NotificationListResponse,
	NotificationUnreadCountResponse,
	WSNotificationCreatedPayload,
	WSNotificationReadAllPayload,
	WSNotificationReadPayload
} from '$lib/types/domain';

/** Page size requested per keyset cursor fetch. */
export const NOTIFICATIONS_PAGE_LIMIT = 20;
/** Hard upper bound on notification rows retained in memory to prevent bloat. */
export const MAX_TRAY_NOTIFICATIONS = 100;

/** Listener callback fired whenever a live notification.created WS frame arrives. */
export type IncomingNotificationListener = (
	item: NotificationItem,
	options: { suppressToast: boolean }
) => void;

/** Optional fetch override used in Vitest unit tests. */
export interface NotificationsRequestOptions {
	fetchImpl?: typeof fetch;
}

class NotificationsStore {
	items = $state<NotificationItem[]>([]);
	unreadCount = $state<number>(0);
	filter = $state<NotificationFilter>('all');
	loaded = $state<boolean>(false);
	loading = $state<boolean>(false);
	loadingMore = $state<boolean>(false);
	markingAll = $state<boolean>(false);
	hasMore = $state<boolean>(false);
	nextCursor = $state<string | null>(null);
	error = $state<string | null>(null);

	private loadSeq = 0;
	private activeChatProjectId: string | null = null;
	private activeChatTabOpen = false;
	private incomingListeners = new Set<IncomingNotificationListener>();

	/**
	 * Registers a listener invoked on live incoming `notification.created` WS
	 * frames (used by WorkspaceChrome for Sonner toasts and sidebar sync).
	 *
	 * @param listener - Callback receiving the incoming notification and toast hint.
	 * @returns Cleanup function removing the listener.
	 */
	onIncoming(listener: IncomingNotificationListener): () => void {
		this.incomingListeners.add(listener);
		return () => {
			this.incomingListeners.delete(listener);
		};
	}

	/**
	 * Tracks whether the user is currently viewing a specific project's active
	 * Chat tab so redundant chat toasts can be suppressed cleanly.
	 *
	 * @param projectId - Active project UUID or null when outside a project.
	 * @param isChatTabOpen - True when the project's Chat tab is currently visible.
	 */
	setActiveChatContext(projectId: string | null, isChatTabOpen: boolean): void {
		this.activeChatProjectId = projectId;
		this.activeChatTabOpen = Boolean(projectId && isChatTabOpen);
	}

	/**
	 * Hydrates the header unread badge count via lightweight REST endpoint.
	 *
	 * @param opts - Optional fetch override for tests.
	 */
	async loadUnreadCount(opts: NotificationsRequestOptions = {}): Promise<number> {
		const res = await apiFetch<NotificationUnreadCountResponse>(
			'/api/notifications/unread-count',
			{ fetchImpl: opts.fetchImpl }
		);
		this.unreadCount = Math.max(0, res.unread_count ?? 0);
		return this.unreadCount;
	}

	/**
	 * Loads the newest page of notifications for the active filter (`all` or `unread`).
	 *
	 * @param nextFilter - Optional filter override (`'all'` | `'unread'`).
	 * @param opts - Optional fetch override for tests.
	 */
	async loadNotifications(
		nextFilter: NotificationFilter = this.filter,
		opts: NotificationsRequestOptions = {}
	): Promise<void> {
		this.filter = nextFilter;
		const seq = ++this.loadSeq;
		this.loading = true;
		this.error = null;

		try {
			const params = new URLSearchParams();
			params.set('limit', String(NOTIFICATIONS_PAGE_LIMIT));
			if (nextFilter === 'unread') {
				params.set('unread_only', 'true');
			}
			const res = await apiFetch<NotificationListResponse>(
				`/api/notifications?${params.toString()}`,
				{ fetchImpl: opts.fetchImpl }
			);
			if (seq !== this.loadSeq) return;

			this.items = (res.notifications ?? []).slice(0, MAX_TRAY_NOTIFICATIONS);
			this.unreadCount = Math.max(0, res.unread_count ?? 0);
			this.hasMore = Boolean(res.has_more && res.next_cursor);
			this.nextCursor = res.next_cursor ?? null;
			this.loaded = true;
		} catch (err) {
			if (seq !== this.loadSeq) return;
			this.error =
				err instanceof ApiError
					? err.message
					: 'Unable to load notifications right now. Please try again.';
		} finally {
			if (seq === this.loadSeq) {
				this.loading = false;
			}
		}
	}

	/**
	 * Appends the next keyset page of older notifications using `nextCursor`,
	 * respecting the `MAX_TRAY_NOTIFICATIONS` memory cap.
	 *
	 * @param opts - Optional fetch override for tests.
	 */
	async loadOlder(opts: NotificationsRequestOptions = {}): Promise<void> {
		if (this.loadingMore || !this.hasMore || !this.nextCursor) return;
		if (this.items.length >= MAX_TRAY_NOTIFICATIONS) {
			this.hasMore = false;
			return;
		}

		const seq = this.loadSeq;
		this.loadingMore = true;
		this.error = null;

		try {
			const params = new URLSearchParams();
			params.set('limit', String(NOTIFICATIONS_PAGE_LIMIT));
			params.set('before', this.nextCursor);
			if (this.filter === 'unread') {
				params.set('unread_only', 'true');
			}
			const res = await apiFetch<NotificationListResponse>(
				`/api/notifications?${params.toString()}`,
				{ fetchImpl: opts.fetchImpl }
			);
			if (seq !== this.loadSeq) return;

			const existingIds = new Set(this.items.map((n) => n.id));
			const appended = (res.notifications ?? []).filter((n) => !existingIds.has(n.id));
			const merged = [...this.items, ...appended].slice(0, MAX_TRAY_NOTIFICATIONS);

			this.items = merged;
			this.unreadCount = Math.max(0, res.unread_count ?? this.unreadCount);
			this.nextCursor = res.next_cursor ?? null;
			this.hasMore = Boolean(
				res.has_more && res.next_cursor && merged.length < MAX_TRAY_NOTIFICATIONS
			);
		} catch (err) {
			if (seq !== this.loadSeq) return;
			this.error =
				err instanceof ApiError
					? err.message
					: 'Unable to load older notifications right now.';
		} finally {
			if (seq === this.loadSeq) {
				this.loadingMore = false;
			}
		}
	}

	/**
	 * Marks a single notification as read optimistically and reconciles the
	 * authoritative unread count from the backend response.
	 *
	 * @param notificationId - Notification UUID to mark read.
	 * @param opts - Optional fetch override for tests.
	 */
	async markRead(notificationId: string, opts: NotificationsRequestOptions = {}): Promise<void> {
		if (!notificationId) return;
		const idx = this.items.findIndex((n) => n.id === notificationId);
		const existing = idx >= 0 ? this.items[idx] : null;
		const wasUnread = existing ? existing.read_at === null : false;

		const optimisticReadAt = new Date().toISOString();
		if (existing && wasUnread) {
			this.unreadCount = Math.max(0, this.unreadCount - 1);
			if (this.filter === 'unread') {
				this.items = this.items.filter((n) => n.id !== notificationId);
			} else {
				this.items = this.items.map((n) =>
					n.id === notificationId ? { ...n, read_at: optimisticReadAt } : n
				);
			}
		}

		try {
			const res = await apiFetch<MarkNotificationReadResponse>(
				`/api/notifications/${encodeURIComponent(notificationId)}/read`,
				{
					method: 'PATCH',
					csrfToken: authStore.csrfToken,
					fetchImpl: opts.fetchImpl
				}
			);
			this.unreadCount = Math.max(0, res.unread_count ?? 0);
			if (this.filter === 'unread') {
				this.items = this.items.filter((n) => n.id !== notificationId);
			} else {
				this.items = this.items.map((n) =>
					n.id === notificationId ? res.notification : n
				);
			}
		} catch (err) {
			// Roll back optimistic mutation on failure.
			if (existing && wasUnread) {
				this.unreadCount = this.unreadCount + 1;
				if (this.filter === 'unread') {
					const restored = [existing, ...this.items.filter((n) => n.id !== existing.id)];
					restored.sort((a, b) => (a.id < b.id ? 1 : a.id > b.id ? -1 : 0));
					this.items = restored.slice(0, MAX_TRAY_NOTIFICATIONS);
				} else {
					this.items = this.items.map((n) => (n.id === notificationId ? existing : n));
				}
			}
			throw err;
		}
	}

	/**
	 * Marks all unread notifications for the authenticated user as read.
	 *
	 * @param opts - Optional fetch override for tests.
	 */
	async markAllRead(opts: NotificationsRequestOptions = {}): Promise<void> {
		if (this.markingAll || this.unreadCount === 0) return;
		this.markingAll = true;
		const prevItems = this.items;
		const prevUnread = this.unreadCount;
		const nowISO = new Date().toISOString();

		this.unreadCount = 0;
		if (this.filter === 'unread') {
			this.items = [];
			this.hasMore = false;
			this.nextCursor = null;
		} else {
			this.items = this.items.map((n) => (n.read_at ? n : { ...n, read_at: nowISO }));
		}

		try {
			const res = await apiFetch<MarkAllNotificationsReadResponse>(
				'/api/notifications/read-all',
				{
					method: 'POST',
					csrfToken: authStore.csrfToken,
					fetchImpl: opts.fetchImpl
				}
			);
			this.unreadCount = Math.max(0, res.unread_count ?? 0);
		} catch (err) {
			this.items = prevItems;
			this.unreadCount = prevUnread;
			throw err;
		} finally {
			this.markingAll = false;
		}
	}

	/**
	 * Reconciles unread count and (if previously opened) the newest tray items
	 * after a WebSocket reconnect following a Render cold start or network drop.
	 *
	 * @param opts - Optional fetch override for tests.
	 */
	async syncOnReconnect(opts: NotificationsRequestOptions = {}): Promise<void> {
		if (this.loaded) {
			await this.loadNotifications(this.filter, opts);
		} else {
			await this.loadUnreadCount(opts);
		}
	}

	/**
	 * Ingests a real-time `notification.created` WebSocket payload, deduplicating
	 * against existing items, enforcing the 100-item memory bound, and firing
	 * incoming toast/chrome listeners.
	 *
	 * @param payload - Parsed `notification.created` payload.
	 */
	applyRealtimeCreated(payload: WSNotificationCreatedPayload): void {
		if (!payload?.notification?.id) return;
		const incoming = payload.notification;
		this.unreadCount = Math.max(0, payload.unread_count ?? this.unreadCount + 1);

		const alreadyPresent = this.items.some((n) => n.id === incoming.id);
		if (!alreadyPresent) {
			this.items = [incoming, ...this.items].slice(0, MAX_TRAY_NOTIFICATIONS);
		}

		const suppressToast =
			incoming.type === 'chat_message' &&
			this.activeChatTabOpen &&
			Boolean(incoming.project_id) &&
			incoming.project_id === this.activeChatProjectId;

		for (const listener of Array.from(this.incomingListeners)) {
			listener(incoming, { suppressToast });
		}
	}

	/**
	 * Synchronizes a single notification marked read in another open tab.
	 *
	 * @param payload - Parsed `notification.read` payload.
	 */
	applyRealtimeRead(payload: WSNotificationReadPayload): void {
		if (!payload?.notification_id) return;
		this.unreadCount = Math.max(0, payload.unread_count ?? 0);
		if (this.filter === 'unread') {
			this.items = this.items.filter((n) => n.id !== payload.notification_id);
		} else {
			this.items = this.items.map((n) =>
				n.id === payload.notification_id
					? { ...n, read_at: n.read_at ?? payload.read_at }
					: n
			);
		}
	}

	/**
	 * Synchronizes mark-all-as-read initiated from another open browser tab.
	 *
	 * @param payload - Parsed `notification.read_all` payload.
	 */
	applyRealtimeReadAll(payload: WSNotificationReadAllPayload): void {
		this.unreadCount = Math.max(0, payload?.unread_count ?? 0);
		if (this.filter === 'unread') {
			this.items = [];
			this.hasMore = false;
			this.nextCursor = null;
		} else {
			const ts = payload?.read_at || new Date().toISOString();
			this.items = this.items.map((n) => (n.read_at ? n : { ...n, read_at: ts }));
		}
	}

	/** Clears all cached notification state on sign-out or test reset. */
	reset(): void {
		this.loadSeq++;
		this.items = [];
		this.unreadCount = 0;
		this.filter = 'all';
		this.loaded = false;
		this.loading = false;
		this.loadingMore = false;
		this.markingAll = false;
		this.hasMore = false;
		this.nextCursor = null;
		this.error = null;
		this.activeChatProjectId = null;
		this.activeChatTabOpen = false;
	}
}

/** Singleton reactive notification store shared across the Reqora SPA. */
export const notificationsStore = new NotificationsStore();
