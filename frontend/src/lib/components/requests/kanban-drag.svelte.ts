/**
 * Zero-dependency Svelte 5 Pointer Events drag-and-drop controller for Reqora's
 * desktop/tablet (>= 768px) 6-column Kanban board.
 *
 * Replaces native HTML5 browser drag ghosts with a tactile, Trello-style
 * floating card overlay:
 * - Whole-card pickup with 6px mouse/pen movement threshold (preserving single-click
 *   to open RequestDetailSheet) and 200ms touch long-press disambiguation (preserving
 *   native vertical column scrolling on tablets).
 * - GPU-composited translate3d cursor tracking separated from inner lift/tilt/scale
 *   transforms so movement stays lag-free while pickup and drop-settle stay smooth.
 * - Column hit-testing strictly scoped to the 6 workflow status columns.
 * - Clean Escape / pointercancel / window-blur cancellation and prefers-reduced-motion
 *   compliance.
 */
import type { ProjectRequest, RequestStatus } from '$lib/types/domain';

/** Minimum pointer travel in pixels before mouse/pen drag activates. */
export const DRAG_ACTIVATION_THRESHOLD_PX = 6;
/** Press-and-hold duration in milliseconds before touch drag activates on tablets. */
export const TOUCH_DRAG_HOLD_MS = 200;
/** Duration in milliseconds of the smooth drop/return settle transition. */
export const DROP_SETTLE_DURATION_MS = 180;
/** Safety fallback timeout (ms) ensuring settling always completes even if transitionend is skipped. */
const DROP_SETTLE_FALLBACK_MS = DROP_SETTLE_DURATION_MS + 60;

/** Current lifecycle phase of the Kanban pointer drag state machine. */
export type KanbanDragPhase = 'idle' | 'pending' | 'dragging' | 'settling';

/** Snapshot of an actively dragging or settling Kanban card. */
export interface ActiveKanbanDrag {
	/** Request rendered inside the floating overlay card. */
	request: ProjectRequest;
	/** Workflow status column where the drag originated. */
	originStatus: RequestStatus;
	/** Measured width of the source card in pixels at pickup. */
	cardWidth: number;
	/** Measured height of the source card in pixels at pickup. */
	cardHeight: number;
	/** Horizontal pointer offset from the source card's left edge. */
	grabOffsetX: number;
	/** Vertical pointer offset from the source card's top edge. */
	grabOffsetY: number;
	/** Current viewport X coordinate of the floating card's top-left corner. */
	x: number;
	/** Current viewport Y coordinate of the floating card's top-left corner. */
	y: number;
	/** True once the floating card has lifted into its elevated/tilted state. */
	lifted: boolean;
	/** Target column currently hovered under the pointer, if any. */
	hoveredStatus: RequestStatus | null;
	/** Target status being settled into when `phase === 'settling'` (null when returning to origin). */
	settlingTargetStatus: RequestStatus | null;
}

/** Configuration callbacks bridging the drag controller with KanbanBoard DOM and actions. */
export interface KanbanDragControllerOptions {
	/** Returns the desktop Kanban container hosting all 6 status columns. */
	getBoardElement: () => HTMLElement | null;
	/** Returns true only when Owner/Developer can mutate statuses on an active project. */
	canDrag: () => boolean;
	/** Feeds live viewport clientX into KanbanBoard's horizontal edge auto-scroll. */
	onDragPointerMove?: (clientX: number) => void;
	/** Stops KanbanBoard's edge auto-scroll when drag ends or cancels. */
	onDragPointerEnd?: () => void;
	/**
	 * Invoked when a card is released over a different workflow status column.
	 * Normal statuses trigger optimistic placement; `declined` opens DeclineRequestDialog.
	 */
	onDropToStatus: (request: ProjectRequest, targetStatus: RequestStatus) => void;
}

/** Internal pending gesture metadata captured on pointerdown prior to activation. */
interface PendingDragGesture {
	pointerId: number;
	pointerType: string;
	request: ProjectRequest;
	sourceEl: HTMLElement;
	startX: number;
	startY: number;
	lastX: number;
	lastY: number;
	touchHoldTimer: ReturnType<typeof setTimeout> | null;
}

