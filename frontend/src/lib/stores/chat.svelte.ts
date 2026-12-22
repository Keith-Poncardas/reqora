/**
 * Reactive Svelte 5 singleton store managing Reqora's Project Group Chat
 * (P4-S2) with memory-bounded bidirectional infinite scroll, latest-first
 * initial loading, smooth live-arrival animation tagging, throttled ephemeral
 * typing indicators, and debounced monotonic O(members) read-receipt watermarks.
 *
 * Memory Optimization Guarantee:
 * - Retains at most `MAX_WINDOW_MESSAGES` (200) messages in RAM/DOM for the
 *   active project, pruning the opposite end while preserving UUIDv7 cursors
 *   (`hasOlder` / `hasNewer`) so arbitrary conversation lengths never bloat memory.
 * - Immediately releases retained messages and timers on project switch or
 *   `project.access_revoked`.
 */
import { SvelteMap, SvelteSet } from 'svelte/reactivity';
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	ChatListResponse,
	ChatMessage,
	ChatMessageBroadcastDTO,
	ChatReadReceipt,
	TypingUser,
	UpsertChatReadReceiptResponse,
	WSClientMessage,
	WSChatTypingPayload
} from '$lib/types/domain';

/** Default page size requested per keyset pagination call. */
export const CHAT_PAGE_LIMIT = 50;
/** Strict sliding-window cap preventing browser RAM/DOM bloat in long chats. */
export const MAX_WINDOW_MESSAGES = 200;

/** Minimum interval between outbound `chat.typing` `{ is_typing: true }` frames. */
const TYPING_SEND_THROTTLE_MS = 2000;
/** Idle timeout after which the composer emits `{ is_typing: false }`. */
const TYPING_IDLE_STOP_MS = 3000;
/** Receiver-side safety expiry for remote typers if disconnect drops stop frame. */
const REMOTE_TYPING_EXPIRE_MS = 4500;
/** Debounce delay before persisting an advancing read-receipt watermark. */
const READ_RECEIPT_DEBOUNCE_MS = 400;
/** Duration newly sent/received bubbles keep their entrance animation class. */
const FRESH_BUBBLE_ANIMATION_MS = 350;

/** Optional runtime dependency overrides used in Vitest unit tests. */
export interface ChatStoreOptions {
	fetchImpl?: typeof fetch;
}

/** Converts a viewer-neutral WebSocket broadcast DTO into a viewer-scoped ChatMessage. */
function hydrateBroadcastMessage(
	dto: ChatMessageBroadcastDTO,
	viewerId: string | null,
	projectArchived: boolean
): ChatMessage {
	const isDeleted = dto.is_deleted || dto.deleted_at !== null;
	const canMutate = !projectArchived && !isDeleted && Boolean(viewerId) && dto.sender_id === viewerId;
	return {
		...dto,
		body: isDeleted ? '' : dto.body,
		is_deleted: isDeleted,
		can_edit: canMutate,
		can_delete: canMutate
	};
}

/** Sorts messages ascending by time-ordered UUIDv7 ID. */
function compareUUIDv7(a: string, b: string): number {
	if (a < b) return -1;
	if (a > b) return 1;
	return 0;
}

/** Internal reactive state container for Project Group Chat. */
class ChatStore {
	/** Project UUID currently bound to this chat store. */
	activeProjectId = $state<string | null>(null);
	/** Chronologically ordered (oldest -> newest) sliding window of messages (<= 200). */
	messages = $state<ChatMessage[]>([]);
	/** Active project members' read-receipt watermarks indexed by user_id. */
	readReceipts = $state<ChatReadReceipt[]>([]);
	/** Active remote typers in the active project (excluding current viewer). */
	typingUsers = $state<TypingUser[]>([]);

	/** True while loading the initial latest-50 page on tab open. */
	loadingInitial = $state<boolean>(false);
	/** True while fetching older history (`?before=...`). */
	loadingOlder = $state<boolean>(false);
	/** True while fetching newer history (`?after=...`) from detached history mode. */
	loadingNewer = $state<boolean>(false);
	/** True after the initial page for activeProjectId has completed at least once. */
	loaded = $state<boolean>(false);
	/** True while sending a new message. */
	sending = $state<boolean>(false);
	/** Sanitized user-facing load error message. */
	error = $state<string | null>(null);

