<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import X from '@lucide/svelte/icons/x';
	import RoleBadge from '$lib/components/domain/RoleBadge.svelte';
	import ChatSeenAvatars from '$lib/components/chat/ChatSeenAvatars.svelte';
	import { formatRequestTimestamp, getInitials } from '$lib/components/requests/status-styles';
	import { Button } from '$lib/components/ui/button';
	import { Textarea } from '$lib/components/ui/textarea';
	import type { ChatMessage, ChatReadReceipt } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Renders a single project group chat message bubble with 5-minute sender
	 * grouping, read-only Google avatar, WCAG AA RoleBadge, tabular-nums
	 * timestamp, smooth live-arrival bubble animation, `(edited)` indicator,
	 * soft-deleted placeholder, author-only inline edit / delete controls, and
	 * Messenger-style circular avatar read receipts.
	 *
	 * Security invariants:
	 * - Zero `{@html}` (plain text rendered strictly via Svelte escaping).
	 * - Zero `{@const}` template directives.
	 * - Soft-deleted messages display only the muted placeholder.
	 */
	interface Props {
		/** Chat message record to display. */
		message: ChatMessage;
		/** True when this message belongs to the currently signed-in viewer. */
		isOwn: boolean;
		/** Position inside a 5-minute consecutive sender stack (controls Messenger-style tight stacking & corner radii). */
		groupPosition?: 'single' | 'first' | 'middle' | 'last';
		/** True only for newly sent/received live messages (triggers smooth bubble entrance). */
		isFresh?: boolean;
		/** Other active project members whose last-read watermark equals this message ID. */
		seenBy?: ChatReadReceipt[];
		/** True while an inline edit save is in flight for this message. */
		savingEdit?: boolean;
		/** Callback to persist an author edit. */
		onSaveEdit?: (messageId: string, nextBody: string) => Promise<boolean>;
		/** Callback to open the soft-delete confirmation dialog. */
		onRequestDelete?: (message: ChatMessage) => void;
	}

	const MAX_MESSAGE_CHARS = 4000;

	let {
		message,
		isOwn,
		groupPosition = 'single',
		isFresh = false,
		seenBy = [],
		savingEdit = false,
		onSaveEdit,
		onRequestDelete
	}: Props = $props();

	let avatarFailed = $state(false);
	let editing = $state(false);
	let editDraft = $state('');
	let editError = $state<string | null>(null);

	const showHeader = $derived(groupPosition === 'single' || groupPosition === 'first');
	const showAvatar = $derived(groupPosition === 'single' || groupPosition === 'last');
	const isGroupedContinuation = $derived(groupPosition === 'middle' || groupPosition === 'last');

	/** Messenger-style adaptive bubble corner radii flattening inner stacked edges. */
	const ownBubbleRadiusClass = $derived.by(() => {
		switch (groupPosition) {
			case 'first':
				return 'rounded-[18px] rounded-br-[4px]';
			case 'middle':
				return 'rounded-[18px] rounded-tr-[4px] rounded-br-[4px]';
			case 'last':
				return 'rounded-[18px] rounded-tr-[4px]';
			default:
				return 'rounded-[18px]';
		}
	});

	/** Messenger-style adaptive bubble corner radii for incoming team bubbles. */
	const otherBubbleRadiusClass = $derived.by(() => {
		switch (groupPosition) {
			case 'first':
				return 'rounded-[18px] rounded-bl-[4px]';
			case 'middle':
				return 'rounded-[18px] rounded-tl-[4px] rounded-bl-[4px]';
			case 'last':
				return 'rounded-[18px] rounded-tl-[4px]';
			default:
				return 'rounded-[18px]';
		}
	});

	const formattedTime = $derived(formatRequestTimestamp(message.created_at));
	const editedTooltip = $derived(
		message.edited_at ? `Edited ${formatRequestTimestamp(message.edited_at)}` : 'Edited'
	);

	/** Enters inline edit mode pre-filled with the current message body. */
	function startEdit(): void {
		if (!message.can_edit || message.is_deleted) return;
		editDraft = message.body;
		editError = null;
		editing = true;
	}

	/** Exits inline edit mode without saving changes. */
	function cancelEdit(): void {
		editing = false;
		editDraft = '';
		editError = null;
	}

	/** Validates and submits the inline edited message text. */
	async function submitEdit(): Promise<void> {
		if (!onSaveEdit || savingEdit) return;
		const trimmed = editDraft.trim();
		if (trimmed.length === 0) {
			editError = 'Message cannot be empty.';
			return;
		}
		if (Array.from(trimmed).length > MAX_MESSAGE_CHARS) {
			editError = `Message must be ${MAX_MESSAGE_CHARS.toLocaleString()} characters or fewer.`;
			return;
		}
		editError = null;
		const ok = await onSaveEdit(message.id, editDraft);
		if (ok) {
			editing = false;
			editDraft = '';
		}
	}

	/** Handles Enter to save, Shift+Enter for newline, and Escape to cancel inline edit. */
	function handleEditKeyDown(event: KeyboardEvent): void {
		if (event.key === 'Escape') {
			event.preventDefault();
			cancelEdit();
		} else if (event.key === 'Enter' && !event.shiftKey) {
			event.preventDefault();
			void submitEdit();
		}
	}
</script>

<div
	data-slot="chat-message-item"
	data-message-id={message.id}
	data-group-position={groupPosition}
	class={cn(
		'chat-message-group group flex w-full flex-col',
		isGroupedContinuation ? 'mt-[2px]' : 'mt-4 first:mt-0'
	)}
