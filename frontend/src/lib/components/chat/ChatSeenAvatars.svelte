<script lang="ts">
	import { SvelteSet } from "svelte/reactivity";
	import { getInitials } from "$lib/components/requests/status-styles";
	import type { ChatReadReceipt } from "$lib/types/domain";

	/**
	 * Messenger-style compact read-receipt indicator displaying circular 18px
	 * Google profile avatars directly beneath the exact message each other active
	 * project member last read.
	 *
	 * - Caps visible avatars at 5 with a crisp `+N` overflow badge.
	 * - Excludes verbose "Seen by" text clutter while providing an accessible
	 *   `aria-label` and hover `title` listing every reader's full name.
	 * - Animates smoothly on entry (`chat-seen-avatar-enter`, reduced-motion safe).
	 */
	interface Props {
		/** Active members (excluding current viewer) whose watermark equals this message. */
		readers: ChatReadReceipt[];
	}

	const MAX_VISIBLE_AVATARS = 5;

	let { readers }: Props = $props();

	let failedAvatarIds = new SvelteSet<string>();

	const visibleReaders = $derived(readers.slice(0, MAX_VISIBLE_AVATARS));
	const overflowCount = $derived(
		Math.max(0, readers.length - MAX_VISIBLE_AVATARS),
	);
	const tooltipLabel = $derived.by(() => {
		if (readers.length === 0) return "";
		const names = readers.map((r) => r.full_name).filter(Boolean);
		return `Seen by ${names.join(", ")}`;
	});

	/** Records an avatar load failure so the member falls back cleanly to initials. */
	function handleAvatarError(userId: string): void {
		failedAvatarIds.add(userId);
	}
</script>

{#if readers.length > 0}
	<div
		data-slot="chat-seen-avatars"
		class="mt-1 flex items-center justify-end pr-0.5"
		role="group"
		aria-label={tooltipLabel}
		title={tooltipLabel}
	>
		<div class="flex -space-x-1">
			{#each visibleReaders as reader (reader.user_id)}
				{#if reader.avatar_url && !failedAvatarIds.has(reader.user_id)}
					<img
						src={reader.avatar_url}
						alt={reader.full_name}
						referrerpolicy="no-referrer"
						loading="lazy"
						onerror={() => handleAvatarError(reader.user_id)}
						class="chat-seen-avatar-enter h-[18px] w-[18px] rounded-full object-cover ring-2 ring-background"
					/>
				{:else}
					<span
						class="chat-seen-avatar-enter inline-flex h-[18px] w-[18px] items-center justify-center rounded-full bg-secondary text-[9px] font-semibold text-secondary-foreground ring-2 ring-background"
					>
						{getInitials(reader.full_name)}
					</span>
				{/if}
			{/each}

			{#if overflowCount > 0}
				<span
					class="chat-seen-avatar-enter tabular-nums inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-muted px-1 text-[9px] font-semibold text-muted-foreground ring-2 ring-background"
				>
					+{overflowCount}
				</span>
			{/if}
		</div>
	</div>
{/if}