	/** True when older messages exist before `messages[0]`. */
	hasOlder = $state<boolean>(false);
	/** True when newer messages exist after `messages[messages.length - 1]` (detached window). */
	hasNewer = $state<boolean>(false);
	/** True when remote messages exist that the user has not viewed on the Chat tab yet. */
	hasUnread = $state<boolean>(false);
	/** Count of live remote messages received while scrolled away or in detached history mode. */
	pendingLiveCount = $state<number>(0);

	/** Live-arriving message IDs that should render with the smooth entrance animation. */
	freshAnimatedIds = new SvelteSet<string>();

	private chatTabActive = false;
	private activeProjectArchived = false;
	private loadSeq = 0;
	private olderCursor: string | null = null;
	private newerCursor: string | null = null;

	private realtimeSender: ((msg: WSClientMessage) => boolean) | null = null;
	private lastTypingTrueSentAt = 0;
	private currentlyTyping = false;
	private typingIdleTimer: ReturnType<typeof setTimeout> | null = null;
	private remoteTypingTimers = new SvelteMap<string, ReturnType<typeof setTimeout>>();

	private readReceiptTimer: ReturnType<typeof setTimeout> | null = null;
	private pendingReadMessageId: string | null = null;
	private lastAckedReadMessageId: string | null = null;
	private freshTimers = new Map<string, ReturnType<typeof setTimeout>>();

	/**
	 * Registers the outbound WebSocket send callback (wired by realtimeStore to
	 * avoid circular ES module dependencies).
	 */
	setRealtimeSender(sender: ((msg: WSClientMessage) => boolean) | null): void {
		this.realtimeSender = sender;
	}

	/**
	 * Binds the store to the active workspace project, releasing any previous
	 * project's messages and timers immediately to prevent memory retention.
	 *
	 * @param projectId - Active project UUID.
	 * @param archived - Whether the active project is archived (read-only).
	 */
	bindProject(projectId: string, archived: boolean): void {
		const trimmed = projectId.trim();
		if (!trimmed) return;
		this.activeProjectArchived = archived;
		if (this.activeProjectId === trimmed) {
			return;
		}
		this.resetProjectState();
		this.activeProjectId = trimmed;
	}

	/** Updates whether the active project is archived (e.g. after ProjectSettings toggle). */
	setProjectArchived(archived: boolean): void {
		this.activeProjectArchived = archived;
		if (archived) {
			this.stopTypingImmediately();
			this.cancelPendingReadReceipt();
		}
		const viewerId = authStore.user?.id ?? null;
		this.messages = this.messages.map((m) => ({
			...m,
			can_edit: !archived && !m.is_deleted && Boolean(viewerId) && m.sender_id === viewerId,
			can_delete: !archived && !m.is_deleted && Boolean(viewerId) && m.sender_id === viewerId
		}));
	}

	/**
	 * Tracks whether the user is currently viewing the Project Chat tab so
	 * unread tab indicators and automatic read receipts stay accurate.
	 */
	setChatTabActive(active: boolean): void {
		this.chatTabActive = active;
		if (active) {
			this.hasUnread = false;
			if (!this.hasNewer && this.messages.length > 0) {
				const latest = this.messages[this.messages.length - 1];
				if (latest) {
					this.scheduleReadReceipt(latest.id);
				}
			}
		} else {
			this.stopTypingImmediately();
		}
	}