/**
 * Checks whether the user currently prefers reduced motion via CSS media query.
 * Safe in SSR/jsdom environments where `matchMedia` may be unavailable.
 */
export function prefersReducedMotion(): boolean {
	if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
		return false;
	}
	return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/**
 * Reports whether an interactive child inside a card (such as the `•••` Change Status
 * menu trigger or an open menu item) owns the pointer event and must not start a drag.
 */
function isExcludedInteractiveTarget(target: EventTarget | null): boolean {
	if (!(target instanceof Element)) {
		return false;
	}
	return Boolean(
		target.closest(
			'[data-slot="card-status-menu-trigger"], [role="menu"], [role="menuitem"], [data-no-drag="true"], a[href], input, textarea, select'
		)
	);
}

/**
 * Reactive Svelte 5 controller coordinating Trello-style pointer drag-and-drop
 * across Reqora's desktop Kanban board.
 */
export class KanbanDragController {
	/** Current state-machine phase. */
	phase = $state<KanbanDragPhase>('idle');
	/** Active floating card snapshot while `dragging` or `settling`, else null. */
	active = $state<ActiveKanbanDrag | null>(null);
	/** True when reduced motion is active for the current drag interaction. */
	reducedMotion = $state<boolean>(false);

	private readonly options: KanbanDragControllerOptions;
	private pending: PendingDragGesture | null = null;
	private activePointerId: number | null = null;
	private lastClientX = 0;
	private lastClientY = 0;
	private pendingMoveClientX: number | null = null;
	private pendingMoveClientY: number | null = null;
	private moveRafId: number | null = null;
	private liftRafId: number | null = null;
	private liftInnerRafId: number | null = null;
	private settleTimerId: ReturnType<typeof setTimeout> | null = null;
	private suppressedClickRequestId: string | null = null;
	private suppressClickUntil = 0;
	private windowListenersAttached = false;

	constructor(options: KanbanDragControllerOptions) {
		this.options = options;
	}

	/** Request ID currently hidden/replaced in its source column during drag or return-to-origin settle. */
	get draggedRequestId(): string | null {
		if (!this.active) return null;
		if (this.phase === 'dragging') {
			return this.active.request.id;
		}
		if (this.phase === 'settling' && this.active.settlingTargetStatus === null) {
			return this.active.request.id;
		}
		return null;
	}

	/** Request ID currently optimistically placed in its destination column while the overlay flies in. */
	get settlingIntoTargetRequestId(): string | null {
		if (this.phase === 'settling' && this.active && this.active.settlingTargetStatus !== null) {
			return this.active.request.id;
		}
		return null;
	}

	/** Currently highlighted destination column status (only when actively dragging over a column). */
	get dropTargetStatus(): RequestStatus | null {
		if (this.phase !== 'dragging' || !this.active) {
			return null;
		}
		return this.active.hoveredStatus;
	}

	/**
	 * Returns true immediately after a completed pointer drag on `requestId` so the
	 * synthetic click event fired on pointerup does not accidentally open RequestDetailSheet,
	 * while never blocking quick clicks on other cards.
	 */
	shouldSuppressClick(requestId?: string): boolean {
		if (Date.now() > this.suppressClickUntil) {
			this.suppressedClickRequestId = null;
			return false;
		}
		if (requestId && this.suppressedClickRequestId && this.suppressedClickRequestId !== requestId) {
			return false;
		}
		this.suppressedClickRequestId = null;
		this.suppressClickUntil = 0;
		return true;
	}

