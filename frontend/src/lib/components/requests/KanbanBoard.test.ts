import { fireEvent, render, screen, within } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { requestsStore } from '$lib/stores/requests.svelte';
import {
	REQUEST_STATUSES,
	type Project,
	type ProjectRequest,
	type RequestStatus
} from '$lib/types/domain';
import KanbanBoard from './KanbanBoard.svelte';

function makeProject(overrides: Partial<Project> = {}): Project {
	return {
		id: 'proj-1',
		name: 'Inventory System',
		description: 'Warehouse portal',
		created_by: 'owner-1',
		archived_at: null,
		created_at: '2026-12-21T00:00:00Z',
		updated_at: '2026-12-21T00:00:00Z',
		my_role: 'developer',
		member_count: 3,
		...overrides
	};
}

function makeRequest(overrides: Partial<ProjectRequest> = {}): ProjectRequest {
	return {
		id: 'req-1',
		project_id: 'proj-1',
		submitted_by: 'client-1',
		submitted_by_name: 'Sam Client',
		submitted_by_avatar_url: 'https://lh3.googleusercontent.com/sam',
		title: 'Fix Safari export',
		description: 'Export fails on Safari.',
		request_type: 'bug_report',
		reference_url: 'https://app.example.com/export',
		status: 'submitted',
		decline_reason: null,
		status_updated_by: null,
		status_updated_by_name: null,
		status_updated_at: null,
		withdrawn_at: null,
		comment_count: 2,
		can_edit: false,
		can_withdraw: false,
		created_at: '2026-12-22T01:00:00Z',
		updated_at: '2026-12-22T02:00:00Z',
		...overrides
	};
}

/** Creates a DOMRect-like object for jsdom layout mocks. */
function makeRect(left: number, top: number, width: number, height: number): DOMRect {
	return {
		left,
		top,
		right: left + width,
		bottom: top + height,
		width,
		height,
		x: left,
		y: top,
		toJSON: () => ({})
	} as DOMRect;
}

/**
 * Constructs a jsdom-safe PointerEvent (falling back to MouseEvent with pointer
 * properties when jsdom omits global PointerEvent).
 */
function makePointerEvent(
	type: string,
	init: {
		clientX?: number;
		clientY?: number;
		button?: number;
		pointerId?: number;
		pointerType?: string;
	} = {}
): Event {
	const baseInit: MouseEventInit = {
		bubbles: true,
		cancelable: true,
		clientX: init.clientX ?? 0,
		clientY: init.clientY ?? 0,
		button: init.button ?? 0
	};
	const Ctor = typeof PointerEvent === 'function' ? PointerEvent : MouseEvent;
	const ev = new Ctor(type, baseInit);
	if (!('pointerId' in ev) || (ev as PointerEvent).pointerId !== (init.pointerId ?? 1)) {
		Object.defineProperty(ev, 'pointerId', {
			configurable: true,
			value: init.pointerId ?? 1
		});
	}
	if (!('pointerType' in ev) || (ev as PointerEvent).pointerType !== (init.pointerType ?? 'mouse')) {
		Object.defineProperty(ev, 'pointerType', {
			configurable: true,
			value: init.pointerType ?? 'mouse'
		});
	}
	return ev;
}

/**
 * Assigns deterministic horizontal bounding boxes to all 6 desktop Kanban columns
 * (`0..304`, `320..624`, ..., `1600..1904`) so hit-testing and landing-rect
 * measurements execute deterministically in jsdom.
 */
function mockDesktopColumnRects(desktopView: HTMLElement): Record<RequestStatus, DOMRect> {
	const rects = {} as Record<RequestStatus, DOMRect>;
	REQUEST_STATUSES.forEach((status, idx) => {
		const left = idx * 320;
		const colRect = makeRect(left, 40, 304, 600);
		rects[status] = colRect;
		const colEl = desktopView.querySelector(
			`[data-slot="kanban-column"][data-status="${status}"]`
		) as HTMLElement | null;
		if (colEl) {
			vi.spyOn(colEl, 'getBoundingClientRect').mockReturnValue(colRect);
			const stackEl = colEl.querySelector('[data-slot="kanban-column-cards"]') as HTMLElement | null;
			if (stackEl) {
				vi.spyOn(stackEl, 'getBoundingClientRect').mockReturnValue(
					makeRect(left + 10, 96, 284, 520)
				);
			}
		}
	});
	return rects;
}

