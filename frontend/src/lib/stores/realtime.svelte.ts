/**
 * Singleton reactive Svelte 5 multiplexed WebSocket client managing Reqora's
 * single real-time connection per authenticated browser tab.
 *
 * Features (P4-S1):
 * - Authenticates via short-lived single-use SHA-256 hashed tickets (`POST /api/auth/ws-ticket`).
 * - Supports direct Render `wss://` URLs (`VITE_WS_URL` / `ws_url`) and same-origin
 *   Vite dev proxy fallback (`/api/ws`).
 * - Render free-tier resilience: 1.5s waking indicator, jittered exponential backoff
 *   (1s -> 2s -> 4s -> 8s -> 15s -> 30s), offline detection with manual Retry,
 *   and automatic REST `?since=` board + open comment thread catch-up on reconnect.
 * - Immediately halts reconnection on 401 ticket failure or close code 4001 (session revoked).
 * - Extensible `onEvent(type, handler)` API ready for P4-S2 Group Chat and P4-S3 Notifications.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import { chatStore } from '$lib/stores/chat.svelte';
import { commentsStore } from '$lib/stores/comments.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { notificationsStore } from '$lib/stores/notifications.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import { requestsStore } from '$lib/stores/requests.svelte';
import { soundStore } from '$lib/stores/sound.svelte';
import type {
	ConnectionStatus,
	WSAccessRequestSyncPayload,
	WSChatMessagePayload,
	WSChatReadReceiptPayload,
	WSChatTypingPayload,
	WSClientMessage,
	WSEventEnvelope,
	WSNotificationCreatedPayload,
	WSNotificationReadAllPayload,
	WSNotificationReadPayload,
	WSProjectAccessGrantedPayload,
	WSProjectRoomPayload,
	WSRequestCommentCreatedPayload,
	WSRequestCommentDeletedPayload,
	WSRequestEventPayload,
	WSRequestStatusChangedPayload,
	WSRequestWithdrawnPayload,
	WSTicketResponse
} from '$lib/types/domain';

/** Custom close code emitted by the Go hub when the user's session is revoked via logout. */
export const WS_CLOSE_SESSION_REVOKED = 4001;
/** Custom close code emitted when a user exceeds WS_MAX_CONNS_PER_USER. */
export const WS_CLOSE_SUPERSEDED = 4008;

/** Backoff delay ladder (milliseconds) before applying ±20% jitter. */
const RECONNECT_BACKOFF_MS = [1000, 2000, 4000, 8000, 15000, 30000] as const;
/** Delay before initial cold-start connect surfaces the slim "Waking server" banner. */
const WAKING_BANNER_DELAY_MS = 1500;
/** Number of consecutive failed reconnect attempts before switching to "offline" with Retry CTA. */
const MAX_RECONNECT_ATTEMPTS_BEFORE_OFFLINE = 5;

/** Minimal WebSocket instance contract allowing clean Vitest mocking. */
export interface WebSocketLike {
	readonly readyState: number;
	onopen: ((event: Event) => void) | null;
	onmessage: ((event: MessageEvent) => void) | null;
	onerror: ((event: Event) => void) | null;
	onclose: ((event: CloseEvent) => void) | null;
	send(data: string): void;
	close(code?: number, reason?: string): void;
}

/** Constructor signature for browser WebSocket or injected test doubles. */
export type WebSocketConstructor = new (url: string) => WebSocketLike;

/** Listener callback invoked when a specific server WebSocket event arrives. */
export type WSEventListener = (event: WSEventEnvelope) => void;

/** Optional runtime dependency overrides used exclusively in unit tests. */
export interface RealtimeConnectOptions {
	fetchImpl?: typeof fetch;
	WebSocketCtor?: WebSocketConstructor;
	viteWSUrl?: string;
	wakingDelayMs?: number;
	backoffScheduleMs?: readonly number[];
	jitterFn?: () => number;
}