	/**
	 * Begins tracking a potential card drag from `pointerdown` on a desktop Kanban card.
	 * Ignores non-primary mouse buttons, unauthorized/archived views, and nested menu triggers.
	 */
	handleCardPointerDown(
		event: PointerEvent,
		request: ProjectRequest,
		sourceEl: HTMLElement
	): void {
		if (!this.options.canDrag()) return;
		if (this.phase !== 'idle') return;
		if (event.pointerType === 'mouse' && event.button !== 0) return;
		if (isExcludedInteractiveTarget(event.target)) return;

		this.clearPending();
		const pointerType = event.pointerType || 'mouse';
		const pending: PendingDragGesture = {
			pointerId: event.pointerId,
			pointerType,
			request,
			sourceEl,
			startX: event.clientX,
			startY: event.clientY,
			lastX: event.clientX,
			lastY: event.clientY,
			touchHoldTimer: null
		};

		if (pointerType === 'touch') {
			pending.touchHoldTimer = setTimeout(() => {
				if (this.pending && this.pending.pointerId === pending.pointerId) {
					this.activateDrag(this.pending);
				}
			}, TOUCH_DRAG_HOLD_MS);
		}

		this.pending = pending;
		this.phase = 'pending';
		this.attachWindowListeners();
	}

	/**
	 * Re-evaluates the hovered status column from the last known pointer position.
	 * Called by KanbanBoard during horizontal edge auto-scroll so columns gliding
	 * under a stationary cursor highlight immediately.
	 */
	refreshHoverTarget(): void {
		if (this.phase !== 'dragging' || !this.active) return;
		const nextHovered = this.hitTestColumnStatus(this.lastClientX, this.lastClientY);
		if (nextHovered !== this.active.hoveredStatus) {
			this.active.hoveredStatus = nextHovered;
		}
	}

	/**
	 * Completes an active `settling` transition immediately (called from overlay
	 * `ontransitionend` or the deterministic fallback timer).
	 */
	completeSettle(): void {
		if (this.phase !== 'settling') return;
		this.clearSettleTimer();
		this.active = null;
		this.phase = 'idle';
	}

	/**
	 * Cancels any pending, dragging, or settling gesture and removes all global
	 * listeners, timers, and body classes cleanly (used on unmount or project switch).
	 */
	destroy(): void {
		this.clearPending();
		this.clearMoveRaf();
		this.clearLiftRaf();
		this.clearSettleTimer();
		this.detachWindowListeners();
		this.setDocumentDraggingClass(false);
		this.options.onDragPointerEnd?.();
		this.activePointerId = null;
		this.active = null;
		this.phase = 'idle';
	}

	/** Promotes a pending gesture into an active floating card drag. */
	private activateDrag(gesture: PendingDragGesture): void {
		this.clearPending();

		const rect = gesture.sourceEl.getBoundingClientRect();
		const cardWidth = rect.width > 0 ? rect.width : 284;
		const cardHeight = rect.height > 0 ? rect.height : 120;
		const grabOffsetX =
			rect.width > 0 ? Math.min(cardWidth, Math.max(0, gesture.startX - rect.left)) : cardWidth / 2;
		const grabOffsetY =
			rect.height > 0 ? Math.min(cardHeight, Math.max(0, gesture.startY - rect.top)) : 24;

		this.activePointerId = gesture.pointerId;
		this.lastClientX = gesture.lastX;
		this.lastClientY = gesture.lastY;
		this.reducedMotion = prefersReducedMotion();

		const initialHovered = this.hitTestColumnStatus(gesture.lastX, gesture.lastY);

		this.active = {
			request: gesture.request,
			originStatus: gesture.request.status,
			cardWidth,
			cardHeight,
			grabOffsetX,
			grabOffsetY,
			x: gesture.lastX - grabOffsetX,
			y: gesture.lastY - grabOffsetY,
			lifted: this.reducedMotion,
			hoveredStatus: initialHovered,
			settlingTargetStatus: null
		};
		this.phase = 'dragging';
		this.setDocumentDraggingClass(true);

		if (!this.reducedMotion) {
			if (typeof requestAnimationFrame === 'function') {
				this.clearLiftRaf();
				// Double-rAF guarantees the browser paints one resting frame before
				// smoothly transitioning into the lifted/tilted Trello state.
				this.liftRafId = requestAnimationFrame(() => {
					this.liftRafId = null;
					this.liftInnerRafId = requestAnimationFrame(() => {
						this.liftInnerRafId = null;
						if (this.phase === 'dragging' && this.active) {
							this.active.lifted = true;
						}
					});
				});
			} else if (this.active) {
				this.active.lifted = true;
			}
		}

		this.options.onDragPointerMove?.(gesture.lastX);
	}

