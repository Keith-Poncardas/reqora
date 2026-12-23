<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import GripVertical from '@lucide/svelte/icons/grip-vertical';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import MoreHorizontal from '@lucide/svelte/icons/more-horizontal';
	import RequestTypeBadge from '$lib/components/domain/RequestTypeBadge.svelte';
	import {
		formatRequestTimestamp,
		getInitials,
		STATUS_DOT_CLASSES
	} from '$lib/components/requests/status-styles';
	import {
		DropdownMenu,
		DropdownMenuContent,
		DropdownMenuItem,
		DropdownMenuLabel,
		DropdownMenuSeparator,
		DropdownMenuTrigger
	} from '$lib/components/ui/dropdown-menu';
	import {
		REQUEST_STATUS_LABELS,
		REQUEST_STATUSES,
		type ProjectRequest,
		type RequestStatus
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Flat border-first Kanban request card matching docs/design/design-system.md.
	 *
	 * - Hard Domain Invariant: Never renders priority, urgency, or severity fields.
	 * - Developers & Owner on active desktop projects get tactile pointer-driven
	 *   whole-card pickup (FEAT-001) PLUS a keyboard-accessible "Change status"
	 *   dropdown menu for full WCAG 2.1 AA parity.
	 * - Clients and archived projects see strictly read-only cards with zero drag
	 *   handles or status-change menus.
	 * - When `isOverlay` is true, renders a non-interactive visual replica inside
	 *   the lifted floating drag layer without duplicating dropdown portals.
	 */
	interface Props {
		/** Request displayed on the card. */
		request: ProjectRequest;
		/** True only when caller is Owner/assigned Developer on an active project. */
		canManageStatus: boolean;
		/** True when pointer drag-and-drop is enabled on this card's board layout (desktop >= 768px). */
		enablePointerDrag?: boolean;
		/** True when rendered inside the lifted floating drag overlay. */
		isOverlay?: boolean;
		/** True while the floating card is lifted in the overlay (strengthens ring border). */
		isLifted?: boolean;
		/** True while a status transition is currently in flight for this card. */
		isMoving?: boolean;
		/** True briefly while the floating overlay flies into this card's optimistic landing slot. */
		isHiddenForSettle?: boolean;
		/** True briefly (600ms) when a remote WebSocket update lands on this card. */
		isRecentlyUpdated?: boolean;
		/** Opens the RequestDetailSheet for this request. */
		onSelect?: (request: ProjectRequest) => void;
		/** Requests a status change via keyboard menu (Declined opens modal). */
		onRequestStatusChange?: (request: ProjectRequest, targetStatus: RequestStatus) => void;
		/** Initiates pointer drag tracking on `pointerdown` for desktop developer cards. */
		onPointerDragStart?: (
			event: PointerEvent,
			request: ProjectRequest,
			sourceEl: HTMLElement
		) => void;
		/** Returns true when a follow-up synthetic click right after drag release should be ignored. */
		shouldSuppressClick?: (requestId: string) => boolean;
	}

	let {
		request,
		canManageStatus,
		enablePointerDrag = false,
		isOverlay = false,
		isLifted = false,
		isMoving = false,
		isHiddenForSettle = false,
		isRecentlyUpdated = false,
		onSelect,
		onRequestStatusChange,
		onPointerDragStart,
		shouldSuppressClick
	}: Props = $props();

	let cardEl = $state<HTMLElement | null>(null);

	const canDragNow = $derived(canManageStatus && enablePointerDrag && !isMoving && !isOverlay);

	/** Forwards primary pointer presses anywhere on the card to KanbanDragController. */
	function handlePointerDown(event: PointerEvent): void {
		if (!canDragNow || !cardEl) return;
		onPointerDragStart?.(event, request, cardEl);
	}

	/** Opens RequestDetailSheet unless a drag gesture just completed on this pointer cycle. */
	function handleCardOpenClick(event: MouseEvent): void {
		if (isOverlay) return;
		if (shouldSuppressClick?.(request.id)) {
			event.preventDefault();
			event.stopPropagation();
			return;
		}
		onSelect?.(request);
	}
</script>

<article
	bind:this={cardEl}
	data-slot={isOverlay ? 'kanban-card-overlay-surface' : 'kanban-card'}
	data-tour={!isOverlay ? 'kanban-card' : undefined}
	data-request-id={request.id}
	data-status={request.status}
	data-draggable={canDragNow ? 'true' : 'false'}
	data-settling={isHiddenForSettle ? 'true' : undefined}
	data-recently-updated={isRecentlyUpdated ? 'true' : undefined}
	onpointerdown={handlePointerDown}
	class={cn(
		'group rounded-lg border border-border bg-card p-3.5 transition-colors duration-150',
		canDragNow && 'cursor-grab hover:border-foreground/25 active:cursor-grabbing',
		!canDragNow && !isOverlay && 'hover:border-foreground/25',
		isOverlay && isLifted && 'border-ring/50',
		isHiddenForSettle && 'pointer-events-none opacity-0',
		isMoving && !isHiddenForSettle && !isOverlay && 'opacity-85',
		isRecentlyUpdated &&
			!isOverlay &&
			'border-ring ring-1 ring-ring/40 motion-safe:transition-colors motion-safe:duration-300'
	)}
>
	<!-- Top Row: Optional Developer Grip + Request Type Chip + Optional Change Status Menu -->
	<div class="flex items-center justify-between gap-2">
		<div class="flex min-w-0 items-center gap-1.5">
			{#if canManageStatus}
				<span
					data-slot="drag-handle"
					aria-hidden="true"
					class={cn(
						'inline-flex h-5 w-4 shrink-0 items-center justify-center text-muted-foreground transition-opacity duration-100',
						isOverlay
							? 'opacity-100'
							: 'opacity-45 group-focus-within:opacity-100 group-hover:opacity-100'
					)}
				>
					<GripVertical class="h-3.5 w-3.5" strokeWidth={1.75} />
				</span>
			{/if}
			<RequestTypeBadge type={request.request_type} />
		</div>

		{#if canManageStatus}
			{#if isOverlay}
				<span
					aria-hidden="true"
					class="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md text-muted-foreground"
				>
					<MoreHorizontal class="h-4 w-4" strokeWidth={1.75} />
				</span>
			{:else}
				<DropdownMenu>
					<DropdownMenuTrigger
						disabled={isMoving}
						aria-label={`Change status for ${request.title}`}
						data-slot="card-status-menu-trigger"
						onclick={(e: MouseEvent) => e.stopPropagation()}
						class="inline-flex h-7 w-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50"
					>
						<MoreHorizontal class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					</DropdownMenuTrigger>
					<DropdownMenuContent align="end" class="w-52">
						<DropdownMenuLabel>Change status</DropdownMenuLabel>
						<DropdownMenuSeparator />
						{#each REQUEST_STATUSES as statusOption (statusOption)}
							<DropdownMenuItem
								disabled={statusOption === request.status && statusOption !== 'declined'}
								onclick={() => onRequestStatusChange?.(request, statusOption)}
								class="flex items-center justify-between gap-2"
							>
								<span class="flex items-center gap-2">
									<span
										class={cn('h-2 w-2 shrink-0 rounded-full', STATUS_DOT_CLASSES[statusOption])}
										aria-hidden="true"
									></span>
									<span>{REQUEST_STATUS_LABELS[statusOption]}</span>
								</span>
								{#if statusOption === request.status}
									<Check
										class="h-3.5 w-3.5 text-muted-foreground"
										strokeWidth={2}
										aria-hidden="true"
									/>
								{/if}
							</DropdownMenuItem>
						{/each}
					</DropdownMenuContent>
				</DropdownMenu>
			{/if}
		{/if}
	</div>

	<!-- Primary Card Click Target (Semantic Button for Keyboard + Pointer Accessibility) -->
	{#if isOverlay}
		<div class="mt-2.5 block w-full text-left">
			<h4 class="line-clamp-2 text-heading-sm text-card-foreground">
				{request.title}
			</h4>

			{#if request.status === 'declined' && request.decline_reason}
				<p
					class="mt-2 line-clamp-2 rounded-sm border border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] px-2 py-1 text-caption text-[var(--status-declined-text)]"
				>
					{request.decline_reason}
				</p>
			{/if}

			<div
				class="mt-3 flex items-center justify-between gap-2 border-t border-border pt-2.5 text-caption text-muted-foreground"
			>
				<div class="flex min-w-0 items-center gap-1.5">
					{#if request.submitted_by_avatar_url}
						<img
							src={request.submitted_by_avatar_url}
							alt={request.submitted_by_name}
							referrerpolicy="no-referrer"
							class="h-5 w-5 shrink-0 rounded-full border border-border object-cover"
						/>
					{:else}
						<span
							class="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-border bg-muted text-[10px] font-semibold text-foreground"
							aria-hidden="true"
						>
							{getInitials(request.submitted_by_name)}
						</span>
					{/if}
					<span class="truncate font-medium text-foreground">{request.submitted_by_name}</span>
				</div>

				<div class="flex shrink-0 items-center gap-2">
					{#if request.comment_count > 0}
						<span class="tabular-nums inline-flex items-center gap-1">
							<MessageSquare class="h-3 w-3" strokeWidth={1.75} aria-hidden="true" />
							<span>{request.comment_count}</span>
						</span>
					{/if}
					<time class="tabular-nums" datetime={request.updated_at}>
						{formatRequestTimestamp(request.updated_at)}
					</time>
				</div>
			</div>
		</div>
	{:else}
		<button
			type="button"
			data-slot="kanban-card-open"
			onclick={handleCardOpenClick}
			class={cn(
				'mt-2.5 block w-full rounded-sm text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
				canDragNow ? 'cursor-grab active:cursor-grabbing' : 'cursor-pointer'
			)}
		>
			<h4 class="line-clamp-2 text-heading-sm text-card-foreground">
				{request.title}
			</h4>

			{#if request.status === 'declined' && request.decline_reason}
				<p
					class="mt-2 line-clamp-2 rounded-sm border border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] px-2 py-1 text-caption text-[var(--status-declined-text)]"
				>
					{request.decline_reason}
				</p>
			{/if}

			<!-- Card Footer: Submitter Google Avatar + Name, Comment Count (>0), Updated Timestamp -->
			<div
				class="mt-3 flex items-center justify-between gap-2 border-t border-border pt-2.5 text-caption text-muted-foreground"
			>
				<div class="flex min-w-0 items-center gap-1.5">
					{#if request.submitted_by_avatar_url}
						<img
							src={request.submitted_by_avatar_url}
							alt={request.submitted_by_name}
							referrerpolicy="no-referrer"
							class="h-5 w-5 shrink-0 rounded-full border border-border object-cover"
						/>
					{:else}
						<span
							class="inline-flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-border bg-muted text-[10px] font-semibold text-foreground"
							aria-hidden="true"
						>
							{getInitials(request.submitted_by_name)}
						</span>
					{/if}
					<span class="truncate font-medium text-foreground">{request.submitted_by_name}</span>
				</div>

				<div class="flex shrink-0 items-center gap-2">
					{#if request.comment_count > 0}
						<span
							class="tabular-nums inline-flex items-center gap-1"
							aria-label={`${request.comment_count} comments`}
						>
							<MessageSquare class="h-3 w-3" strokeWidth={1.75} aria-hidden="true" />
							<span>{request.comment_count}</span>
						</span>
					{/if}
					<time class="tabular-nums" datetime={request.updated_at}>
						{formatRequestTimestamp(request.updated_at)}
					</time>
				</div>
			</div>
		</button>
	{/if}
</article>