/**
 * Resolves the final authenticated WebSocket upgrade URL (`...?ticket=...`)
 * following priority order:
 * 1. Explicit frontend `VITE_WS_URL` (production Vercel -> Render `wss://...`)
 * 2. Optional backend `ticketRes.ws_url` (`WS_PUBLIC_URL`)
 * 3. Same-origin `ws(s)://<location.host><ws_path>` (local Vite proxy or custom domain)
 *
 * @param ticketRes - Payload returned by `POST /api/auth/ws-ticket`.
 * @param viteWSUrl - Optional explicit WebSocket base URL override.
 * @param loc - Browser location object used for same-origin fallback.
 * @returns Full WebSocket URL including the single-use `ticket` query parameter.
 */
export function resolveWebSocketURL(
	ticketRes: WSTicketResponse,
	viteWSUrl?: string,
	loc?: Pick<Location, 'protocol' | 'host'>
): string {
	const explicit = (viteWSUrl ?? '').trim();
	const backendURL = (ticketRes.ws_url ?? '').trim();
	let base = '';

	if (isValidWSBaseURL(explicit)) {
		base = explicit;
	} else if (isValidWSBaseURL(backendURL)) {
		base = backendURL;
	} else {
		const targetLoc = loc ?? (typeof window !== 'undefined' ? window.location : null);
		const protocol = targetLoc?.protocol === 'https:' ? 'wss:' : 'ws:';
		const host = targetLoc?.host || 'localhost:5173';
		const wsPath = ticketRes.ws_path && ticketRes.ws_path.startsWith('/') ? ticketRes.ws_path : '/api/ws';
		base = `${protocol}//${host}${wsPath}`;
	}

	const separator = base.includes('?') ? '&' : '?';
	return `${base}${separator}ticket=${encodeURIComponent(ticketRes.ticket)}`;
}

/** Validates that raw is an absolute `ws://` or `wss://` URL without query/fragment. */
function isValidWSBaseURL(raw: string): boolean {
	if (!raw) return false;
	try {
		const parsed = new URL(raw);
		return (
			(parsed.protocol === 'ws:' || parsed.protocol === 'wss:') &&
			Boolean(parsed.host) &&
			!parsed.search &&
			!parsed.hash
		);
	} catch {
		return false;
	}
}

/** Computes jittered exponential backoff delay in milliseconds. */
function computeBackoffDelay(
	attemptIndex: number,
	schedule: readonly number[],
	jitterFn: () => number
): number {
	const base = schedule[Math.min(attemptIndex, schedule.length - 1)] ?? 30000;
	const factor = 0.8 + Math.max(0, Math.min(1, jitterFn())) * 0.4; // [0.8, 1.2]
	return Math.max(10, Math.round(base * factor));
}

/** Internal reactive multiplexed WebSocket state & reconnect orchestrator. */
class RealtimeStore {
	/** Live connection state driving AppShell's 32px ConnectionBanner. */
	connectionStatus = $state<ConnectionStatus>('connected');
	/** True once the current socket has completed the `connected` handshake. */
	isOpen = $state<boolean>(false);
	/** Count of completed reconnects after an initial connection drop. */
	reconnectCount = $state<number>(0);

	private active = false;
	private hasConnectedOnce = false;
	private consecutiveFailures = 0;
	private socket: WebSocketLike | null = null;
	private connectSeq = 0;

	private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
	private wakingTimer: ReturnType<typeof setTimeout> | null = null;
	private subscribedProjects = new Set<string>();
	private listeners = new Map<string, Set<WSEventListener>>();
	private recentRefreshTriggers = new Map<string, number>();

	private options: RealtimeConnectOptions = {};
	private networkListenersBound = false;

	/**
	 * Starts and maintains the single multiplexed WebSocket connection for the
	 * authenticated browser tab. Safe to call repeatedly (idempotent when active).
	 *
	 * @param options - Optional test dependency overrides.
	 */
	connect(options?: RealtimeConnectOptions): void {
		if (options) {
			this.options = options;
		}
		chatStore.setRealtimeSender((msg) => this.send(msg));
		if (this.active) {
			return;
		}
		this.active = true;
		this.consecutiveFailures = 0;
		this.bindNetworkListeners();
		void this.openConnection(false);
	}