>
	{#if isOwn}
		<!-- Own message: right-aligned Messenger-stacked monochrome bubble -->
		<div class="flex flex-col items-end">
			{#if showHeader}
				<div class="mb-1 flex items-center gap-1.5 pr-1">
					<span class="tabular-nums text-[11px] text-muted-foreground">{formattedTime}</span>
					<span class="text-caption font-medium text-foreground">You</span>
					<RoleBadge role={message.sender_role} />
				</div>
			{/if}

			<div class="flex max-w-[85%] items-center justify-end gap-1.5 sm:max-w-[75%]">
				{#if !editing && (message.can_edit || message.can_delete) && !message.is_deleted}
					<div
						class="flex shrink-0 items-center gap-0.5 opacity-100 transition-opacity duration-150 md:opacity-0 md:group-hover:opacity-100 md:group-focus-within:opacity-100"
					>
						{#if message.can_edit}
							<button
								type="button"
								onclick={startEdit}
								aria-label="Edit message"
								title="Edit message"
								class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
							>
								<Pencil class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
							</button>
						{/if}
						{#if message.can_delete}
							<button
								type="button"
								onclick={() => onRequestDelete?.(message)}
								aria-label="Delete message"
								title="Delete message"
								class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-destructive/10 hover:text-destructive focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
							>
								<Trash2 class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
							</button>
						{/if}
					</div>
				{/if}

				{#if message.is_deleted}
					<div
						data-slot="chat-deleted-placeholder"
						class={cn(
							'rounded-[18px] border border-dashed border-border px-3.5 py-1.5 text-body-sm italic text-muted-foreground',
							isFresh && 'chat-bubble-enter'
						)}
					>
						This message was deleted
					</div>
				{:else if editing}
					<div class="w-full min-w-[260px] rounded-xl border border-border bg-card p-2.5 sm:min-w-[340px]">
						<Textarea
							bind:value={editDraft}
							onkeydown={handleEditKeyDown}
							rows={2}
							maxlength={MAX_MESSAGE_CHARS}
							disabled={savingEdit}
							aria-label="Edit message text"
							class="min-h-[60px] max-h-36 resize-y text-body-sm"
						/>
						{#if editError}
							<p class="mt-1 text-caption text-destructive" role="alert">{editError}</p>
						{/if}
						<div class="mt-2 flex items-center justify-end gap-1.5">
							<Button type="button" size="sm" variant="ghost" disabled={savingEdit} onclick={cancelEdit}>
								<X class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
								<span>Cancel</span>
							</Button>
							<Button type="button" size="sm" disabled={savingEdit} onclick={() => void submitEdit()}>
								<Check class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
								<span>{savingEdit ? 'Saving…' : 'Save'}</span>
							</Button>
						</div>
					</div>
				{:else}
					<div
						data-slot="chat-bubble"
						title={formattedTime}
						class={cn(
							ownBubbleRadiusClass,
							'bg-primary px-3.5 py-2 text-sm leading-relaxed text-primary-foreground transition-[border-radius,background-color] duration-150',
							isFresh && 'chat-bubble-enter'
						)}
					>
						<p class="whitespace-pre-wrap break-words">{message.body}</p>
						{#if message.edited_at}
							<span
								data-slot="chat-edited-tag"
								title={editedTooltip}
								class="mt-0.5 block text-right text-[11px] text-primary-foreground/70"
							>
								(edited)
							</span>
						{/if}
					</div>
				{/if}
			</div>
		</div>
	{:else}
		<!-- Other member's message: left-aligned Messenger-stacked bubbles with avatar anchored at bottom of stack -->
		<div class="flex items-end gap-2">
			<div class="w-8 shrink-0">
				{#if showAvatar}
					{#if message.sender_avatar_url && !avatarFailed}
						<img
							src={message.sender_avatar_url}
							alt={message.sender_name}
							referrerpolicy="no-referrer"
							loading="lazy"
							onerror={() => (avatarFailed = true)}
							class="h-8 w-8 rounded-full border border-border object-cover"
						/>
					{:else}
						<div
							class="flex h-8 w-8 items-center justify-center rounded-full border border-border bg-secondary text-caption font-semibold text-secondary-foreground"
						>
							{getInitials(message.sender_name)}
						</div>
					{/if}
				{/if}
			</div>

			<div class="flex min-w-0 max-w-[82%] flex-col items-start sm:max-w-[75%]">
				{#if showHeader}
					<div class="mb-1 flex flex-wrap items-center gap-1.5 pl-1">
						<span class="text-caption font-semibold text-foreground">{message.sender_name}</span>
						<RoleBadge role={message.sender_role} />
						<span class="tabular-nums text-[11px] text-muted-foreground">{formattedTime}</span>
					</div>
				{/if}

				{#if message.is_deleted}
					<div
						data-slot="chat-deleted-placeholder"
						class={cn(
							'rounded-[18px] border border-dashed border-border px-3.5 py-1.5 text-body-sm italic text-muted-foreground',
							isFresh && 'chat-bubble-enter'
						)}
					>
						This message was deleted
					</div>
				{:else}
					<div
						data-slot="chat-bubble"
						title={formattedTime}
						class={cn(
							otherBubbleRadiusClass,
							'border border-border/70 bg-muted px-3.5 py-2 text-sm leading-relaxed text-foreground transition-[border-radius,background-color] duration-150',
							isFresh && 'chat-bubble-enter'
						)}
					>
						<p class="whitespace-pre-wrap break-words">{message.body}</p>
						{#if message.edited_at}
							<span
								data-slot="chat-edited-tag"
								title={editedTooltip}
								class="mt-0.5 block text-[11px] text-muted-foreground"
							>
								(edited)
							</span>
						{/if}
					</div>
				{/if}
			</div>
		</div>
	{/if}

	<!-- Messenger-style circular Google profile avatars for members who read up to this message -->
	{#if seenBy.length > 0}
		<ChatSeenAvatars readers={seenBy} />
	{/if}
</div>