	/** Window `pointermove` handler driving activation threshold and smooth rAF tracking. */
	private readonly handleWindowPointerMove = (event: PointerEvent): void => {
		if (this.phase === 'pending' && this.pending) {
			if (event.pointerId !== this.pending.pointerId) return;
			this.pending.lastX = event.clientX;
			this.pending.lastY = event.clientY;
			const dist = Math.hypot(
				event.clientX - this.pending.startX,
				event.clientY - this.pending.startY
			);

			if (this.pending.pointerType === 'touch') {
				// Movement beyond threshold before long-press completes preserves native touch scrolling.
				if (dist >= DRAG_ACTIVATION_THRESHOLD_PX) {
					this.cancelPendingToIdle();
				}
				return;
			}

			if (dist >= DRAG_ACTIVATION_THRESHOLD_PX) {
				this.activateDrag(this.pending);
			}
			return;
		}

		if (this.phase !== 'dragging' || !this.active) return;
		if (this.activePointerId !== null && event.pointerId !== this.activePointerId) return;

		this.pendingMoveClientX = event.clientX;
		this.pendingMoveClientY = event.clientY;

		if (typeof requestAnimationFrame === 'function') {
			if (this.moveRafId === null) {
				this.moveRafId = requestAnimationFrame(() => {
					this.moveRafId = null;
					this.flushPendingMove();
				});
			}
		} else {
			this.flushPendingMove();
		}
	};

	/** Applies queued pointer coordinates to the floating card and drop-column hit test. */
	private flushPendingMove(): void {
		if (this.phase !== 'dragging' || !this.active) return;
		if (this.pendingMoveClientX === null || this.pendingMoveClientY === null) return;

		const clientX = this.pendingMoveClientX;
		const clientY = this.pendingMoveClientY;
		this.pendingMoveClientX = null;
		this.pendingMoveClientY = null;

		this.lastClientX = clientX;
		this.lastClientY = clientY;
		this.active.x = clientX - this.active.grabOffsetX;
		this.active.y = clientY - this.active.grabOffsetY;
		this.active.hoveredStatus = this.hitTestColumnStatus(clientX, clientY);
		this.options.onDragPointerMove?.(clientX);
	}

	/** Prevents native touch scroll while actively holding a dragged card on touchscreens. */
	private readonly handleWindowTouchMove = (event: TouchEvent): void => {
		if (this.phase === 'dragging' && event.cancelable) {
			event.preventDefault();
		}
	};

	/** Window `pointerup` handler finalizing a drop or cancelling a sub-threshold press. */
	private readonly handleWindowPointerUp = (event: PointerEvent): void => {
		if (this.phase === 'pending' && this.pending) {
			if (event.pointerId !== this.pending.pointerId) return;
			this.cancelPendingToIdle();
			return;
		}

		if (this.phase !== 'dragging' || !this.active) return;
		if (this.activePointerId !== null && event.pointerId !== this.activePointerId) return;

		this.clearMoveRaf();
		// Apply final release pointer coordinates before deciding drop target.
		this.lastClientX = event.clientX;
		this.lastClientY = event.clientY;
		this.active.x = event.clientX - this.active.grabOffsetX;
		this.active.y = event.clientY - this.active.grabOffsetY;
		this.active.hoveredStatus = this.hitTestColumnStatus(event.clientX, event.clientY);

		this.finishDrag(false);
	};

	/** Window `pointercancel` handler aborting any active gesture cleanly. */
	private readonly handleWindowPointerCancel = (event: PointerEvent): void => {
		if (this.phase === 'pending' && this.pending) {
			if (event.pointerId !== this.pending.pointerId) return;
			this.cancelPendingToIdle();
			return;
		}
		if (this.phase === 'dragging') {
			this.finishDrag(true);
		}
	};