	/**
	 * Cleanly closes any active WebSocket, cancels pending reconnect/waking
	 * timers, and resets connection status (used on sign-out or auth loss).
	 */
	disconnect(): void {
		this.active = false;
		this.connectSeq++;
		this.clearTimers();
		this.unbindNetworkListeners();
		this.isOpen = false;
		this.hasConnectedOnce = false;
		this.reconnectCount = 0;
		this.consecutiveFailures = 0;
		this.connectionStatus = 'connected';
		soundStore.clearSessionState();

		if (this.socket) {
			const sock = this.socket;
			this.socket = null;
			sock.onopen = null;
			sock.onmessage = null;
			sock.onerror = null;
			sock.onclose = null;
			try {
				sock.close(1000, 'client disconnect');
			} catch {
				// Ignore close errors on already-closed sockets.
			}
		}
	}

	/**
	 * Immediately resets backoff and attempts reconnection (wired to
	 * ConnectionBanner's manual "Retry" button in offline state).
	 */
	retryNow(): void {
		if (!this.active) {
			this.connect();
			return;
		}
		this.clearTimers();
		this.consecutiveFailures = 0;
		this.connectionStatus = this.hasConnectedOnce ? 'reconnecting' : 'waking';
		void this.openConnection(this.hasConnectedOnce);
	}

	/**
	 * Registers interest in real-time updates for `projectId` and sends
	 * `project.subscribe` immediately if the socket is open (and automatically
	 * on every future reconnect).
	 *
	 * @param projectId - Target project UUID.
	 */
	subscribeProject(projectId: string): void {
		const trimmed = projectId.trim();
		if (!trimmed) return;
		const added = !this.subscribedProjects.has(trimmed);
		this.subscribedProjects.add(trimmed);
		if (added && this.isOpen) {
			this.send({ type: 'project.subscribe', project_id: trimmed });
		}
	}

	/**
	 * Unregisters interest in `projectId` and sends `project.unsubscribe` when
	 * currently connected.
	 *
	 * @param projectId - Target project UUID.
	 */
	unsubscribeProject(projectId: string): void {
		const trimmed = projectId.trim();
		if (!trimmed) return;
		const removed = this.subscribedProjects.delete(trimmed);
		if (removed && this.isOpen) {
			this.send({ type: 'project.unsubscribe', project_id: trimmed });
		}
	}

	/**
	 * Transmits a JSON client command frame over the active socket if open.
	 *
	 * @param msg - Structured client command frame.
	 * @returns True if sent immediately on an open socket.
	 */
	send(msg: WSClientMessage): boolean {
		if (!this.socket || !this.isOpen) {
			return false;
		}
		try {
			this.socket.send(JSON.stringify(msg));
			return true;
		} catch {
			return false;
		}
	}

	/**
	 * Subscribes a custom listener to a specific server event type (used by
	 * project workspace routes and downstream P4-S2/P4-S3 modules).
	 *
	 * @param eventType - Server event type name (e.g. `'request.withdrawn'`).
	 * @param listener - Callback invoked on matching frames.
	 * @returns Unsubscribe cleanup function.
	 */
	onEvent(eventType: string, listener: WSEventListener): () => void {
		let set = this.listeners.get(eventType);
		if (!set) {
			set = new Set<WSEventListener>();
			this.listeners.set(eventType, set);
		}
		set.add(listener);
		return () => {
			const current = this.listeners.get(eventType);
			if (!current) return;
			current.delete(listener);
			if (current.size === 0) {
				this.listeners.delete(eventType);
			}
		};
	}

	/** Resets all state, subscriptions, listeners, and timers between Vitest tests. */
	resetForTests(): void {
		this.disconnect();
		this.subscribedProjects.clear();
		this.listeners.clear();
		this.recentRefreshTriggers.clear();
		this.options = {};
	}