	/**
	 * Performs a lightweight latest-1 peek when entering a project on another tab
	 * (such as Board) to determine whether the Chat tab should show an unread dot
	 * without loading full history into memory prematurely.
	 */
	async checkUnreadStatus(projectId: string, options?: ChatStoreOptions): Promise<void> {
		const trimmed = projectId.trim();
		if (!trimmed) return;
		const seq = this.loadSeq;
		try {
			const res = await apiFetch<ChatListResponse>(
				`/api/projects/${encodeURIComponent(trimmed)}/chat/messages?limit=1`,
				{ fetchImpl: options?.fetchImpl }
			);
			if (this.activeProjectId !== trimmed || seq !== this.loadSeq || this.chatTabActive) {
				return;
			}
			this.syncViewerWatermarkFromReceipts(res.read_receipts);
			const latest = res.messages[res.messages.length - 1];
			const viewerId = authStore.user?.id ?? null;
			if (
				latest &&
				latest.sender_id !== viewerId &&
				(!this.lastAckedReadMessageId ||
					compareUUIDv7(latest.id, this.lastAckedReadMessageId) > 0)
			) {
				this.hasUnread = true;
			}
		} catch {
			// Best-effort badge probe; opening the Chat tab handles error states directly.
		}
	}

	/**
	 * Fetches the **most recent** `CHAT_PAGE_LIMIT` (50) messages for `projectId`
	 * (`ORDER BY id DESC LIMIT 50` reversed to chronological ascending) and resets
	 * the sliding window cleanly to the live tail.
	 */
	async loadLatest(projectId: string, options?: ChatStoreOptions): Promise<void> {
		const trimmed = projectId.trim();
		if (!trimmed) return;

		if (this.activeProjectId !== trimmed) {
			this.resetProjectState();
			this.activeProjectId = trimmed;
		}

		const seq = ++this.loadSeq;
		this.loadingInitial = true;
		this.error = null;

		try {
			const res = await apiFetch<ChatListResponse>(
				`/api/projects/${encodeURIComponent(trimmed)}/chat/messages?limit=${CHAT_PAGE_LIMIT}`,
				{ fetchImpl: options?.fetchImpl }
			);
			if (seq !== this.loadSeq || this.activeProjectId !== trimmed) {
				return;
			}
			this.messages = res.messages;
			this.readReceipts = res.read_receipts;
			this.syncViewerWatermarkFromReceipts(res.read_receipts);
			this.hasOlder = res.has_more;
			this.olderCursor = res.next_cursor ?? res.messages[0]?.id ?? null;
			this.hasNewer = false;
			this.newerCursor = null;
			this.pendingLiveCount = 0;
			this.loaded = true;

			if (this.chatTabActive) {
				this.hasUnread = false;
				const latest = res.messages[res.messages.length - 1];
				if (latest) {
					this.scheduleReadReceipt(latest.id);
				}
			}
		} catch (err) {
			if (seq !== this.loadSeq || this.activeProjectId !== trimmed) {
				return;
			}
			this.error =
				err instanceof ApiError
					? err.message
					: 'Unable to load project chat right now. Please try again.';
		} finally {
			if (seq === this.loadSeq) {
				this.loadingInitial = false;
			}
		}
	}