	/** Window `keydown` handler allowing `Escape` to cancel an in-progress drag. */
	private readonly handleWindowKeyDown = (event: KeyboardEvent): void => {
		if (event.key !== 'Escape') return;
		if (this.phase === 'pending') {
			this.cancelPendingToIdle();
		} else if (this.phase === 'dragging') {
			event.preventDefault();
			this.finishDrag(true);
		}
	};

	/** Window `blur` handler returning any held card cleanly when focus leaves the tab. */
	private readonly handleWindowBlur = (): void => {
		if (this.phase === 'pending') {
			this.cancelPendingToIdle();
		} else if (this.phase === 'dragging') {
			this.finishDrag(true);
		}
	};

	/**
	 * Concludes an active drag, computing the landing rectangle, invoking
	 * `onDropToStatus` when dropped on a new workflow status column, and running
	 * the smooth settle animation (or instant completion under reduced motion).
	 */
	private finishDrag(cancelled: boolean): void {
		const drag = this.active;
		this.clearMoveRaf();
		this.clearLiftRaf();
		this.detachWindowListeners();
		this.setDocumentDraggingClass(false);
		this.options.onDragPointerEnd?.();
		this.activePointerId = null;

		// Suppress the synthetic click event that browsers emit immediately after pointerup.
		this.suppressedClickRequestId = drag?.request.id ?? null;
		this.suppressClickUntil = Date.now() + 250;

		if (!drag) {
			this.phase = 'idle';
			return;
		}

		const targetStatus = !cancelled ? drag.hoveredStatus : null;
		const isDifferentColumn = Boolean(targetStatus && targetStatus !== drag.originStatus);
		const isDeclinedDrop = isDifferentColumn && targetStatus === 'declined';
		const isOptimisticStatusDrop = isDifferentColumn && targetStatus !== 'declined';

		// Measure destination landing rect BEFORE mutating store so placeholder/origin rect is exact.
		const landingRect = isOptimisticStatusDrop && targetStatus
			? this.measureTargetLandingRect(targetStatus)
			: this.measureOriginPlaceholderRect();

		if (isOptimisticStatusDrop && targetStatus) {
			drag.settlingTargetStatus = targetStatus;
			this.options.onDropToStatus(drag.request, targetStatus);
		} else if (isDeclinedDrop && targetStatus) {
			drag.settlingTargetStatus = null;
			this.options.onDropToStatus(drag.request, targetStatus);
		} else {
			drag.settlingTargetStatus = null;
		}

		if (this.reducedMotion || !landingRect) {
			this.active = null;
			this.phase = 'idle';
			return;
		}

		drag.hoveredStatus = null;
		drag.lifted = false;
		drag.x = landingRect.left;
		drag.y = landingRect.top;
		this.phase = 'settling';

		this.clearSettleTimer();
		this.settleTimerId = setTimeout(() => {
			this.completeSettle();
		}, DROP_SETTLE_FALLBACK_MS);
	}

	/**
	 * Hit-tests the desktop board's 6 workflow status columns against pointer
	 * coordinates, returning the matching RequestStatus or null if outside columns.
	 */
	private hitTestColumnStatus(clientX: number, clientY: number): RequestStatus | null {
		const board = this.options.getBoardElement();
		if (!board) return null;

		const columns = board.querySelectorAll<HTMLElement>('[data-slot="kanban-column"]');
		for (const col of columns) {
			const rect = col.getBoundingClientRect();
			if (rect.width <= 0 && rect.height <= 0) continue;
			if (
				clientX >= rect.left &&
				clientX <= rect.right &&
				clientY >= rect.top &&
				clientY <= rect.bottom
			) {
				const status = col.getAttribute('data-status') as RequestStatus | null;
				if (status) {
					return status;
				}
			}
		}
		return null;
	}