	/** Acquires a single-use WS ticket and opens the WebSocket connection. */
	private async openConnection(isReconnect: boolean): Promise<void> {
		if (!this.active) return;

		if (typeof navigator !== 'undefined' && navigator.onLine === false) {
			this.connectionStatus = 'offline';
			return;
		}

		const seq = ++this.connectSeq;
		this.clearTimers();

		if (isReconnect) {
			this.connectionStatus = 'reconnecting';
		} else {
			// Avoid flashing the banner on fast connects; surface "Waking server" if Render is cold.
			const delay = this.options.wakingDelayMs ?? WAKING_BANNER_DELAY_MS;
			this.wakingTimer = setTimeout(() => {
				if (this.active && seq === this.connectSeq && !this.isOpen) {
					this.connectionStatus = 'waking';
				}
			}, delay);
		}

		let ticketRes: WSTicketResponse;
		try {
			ticketRes = await apiFetch<WSTicketResponse>('/api/auth/ws-ticket', {
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: this.options.fetchImpl
			});
		} catch (err) {
			if (!this.active || seq !== this.connectSeq) {
				return;
			}
			this.clearWakingTimer();
			if (err instanceof ApiError && err.status === 401) {
				// Session is no longer valid — halt reconnect loops immediately.
				this.disconnect();
				void authStore.hydrateSession({ force: true, fetchImpl: this.options.fetchImpl });
				return;
			}
			this.scheduleReconnect(seq);
			return;
		}

		if (!this.active || seq !== this.connectSeq) {
			return;
		}

		const Ctor =
			this.options.WebSocketCtor ??
			(typeof WebSocket !== 'undefined' ? (WebSocket as unknown as WebSocketConstructor) : null);
		if (!Ctor) {
			this.clearWakingTimer();
			this.connectionStatus = 'offline';
			return;
		}

		const viteWSUrl =
			this.options.viteWSUrl !== undefined
				? this.options.viteWSUrl
				: ((import.meta.env?.VITE_WS_URL as string | undefined) ?? '');
		const targetURL = resolveWebSocketURL(ticketRes, viteWSUrl);

		let sock: WebSocketLike;
		try {
			sock = new Ctor(targetURL);
		} catch {
			this.clearWakingTimer();
			this.scheduleReconnect(seq);
			return;
		}

		this.socket = sock;

		sock.onopen = () => {
			if (!this.active || seq !== this.connectSeq || this.socket !== sock) {
				return;
			}
			this.clearWakingTimer();
			this.isOpen = true;
			this.consecutiveFailures = 0;
			this.connectionStatus = 'connected';

			const wasReconnect = this.hasConnectedOnce;
			this.hasConnectedOnce = true;

			// Re-subscribe all desired project rooms on every open/reconnect.
			for (const projectId of this.subscribedProjects) {
				this.send({ type: 'project.subscribe', project_id: projectId });
			}

			if (wasReconnect) {
				this.reconnectCount++;
				void this.runReconnectCatchUp();
			}
		};

		sock.onmessage = (msgEvent: MessageEvent) => {
			if (!this.active || seq !== this.connectSeq || this.socket !== sock) {
				return;
			}
			this.handleRawMessage(msgEvent.data);
		};

		sock.onerror = () => {
			// Browsers always emit onclose right after onerror; reconnect is driven from onclose.
		};

		sock.onclose = (closeEvent: CloseEvent) => {
			if (this.socket === sock) {
				this.socket = null;
			}
			if (!this.active || seq !== this.connectSeq) {
				return;
			}
			this.clearWakingTimer();
			this.isOpen = false;

			if (closeEvent.code === WS_CLOSE_SESSION_REVOKED) {
				// Server explicitly revoked session on logout; do not reconnect.
				this.disconnect();
				void authStore.hydrateSession({ force: true, fetchImpl: this.options.fetchImpl });
				return;
			}

			this.scheduleReconnect(seq);
		};
	}

	/** Schedules jittered exponential-backoff reconnection or transitions to offline. */
	private scheduleReconnect(seq: number): void {
		if (!this.active || seq !== this.connectSeq) return;

		if (typeof navigator !== 'undefined' && navigator.onLine === false) {
			this.connectionStatus = 'offline';
			return;
		}

		this.consecutiveFailures++;
		if (this.consecutiveFailures >= MAX_RECONNECT_ATTEMPTS_BEFORE_OFFLINE) {
			this.connectionStatus = 'offline';
			return;
		}

		this.connectionStatus = this.hasConnectedOnce ? 'reconnecting' : 'waking';
		const schedule = this.options.backoffScheduleMs ?? RECONNECT_BACKOFF_MS;
		const jitter = this.options.jitterFn ?? Math.random;
		const delay = computeBackoffDelay(this.consecutiveFailures - 1, schedule, jitter);

		this.reconnectTimer = setTimeout(() => {
			this.reconnectTimer = null;
			if (this.active && seq === this.connectSeq) {
				void this.openConnection(true);
			}
		}, delay);
	}