	/**
	 * Loads the next older page (`?before=<olderCursor>&limit=50`) for upward
	 * infinite scroll and enforces `MAX_WINDOW_MESSAGES` (200) by pruning excess
	 * tail items into detached history mode (`hasNewer = true`).
	 *
	 * @returns Number of newly prepended messages.
	 */
	async loadOlder(options?: ChatStoreOptions): Promise<number> {
		const projectId = this.activeProjectId;
		if (!projectId || !this.hasOlder || this.loadingOlder || this.loadingInitial) {
			return 0;
		}
		const cursor = this.olderCursor ?? this.messages[0]?.id ?? null;
		if (!cursor) {
			this.hasOlder = false;
			return 0;
		}

		const seq = this.loadSeq;
		this.loadingOlder = true;
		try {
			const res = await apiFetch<ChatListResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/chat/messages?before=${encodeURIComponent(cursor)}&limit=${CHAT_PAGE_LIMIT}`,
				{ fetchImpl: options?.fetchImpl }
			);
			if (seq !== this.loadSeq || this.activeProjectId !== projectId) {
				return 0;
			}

			const existingIds = new Set(this.messages.map((m) => m.id));
			const incoming = res.messages.filter((m) => !existingIds.has(m.id));
			let combined = [...incoming, ...this.messages];

			this.hasOlder = res.has_more;
			this.olderCursor = res.next_cursor ?? combined[0]?.id ?? null;

			// Sliding-window memory cap: trim excess newest items when scrolling deep up.
			if (combined.length > MAX_WINDOW_MESSAGES) {
				combined = combined.slice(0, MAX_WINDOW_MESSAGES);
				this.hasNewer = true;
				this.newerCursor = combined[combined.length - 1]?.id ?? null;
			}

			this.messages = combined;
			this.mergeReadReceipts(res.read_receipts);
			return incoming.length;
		} catch (err) {
			if (seq === this.loadSeq && this.activeProjectId === projectId) {
				this.error =
					err instanceof ApiError ? err.message : 'Unable to load older messages right now.';
			}
			return 0;
		} finally {
			if (seq === this.loadSeq) {
				this.loadingOlder = false;
			}
		}
	}

	/**
	 * Loads the next newer page (`?after=<newerCursor>&limit=50`) when scrolling
	 * back down from detached history mode, pruning top head messages to stay
	 * strictly within `MAX_WINDOW_MESSAGES` (200).
	 *
	 * @returns Number of newly appended messages.
	 */
	async loadNewer(options?: ChatStoreOptions): Promise<number> {
		const projectId = this.activeProjectId;
		if (!projectId || !this.hasNewer || this.loadingNewer || this.loadingInitial) {
			return 0;
		}
		const cursor = this.newerCursor ?? this.messages[this.messages.length - 1]?.id ?? null;
		if (!cursor) {
			this.hasNewer = false;
			return 0;
		}

		const seq = this.loadSeq;
		this.loadingNewer = true;
		try {
			const res = await apiFetch<ChatListResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/chat/messages?after=${encodeURIComponent(cursor)}&limit=${CHAT_PAGE_LIMIT}`,
				{ fetchImpl: options?.fetchImpl }
			);
			if (seq !== this.loadSeq || this.activeProjectId !== projectId) {
				return 0;
			}

			const existingIds = new Set(this.messages.map((m) => m.id));
			const incoming = res.messages.filter((m) => !existingIds.has(m.id));
			let combined = [...this.messages, ...incoming];

			if (combined.length > MAX_WINDOW_MESSAGES) {
				combined = combined.slice(combined.length - MAX_WINDOW_MESSAGES);
				this.hasOlder = true;
				this.olderCursor = combined[0]?.id ?? null;
			}

			this.messages = combined;
			this.hasNewer = res.has_more;
			this.newerCursor = res.has_more ? (res.next_cursor ?? combined[combined.length - 1]?.id ?? null) : null;
			if (!this.hasNewer) {
				this.pendingLiveCount = 0;
				const latest = combined[combined.length - 1];
				if (this.chatTabActive && latest) {
					this.scheduleReadReceipt(latest.id);
				}
			}
			this.mergeReadReceipts(res.read_receipts);
			return incoming.length;
		} finally {
			if (seq === this.loadSeq) {
				this.loadingNewer = false;
			}
		}
	}

	/**
	 * Resets cleanly back to the most recent 50 messages at the live tail
	 * (wired to the floating "Jump to latest" / "New messages" pill).
	 */
	async jumpToLatest(options?: ChatStoreOptions): Promise<void> {
		if (!this.activeProjectId) return;
		this.pendingLiveCount = 0;
		if (this.hasNewer) {
			await this.loadLatest(this.activeProjectId, options);
		} else if (this.chatTabActive && this.messages.length > 0) {
			const latest = this.messages[this.messages.length - 1];
			if (latest) {
				this.scheduleReadReceipt(latest.id);
			}
		}
	}

	/**
	 * Sends a new plain-text chat message via REST, deduplicating cleanly against
	 * the subsequent `chat.message_created` WebSocket echo.
	 */
	async sendMessage(
		projectId: string,
		body: string,
		options?: ChatStoreOptions
	): Promise<ChatMessage> {
		this.sending = true;
		this.stopTypingImmediately();
		try {
			const res = await apiFetch<{ message: ChatMessage }>(
				`/api/projects/${encodeURIComponent(projectId)}/chat/messages`,
				{
					method: 'POST',
					json: { body },
					csrfToken: authStore.csrfToken,
					fetchImpl: options?.fetchImpl
				}
			);
			const created = res.message;
			if (this.activeProjectId === projectId) {
				if (this.hasNewer) {
					// User sent a message while browsing old history -> jump back to live tail.
					await this.loadLatest(projectId, options);
				} else {
					this.upsertLiveMessage(created, { animate: true });
				}
				this.lastAckedReadMessageId = created.id;
			}
			return created;
		} finally {
			this.sending = false;
		}
	}

	/** Edits the caller's own active chat message via REST PATCH. */
	async editMessage(
		projectId: string,
		messageId: string,
		body: string,
		options?: ChatStoreOptions
	): Promise<ChatMessage> {
		const res = await apiFetch<{ message: ChatMessage }>(
			`/api/projects/${encodeURIComponent(projectId)}/chat/messages/${encodeURIComponent(messageId)}`,
			{
				method: 'PATCH',
				json: { body },
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		if (this.activeProjectId === projectId) {
			this.replaceExistingMessage(res.message);
		}
		return res.message;
	}

	/** Soft-deletes the caller's own active chat message via REST DELETE. */
	async deleteMessage(
		projectId: string,
		messageId: string,
		options?: ChatStoreOptions
	): Promise<ChatMessage> {
		const res = await apiFetch<{ message: ChatMessage }>(
			`/api/projects/${encodeURIComponent(projectId)}/chat/messages/${encodeURIComponent(messageId)}`,
			{
				method: 'DELETE',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		if (this.activeProjectId === projectId) {
			this.replaceExistingMessage(res.message);
		}
		return res.message;
	}

	/**
	 * Schedules a debounced, monotonic read-receipt watermark update for the
	 * active project (skipped when archived, hidden, or already acknowledged).
	 */
	scheduleReadReceipt(messageId: string, options?: ChatStoreOptions): void {
		if (!this.activeProjectId || this.activeProjectArchived || !messageId) return;
		if (typeof document !== 'undefined' && document.visibilityState === 'hidden') return;
		if (
			this.lastAckedReadMessageId &&
			compareUUIDv7(messageId, this.lastAckedReadMessageId) <= 0
		) {
			return;
		}
		if (
			this.pendingReadMessageId &&
			compareUUIDv7(messageId, this.pendingReadMessageId) <= 0
		) {
			return;
		}

		this.pendingReadMessageId = messageId;
		if (this.readReceiptTimer) {
			clearTimeout(this.readReceiptTimer);
		}
		const targetProjectId = this.activeProjectId;
		this.readReceiptTimer = setTimeout(() => {
			this.readReceiptTimer = null;
			const toAck = this.pendingReadMessageId;
			this.pendingReadMessageId = null;
			if (!toAck || this.activeProjectId !== targetProjectId || this.activeProjectArchived) {
				return;
			}
			void this.flushReadReceipt(targetProjectId, toAck, options);
		}, READ_RECEIPT_DEBOUNCE_MS);
	}

	/**
	 * Throttles outbound ephemeral `chat.typing` frames (`2000ms` min interval
	 * for `true`, `3000ms` idle auto-stop, immediate `false` on clear/blur/send).
	 */
	notifyTyping(isTyping: boolean): void {
		const projectId = this.activeProjectId;
		if (!projectId || this.activeProjectArchived || !this.realtimeSender) return;

		if (!isTyping) {
			this.stopTypingImmediately();
			return;
		}

		const now = Date.now();
		if (!this.currentlyTyping || now - this.lastTypingTrueSentAt >= TYPING_SEND_THROTTLE_MS) {
			this.currentlyTyping = true;
			this.lastTypingTrueSentAt = now;
			this.realtimeSender({
				type: 'chat.typing',
				project_id: projectId,
				payload: { is_typing: true }
			});
		}

		if (this.typingIdleTimer) {
			clearTimeout(this.typingIdleTimer);
		}
		this.typingIdleTimer = setTimeout(() => {
			this.typingIdleTimer = null;
			this.stopTypingImmediately();
		}, TYPING_IDLE_STOP_MS);
	}

	/** Applies an inbound `chat.message_created` WebSocket event. */
	applyRealtimeMessageCreated(dto: ChatMessageBroadcastDTO): void {
		if (!this.activeProjectId || dto.project_id !== this.activeProjectId) {
			return;
		}
		const viewerId = authStore.user?.id ?? null;
		const isSelf = Boolean(viewerId) && dto.sender_id === viewerId;

		// Clear sender's typing indicator immediately on message arrival.
		this.removeRemoteTyper(dto.sender_id);

		if (!this.chatTabActive && !isSelf) {
			this.hasUnread = true;
		}

		if (!this.loaded) {
			return;
		}

		if (this.hasNewer) {
			// User is reading deep history; increment badge without disrupting their window.
			if (!isSelf) {
				this.pendingLiveCount++;
			}
			return;
		}

		const hydrated = hydrateBroadcastMessage(dto, viewerId, this.activeProjectArchived);
		const alreadyExists = this.messages.some((m) => m.id === hydrated.id);
		this.upsertLiveMessage(hydrated, { animate: !alreadyExists });

		if (this.chatTabActive && !isSelf) {
			this.scheduleReadReceipt(hydrated.id);
		}
	}

	/** Applies an inbound `chat.message_updated` WebSocket event. */
	applyRealtimeMessageUpdated(dto: ChatMessageBroadcastDTO): void {
		if (!this.activeProjectId || dto.project_id !== this.activeProjectId) {
			return;
		}
		const viewerId = authStore.user?.id ?? null;
		const hydrated = hydrateBroadcastMessage(dto, viewerId, this.activeProjectArchived);
		this.replaceExistingMessage(hydrated);
	}

	/** Applies an inbound `chat.message_deleted` WebSocket event (body masked to ""). */
	applyRealtimeMessageDeleted(dto: ChatMessageBroadcastDTO): void {
		if (!this.activeProjectId || dto.project_id !== this.activeProjectId) {
			return;
		}
		const viewerId = authStore.user?.id ?? null;
		const hydrated = hydrateBroadcastMessage(
			{ ...dto, body: '', is_deleted: true },
			viewerId,
			this.activeProjectArchived
		);
		this.replaceExistingMessage(hydrated);
	}

	/** Applies an inbound `chat.read_receipt` WebSocket event monotonically. */
	applyRealtimeReadReceipt(receipt: ChatReadReceipt): void {
		if (!this.activeProjectId || receipt.project_id !== this.activeProjectId) {
			return;
		}
		this.mergeReadReceipts([receipt]);
		this.syncViewerWatermarkFromReceipts([receipt]);
	}

	/** Applies an inbound ephemeral `chat.typing` WebSocket event with 4.5s auto-expiry. */
	applyRealtimeTyping(projectId: string, payload: WSChatTypingPayload): void {
		if (!this.activeProjectId || projectId !== this.activeProjectId) {
			return;
		}
		const viewerId = authStore.user?.id ?? null;
		if (viewerId && payload.user_id === viewerId) {
			return;
		}

		if (!payload.is_typing) {
			this.removeRemoteTyper(payload.user_id);
			return;
		}

		const existingIdx = this.typingUsers.findIndex((u) => u.user_id === payload.user_id);
		const entry: TypingUser = {
			user_id: payload.user_id,
			user_name: payload.user_name,
			avatar_url: payload.avatar_url
		};
		if (existingIdx >= 0) {
			const next = this.typingUsers.slice();
			next[existingIdx] = entry;
			this.typingUsers = next;
		} else {
			this.typingUsers = [...this.typingUsers, entry];
		}

		const prevTimer = this.remoteTypingTimers.get(payload.user_id);
		if (prevTimer) {
			clearTimeout(prevTimer);
		}
		const timer = setTimeout(() => {
			this.removeRemoteTyper(payload.user_id);
		}, REMOTE_TYPING_EXPIRE_MS);
		this.remoteTypingTimers.set(payload.user_id, timer);
	}

	/**
	 * Reconciles missed chat messages, edits, soft-deletions, and read receipts
	 * after a WebSocket reconnect (e.g. Render free-tier cold start).
	 */
	async syncOnReconnect(options?: ChatStoreOptions): Promise<void> {
		const projectId = this.activeProjectId;
		if (!projectId) return;

		if (!this.loaded) {
			if (!this.chatTabActive) {
				await this.checkUnreadStatus(projectId, options);
			}
			return;
		}

		if (this.hasNewer) {
			// Do not yank user away from older history; just probe latest for receipts.
			return;
		}

		const seq = this.loadSeq;
		try {
			const res = await apiFetch<ChatListResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/chat/messages?limit=${CHAT_PAGE_LIMIT}`,
				{ fetchImpl: options?.fetchImpl }
			);
			if (seq !== this.loadSeq || this.activeProjectId !== projectId) {
				return;
			}

			// Merge latest window into existing messages cleanly, preserving older loaded rows up to 200.
			const byId = new Map<string, ChatMessage>();
			for (const m of this.messages) {
				byId.set(m.id, m);
			}
			for (const m of res.messages) {
				byId.set(m.id, m);
			}
			let merged = Array.from(byId.values()).sort((a, b) => compareUUIDv7(a.id, b.id));
			if (merged.length > MAX_WINDOW_MESSAGES) {
				merged = merged.slice(merged.length - MAX_WINDOW_MESSAGES);
				this.hasOlder = true;
				this.olderCursor = merged[0]?.id ?? null;
			} else if (res.has_more) {
				this.hasOlder = true;
			}

			this.messages = merged;
			this.readReceipts = res.read_receipts;
			this.syncViewerWatermarkFromReceipts(res.read_receipts);

			if (this.chatTabActive && merged.length > 0) {
				const latest = merged[merged.length - 1];
				if (latest) {
					this.scheduleReadReceipt(latest.id, options);
				}
			}
		} catch {
			// Non-fatal reconnect catch-up failure.
		}
	}

	/** Clears retained project chat state if `projectId` matches the active project. */
	clearProject(projectId: string): void {
		if (!projectId || this.activeProjectId !== projectId) {
			return;
		}
		this.resetProjectState();
		this.activeProjectId = null;
	}

	/** Resets all state and timers cleanly between Vitest runs. */
	resetForTests(): void {
		this.resetProjectState();
		this.activeProjectId = null;
		this.chatTabActive = false;
		this.activeProjectArchived = false;
		this.realtimeSender = null;
	}

	private upsertLiveMessage(msg: ChatMessage, opts: { animate: boolean }): void {
		const idx = this.messages.findIndex((m) => m.id === msg.id);
		if (idx >= 0) {
			const next = this.messages.slice();
			next[idx] = msg;
			this.messages = next;
			return;
		}

		let next = [...this.messages, msg];
		if (next.length > 1 && compareUUIDv7(next[next.length - 2].id, msg.id) > 0) {
			next.sort((a, b) => compareUUIDv7(a.id, b.id));
		}

		// Live-tail sliding-window cap: prune oldest head entries beyond 200.
		if (next.length > MAX_WINDOW_MESSAGES) {
			next = next.slice(next.length - MAX_WINDOW_MESSAGES);
			this.hasOlder = true;
			this.olderCursor = next[0]?.id ?? null;
		}
		this.messages = next;

		if (opts.animate) {
			this.markFreshAnimation(msg.id);
		}
	}

	private replaceExistingMessage(updated: ChatMessage): void {
		const idx = this.messages.findIndex((m) => m.id === updated.id);
		if (idx < 0) return;
		const next = this.messages.slice();
		next[idx] = updated;
		this.messages = next;
	}

	private markFreshAnimation(messageId: string): void {
		this.freshAnimatedIds.add(messageId);
		const prev = this.freshTimers.get(messageId);
		if (prev) clearTimeout(prev);
		const timer = setTimeout(() => {
			this.freshTimers.delete(messageId);
			this.freshAnimatedIds.delete(messageId);
		}, FRESH_BUBBLE_ANIMATION_MS);
		this.freshTimers.set(messageId, timer);
	}

	private mergeReadReceipts(incoming: ChatReadReceipt[]): void {
		if (incoming.length === 0) return;
		const byUser = new Map<string, ChatReadReceipt>();
		for (const r of this.readReceipts) {
			byUser.set(r.user_id, r);
		}
		for (const rec of incoming) {
			if (!rec.last_read_message_id) continue;
			const prev = byUser.get(rec.user_id);
			if (
				!prev ||
				!prev.last_read_message_id ||
				compareUUIDv7(rec.last_read_message_id, prev.last_read_message_id) >= 0
			) {
				byUser.set(rec.user_id, rec);
			}
		}
		this.readReceipts = Array.from(byUser.values());
	}

	private syncViewerWatermarkFromReceipts(receipts: ChatReadReceipt[]): void {
		const viewerId = authStore.user?.id ?? null;
		if (!viewerId) return;
		const mine = receipts.find((r) => r.user_id === viewerId);
		if (
			mine?.last_read_message_id &&
			(!this.lastAckedReadMessageId ||
				compareUUIDv7(mine.last_read_message_id, this.lastAckedReadMessageId) > 0)
		) {
			this.lastAckedReadMessageId = mine.last_read_message_id;
		}
	}

	private async flushReadReceipt(
		projectId: string,
		messageId: string,
		options?: ChatStoreOptions
	): Promise<void> {
		if (
			this.lastAckedReadMessageId &&
			compareUUIDv7(messageId, this.lastAckedReadMessageId) <= 0
		) {
			return;
		}
		this.lastAckedReadMessageId = messageId;
		try {
			const res = await apiFetch<UpsertChatReadReceiptResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/chat/read-receipt`,
				{
					method: 'PUT',
					json: { last_read_message_id: messageId },
					csrfToken: authStore.csrfToken,
					fetchImpl: options?.fetchImpl
				}
			);
			if (this.activeProjectId === projectId && res.read_receipt) {
				this.mergeReadReceipts([res.read_receipt]);
			}
		} catch {
			// Non-fatal; next message or tab revisit retries cleanly.
		}
	}

	private stopTypingImmediately(): void {
		if (this.typingIdleTimer) {
			clearTimeout(this.typingIdleTimer);
			this.typingIdleTimer = null;
		}
		if (this.currentlyTyping && this.activeProjectId && this.realtimeSender) {
			this.realtimeSender({
				type: 'chat.typing',
				project_id: this.activeProjectId,
				payload: { is_typing: false }
			});
		}
		this.currentlyTyping = false;
		this.lastTypingTrueSentAt = 0;
	}

	private removeRemoteTyper(userId: string): void {
		const timer = this.remoteTypingTimers.get(userId);
		if (timer) {
			clearTimeout(timer);
			this.remoteTypingTimers.delete(userId);
		}
		if (this.typingUsers.some((u) => u.user_id === userId)) {
			this.typingUsers = this.typingUsers.filter((u) => u.user_id !== userId);
		}
	}

	private cancelPendingReadReceipt(): void {
		if (this.readReceiptTimer) {
			clearTimeout(this.readReceiptTimer);
			this.readReceiptTimer = null;
		}
		this.pendingReadMessageId = null;
	}

	private resetProjectState(): void {
		this.loadSeq++;
		this.stopTypingImmediately();
		this.cancelPendingReadReceipt();
		for (const timer of this.remoteTypingTimers.values()) {
			clearTimeout(timer);
		}
		this.remoteTypingTimers.clear();
		for (const timer of this.freshTimers.values()) {
			clearTimeout(timer);
		}
		this.freshTimers.clear();
		this.freshAnimatedIds.clear();

		this.messages = [];
		this.readReceipts = [];
		this.typingUsers = [];
		this.loadingInitial = false;
		this.loadingOlder = false;
		this.loadingNewer = false;
		this.loaded = false;
		this.sending = false;
		this.error = null;
		this.hasOlder = false;
		this.hasNewer = false;
		this.hasUnread = false;
		this.pendingLiveCount = 0;
		this.olderCursor = null;
		this.newerCursor = null;
		this.lastAckedReadMessageId = null;
	}
}

/** Singleton reactive Project Group Chat store for the Reqora SPA. */
export const chatStore = new ChatStore();
