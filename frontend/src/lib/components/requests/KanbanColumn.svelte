<script lang="ts">
	import KanbanCard from '$lib/components/requests/KanbanCard.svelte';
	import { STATUS_DOT_CLASSES } from '$lib/components/requests/status-styles';
	import {
		REQUEST_STATUS_LABELS,
		type ProjectRequest,
		type RequestStatus
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Single Kanban workflow status column (304px fixed width on desktop, full
	 * width on mobile). Displays a calm --muted track, WCAG AA status dot header
	 * with tabular-nums count, recessed origin placeholder during pickup, and a
	 * top card-height landing placeholder when hovered as a drop destination.
	 */
	interface Props {
		/** Canonical Kanban status represented by this column. */
		status: RequestStatus;
		/** Requests currently in this column, already sorted by updated_at DESC. */
		requests: ProjectRequest[];
		/** True only for Owner / assigned Developers on active projects. */
		canManageStatus: boolean;
		/** Visual layout mode: 304px desktop track or full-width mobile stack. */
		layout?: 'desktop' | 'mobile';
		/** ID of the card currently replaced by its origin placeholder in this column. */
		draggedRequestId?: string | null;
		/** Origin workflow status of the actively dragged card, if any. */
		draggedOriginStatus?: RequestStatus | null;
		/** Measured height (px) of the actively dragged card for geometry-matched placeholders. */
		draggedCardHeight?: number;
		/** Request ID currently hidden in this column while the floating overlay finishes landing. */
		settlingRequestId?: string | null;
		/** True when a draggable card is actively hovered over this column. */
		isDropTarget?: boolean;
		/** Map of request IDs currently executing a status transition. */
		movingIds?: Record<string, boolean>;
		/** Map of request IDs displaying a brief remote live-update highlight pulse. */
		recentlyUpdatedIds?: Record<string, boolean>;
		/** Opens the RequestDetailSheet for a clicked card. */
		onSelectRequest: (request: ProjectRequest) => void;
		/** Requests a status transition from a card menu. */
		onRequestStatusChange: (request: ProjectRequest, targetStatus: RequestStatus) => void;
		/** Initiates pointer drag tracking on `pointerdown` for desktop developer cards. */
		onPointerDragStart?: (
			event: PointerEvent,
			request: ProjectRequest,
			sourceEl: HTMLElement
		) => void;
		/** Returns true when a synthetic click immediately after drag release should be ignored. */
		shouldSuppressClick?: (requestId: string) => boolean;
	}

	let {
		status,
		requests,
		canManageStatus,
		layout = 'desktop',
		draggedRequestId = null,
		draggedOriginStatus = null,
		draggedCardHeight = 120,
		settlingRequestId = null,
		isDropTarget = false,
		movingIds = {},
		recentlyUpdatedIds = {},
		onSelectRequest,
		onRequestStatusChange,
		onPointerDragStart,
		shouldSuppressClick
	}: Props = $props();

	const label = $derived(REQUEST_STATUS_LABELS[status]);
	const isDesktopDragEnabled = $derived(layout === 'desktop' && canManageStatus);
	/** True when hovering a card from a different status column over this column. */
	const showDestinationDropPreview = $derived(
		isDesktopDragEnabled &&
			isDropTarget &&
			draggedOriginStatus !== null &&
			draggedOriginStatus !== status
	);
</script>

<section
	data-slot="kanban-column"
	data-tour={status === 'submitted' ? 'kanban-column-submitted' : undefined}
	data-status={status}
	data-layout={layout}
	data-drop-target={showDestinationDropPreview ? 'true' : 'false'}
	aria-label={`${label} column`}
	class={cn(
		'flex flex-col rounded-lg border transition-colors duration-150',
		layout === 'desktop' ? 'max-h-full w-[var(--kanban-column-width)] shrink-0' : 'w-full',
		showDestinationDropPreview
			? 'border-dashed border-ring bg-muted shadow-xs'
			: 'border-border bg-muted/60'
	)}
>
	<!-- Column Header: Status Dot + Client-Friendly Name + Tabular Count -->
	<header class="flex shrink-0 items-center justify-between gap-2 px-3.5 py-3">
		<div class="flex min-w-0 items-center gap-2">
			<span
				class={cn('h-2 w-2 shrink-0 rounded-full', STATUS_DOT_CLASSES[status])}
				aria-hidden="true"
			></span>
			<h3 class="truncate text-heading-sm text-foreground">{label}</h3>
		</div>
		<span
			data-slot="column-count"
			class="tabular-nums inline-flex min-w-6 items-center justify-center rounded-sm border border-border bg-background px-1.5 py-0.5 text-caption text-muted-foreground"
		>
			{requests.length}
		</span>
	</header>

	<!-- Column Card Stack (scrolls independently when tall while board horizontal scrollbar stays pinned) -->
	<div
		data-slot="kanban-column-cards"
		data-status={status}
		class="flex min-h-[140px] flex-1 flex-col gap-2.5 overflow-y-auto px-2.5 pb-3"
	>
		<!-- Top-of-column landing placeholder when dragging a card from another column -->
		{#if showDestinationDropPreview}
			<div
				data-slot="kanban-drop-placeholder"
				data-status={status}
				aria-hidden="true"
				style={`height: ${Math.max(76, Math.round(draggedCardHeight))}px;`}
				class="kanban-drop-placeholder flex shrink-0 items-center justify-center rounded-lg border border-dashed border-ring/55 bg-background/75 px-3 text-center text-caption font-medium text-muted-foreground dark:bg-background/35"
			>
				Drop to move to {label}
			</div>
		{/if}

		{#if requests.length === 0}
			{#if !showDestinationDropPreview}
				<div
					class="flex flex-1 items-center justify-center rounded-md border border-dashed border-border/70 px-3 py-8 text-center text-caption text-muted-foreground"
				>
					No requests in {label}
				</div>
			{/if}
		{:else}
			{#each requests as item (item.id)}
				{#if layout === 'desktop' && draggedRequestId === item.id}
					<div
						data-slot="kanban-origin-placeholder"
						data-request-id={item.id}
						aria-hidden="true"
						style={`height: ${Math.max(76, Math.round(draggedCardHeight))}px;`}
						class="shrink-0 rounded-lg border border-dashed border-border bg-background/55 dark:bg-background/25"
					></div>
				{:else}
					<KanbanCard
						request={item}
						{canManageStatus}
						enablePointerDrag={isDesktopDragEnabled}
						isMoving={Boolean(movingIds[item.id])}
						isHiddenForSettle={layout === 'desktop' && settlingRequestId === item.id}
						isRecentlyUpdated={Boolean(recentlyUpdatedIds[item.id])}
						onSelect={onSelectRequest}
						{onRequestStatusChange}
						{onPointerDragStart}
						{shouldSuppressClick}
					/>
				{/if}
			{/each}
		{/if}
	</div>
</section>