	/**
	 * Reconciles any Kanban board updates, open comments, chat history,
	 * notifications, project list changes, and pending approvals missed while
	 * the WebSocket was disconnected (e.g., during a Render cold start).
	 */
	private async runReconnectCatchUp(): Promise<void> {
		const tasks: Promise<unknown>[] = [];

		const activeProjectId = requestsStore.activeProjectId;
		if (activeProjectId) {
			tasks.push(
				requestsStore.lastSyncedAt
					? requestsStore.syncRequestsSince(activeProjectId, requestsStore.lastSyncedAt, {
							fetchImpl: this.options.fetchImpl
						})
					: requestsStore.loadRequests(activeProjectId, undefined, {
							fetchImpl: this.options.fetchImpl
						})
			);
		}

		if (commentsStore.activeProjectId && commentsStore.activeRequestId) {
			tasks.push(
				commentsStore.loadComments(
					commentsStore.activeProjectId,
					commentsStore.activeRequestId,
					{ fetchImpl: this.options.fetchImpl }
				)
			);
		}

		if (chatStore.activeProjectId) {
			tasks.push(chatStore.syncOnReconnect({ fetchImpl: this.options.fetchImpl }));
		}

		tasks.push(notificationsStore.syncOnReconnect({ fetchImpl: this.options.fetchImpl }));

		if (authStore.status === 'authenticated') {
			tasks.push(
				projectsStore.loadProjects({
					force: true,
					fetchImpl: this.options.fetchImpl
				})
			);

			if (this.canManageApprovals()) {
				tasks.push(
					invitesStore.loadPendingApprovals({
						force: true,
						fetchImpl: this.options.fetchImpl
					})
				);
			}
		}

		await Promise.allSettled(tasks);
	}

	/** Parses and dispatches an inbound server JSON WebSocket frame. */
	private handleRawMessage(raw: unknown): void {
		if (typeof raw !== 'string') return;
		let ev: WSEventEnvelope;
		try {
			ev = JSON.parse(raw) as WSEventEnvelope;
		} catch {
			return;
		}
		if (!ev || typeof ev.type !== 'string') return;

		this.applyBuiltInEvent(ev);

		const registered = this.listeners.get(ev.type);
		if (registered) {
			for (const fn of Array.from(registered)) {
				fn(ev);
			}
		}
	}

