<script lang="ts">
	import { tick, untrack } from 'svelte';
	import ArrowDown from '@lucide/svelte/icons/arrow-down';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Lock from '@lucide/svelte/icons/lock';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import Send from '@lucide/svelte/icons/send';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import ChatMessageItem from '$lib/components/chat/ChatMessageItem.svelte';
	import DeleteChatMessageDialog from '$lib/components/chat/DeleteChatMessageDialog.svelte';
	import { Button } from '$lib/components/ui/button';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { authStore } from '$lib/stores/auth.svelte';
	import { chatStore } from '$lib/stores/chat.svelte';
	import type { ChatMessage, ChatReadReceipt, Project } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Project Group Chat workspace panel (P4-S2) mounted on the project `Chat` tab.
	 *
	 * Performance & UX highlights:
	 * - Opens directly on the **most recent** messages (latest-50 fetch + instant
	 *   scroll to bottom on first render — never fetching oldest messages first).
	 * - Bidirectional infinite scroll (`IntersectionObserver` on top & bottom
	 *   sentinels) backed by `chatStore`'s 200-message sliding window to prevent
	 *   memory/DOM bloat even in very long project conversations.
	 * - Preserves exact scroll offset (`scrollHeight` delta) when prepending older
	 *   pages so the reader never loses their place.
	 * - Smooth reduced-motion-safe entrance transitions on newly sent/received
	 *   bubbles, typing strip, and Messenger-style circular 18px seen avatars.
	 * - Zero `{@html}`, zero `{@const}`, zero file/image uploads, zero priority UI.
	 */
	interface Props {
		/** Active project workspace metadata. */
		project: Project;
	}

	const MAX_MESSAGE_CHARS = 4000;
	const GROUP_WINDOW_MS = 5 * 60 * 1000;
	const STICKY_BOTTOM_THRESHOLD_PX = 120;

	let { project }: Props = $props();

	const isArchived = $derived(project.archived_at !== null);
	const currentUserId = $derived(authStore.user?.id ?? null);

	let scrollEl = $state<HTMLDivElement | null>(null);
	let topSentinelEl = $state<HTMLDivElement | null>(null);
	let bottomSentinelEl = $state<HTMLDivElement | null>(null);
	let composerEl = $state<HTMLTextAreaElement | null>(null);

	let draftBody = $state('');
	let composerError = $state<string | null>(null);
	let savingEditId = $state<string | null>(null);
	let deleteDialogOpen = $state(false);
	let pendingDelete = $state<ChatMessage | null>(null);
	let deleting = $state(false);

	let isNearBottom = $state(true);
	let unreadWhileScrolledUp = $state(0);
	let hasPositionedInitial = $state(false);
	let lastSeenMessageId = $state<string | null>(null);
	let lastObservedLength = $state(0);

	const charCount = $derived(Array.from(draftBody).length);
	const trimmedLength = $derived(draftBody.trim().length);
	const canSend = $derived(
		!isArchived && !chatStore.sending && trimmedLength > 0 && charCount <= MAX_MESSAGE_CHARS
	);

	/**
	 * Precomputes a lookup map from `messageId -> other active readers` whose
	 * `last_read_message_id` equals that message (Messenger-style seen placement).
	 */
	const seenByMessageId = $derived.by(() => {
		const map = new Map<string, ChatReadReceipt[]>();
		const me = currentUserId;
		for (const rec of chatStore.readReceipts) {
			if (!rec.last_read_message_id) continue;
			if (me && rec.user_id === me) continue;
			const existing = map.get(rec.last_read_message_id);
			if (existing) {
				existing.push(rec);
			} else {
				map.set(rec.last_read_message_id, [rec]);
			}
		}
		return map;
	});

	/**
	 * Computes Messenger-style consecutive grouping positions (`single`, `first`,
	 * `middle`, `last`) across messages by the same sender within 5 minutes so
	 * stacked bubbles nestle tightly with flattened inner corners.
	 */
	const groupPositions = $derived.by((): Array<'single' | 'first' | 'middle' | 'last'> => {
		const msgs = chatStore.messages;
		const positions = new Array<'single' | 'first' | 'middle' | 'last'>(msgs.length);

		const isLinked = (a: ChatMessage | undefined, b: ChatMessage | undefined): boolean => {
			if (!a || !b || a.is_deleted || b.is_deleted || a.sender_id !== b.sender_id) {
				return false;
			}
			const delta = Date.parse(b.created_at) - Date.parse(a.created_at);
			return Number.isFinite(delta) && delta >= 0 && delta <= GROUP_WINDOW_MS;
		};

		for (let i = 0; i < msgs.length; i++) {
			const hasPrev = isLinked(msgs[i - 1], msgs[i]);
			const hasNext = isLinked(msgs[i], msgs[i + 1]);
			if (hasPrev && hasNext) {
				positions[i] = 'middle';
			} else if (hasPrev) {
				positions[i] = 'last';
			} else if (hasNext) {
				positions[i] = 'first';
			} else {
				positions[i] = 'single';
			}
		}
		return positions;
	});

	/** Human-readable ephemeral typing indicator string (`aria-live="polite"`). */
	const typingCopy = $derived.by(() => {
		const typers = chatStore.typingUsers;
		if (typers.length === 0) return '';
		if (typers.length === 1) return `${typers[0].user_name} is typing…`;
		if (typers.length === 2) return `${typers[0].user_name} and ${typers[1].user_name} are typing…`;
		const rest = typers.length - 2;
		return `${typers[0].user_name}, ${typers[1].user_name}, and ${rest} ${rest === 1 ? 'other' : 'others'} are typing…`;
	});

	/** Combined count of unseen live messages while scrolled up or in detached history mode. */
	const jumpBadgeCount = $derived(
		chatStore.hasNewer ? chatStore.pendingLiveCount : unreadWhileScrolledUp
	);

	const showJumpButton = $derived(
		chatStore.loaded && (chatStore.hasNewer || !isNearBottom) && chatStore.messages.length > 0
	);

	/** Loads the latest 50 messages immediately when mounted or switching projects. */
	$effect(() => {
		const pid = project.id;
		const archived = isArchived;
		if (!pid) return;
		hasPositionedInitial = false;
		lastSeenMessageId = null;
		lastObservedLength = 0;
		unreadWhileScrolledUp = 0;
		isNearBottom = true;
		draftBody = '';
		composerError = null;

		untrack(() => {
			chatStore.bindProject(pid, archived);
			chatStore.setChatTabActive(true);
			void chatStore.loadLatest(pid);
		});

		return () => {
			untrack(() => {
				chatStore.setChatTabActive(false);
			});
		};
	});

	/** Propagates live archive/unarchive state into chatStore. */
	$effect(() => {
		const archived = isArchived;
		untrack(() => {
			chatStore.setProjectArchived(archived);
		});
	});

	/**
	 * Immediately positions the viewport at the **bottom (most recent messages)**
	 * on initial load, and handles smart auto-scroll for newly arriving live messages.
	 */
	$effect(() => {
		const loaded = chatStore.loaded;
		const msgs = chatStore.messages;
		const el = scrollEl;
		if (!loaded || !el) return;

		const latest = msgs[msgs.length - 1] ?? null;
		const latestId = latest?.id ?? null;

		if (!hasPositionedInitial) {
			hasPositionedInitial = true;
			lastSeenMessageId = latestId;
			lastObservedLength = msgs.length;
			void tick().then(() => {
				if (!scrollEl) return;
				scrollEl.scrollTop = scrollEl.scrollHeight;
				isNearBottom = true;
				if (latestId) {
					chatStore.scheduleReadReceipt(latestId);
				}
				// Focus composer automatically on non-touch desktop screens for quick replies.
				if (
					!isArchived &&
					composerEl &&
					typeof window !== 'undefined' &&
					!window.matchMedia?.('(pointer: coarse)').matches
				) {
					composerEl.focus({ preventScroll: true });
				}
			});
			return;
		}

		// React when a newer message appends to the live tail.
		if (
			latestId &&
			latestId !== lastSeenMessageId &&
			!chatStore.hasNewer &&
			msgs.length >= lastObservedLength
		) {
			const isOwnLatest = Boolean(currentUserId) && latest?.sender_id === currentUserId;
			lastSeenMessageId = latestId;
			lastObservedLength = msgs.length;

			if (isOwnLatest || isNearBottom) {
				unreadWhileScrolledUp = 0;
				void tick().then(() => {
					if (!scrollEl) return;
					scrollEl.scrollTop = scrollEl.scrollHeight;
					isNearBottom = true;
				});
			} else {
				unreadWhileScrolledUp++;
			}
		} else {
			lastSeenMessageId = latestId;
			lastObservedLength = msgs.length;
		}
	});

	/**
	 * Observes the top and bottom infinite-scroll sentinels using
	 * `IntersectionObserver` to seamlessly load older/newer pages within the
	 * 200-message sliding window while anchoring scroll position.
	 */
	$effect(() => {
		const root = scrollEl;
		const topNode = topSentinelEl;
		const bottomNode = bottomSentinelEl;
		if (!root || typeof IntersectionObserver === 'undefined') return;

		const observer = new IntersectionObserver(
			(entries) => {
				for (const entry of entries) {
					if (!entry.isIntersecting) continue;
					if (entry.target === topNode && hasPositionedInitial && chatStore.hasOlder) {
						void handleLoadOlder();
					} else if (entry.target === bottomNode && hasPositionedInitial && chatStore.hasNewer) {
						void handleLoadNewer();
					}
				}
			},
			{
				root,
				rootMargin: '200px 0px 200px 0px',
				threshold: 0
			}
		);

		if (topNode) observer.observe(topNode);
		if (bottomNode) observer.observe(bottomNode);

		return () => observer.disconnect();
	});

	/** Tracks whether the user is near the live bottom and acknowledges visible messages. */
	function handleScroll(): void {
		if (!scrollEl) return;
		const distanceFromBottom =
			scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight;
		const near = distanceFromBottom <= STICKY_BOTTOM_THRESHOLD_PX;
		isNearBottom = near;
		if (near && !chatStore.hasNewer) {
			unreadWhileScrolledUp = 0;
			const latest = chatStore.messages[chatStore.messages.length - 1];
			if (latest) {
				chatStore.scheduleReadReceipt(latest.id);
			}
		}
	}

	/**
	 * Loads the next older keyset page and adjusts `scrollTop` by the exact
	 * `scrollHeight` delta so the user's current reading position stays rock-steady.
	 */
	async function handleLoadOlder(): Promise<void> {
		if (!scrollEl || chatStore.loadingOlder || !chatStore.hasOlder) return;
		const prevHeight = scrollEl.scrollHeight;
		const prevTop = scrollEl.scrollTop;
		const added = await chatStore.loadOlder();
		if (added > 0) {
			await tick();
			if (scrollEl) {
				const delta = scrollEl.scrollHeight - prevHeight;
				scrollEl.scrollTop = Math.max(0, prevTop + delta);
			}
		}
	}

	/** Loads the next newer keyset page when scrolling downward from detached history. */
	async function handleLoadNewer(): Promise<void> {
		if (!scrollEl || chatStore.loadingNewer || !chatStore.hasNewer) return;
		await chatStore.loadNewer();
	}

	/** Jumps directly back to the latest messages at the bottom of the feed. */
	async function handleJumpToLatest(): Promise<void> {
		unreadWhileScrolledUp = 0;
		await chatStore.jumpToLatest();
		await tick();
		if (scrollEl) {
			scrollEl.scrollTop = scrollEl.scrollHeight;
			isNearBottom = true;
		}
	}

	/** Auto-sizes the sticky composer textarea up to `max-h-36` (144px). */
	function resizeComposer(): void {
		if (!composerEl) return;
		composerEl.style.height = 'auto';
		composerEl.style.height = `${Math.min(composerEl.scrollHeight, 144)}px`;
	}

	/** Handles composer input, resizing, and throttled ephemeral `chat.typing` frames. */
	function handleComposerInput(): void {
		composerError = null;
		resizeComposer();
		if (draftBody.trim().length > 0) {
			chatStore.notifyTyping(true);
		} else {
			chatStore.notifyTyping(false);
		}
	}

	/** Sends on Enter and inserts newline on Shift+Enter. */
	function handleComposerKeyDown(event: KeyboardEvent): void {
		if (event.key === 'Enter' && !event.shiftKey) {
			event.preventDefault();
			void handleSendMessage();
		}
	}

	/** Validates and submits a new chat message. */
	async function handleSendMessage(event?: SubmitEvent): Promise<void> {
		event?.preventDefault();
		if (isArchived || chatStore.sending) return;

		const trimmed = draftBody.trim();
		if (trimmed.length === 0) {
			return;
		}
		if (Array.from(trimmed).length > MAX_MESSAGE_CHARS) {
			composerError = `Message must be ${MAX_MESSAGE_CHARS.toLocaleString()} characters or fewer.`;
			return;
		}

		const bodyToSend = draftBody;
		composerError = null;
		try {
			await chatStore.sendMessage(project.id, bodyToSend);
			draftBody = '';
			await tick();
			resizeComposer();
			if (scrollEl) {
				scrollEl.scrollTop = scrollEl.scrollHeight;
				isNearBottom = true;
			}
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to send your message right now. Please try again.';
			composerError = message;
			toast.error(message);
		}
	}

	/** Persists an author inline edit via chatStore. */
	async function handleSaveEdit(messageId: string, nextBody: string): Promise<boolean> {
		savingEditId = messageId;
		try {
			await chatStore.editMessage(project.id, messageId, nextBody);
			return true;
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to update this message right now. Please try again.';
			toast.error(message);
			return false;
		} finally {
			savingEditId = null;
		}
	}

	/** Opens the author soft-delete confirmation AlertDialog. */
	function handleRequestDelete(msg: ChatMessage): void {
		if (isArchived || !msg.can_delete) return;
		pendingDelete = msg;
		deleteDialogOpen = true;
	}

	/** Executes soft-deletion after AlertDialog confirmation. */
	async function handleConfirmDelete(msg: ChatMessage): Promise<void> {
		deleting = true;
		try {
			await chatStore.deleteMessage(project.id, msg.id);
			deleteDialogOpen = false;
			pendingDelete = null;
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to delete this message right now. Please try again.';
			toast.error(message);
		} finally {
			deleting = false;
		}
	}