describe('KanbanBoard', () => {
	beforeEach(() => {
		requestsStore.resetForTests();
		document.body.classList.remove('reqora-card-dragging');
		vi.restoreAllMocks();
	});

	it('renders all 6 desktop columns sorted by updated_at DESC, mobile status-pill tabs, and zero priority UI', () => {
		const reqOlder = makeRequest({
			id: 'req-older',
			title: 'Older submitted card',
			status: 'submitted',
			updated_at: '2026-12-22T01:00:00Z'
		});
		const reqNewer = makeRequest({
			id: 'req-newer',
			title: 'Newer submitted card',
			status: 'submitted',
			updated_at: '2026-12-22T03:00:00Z'
		});
		const reqDeclined = makeRequest({
			id: 'req-declined',
			title: 'Declined card',
			request_type: 'feature_request',
			status: 'declined',
			decline_reason: 'Covered by existing workflow.',
			updated_at: '2026-12-22T02:00:00Z'
		});

		vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [reqNewer, reqDeclined, reqOlder];
			requestsStore.loaded = true;
			return requestsStore.requests;
		});

		const { container } = render(KanbanBoard, {
			project: makeProject(),
			canManageStatus: true,
			onCreateRequest: vi.fn(),
			onSelectRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		// Desktop view renders all 6 columns in canonical order.
		const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
		const desktopColumns = Array.from(
			desktopView.querySelectorAll('[data-slot="kanban-column"]')
		).map((el) => el.getAttribute('data-status'));
		expect(desktopColumns).toEqual([
			'submitted',
			'under_review',
			'in_progress',
			'ready_for_testing',
			'completed',
			'declined'
		]);

		// Submitted column preserves newest updated_at first ordering and accurate count.
		const submittedCol = desktopView.querySelector(
			'[data-slot="kanban-column"][data-status="submitted"]'
		) as HTMLElement;
		expect(submittedCol.querySelector('[data-slot="column-count"]')?.textContent?.trim()).toBe('2');
		const submittedIds = Array.from(submittedCol.querySelectorAll('[data-slot="kanban-card"]')).map(
			(el) => el.getAttribute('data-request-id')
		);
		expect(submittedIds).toEqual(['req-newer', 'req-older']);

		// Mobile tablist exposes all 6 status-pill tabs.
		const mobileTablist = screen.getByRole('tablist', { name: /workflow statuses/i });
		expect(within(mobileTablist).getAllByRole('tab')).toHaveLength(6);

		// Hard domain invariant: zero priority / urgency / severity UI.
		expect(container.textContent?.toLowerCase()).not.toContain('priority');
		expect(container.textContent?.toLowerCase()).not.toContain('urgency');
	});

	it('lifts a tilted floating overlay on whole-card drag, shows top landing placeholder, settles smoothly, and delegates optimistic status moves', async () => {
		vi.useFakeTimers();
		try {
			const card = makeRequest({ id: 'req-drag', title: 'Export CSV bug', status: 'submitted' });
			vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
				requestsStore.activeProjectId = 'proj-1';
				requestsStore.requests = [card];
				requestsStore.loaded = true;
				return requestsStore.requests;
			});

			const rafQueue: FrameRequestCallback[] = [];
			vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
				rafQueue.push(cb);
				return rafQueue.length;
			});
			vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {});

			const onStatusChange = vi.fn();
			const onSelect = vi.fn();
			const { container } = render(KanbanBoard, {
				project: makeProject({ my_role: 'developer' }),
				canManageStatus: true,
				onCreateRequest: vi.fn(),
				onSelectRequest: onSelect,
				onRequestStatusChange: onStatusChange
			});

			const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
			const colRects = mockDesktopColumnRects(desktopView);

			const cardEl = desktopView.querySelector('[data-request-id="req-drag"]') as HTMLElement;
			vi.spyOn(cardEl, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 128));
			expect(cardEl.getAttribute('data-draggable')).toBe('true');
			expect(cardEl.querySelector('[data-slot="drag-handle"]')).not.toBeNull();
			expect(cardEl.querySelector('[data-slot="card-status-menu-trigger"]')).not.toBeNull();

			// Press anywhere on card and move > 6px into the Completed column.
			await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 80, clientY: 130 }));
			await fireEvent(
				window,
				makePointerEvent('pointermove', {
					clientX: colRects.completed.left + 80,
					clientY: 160
				})
			);

			// Double-rAF transitions the floating card into its lifted & tilted Trello state.
			rafQueue.shift()?.(16);
			rafQueue.shift()?.(32);
			await Promise.resolve();

			const overlay = container.querySelector('[data-slot="kanban-drag-overlay"]') as HTMLElement;
			expect(overlay).not.toBeNull();
			expect(overlay.getAttribute('data-phase')).toBe('dragging');
			expect(document.body.classList.contains('reqora-card-dragging')).toBe(true);

			const liftSurface = overlay.querySelector('[data-slot="kanban-drag-overlay-lift"]') as HTMLElement;
			expect(liftSurface.getAttribute('data-lifted')).toBe('true');

			// Origin column displays recessed placeholder matching card height.
			const originPlaceholder = desktopView.querySelector(
				'[data-slot="kanban-origin-placeholder"]'
			) as HTMLElement;
			expect(originPlaceholder).not.toBeNull();
			expect(originPlaceholder.style.height).toBe('128px');

			// Completed column highlights and shows a top landing placeholder.
			const completedCol = desktopView.querySelector(
				'[data-slot="kanban-column"][data-status="completed"]'
			) as HTMLElement;
			expect(completedCol.getAttribute('data-drop-target')).toBe('true');
			const dropPlaceholder = completedCol.querySelector(
				'[data-slot="kanban-drop-placeholder"]'
			) as HTMLElement;
			expect(dropPlaceholder).not.toBeNull();
			vi.spyOn(dropPlaceholder, 'getBoundingClientRect').mockReturnValue(
				makeRect(colRects.completed.left + 10, 96, 284, 128)
			);

			// Release pointer -> delegates optimistic move and begins smooth settle animation.
			await fireEvent(
				window,
				makePointerEvent('pointerup', {
					clientX: colRects.completed.left + 80,
					clientY: 160
				})
			);
			expect(onStatusChange).toHaveBeenCalledWith(card, 'completed', { optimistic: true });
			expect(document.body.classList.contains('reqora-card-dragging')).toBe(false);

			const settlingOverlay = container.querySelector('[data-slot="kanban-drag-overlay"]') as HTMLElement;
			expect(settlingOverlay?.getAttribute('data-phase')).toBe('settling');
			expect(
				settlingOverlay
					?.querySelector('[data-slot="kanban-drag-overlay-lift"]')
					?.getAttribute('data-lifted')
			).toBe('false');

			// Settle timer unmounts the overlay cleanly.
			vi.advanceTimersByTime(260);
			await Promise.resolve();
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();
		} finally {
			vi.useRealTimers();
		}
	});

	it('delegates Declined drops with optimistic=false so DeclineRequestDialog confirms before moving', async () => {
		vi.useFakeTimers();
		try {
			const card = makeRequest({ id: 'req-dec', title: 'Declinable request', status: 'submitted' });
			vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
				requestsStore.activeProjectId = 'proj-1';
				requestsStore.requests = [card];
				requestsStore.loaded = true;
				return requestsStore.requests;
			});
			vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
				cb(16);
				return 1;
			});

			const onStatusChange = vi.fn();
			const { container } = render(KanbanBoard, {
				project: makeProject({ my_role: 'developer' }),
				canManageStatus: true,
				onCreateRequest: vi.fn(),
				onSelectRequest: vi.fn(),
				onRequestStatusChange: onStatusChange
			});

			const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
			const colRects = mockDesktopColumnRects(desktopView);
			const cardEl = desktopView.querySelector('[data-request-id="req-dec"]') as HTMLElement;
			vi.spyOn(cardEl, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 120));

			await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 60, clientY: 130 }));
			await fireEvent(
				window,
				makePointerEvent('pointermove', { clientX: colRects.declined.left + 80, clientY: 150 })
			);
			const originPlaceholder = desktopView.querySelector(
				'[data-slot="kanban-origin-placeholder"]'
			) as HTMLElement;
			vi.spyOn(originPlaceholder, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 120));

			await fireEvent(
				window,
				makePointerEvent('pointerup', { clientX: colRects.declined.left + 80, clientY: 150 })
			);

			expect(onStatusChange).toHaveBeenCalledWith(card, 'declined', { optimistic: false });
			// Origin placeholder remains during return-to-origin settle animation.
			expect(desktopView.querySelector('[data-slot="kanban-origin-placeholder"]')).not.toBeNull();
			vi.advanceTimersByTime(260);
		} finally {
			vi.useRealTimers();
		}
	});

	it('preserves click-to-open below 6px threshold, ignores ••• menu presses, and cancels cleanly on Escape or same-column drop', async () => {
		vi.useFakeTimers();
		try {
			const card = makeRequest({ id: 'req-click', title: 'Clickable card', status: 'submitted' });
			vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
				requestsStore.activeProjectId = 'proj-1';
				requestsStore.requests = [card];
				requestsStore.loaded = true;
				return requestsStore.requests;
			});

			const onStatusChange = vi.fn();
			const onSelect = vi.fn();
			const { container } = render(KanbanBoard, {
				project: makeProject({ my_role: 'developer' }),
				canManageStatus: true,
				onCreateRequest: vi.fn(),
				onSelectRequest: onSelect,
				onRequestStatusChange: onStatusChange
			});

			const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
			mockDesktopColumnRects(desktopView);
			const cardEl = desktopView.querySelector('[data-request-id="req-click"]') as HTMLElement;
			vi.spyOn(cardEl, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 120));

			// Sub-threshold press (3px jitter) never mounts overlay and still opens Detail Sheet on click.
			await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 50, clientY: 120 }));
			await fireEvent(window, makePointerEvent('pointermove', { clientX: 52, clientY: 122 }));
			await fireEvent(window, makePointerEvent('pointerup', { clientX: 52, clientY: 122 }));
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();

			const openBtn = cardEl.querySelector('[data-slot="kanban-card-open"]') as HTMLButtonElement;
			await fireEvent.click(openBtn);
			expect(onSelect).toHaveBeenCalledTimes(1);
			expect(onSelect).toHaveBeenCalledWith(card);

			// Pressing and dragging from the ••• Change Status trigger never initiates a drag.
			const menuTrigger = cardEl.querySelector(
				'[data-slot="card-status-menu-trigger"]'
			) as HTMLElement;
			await fireEvent(menuTrigger, makePointerEvent('pointerdown', { clientX: 260, clientY: 110 }));
			await fireEvent(window, makePointerEvent('pointermove', { clientX: 460, clientY: 110 }));
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();

			// Starting a real drag and pressing Escape cancels with zero status transitions.
			await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 80, clientY: 120 }));
			await fireEvent(window, makePointerEvent('pointermove', { clientX: 420, clientY: 120 }));
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).not.toBeNull();

			await fireEvent.keyDown(window, { key: 'Escape' });
			vi.advanceTimersByTime(260);
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();
			expect(onStatusChange).not.toHaveBeenCalled();
			expect(document.body.classList.contains('reqora-card-dragging')).toBe(false);
		} finally {
			vi.useRealTimers();
		}
	});

	it('disambiguates tablet touch long-press (200ms) from vertical touch scroll and honors prefers-reduced-motion', async () => {
		vi.useFakeTimers();
		try {
			const card = makeRequest({ id: 'req-touch', title: 'Tablet touch card', status: 'submitted' });
			vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
				requestsStore.activeProjectId = 'proj-1';
				requestsStore.requests = [card];
				requestsStore.loaded = true;
				return requestsStore.requests;
			});

			// Enable prefers-reduced-motion: reduce.
			vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({
				matches: query === '(prefers-reduced-motion: reduce)',
				media: query,
				onchange: null,
				addListener: vi.fn(),
				removeListener: vi.fn(),
				addEventListener: vi.fn(),
				removeEventListener: vi.fn(),
				dispatchEvent: vi.fn()
			}));

			const onStatusChange = vi.fn();
			const { container } = render(KanbanBoard, {
				project: makeProject({ my_role: 'developer' }),
				canManageStatus: true,
				onCreateRequest: vi.fn(),
				onSelectRequest: vi.fn(),
				onRequestStatusChange: onStatusChange
			});

			const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
			const colRects = mockDesktopColumnRects(desktopView);
			const cardEl = desktopView.querySelector('[data-request-id="req-touch"]') as HTMLElement;
			vi.spyOn(cardEl, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 120));

			// Touch scroll > 6px before 200ms cancels drag to preserve scrolling.
			await fireEvent(
				cardEl,
				makePointerEvent('pointerdown', { clientX: 80, clientY: 120, pointerType: 'touch' })
			);
			await fireEvent(
				window,
				makePointerEvent('pointermove', { clientX: 80, clientY: 150, pointerType: 'touch' })
			);
			vi.advanceTimersByTime(220);
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();

			// Holding touch still for 200ms activates drag under reduced motion (no tilt/lift, instant settle).
			await fireEvent(
				cardEl,
				makePointerEvent('pointerdown', { clientX: 80, clientY: 120, pointerType: 'touch' })
			);
			vi.advanceTimersByTime(205);
			await Promise.resolve();

			const overlay = container.querySelector('[data-slot="kanban-drag-overlay"]') as HTMLElement;
			expect(overlay).not.toBeNull();
			expect(overlay.getAttribute('data-reduced-motion')).toBe('true');
			expect(
				overlay.querySelector('[data-slot="kanban-drag-overlay-lift"]')?.getAttribute('data-lifted')
			).toBe('false');

			await fireEvent(
				window,
				makePointerEvent('pointerup', {
					clientX: colRects.in_progress.left + 60,
					clientY: 140,
					pointerType: 'touch'
				})
			);
			expect(onStatusChange).toHaveBeenCalledWith(card, 'in_progress', { optimistic: true });
			// Reduced motion snaps directly to idle without a settling flight overlay.
			expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();
		} finally {
			vi.useRealTimers();
		}
	});

	it('renders strictly read-only cards with zero drag handles, menus, or pointer drag activation for Clients and archived projects', async () => {
		const card = makeRequest({ id: 'req-ro', title: 'Read-only card', status: 'in_progress' });
		vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [card];
			requestsStore.loaded = true;
			return requestsStore.requests;
		});

		const { container } = render(KanbanBoard, {
			project: makeProject({ my_role: 'client', archived_at: '2026-12-22T00:00:00Z' }),
			canManageStatus: false,
			onCreateRequest: vi.fn(),
			onSelectRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		expect(container.querySelector('[data-slot="archived-readonly-banner"]')).not.toBeNull();

		const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
		const cardEl = desktopView.querySelector('[data-request-id="req-ro"]') as HTMLElement;
		expect(cardEl.getAttribute('data-draggable')).toBe('false');
		expect(cardEl.querySelector('[data-slot="drag-handle"]')).toBeNull();
		expect(cardEl.querySelector('[data-slot="card-status-menu-trigger"]')).toBeNull();

		await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 50, clientY: 120 }));
		await fireEvent(window, makePointerEvent('pointermove', { clientX: 250, clientY: 120 }));
		expect(container.querySelector('[data-slot="kanban-drag-overlay"]')).toBeNull();
	});

	it('filters columns by request type and switches mobile tabs cleanly', async () => {
		const bugCard = makeRequest({
			id: 'req-bug',
			title: 'Bug A',
			request_type: 'bug_report',
			status: 'submitted'
		});
		const featCard = makeRequest({
			id: 'req-feat',
			title: 'Feat B',
			request_type: 'feature_request',
			status: 'in_progress'
		});
		vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [bugCard, featCard];
			requestsStore.loaded = true;
			return requestsStore.requests;
		});

		const { container } = render(KanbanBoard, {
			project: makeProject(),
			canManageStatus: false,
			onCreateRequest: vi.fn(),
			onSelectRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		// Filter to Feature Request only.
		await fireEvent.click(screen.getByRole('button', { name: 'Feature Request' }));
		const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLElement;
		expect(desktopView.querySelector('[data-request-id="req-bug"]')).toBeNull();
		expect(desktopView.querySelector('[data-request-id="req-feat"]')).not.toBeNull();

		// Switch mobile tab to In Progress and verify Feat B renders in mobile tabpanel.
		const inProgressTab = screen.getByRole('tab', { name: /in progress/i });
		await fireEvent.click(inProgressTab);
		expect(inProgressTab.getAttribute('aria-selected')).toBe('true');
		const mobilePanel = screen.getByRole('tabpanel', { name: /in progress requests/i });
		expect(within(mobilePanel).getByText('Feat B')).toBeTruthy();
	});

	it('auto-scrolls the desktop Kanban board horizontally when dragging near the right or left edge', async () => {
		const card = makeRequest({ id: 'req-scroll', title: 'Scrollable card', status: 'submitted' });
		vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [card];
			requestsStore.loaded = true;
			return requestsStore.requests;
		});

		const scheduled: FrameRequestCallback[] = [];
		const rafSpy = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
			scheduled.push(cb);
			return scheduled.length;
		});
		const cancelSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {});

		const { container } = render(KanbanBoard, {
			project: makeProject({ my_role: 'developer' }),
			canManageStatus: true,
			onCreateRequest: vi.fn(),
			onSelectRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLDivElement;
		vi.spyOn(desktopView, 'getBoundingClientRect').mockReturnValue(makeRect(0, 0, 800, 600));
		Object.defineProperty(desktopView, 'scrollWidth', { configurable: true, value: 2000 });
		Object.defineProperty(desktopView, 'clientWidth', { configurable: true, value: 800 });
		desktopView.scrollLeft = 100;

		const cardEl = desktopView.querySelector('[data-request-id="req-scroll"]') as HTMLElement;
		vi.spyOn(cardEl, 'getBoundingClientRect').mockReturnValue(makeRect(10, 96, 284, 120));

		// Start pointer drag near the right edge (clientX=785 within DRAG_SCROLL_EDGE_PX of right=800).
		await fireEvent(cardEl, makePointerEvent('pointerdown', { clientX: 700, clientY: 130 }));
		await fireEvent(window, makePointerEvent('pointermove', { clientX: 785, clientY: 130 }));
		expect(rafSpy).toHaveBeenCalled();

		// Flush queued rAF callbacks (lift frame + auto-scroll frame).
		while (scheduled.length > 0) {
			const cb = scheduled.shift();
			cb?.(16);
			if (desktopView.scrollLeft > 100) break;
		}
		expect(desktopView.scrollLeft).toBeGreaterThan(100);

		const afterRightScroll = desktopView.scrollLeft;

		// Move dragged pointer near the left edge (clientX=15 within DRAG_SCROLL_EDGE_PX of left=0).
		await fireEvent(window, makePointerEvent('pointermove', { clientX: 15, clientY: 130 }));
		while (scheduled.length > 0) {
			const cb = scheduled.shift();
			cb?.(32);
			if (desktopView.scrollLeft < afterRightScroll) break;
		}
		expect(desktopView.scrollLeft).toBeLessThan(afterRightScroll);

		// Ending drag cancels the animation loop cleanly.
		await fireEvent(window, makePointerEvent('pointerup', { clientX: 400, clientY: 130 }));
		expect(cancelSpy).toHaveBeenCalled();
	});

	it('auto-scrolls smoothly when mouse cursor hovers near the right or left board edges and stops in the center or on leave', async () => {
		const req = makeRequest({ id: 'req-hover-scroll', status: 'submitted' });
		vi.spyOn(requestsStore, 'loadRequests').mockImplementation(async () => {
			requestsStore.activeProjectId = 'proj-1';
			requestsStore.requests = [req];
			requestsStore.loaded = true;
			return requestsStore.requests;
		});

		const scheduled: FrameRequestCallback[] = [];
		const rafSpy = vi.spyOn(window, 'requestAnimationFrame').mockImplementation((cb) => {
			scheduled.push(cb);
			return scheduled.length;
		});
		const cancelSpy = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {});

		const { container } = render(KanbanBoard, {
			project: makeProject({ my_role: 'client' }),
			canManageStatus: false,
			onCreateRequest: vi.fn(),
			onSelectRequest: vi.fn(),
			onRequestStatusChange: vi.fn()
		});

		const desktopView = container.querySelector('[data-slot="kanban-desktop-view"]') as HTMLDivElement;
		vi.spyOn(desktopView, 'getBoundingClientRect').mockReturnValue(makeRect(0, 0, 800, 600));
		Object.defineProperty(desktopView, 'scrollWidth', { configurable: true, value: 2000 });
		Object.defineProperty(desktopView, 'clientWidth', { configurable: true, value: 800 });
		desktopView.scrollLeft = 100;

		// Hovering near the right edge (clientX=785 within 80px of right=800) auto-scrolls right.
		await fireEvent(desktopView, new MouseEvent('mousemove', { bubbles: true, clientX: 785 }));
		expect(rafSpy).toHaveBeenCalled();
		scheduled.shift()?.(16);
		expect(desktopView.scrollLeft).toBeGreaterThan(100);

		const afterRight = desktopView.scrollLeft;

		// Moving cursor back into the center (clientX=400) stops auto-scrolling.
		await fireEvent(desktopView, new MouseEvent('mousemove', { bubbles: true, clientX: 400 }));
		expect(cancelSpy).toHaveBeenCalled();

		// Hovering near the left edge (clientX=10 within 80px of left=0) auto-scrolls left toward the start.
		await fireEvent(desktopView, new MouseEvent('mousemove', { bubbles: true, clientX: 10 }));
		scheduled.shift()?.(32);
		expect(desktopView.scrollLeft).toBeLessThan(afterRight);

		// Leaving the board cancels hover auto-scrolling cleanly.
		await fireEvent(desktopView, new MouseEvent('mouseleave', { bubbles: true }));
		expect(cancelSpy).toHaveBeenCalledTimes(2);
	});
});