	/** Applies P4-S1 live Kanban, comment, and project access revocation events to stores. */
	private applyBuiltInEvent(ev: WSEventEnvelope): void {
		const viewerId = authStore.user?.id ?? null;
		const projectId = ev.project_id ?? '';
		const project = projectId ? projectsStore.projects.find((p) => p.id === projectId) : undefined;
		const projectArchived = project ? project.archived_at !== null : false;

		switch (ev.type) {
			case 'request.created': {
				const payload = ev.payload as WSRequestEventPayload | undefined;
				if (!payload?.request) return;
				const isRemote = !viewerId || payload.request.submitted_by !== viewerId;
				requestsStore.applyRealtimeRequestUpsert(payload.request, viewerId, projectArchived, {
					pulse: isRemote
				});
				break;
			}
			case 'request.updated': {
				const payload = ev.payload as WSRequestEventPayload | undefined;
				if (!payload?.request) return;
				const isRemote = !viewerId || payload.request.submitted_by !== viewerId;
				requestsStore.applyRealtimeRequestUpsert(payload.request, viewerId, projectArchived, {
					pulse: isRemote
				});
				break;
			}
			case 'request.status_changed': {
				const payload = ev.payload as WSRequestStatusChangedPayload | undefined;
				if (!payload?.request) return;
				const isRemote = !viewerId || payload.actor_id !== viewerId;
				requestsStore.applyRealtimeRequestUpsert(payload.request, viewerId, projectArchived, {
					pulse: isRemote
				});
				break;
			}
			case 'request.withdrawn': {
				const payload = ev.payload as WSRequestWithdrawnPayload | undefined;
				if (!payload?.request_id || !projectId) return;
				requestsStore.applyRealtimeRequestWithdrawn(projectId, payload.request_id);
				break;
			}
			case 'request.comment_created': {
				const payload = ev.payload as WSRequestCommentCreatedPayload | undefined;
				if (!payload?.comment || !projectId) return;
				commentsStore.applyRealtimeCommentCreated(
					projectId,
					payload.comment,
					payload.comment_count,
					payload.request_updated_at,
					viewerId,
					projectArchived
				);
				break;
			}
			case 'request.comment_deleted': {
				const payload = ev.payload as WSRequestCommentDeletedPayload | undefined;
				if (!payload?.request_id || !payload?.comment_id || !projectId) return;
				commentsStore.applyRealtimeCommentDeleted(
					projectId,
					payload.request_id,
					payload.comment_id,
					payload.comment_count,
					payload.request_updated_at
				);
				break;
			}
			case 'chat.message_created': {
				const payload = ev.payload as WSChatMessagePayload | undefined;
				if (!payload?.message) return;
				chatStore.applyRealtimeMessageCreated(payload.message);
				if (payload.message.id && (!viewerId || payload.message.sender_id !== viewerId)) {
					soundStore.play('chat', `chat:${payload.message.id}`);
				}
				break;
			}
			case 'chat.message_updated': {
				const payload = ev.payload as WSChatMessagePayload | undefined;
				if (!payload?.message) return;
				chatStore.applyRealtimeMessageUpdated(payload.message);
				break;
			}
			case 'chat.message_deleted': {
				const payload = ev.payload as WSChatMessagePayload | undefined;
				if (!payload?.message) return;
				chatStore.applyRealtimeMessageDeleted(payload.message);
				break;
			}
			case 'chat.read_receipt': {
				const payload = ev.payload as WSChatReadReceiptPayload | undefined;
				if (!payload?.read_receipt) return;
				chatStore.applyRealtimeReadReceipt(payload.read_receipt);
				break;
			}
			case 'chat.typing': {
				const payload = ev.payload as WSChatTypingPayload | undefined;
				if (!payload?.user_id || !projectId) return;
				chatStore.applyRealtimeTyping(projectId, payload);
				break;
			}
			case 'notification.created': {
				const payload = ev.payload as WSNotificationCreatedPayload | undefined;
				if (!payload?.notification) return;
				notificationsStore.applyRealtimeCreated(payload);
				const item = payload.notification;
				if (item.type === 'access_approved') {
					const key = `project_granted:${item.project_id ?? ''}`;
					if (!this.wasRecentlyRefreshed(key, 2000)) {
						this.markRefreshed(key);
						void projectsStore
							.loadProjects({ force: true, fetchImpl: this.options.fetchImpl })
							.catch(() => {});
					}
				} else if (item.type === 'member_removed') {
					const key = `project_revoked:${item.project_id ?? ''}`;
					if (!this.wasRecentlyRefreshed(key, 2000)) {
						this.markRefreshed(key);
						void projectsStore
							.loadProjects({ force: true, fetchImpl: this.options.fetchImpl })
							.catch(() => {});
					}
				} else if (item.type === 'access_requested' && this.canManageApprovals()) {
					const key = `access_requested:${item.entity_id ?? ''}`;
					if (!this.wasRecentlyRefreshed(key, 2000)) {
						this.markRefreshed(key);
						void invitesStore
							.loadPendingApprovals({ force: true, fetchImpl: this.options.fetchImpl })
							.catch(() => {});
					}
				}
				if (item.id) {
					if (item.type === 'chat_message') {
						if (!viewerId || item.actor_id !== viewerId) {
							soundStore.play('chat', `chat:${item.entity_id || item.id}`);
						}
					} else {
						soundStore.play('notification', `notification:${item.id}`);
					}
				}
				break;
			}
			case 'notification.read': {
				const payload = ev.payload as WSNotificationReadPayload | undefined;
				if (!payload?.notification_id) return;
				notificationsStore.applyRealtimeRead(payload);
				break;
			}
			case 'notification.read_all': {
				const payload = ev.payload as WSNotificationReadAllPayload | undefined;
				notificationsStore.applyRealtimeReadAll(
					payload ?? { read_at: new Date().toISOString(), unread_count: 0 }
				);
				break;
			}
			case 'project.access_granted': {
				const payload = ev.payload as WSProjectAccessGrantedPayload | undefined;
				const grantedId = payload?.project_id || projectId;
				if (!grantedId) return;
				this.markRefreshed(`project_granted:${grantedId}`);
				void projectsStore
					.loadProjects({ force: true, fetchImpl: this.options.fetchImpl })
					.catch(() => {});
				break;
			}
			case 'access_request.created': {
				const payload = ev.payload as WSAccessRequestSyncPayload | undefined;
				if (!payload?.request_id || !this.canManageApprovals()) return;
				this.markRefreshed(`access_requested:${payload.request_id}`);
				void invitesStore
					.loadPendingApprovals({ force: true, fetchImpl: this.options.fetchImpl })
					.catch(() => {});
				break;
			}
			case 'access_request.updated': {
				const payload = ev.payload as WSAccessRequestSyncPayload | undefined;
				if (!payload?.request_id || !this.canManageApprovals()) return;
				void invitesStore
					.loadPendingApprovals({ force: true, fetchImpl: this.options.fetchImpl })
					.catch(() => {});
				if (payload.status === 'approved') {
					void projectsStore
						.loadProjects({ force: true, fetchImpl: this.options.fetchImpl })
						.catch(() => {});
				}
				break;
			}
			case 'project.access_revoked': {
				const payload = ev.payload as WSProjectRoomPayload | undefined;
				const revokedId = payload?.project_id || projectId;
				if (!revokedId) return;
				this.markRefreshed(`project_revoked:${revokedId}`);
				this.subscribedProjects.delete(revokedId);
				projectsStore.removeProjectLocally(revokedId);
				if (requestsStore.activeProjectId === revokedId) {
					requestsStore.resetForTests();
				}
				if (commentsStore.activeProjectId === revokedId) {
					commentsStore.clear();
				}
				chatStore.clearProject(revokedId);
				break;
			}
		}
	}