	/** Measures the top landing placeholder (or card stack top) in `targetStatus`. */
	private measureTargetLandingRect(targetStatus: RequestStatus): DOMRect | null {
		const board = this.options.getBoardElement();
		if (!board) return null;

		const placeholder = board.querySelector<HTMLElement>(
			`[data-slot="kanban-drop-placeholder"][data-status="${targetStatus}"]`
		);
		if (placeholder) {
			const rect = placeholder.getBoundingClientRect();
			if (rect.width > 0 || rect.height > 0) {
				return rect;
			}
		}

		const cardStack = board.querySelector<HTMLElement>(
			`[data-slot="kanban-column"][data-status="${targetStatus}"] [data-slot="kanban-column-cards"]`
		);
		if (cardStack) {
			const rect = cardStack.getBoundingClientRect();
			if (rect.width > 0 || rect.height > 0) {
				return rect;
			}
		}
		return null;
	}

	/** Measures the recessed origin placeholder in the dragged card's original column. */
	private measureOriginPlaceholderRect(): DOMRect | null {
		const board = this.options.getBoardElement();
		if (!board) return null;

		const originPlaceholder = board.querySelector<HTMLElement>(
			'[data-slot="kanban-origin-placeholder"]'
		);
		if (!originPlaceholder) return null;
		const rect = originPlaceholder.getBoundingClientRect();
		return rect.width > 0 || rect.height > 0 ? rect : null;
	}

	/** Cancels a pre-activation gesture cleanly back to `idle`. */
	private cancelPendingToIdle(): void {
		this.clearPending();
		this.detachWindowListeners();
		this.phase = 'idle';
	}

	/** Clears any pending touch-hold timer and reference. */
	private clearPending(): void {
		if (this.pending?.touchHoldTimer) {
			clearTimeout(this.pending.touchHoldTimer);
		}
		this.pending = null;
	}

	/** Cancels any scheduled pointer-move animation frame. */
	private clearMoveRaf(): void {
		this.pendingMoveClientX = null;
		this.pendingMoveClientY = null;
		if (this.moveRafId !== null && typeof cancelAnimationFrame === 'function') {
			cancelAnimationFrame(this.moveRafId);
		}
		this.moveRafId = null;
	}

	/** Cancels any scheduled post-mount lift animation frames. */
	private clearLiftRaf(): void {
		if (this.liftRafId !== null && typeof cancelAnimationFrame === 'function') {
			cancelAnimationFrame(this.liftRafId);
		}
		if (this.liftInnerRafId !== null && typeof cancelAnimationFrame === 'function') {
			cancelAnimationFrame(this.liftInnerRafId);
		}
		this.liftRafId = null;
		this.liftInnerRafId = null;
	}

	/** Clears the settling fallback timeout. */
	private clearSettleTimer(): void {
		if (this.settleTimerId !== null) {
			clearTimeout(this.settleTimerId);
			this.settleTimerId = null;
		}
	}

	/** Attaches viewport-level drag listeners once per gesture. */
	private attachWindowListeners(): void {
		if (this.windowListenersAttached || typeof window === 'undefined') return;
		window.addEventListener('pointermove', this.handleWindowPointerMove);
		window.addEventListener('pointerup', this.handleWindowPointerUp);
		window.addEventListener('pointercancel', this.handleWindowPointerCancel);
		window.addEventListener('touchmove', this.handleWindowTouchMove, { passive: false });
		window.addEventListener('keydown', this.handleWindowKeyDown);
		window.addEventListener('blur', this.handleWindowBlur);
		this.windowListenersAttached = true;
	}

	/** Removes all viewport-level drag listeners cleanly. */
	private detachWindowListeners(): void {
		if (!this.windowListenersAttached || typeof window === 'undefined') return;
		window.removeEventListener('pointermove', this.handleWindowPointerMove);
		window.removeEventListener('pointerup', this.handleWindowPointerUp);
		window.removeEventListener('pointercancel', this.handleWindowPointerCancel);
		window.removeEventListener('touchmove', this.handleWindowTouchMove);
		window.removeEventListener('keydown', this.handleWindowKeyDown);
		window.removeEventListener('blur', this.handleWindowBlur);
		this.windowListenersAttached = false;
	}

	/** Toggles global grabbing cursor and text-selection lock on `<body>` while dragging. */
	private setDocumentDraggingClass(active: boolean): void {
		if (typeof document === 'undefined' || !document.body) return;
		document.body.classList.toggle('reqora-card-dragging', active);
	}
}
