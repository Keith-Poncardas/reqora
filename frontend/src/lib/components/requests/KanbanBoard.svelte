<script lang="ts">
	import { untrack } from 'svelte';
	import Archive from '@lucide/svelte/icons/archive';
	import FolderKanban from '@lucide/svelte/icons/folder-kanban';
	import Plus from '@lucide/svelte/icons/plus';
	import KanbanCard from '$lib/components/requests/KanbanCard.svelte';
	import KanbanColumn from '$lib/components/requests/KanbanColumn.svelte';
	import { KanbanDragController } from '$lib/components/requests/kanban-drag.svelte';
	import { STATUS_DOT_CLASSES } from '$lib/components/requests/status-styles';
	import { Button } from '$lib/components/ui/button';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import {
		REQUEST_STATUS_LABELS,
		REQUEST_STATUSES,
		REQUEST_TYPE_LABELS,
		REQUEST_TYPES,
		type Project,
		type ProjectRequest,
		type RequestStatus,
		type RequestType
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Shared responsive 6-column Kanban board workspace mounted on a project's
	 * Board tab for all authorized members (Owner, Developers, and approved Clients).
	 *
	 * - Desktop (>= 768px): Horizontal scrollable row of 6 equal 304px columns with
	 *   Trello-style tactile pointer drag-and-drop (FEAT-001) and edge auto-scroll.
	 * - Mobile (< 768px): Horizontal scrollable status-pill tab bar switching a
	 *   single full-width column stack (minimum 40px tap targets).
	 * - Automatic sorting: Cards within every column are sorted by `updated_at DESC, id DESC`.
	 * - Hard Invariant: Zero priority, urgency, or manual ordering controls.
	 */
	interface Props {
		/** Active or archived project workspace. */
		project: Project;
		/** True only when caller is Owner or assigned Developer on an active project. */
		canManageStatus: boolean;
		/** Opens the RequestFormDialog in create mode. */
		onCreateRequest: () => void;
		/** Opens the RequestDetailSheet for a clicked card. */
		onSelectRequest: (request: ProjectRequest) => void;
		/** Initiates a status transition (delegating Declined to DeclineRequestDialog). */
		onRequestStatusChange: (
			request: ProjectRequest,
			targetStatus: RequestStatus,
			options?: { optimistic?: boolean }
		) => void;
	}

	let {
		project,
		canManageStatus,
		onCreateRequest,
		onSelectRequest,
		onRequestStatusChange
	}: Props = $props();

	let selectedTypeFilter = $state<RequestType | 'all'>('all');
	let mobileActiveStatus = $state<RequestStatus>('submitted');
	let desktopBoardEl = $state<HTMLDivElement | null>(null);

	/** Edge hot-zone widths (px) and max per-frame speeds (px @ 60fps) for hover & drag auto-scroll. */
	const HOVER_SCROLL_EDGE_PX = 80;
	const HOVER_SCROLL_MIN_STEP_PX = 2;
	const HOVER_SCROLL_MAX_STEP_PX = 12;
	const DRAG_SCROLL_EDGE_PX = 140;
	const DRAG_SCROLL_MIN_STEP_PX = 4;
	const DRAG_SCROLL_MAX_STEP_PX = 22;

	let autoScrollSpeed = 0;
	let autoScrollMode: 'none' | 'hover' | 'drag' = 'none';
	let autoScrollRafId: number | null = null;
	let lastAutoScrollTs = 0;

	const isArchived = $derived(project.archived_at !== null);
	const effectiveCanManageStatus = $derived(canManageStatus && !isArchived);

	/** Pointer-driven tactile Kanban card drag controller (desktop >= 768px). */
	const dragController = new KanbanDragController({
		getBoardElement: () => desktopBoardEl,
		canDrag: () => effectiveCanManageStatus,
		onDragPointerMove: (clientX) => updateAutoScrollForX(clientX, 'drag'),
		onDragPointerEnd: () => stopAutoScroll(),
		onDropToStatus: (request, targetStatus) => {
			onRequestStatusChange(request, targetStatus, {
				optimistic: targetStatus !== 'declined'
			});
		}
	});
	const activeDrag = $derived(dragController.active);

	/** Cancels any active hover or drag edge auto-scroll animation frame cleanly. */
	function stopAutoScroll(): void {
		autoScrollSpeed = 0;
		autoScrollMode = 'none';
		lastAutoScrollTs = 0;
		if (autoScrollRafId !== null && typeof cancelAnimationFrame === 'function') {
			cancelAnimationFrame(autoScrollRafId);
		}
		autoScrollRafId = null;
	}

	/** Reports whether an interactive menu or dialog overlay is open over the board. */
	function hasOpenOverlay(): boolean {
		if (typeof document === 'undefined') return false;
		return Boolean(document.querySelector('[role="menu"], [role="dialog"]'));
	}

	/**
	 * Updates horizontal board auto-scroll velocity from pointer `clientX` in either
	 * normal cursor hover mode or active drag-and-drop mode.
	 */
	function updateAutoScrollForX(clientX: number, mode: 'hover' | 'drag'): void {
		if (!desktopBoardEl || !Number.isFinite(clientX)) {
			stopAutoScroll();
			return;
		}
		if (mode === 'hover' && hasOpenOverlay()) {
			stopAutoScroll();
			return;
		}

		const rect = desktopBoardEl.getBoundingClientRect();
		if (rect.width <= 0) {
			stopAutoScroll();
			return;
		}

		const hasLayoutMetrics = desktopBoardEl.scrollWidth > 0 && desktopBoardEl.clientWidth > 0;
		const maxScroll = hasLayoutMetrics
			? Math.max(0, desktopBoardEl.scrollWidth - desktopBoardEl.clientWidth)
			: Number.POSITIVE_INFINITY;
		if (hasLayoutMetrics && maxScroll <= 0) {
			stopAutoScroll();
			return;
		}

		const edgePx = mode === 'drag' ? DRAG_SCROLL_EDGE_PX : HOVER_SCROLL_EDGE_PX;
		const minStep = mode === 'drag' ? DRAG_SCROLL_MIN_STEP_PX : HOVER_SCROLL_MIN_STEP_PX;
		const maxStep = mode === 'drag' ? DRAG_SCROLL_MAX_STEP_PX : HOVER_SCROLL_MAX_STEP_PX;

		const distLeft = clientX - rect.left;
		const distRight = rect.right - clientX;

		let nextSpeed = 0;
		if (distLeft < edgePx) {
			if (!hasLayoutMetrics || desktopBoardEl.scrollLeft > 0) {
				const raw = Math.min(1, Math.max(0, (edgePx - distLeft) / edgePx));
				const eased = mode === 'hover' ? raw * raw : raw;
				nextSpeed = -(minStep + eased * (maxStep - minStep));
			}
		} else if (distRight < edgePx) {
			if (!hasLayoutMetrics || desktopBoardEl.scrollLeft < maxScroll) {
				const raw = Math.min(1, Math.max(0, (edgePx - distRight) / edgePx));
				const eased = mode === 'hover' ? raw * raw : raw;
				nextSpeed = minStep + eased * (maxStep - minStep);
			}
		}

		if (nextSpeed === 0) {
			stopAutoScroll();
			return;
		}

		autoScrollMode = mode;
		autoScrollSpeed = nextSpeed;
		if (autoScrollRafId === null && typeof requestAnimationFrame === 'function') {
			lastAutoScrollTs = 0;
			autoScrollRafId = requestAnimationFrame(stepAutoScroll);
		}
	}

	/** Advances horizontal board scroll smoothly each frame (normalized across 60Hz-144Hz). */
	function stepAutoScroll(timestamp: number): void {
		if (!desktopBoardEl || autoScrollSpeed === 0 || autoScrollMode === 'none') {
			stopAutoScroll();
			return;
		}
		if (autoScrollMode === 'drag' && dragController.phase !== 'dragging') {
			stopAutoScroll();
			return;
		}
		if (autoScrollMode === 'hover' && hasOpenOverlay()) {
			stopAutoScroll();
			return;
		}

		const hasLayoutMetrics = desktopBoardEl.scrollWidth > 0 && desktopBoardEl.clientWidth > 0;
		const maxScroll = hasLayoutMetrics
			? Math.max(0, desktopBoardEl.scrollWidth - desktopBoardEl.clientWidth)
			: Number.POSITIVE_INFINITY;

		if (
			hasLayoutMetrics &&
			((autoScrollSpeed < 0 && desktopBoardEl.scrollLeft <= 0) ||
				(autoScrollSpeed > 0 && desktopBoardEl.scrollLeft >= maxScroll))
		) {
			stopAutoScroll();
			return;
		}

		const scale =
			lastAutoScrollTs > 0 && timestamp > lastAutoScrollTs
				? Math.min(2.5, Math.max(0.5, (timestamp - lastAutoScrollTs) / 16.67))
				: 1;
		lastAutoScrollTs = timestamp;

		desktopBoardEl.scrollLeft += autoScrollSpeed * scale;
		if (autoScrollMode === 'drag') {
			dragController.refreshHoverTarget();
		}
		autoScrollRafId = requestAnimationFrame(stepAutoScroll);
	}

	/**
	 * Smoothly auto-scrolls the desktop Kanban board when a mouse cursor moves
	 * into the outer left or right edge hot-zone so hidden columns slide into view.
	 */
	function handleBoardMouseMove(event: MouseEvent): void {
		if (dragController.phase !== 'idle') {
			return;
		}
		if (typeof window !== 'undefined' && window.matchMedia?.('(pointer: coarse)').matches) {
			return;
		}
		updateAutoScrollForX(event.clientX, 'hover');
	}

	/** Stops hover auto-scrolling as soon as the mouse cursor exits the board region. */
	function handleBoardMouseLeave(): void {
		if (autoScrollMode === 'hover') {
			stopAutoScroll();
		}
	}

	/** Stops hover auto-scroll on window blur and tears down drag resources on unmount. */
	$effect(() => {
		if (typeof window === 'undefined') return;
		const onWindowBlur = () => stopAutoScroll();
		window.addEventListener('blur', onWindowBlur);
		return () => {
			window.removeEventListener('blur', onWindowBlur);
			dragController.destroy();
			stopAutoScroll();
		};
	});

	/** Hydrates the project's requests whenever project.id changes (isolated via untrack). */
	$effect(() => {
		const pid = project.id;
		if (pid) {
			untrack(() => {
				selectedTypeFilter = 'all';
				mobileActiveStatus = 'submitted';
				dragController.destroy();
				void requestsStore.loadRequests(pid).catch(() => {
					// Errors surface via requestsStore.error with a Retry action.
				});
			});
		}
	});

	const filteredRequests = $derived.by(() => {
		if (selectedTypeFilter === 'all') {
			return requestsStore.requests;
		}
		return requestsStore.requests.filter((r) => r.request_type === selectedTypeFilter);
	});

	/** Groups filtered requests into the 6 canonical columns preserving updated_at DESC order. */
	const requestsByStatus = $derived.by(() => {
		const grouped: Record<RequestStatus, ProjectRequest[]> = {
			submitted: [],
			under_review: [],
			in_progress: [],
			ready_for_testing: [],
			completed: [],
			declined: []
		};
		for (const item of filteredRequests) {
			grouped[item.status].push(item);
		}
		return grouped;
	});

	/** Forwards a card's pointerdown event into the KanbanDragController. */
	function handlePointerDragStart(
		event: PointerEvent,
		request: ProjectRequest,
		sourceEl: HTMLElement
	): void {
		if (!effectiveCanManageStatus) return;
		dragController.handleCardPointerDown(event, request, sourceEl);
	}

	/** Completes settling cleanly once the floating card's transform transition finishes. */
	function handleOverlayTransitionEnd(event: TransitionEvent): void {
		if (event.target !== event.currentTarget) return;
		if (event.propertyName === 'transform') {
			dragController.completeSettle();
		}
	}
</script>

<section
	aria-label="Project Kanban board"
	data-tour="kanban-board-area"
	class="flex min-h-0 flex-1 flex-col gap-4 p-4 md:overflow-hidden md:px-6 md:pt-6 md:pb-2"
>
	<!-- Archived read-only banner (docs/design/design-system.md Section 6.2) -->
	{#if isArchived}
		<div
			role="status"
			data-slot="archived-readonly-banner"
			class="flex items-center gap-2.5 rounded-lg border border-border bg-muted px-4 py-3 text-body-sm text-muted-foreground"
		>
			<Archive class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
			<span>
				This project is archived and read-only. Existing requests remain visible, while new
				submissions, status changes, edits, and withdrawals are disabled.
			</span>
		</div>
	{/if}

	<!-- Board Header & Request Type Filters -->
	<div class="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
		<div
			role="group"
			aria-label="Filter requests by type"
			class="flex flex-wrap items-center gap-1.5"
		>
			<button
				type="button"
				aria-pressed={selectedTypeFilter === 'all'}
				onclick={() => (selectedTypeFilter = 'all')}
				class={cn(
					'inline-flex h-8 cursor-pointer items-center rounded-md border px-2.5 text-caption transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
					selectedTypeFilter === 'all'
						? 'border-foreground bg-muted text-foreground'
						: 'border-border bg-background text-muted-foreground hover:bg-accent hover:text-accent-foreground'
				)}
			>
				All types
			</button>
			{#each REQUEST_TYPES as typeOption (typeOption)}
				<button
					type="button"
					aria-pressed={selectedTypeFilter === typeOption}
					onclick={() => (selectedTypeFilter = typeOption)}
					class={cn(
						'inline-flex h-8 cursor-pointer items-center rounded-md border px-2.5 text-caption transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
						selectedTypeFilter === typeOption
							? 'border-foreground bg-muted text-foreground'
							: 'border-border bg-background text-muted-foreground hover:bg-accent hover:text-accent-foreground'
					)}
				>
					{REQUEST_TYPE_LABELS[typeOption]}
				</button>
			{/each}
		</div>

		<div class="flex items-center justify-between gap-3 text-caption text-muted-foreground lg:justify-end">
			<span>
				{#if effectiveCanManageStatus}
					Drag cards or use card menus to update status
				{:else}
					Read-only board view · Click any card for details
				{/if}
			</span>
			<span class="tabular-nums shrink-0 font-medium text-foreground">
				{filteredRequests.length}
				{filteredRequests.length === 1 ? 'request' : 'requests'}
			</span>
		</div>
	</div>

	<!-- Loading State -->
	{#if requestsStore.loading && !requestsStore.loaded}
		<div
			aria-busy="true"
			aria-label="Loading Kanban board"
			class="flex gap-4 overflow-x-auto pb-2"
		>
			{#each REQUEST_STATUSES as statusKey (statusKey)}
				<div
					class="w-[var(--kanban-column-width)] shrink-0 space-y-2.5 rounded-lg border border-border bg-muted/60 p-3"
				>
					<Skeleton class="h-5 w-32" />
					<Skeleton class="h-28 w-full rounded-lg" />
					<Skeleton class="h-28 w-full rounded-lg" />
				</div>
			{/each}
		</div>
	{:else if requestsStore.error}
		<div
			role="alert"
			class="mx-auto flex w-full max-w-md flex-col items-center px-4 py-16 text-center"
		>
			<p class="text-body-sm text-foreground">{requestsStore.error}</p>
			<Button
				variant="outline"
				size="sm"
				class="mt-4"
				onclick={() => void requestsStore.loadRequests(project.id)}
			>
				Retry
			</Button>
		</div>
	{:else if requestsStore.requests.length === 0}
		<div
			data-slot="requests-empty-state"
			data-tour="requests-empty-state"
			class="mx-auto flex w-full max-w-md flex-col items-center px-4 py-20 text-center"
		>
			<div
				class="flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
			>
				<FolderKanban class="h-6 w-6" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h2 class="mt-4 text-heading-sm text-foreground">No requests yet</h2>
			<p class="mt-1.5 max-w-sm text-body-sm text-muted-foreground">
				Submit a bug report, feature request, quick fix, or improvement to get started.
			</p>
			{#if !isArchived}
				<Button size="sm" class="mt-5" onclick={onCreateRequest}>
					<Plus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					<span>New Request</span>
				</Button>
			{/if}
		</div>
	{:else if filteredRequests.length === 0}
		<div class="mx-auto flex w-full max-w-md flex-col items-center px-4 py-16 text-center">
			<p class="text-body-sm text-muted-foreground">
				No {REQUEST_TYPE_LABELS[selectedTypeFilter as RequestType].toLowerCase()} requests found in
				this project.
			</p>
			<Button
				variant="outline"
				size="sm"
				class="mt-3"
				onclick={() => (selectedTypeFilter = 'all')}
			>
				Show all requests
			</Button>
		</div>
	{:else}
		<!-- Mobile (< 768px): Status-pill tab bar + single full-width column stack -->
		<div class="space-y-3 md:hidden" data-slot="kanban-mobile-view">
			<div
				role="tablist"
				aria-label="Workflow statuses"
				class="flex items-center gap-1.5 overflow-x-auto pb-1"
			>
				{#each REQUEST_STATUSES as statusTab (statusTab)}
					<button
						type="button"
						role="tab"
						aria-selected={mobileActiveStatus === statusTab}
						onclick={() => (mobileActiveStatus = statusTab)}
						class={cn(
							'inline-flex min-h-10 shrink-0 cursor-pointer items-center gap-2 rounded-md border px-3 text-caption transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							mobileActiveStatus === statusTab
								? 'border-foreground bg-muted text-foreground'
								: 'border-border bg-background text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<span
							class={cn('h-2 w-2 shrink-0 rounded-full', STATUS_DOT_CLASSES[statusTab])}
							aria-hidden="true"
						></span>
						<span>{REQUEST_STATUS_LABELS[statusTab]}</span>
						<span class="tabular-nums rounded-sm bg-background/80 px-1.5 py-0.5 text-[11px]">
							{requestsByStatus[statusTab].length}
						</span>
					</button>
				{/each}
			</div>

			<div role="tabpanel" aria-label={`${REQUEST_STATUS_LABELS[mobileActiveStatus]} requests`}>
				<KanbanColumn
					status={mobileActiveStatus}
					requests={requestsByStatus[mobileActiveStatus]}
					canManageStatus={effectiveCanManageStatus}
					layout="mobile"
					movingIds={requestsStore.movingIds}
					recentlyUpdatedIds={requestsStore.recentlyUpdatedIds}
					{onSelectRequest}
					{onRequestStatusChange}
				/>
			</div>
		</div>

		<!-- Desktop (>= 768px): Full-height horizontal 6-column Kanban board (bottom-pinned scrollbar) -->
		<div
			bind:this={desktopBoardEl}
			role="region"
			aria-label="Kanban columns"
			data-slot="kanban-desktop-view"
			onmousemove={handleBoardMouseMove}
			onmouseleave={handleBoardMouseLeave}
			class="hidden min-h-0 flex-1 items-start gap-4 overflow-x-auto overflow-y-hidden pb-3 md:flex"
		>
			{#each REQUEST_STATUSES as colStatus (colStatus)}
				<KanbanColumn
					status={colStatus}
					requests={requestsByStatus[colStatus]}
					canManageStatus={effectiveCanManageStatus}
					layout="desktop"
					draggedRequestId={dragController.draggedRequestId}
					draggedOriginStatus={dragController.active?.originStatus ?? null}
					draggedCardHeight={dragController.active?.cardHeight ?? 120}
					settlingRequestId={dragController.settlingIntoTargetRequestId}
					isDropTarget={dragController.dropTargetStatus === colStatus}
					movingIds={requestsStore.movingIds}
					recentlyUpdatedIds={requestsStore.recentlyUpdatedIds}
					{onSelectRequest}
					{onRequestStatusChange}
					onPointerDragStart={handlePointerDragStart}
					shouldSuppressClick={(requestId) => dragController.shouldSuppressClick(requestId)}
				/>
			{/each}
		</div>

		<!-- Floating Trello-style Lifted & Tilted Dragged Card Overlay -->
		{#if activeDrag && (dragController.phase === 'dragging' || dragController.phase === 'settling')}
			<div
				data-slot="kanban-drag-overlay"
				data-phase={dragController.phase}
				data-request-id={activeDrag.request.id}
				data-reduced-motion={dragController.reducedMotion ? 'true' : 'false'}
				aria-hidden="true"
				ontransitionend={handleOverlayTransitionEnd}
				style={`width: ${activeDrag.cardWidth}px; transform: translate3d(${activeDrag.x}px, ${activeDrag.y}px, 0);`}
				class="kanban-drag-overlay-outer"
			>
				<div
					data-slot="kanban-drag-overlay-lift"
					data-lifted={activeDrag.lifted && !dragController.reducedMotion ? 'true' : 'false'}
					class="kanban-drag-overlay-inner"
				>
					<KanbanCard
						request={activeDrag.request}
						canManageStatus={effectiveCanManageStatus}
						isOverlay={true}
						isLifted={activeDrag.lifted && !dragController.reducedMotion}
					/>
				</div>
			</div>
		{/if}
	{/if}
</section>