	private canManageApprovals(): boolean {
		const role = authStore.user?.global_role;
		return role === 'owner' || role === 'developer';
	}

	private markRefreshed(key: string): void {
		const now = Date.now();
		this.recentRefreshTriggers.set(key, now);
		if (this.recentRefreshTriggers.size > 64) {
			for (const [k, ts] of this.recentRefreshTriggers) {
				if (now - ts > 5000) {
					this.recentRefreshTriggers.delete(k);
				}
			}
		}
	}

	private wasRecentlyRefreshed(key: string, windowMs: number): boolean {
		const ts = this.recentRefreshTriggers.get(key);
		if (ts === undefined) return false;
		return Date.now() - ts < windowMs;
	}

	private readonly handleBrowserOnline = (): void => {
		if (!this.active) return;
		if (!this.isOpen) {
			this.retryNow();
		}
	};

	private readonly handleBrowserOffline = (): void => {
		if (!this.active) return;
		this.clearTimers();
		this.connectionStatus = 'offline';
	};

	private bindNetworkListeners(): void {
		if (this.networkListenersBound || typeof window === 'undefined') return;
		window.addEventListener('online', this.handleBrowserOnline);
		window.addEventListener('offline', this.handleBrowserOffline);
		this.networkListenersBound = true;
	}

	private unbindNetworkListeners(): void {
		if (!this.networkListenersBound || typeof window === 'undefined') return;
		window.removeEventListener('online', this.handleBrowserOnline);
		window.removeEventListener('offline', this.handleBrowserOffline);
		this.networkListenersBound = false;
	}

	private clearWakingTimer(): void {
		if (this.wakingTimer) {
			clearTimeout(this.wakingTimer);
			this.wakingTimer = null;
		}
	}

	private clearTimers(): void {
		this.clearWakingTimer();
		if (this.reconnectTimer) {
			clearTimeout(this.reconnectTimer);
			this.reconnectTimer = null;
		}
	}
}

/** Singleton reactive multiplexed WebSocket manager for the Reqora SPA. */
export const realtimeStore = new RealtimeStore();