</script>

<section
	aria-label="Project Group Chat"
	data-slot="project-chat-panel"
	class="relative flex min-h-0 w-full flex-1 flex-col overflow-hidden"
>
	<!-- Scrollable message feed (always opens positioned at the most recent messages) -->
	<div
		bind:this={scrollEl}
		onscroll={handleScroll}
		data-slot="chat-scroll-region"
		class="min-h-0 flex-1 overflow-y-auto px-4 py-4 md:px-8"
	>
		<div class="mx-auto flex min-h-full w-full max-w-6xl flex-col">
		{#if chatStore.loadingInitial && !chatStore.loaded}
			<div class="space-y-4 py-2" aria-busy="true" aria-label="Loading chat messages">
				{#each [1, 2, 3, 4] as row (row)}
					<div class={cn('flex items-start gap-2.5', row % 2 === 0 && 'justify-end')}>
						{#if row % 2 !== 0}
							<Skeleton class="h-8 w-8 shrink-0 rounded-full" />
						{/if}
						<div class="space-y-1.5">
							<Skeleton class="h-3 w-28" />
							<Skeleton class="h-12 w-64 rounded-2xl" />
						</div>
					</div>
				{/each}
			</div>
		{:else if chatStore.error && chatStore.messages.length === 0}
			<div
				class="flex h-full min-h-[260px] flex-col items-center justify-center py-12 text-center"
				role="alert"
			>
				<p class="text-body-sm text-foreground">{chatStore.error}</p>
				<Button
					variant="outline"
					size="sm"
					class="mt-4"
					onclick={() => void chatStore.loadLatest(project.id)}
				>
					Retry
				</Button>
			</div>
		{:else if chatStore.messages.length === 0}
			<div
				data-slot="chat-empty-state"
				class="flex h-full min-h-[260px] flex-col items-center justify-center py-12 text-center"
			>
				<div
					class="flex h-11 w-11 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
				>
					<MessageSquare class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
				</div>
				<h2 class="mt-3.5 text-heading-sm text-foreground">No messages yet</h2>
				<p class="mt-1 max-w-sm text-body-sm text-muted-foreground">
					{isArchived
						? 'No group chat messages were posted in this archived project.'
						: 'Start the conversation with your project team.'}
				</p>
			</div>
		{:else}
			<!-- Top upward infinite-scroll sentinel + manual fallback trigger -->
			<div bind:this={topSentinelEl} class="mb-3 flex min-h-6 items-center justify-center">
				{#if chatStore.loadingOlder}
					<span class="inline-flex items-center gap-1.5 text-caption text-muted-foreground">
						<LoaderCircle class="h-3.5 w-3.5 animate-spin" strokeWidth={1.75} aria-hidden="true" />
						<span>Loading older messages…</span>
					</span>
				{:else if chatStore.hasOlder}
					<button
						type="button"
						onclick={() => void handleLoadOlder()}
						class="cursor-pointer rounded-full border border-border bg-background px-3 py-1 text-caption text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					>
						Load older messages
					</button>
				{:else}
					<span class="text-[11px] text-muted-foreground/75">Beginning of conversation</span>
				{/if}
			</div>

			<!-- Chronological message window (strictly capped <= 200 items in RAM/DOM) -->
			<div role="log" aria-live="polite" aria-relevant="additions text" class="flex flex-col pb-2">
				{#each chatStore.messages as message, idx (message.id)}
					<ChatMessageItem
						{message}
						isOwn={Boolean(currentUserId) && message.sender_id === currentUserId}
						groupPosition={groupPositions[idx] ?? 'single'}
						isFresh={chatStore.freshAnimatedIds.has(message.id)}
						seenBy={seenByMessageId.get(message.id) ?? []}
						savingEdit={savingEditId === message.id}
						onSaveEdit={handleSaveEdit}
						onRequestDelete={handleRequestDelete}
					/>
				{/each}
			</div>

			<!-- Bottom downward infinite-scroll sentinel (active only in detached history mode) -->
			<div bind:this={bottomSentinelEl} class="mt-1 flex min-h-2 items-center justify-center">
				{#if chatStore.loadingNewer}
					<span class="inline-flex items-center gap-1.5 py-2 text-caption text-muted-foreground">
						<LoaderCircle class="h-3.5 w-3.5 animate-spin" strokeWidth={1.75} aria-hidden="true" />
						<span>Loading newer messages…</span>
					</span>
				{/if}
			</div>
		{/if}
		</div>
	</div>

	<!-- Floating "Jump to latest / N new messages" pill centered above the composer when scrolled up -->
	{#if showJumpButton}
		<div class="pointer-events-none absolute inset-x-0 bottom-24 z-10 flex justify-center px-4">
			<button
				type="button"
				onclick={() => void handleJumpToLatest()}
				data-slot="chat-jump-latest"
				class="chat-bubble-enter pointer-events-auto inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-full border border-border bg-popover px-3 text-caption font-medium text-popover-foreground shadow-[var(--shadow-popover)] transition-colors duration-150 hover:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<ArrowDown class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
				<span>
					{jumpBadgeCount > 0
						? `${jumpBadgeCount} new ${jumpBadgeCount === 1 ? 'message' : 'messages'}`
						: 'Jump to latest'}
				</span>
			</button>
		</div>
	{/if}

	<!-- Ephemeral typing indicator strip (zero DB writes, aria-live="polite") -->
	<div
		aria-live="polite"
		data-slot="chat-typing-strip"
		class="flex min-h-6 shrink-0 items-center px-4 md:px-8"
	>
		<div class="mx-auto w-full max-w-6xl">
			{#if typingCopy}
				<p class="chat-bubble-enter text-caption text-muted-foreground">{typingCopy}</p>
			{/if}
		</div>
	</div>

	<!-- Sticky bottom composer (borderless, disabled & replaced with read-only notice on archived projects) -->
	<div class="shrink-0 bg-background px-4 pt-1 pb-3 md:px-8">
		<div class="mx-auto w-full max-w-6xl">
		{#if isArchived}
			<div
				data-slot="chat-archived-notice"
				class="flex items-center justify-center gap-2 rounded-lg border border-border bg-muted/60 px-3 py-2.5 text-body-sm text-muted-foreground"
			>
				<Lock class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
				<span>This project is archived and read-only. New messages are disabled.</span>
			</div>
		{:else}
			<form onsubmit={handleSendMessage} class="flex flex-col gap-1.5">
				<div class="flex items-end gap-2">
					<textarea
						bind:this={composerEl}
						bind:value={draftBody}
						oninput={handleComposerInput}
						onkeydown={handleComposerKeyDown}
						onblur={() => chatStore.notifyTyping(false)}
						rows={1}
						maxlength={MAX_MESSAGE_CHARS}
						disabled={chatStore.sending}
						placeholder={`Message ${project.name}…`}
						aria-label="Write a project chat message"
						class="max-h-36 min-h-10 flex-1 resize-none rounded-lg border border-input bg-background px-3 py-2 text-sm leading-relaxed text-foreground placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50"
					></textarea>

					<Button
						type="submit"
						disabled={!canSend}
						aria-label="Send message"
						class="h-10 min-w-10 shrink-0 px-3.5"
					>
						<Send class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						<span class="hidden sm:inline">Send</span>
					</Button>
				</div>

				<div class="flex items-center justify-between gap-2 px-0.5">
					{#if composerError}
						<p class="text-caption text-destructive" role="alert">{composerError}</p>
					{:else}
						<span class="text-[11px] text-muted-foreground">
							Press Enter to send, Shift+Enter for a new line
						</span>
					{/if}

					{#if charCount >= 3500}
						<span
							class={cn(
								'tabular-nums text-[11px]',
								charCount > MAX_MESSAGE_CHARS ? 'text-destructive' : 'text-muted-foreground'
							)}
						>
							{charCount.toLocaleString()} / {MAX_MESSAGE_CHARS.toLocaleString()}
						</span>
					{/if}
				</div>
			</form>
		{/if}
		</div>
	</div>
</section>

<DeleteChatMessageDialog
	bind:open={deleteDialogOpen}
	message={pendingDelete}
	{deleting}
	onConfirm={(msg) => void handleConfirmDelete(msg)}
/>
