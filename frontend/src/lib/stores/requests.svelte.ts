/**
 * Reactive Svelte 5 store managing project-scoped client requests across
 * Reqora's Board workspace, Create/Edit Request modal, and Withdraw confirmation.
 *
 * Hard Domain Invariant: Zero priority or urgency fields exist in store state
 * or mutation payloads.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	CreateRequestPayload,
	ProjectRequest,
	RequestBroadcastDTO,
	RequestListFilters,
	RequestListResponse,
	TransitionRequestStatusPayload,
	UpdateRequestPayload
} from '$lib/types/domain';

/** Duration in milliseconds that remotely updated/moved cards show a subtle border pulse. */
const REMOTE_UPDATE_PULSE_MS = 600;

/** Sorts requests automatically by `updated_at DESC, id DESC` matching backend order. */
function sortRequestsByUpdatedDesc(items: ProjectRequest[]): ProjectRequest[] {
	return [...items].sort((a, b) => {
		const diff = Date.parse(b.updated_at) - Date.parse(a.updated_at);
		if (diff !== 0 && !Number.isNaN(diff)) {
			return diff;
		}
		return b.id.localeCompare(a.id);
	});
}

/** Internal reactive container for active project requests. */
class RequestsStore {
	/** Non-withdrawn requests loaded for {@link activeProjectId}. */
	requests = $state<ProjectRequest[]>([]);
	/** Project UUID currently bound to {@link requests}. */
	activeProjectId = $state<string | null>(null);
	/** True while loading requests from the backend. */
	loading = $state<boolean>(false);
	/** True once the active project's request list has completed at least one load. */
	loaded = $state<boolean>(false);
	/** Sanitized user-facing error message if loading failed. */
	error = $state<string | null>(null);
	/** Latest UTC server watermark returned by `GET .../requests` for `?since=` catch-up. */
	lastSyncedAt = $state<string | null>(null);
	/** Map of request IDs currently undergoing an in-flight status transition. */
	movingIds = $state<Record<string, boolean>>({});
	/** Map of request IDs currently displaying a 600ms remote live-update border pulse. */
	recentlyUpdatedIds = $state<Record<string, boolean>>({});

	/** Monotonic sequence guard preventing stale cross-project fetch races. */
	private requestSeq = 0;
	/** Active pulse-clear timers keyed by request ID. */
	private pulseTimers = new Map<string, ReturnType<typeof setTimeout>>();

	/**
	 * Loads all non-withdrawn requests for `projectId` (`GET /api/projects/{projectId}/requests`),
	 * optionally filtered by workflow status and/or request type.
	 *
	 * @param projectId - Target project UUID.
	 * @param filters - Optional status and type query filters.
	 * @param options - Optional custom fetch implementation for unit tests.
	 * @returns Ordered array of {@link ProjectRequest} items.
	 */
	async loadRequests(
		projectId: string,
		filters?: RequestListFilters,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectRequest[]> {
		const seq = ++this.requestSeq;
		const switchingProject = this.activeProjectId !== projectId;
		this.activeProjectId = projectId;
		if (switchingProject) {
			this.requests = [];
			this.loaded = false;
			this.lastSyncedAt = null;
			this.movingIds = {};
		}
		this.loading = true;
		this.error = null;

		const params = new URLSearchParams();
		if (filters?.status) {
			params.set('status', filters.status);
		}
		if (filters?.type) {
			params.set('type', filters.type);
		}
		if (filters?.since) {
			params.set('since', filters.since);
		}
		const query = params.toString();
		const path = `/api/projects/${encodeURIComponent(projectId)}/requests${query ? `?${query}` : ''}`;

		try {
			const res = await apiFetch<RequestListResponse>(path, {
				method: 'GET',
				fetchImpl: options?.fetchImpl
			});
			if (seq !== this.requestSeq) {
				return this.requests;
			}
			const sorted = sortRequestsByUpdatedDesc(res.requests ?? []);
			this.requests = sorted;
			this.lastSyncedAt = res.server_time ?? this.lastSyncedAt;
			this.loaded = true;
			return sorted;
		} catch (err) {
			if (seq === this.requestSeq) {
				this.error =
					err instanceof ApiError
						? err.message
						: 'Unable to load project requests right now. Please try again.';
			}
			throw err;
		} finally {
			if (seq === this.requestSeq) {
				this.loading = false;
			}
		}
	}

	/**
	 * Submits a new client request (`POST /api/projects/{projectId}/requests`)
	 * and prepends the created record into {@link requests} when matching the
	 * currently active project.
	 *
	 * @param projectId - Active project UUID.
	 * @param payload - Strictly typed create payload (zero priority fields).
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Newly created {@link ProjectRequest}.
	 */
	async createRequest(
		projectId: string,
		payload: CreateRequestPayload,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectRequest> {
		const res = await apiFetch<{ request: ProjectRequest }>(
			`/api/projects/${encodeURIComponent(projectId)}/requests`,
			{
				method: 'POST',
				json: payload,
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		if (this.activeProjectId === projectId) {
			this.requests = sortRequestsByUpdatedDesc([
				res.request,
				...this.requests.filter((r) => r.id !== res.request.id)
			]);
		}
		return res.request;
	}

	/**
	 * Updates a submitter-owned `Submitted` request (`PATCH /api/projects/{projectId}/requests/{requestId}`)
	 * and synchronizes {@link requests} in place.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param payload - Partial editable fields.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated {@link ProjectRequest}.
	 */
	async updateRequest(
		projectId: string,
		requestId: string,
		payload: UpdateRequestPayload,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectRequest> {
		const res = await apiFetch<{ request: ProjectRequest }>(
			`/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}`,
			{
				method: 'PATCH',
				json: payload,
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		if (this.activeProjectId === projectId) {
			this.requests = sortRequestsByUpdatedDesc(
				this.requests.map((r) => (r.id === res.request.id ? res.request : r))
			);
		}
		return res.request;
	}

	/**
	 * Soft-withdraws a submitter-owned `Submitted` request
	 * (`POST /api/projects/{projectId}/requests/{requestId}/withdraw`) and
	 * immediately removes it from {@link requests}.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Withdrawn {@link ProjectRequest} returned by the server.
	 */
	async withdrawRequest(
		projectId: string,
		requestId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectRequest> {
		const res = await apiFetch<{ request: ProjectRequest }>(
			`/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}/withdraw`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		if (this.activeProjectId === projectId) {
			this.requests = this.requests.filter((r) => r.id !== requestId);
		}
		return res.request;
	}

	/**
	 * Transitions a project request across any of the 6 Kanban workflow statuses
	 * (`PATCH /api/projects/{projectId}/requests/{requestId}/status`), enforced
	 * server-side for Owner and assigned Developers only. Re-sorts {@link requests}
	 * automatically by `updated_at DESC, id DESC` on success.
	 *
	 * When `options.optimistic` is true (used by tactile Kanban card drops on
	 * non-`declined` columns), the card immediately moves to the top of the
	 * destination column and rolls back cleanly to its prior snapshot on API error.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param payload - Target status and mandatory `decline_reason` when `declined`.
	 * @param options - Optional custom fetch implementation and optimistic flag.
	 * @returns Updated {@link ProjectRequest}.
	 */
	async transitionRequestStatus(
		projectId: string,
		requestId: string,
		payload: TransitionRequestStatusPayload,
		options?: { fetchImpl?: typeof fetch; optimistic?: boolean }
	): Promise<ProjectRequest> {
		let previousSnapshot: ProjectRequest | null = null;
		const useOptimistic =
			Boolean(options?.optimistic) &&
			this.activeProjectId === projectId &&
			payload.status !== 'declined';

		if (useOptimistic) {
			const existing = this.requests.find((r) => r.id === requestId) ?? null;
			if (existing && existing.status !== payload.status) {
				previousSnapshot = { ...existing };
				const maxExistingMs = this.requests.reduce((max, item) => {
					const parsed = Date.parse(item.updated_at);
					return Number.isNaN(parsed) ? max : Math.max(max, parsed);
				}, 0);
				const optimisticUpdatedAt = new Date(Math.max(Date.now(), maxExistingMs + 1)).toISOString();
				const canModifySubmitted =
					payload.status === 'submitted' &&
					Boolean(authStore.user?.id && existing.submitted_by === authStore.user.id);

				const optimisticCard: ProjectRequest = {
					...existing,
					status: payload.status,
					decline_reason: null,
					status_updated_at: optimisticUpdatedAt,
					updated_at: optimisticUpdatedAt,
					can_edit: canModifySubmitted,
					can_withdraw: canModifySubmitted
				};
				this.requests = sortRequestsByUpdatedDesc(
					this.requests.map((r) => (r.id === requestId ? optimisticCard : r))
				);
			}
		}

		this.movingIds = { ...this.movingIds, [requestId]: true };
		try {
			const res = await apiFetch<{ request: ProjectRequest }>(
				`/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}/status`,
				{
					method: 'PATCH',
					json: payload,
					csrfToken: authStore.csrfToken,
					fetchImpl: options?.fetchImpl
				}
			);
			if (this.activeProjectId === projectId) {
				const exists = this.requests.some((r) => r.id === res.request.id);
				const next = exists
					? this.requests.map((r) => (r.id === res.request.id ? res.request : r))
					: [res.request, ...this.requests];
				this.requests = sortRequestsByUpdatedDesc(next);
			}
			return res.request;
		} catch (err) {
			if (previousSnapshot && this.activeProjectId === projectId) {
				const exists = this.requests.some((r) => r.id === previousSnapshot.id);
				const restored = exists
					? this.requests.map((r) => (r.id === previousSnapshot.id ? previousSnapshot : r))
					: [previousSnapshot, ...this.requests];
				this.requests = sortRequestsByUpdatedDesc(restored);
			}
			throw err;
		} finally {
			const rest = { ...this.movingIds };
			delete rest[requestId];
			this.movingIds = rest;
		}
	}

	/**
	 * Performs incremental reconnect catch-up (`GET .../requests?since=<ts>`),
	 * merging updated/created active requests, pruning withdrawn IDs, and
	 * advancing {@link lastSyncedAt}.
	 *
	 * @param projectId - Active project UUID.
	 * @param since - RFC3339/RFC3339Nano UTC watermark.
	 * @param options - Optional custom fetch implementation for unit tests.
	 * @returns Updated ordered list of {@link ProjectRequest} items.
	 */
	async syncRequestsSince(
		projectId: string,
		since: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectRequest[]> {
		const params = new URLSearchParams({ since });
		const path = `/api/projects/${encodeURIComponent(projectId)}/requests?${params.toString()}`;
		const res = await apiFetch<RequestListResponse>(path, {
			method: 'GET',
			fetchImpl: options?.fetchImpl
		});

		if (this.activeProjectId !== projectId) {
			return this.requests;
		}

		const withdrawnSet = new Set(res.withdrawn_ids ?? []);
		const byId = new Map<string, ProjectRequest>();
		for (const existing of this.requests) {
			if (!withdrawnSet.has(existing.id)) {
				byId.set(existing.id, existing);
			}
		}
		for (const incoming of res.requests ?? []) {
			if (!withdrawnSet.has(incoming.id)) {
				byId.set(incoming.id, incoming);
			}
		}

		const merged = sortRequestsByUpdatedDesc(Array.from(byId.values()));
		this.requests = merged;
		if (res.server_time) {
			this.lastSyncedAt = res.server_time;
		}
		return merged;
	}

	/**
	 * Synchronizes a request's active `comment_count` and `updated_at` timestamp
	 * immediately after a per-request comment is created or soft-deleted so
	 * Kanban card badges and column sorting stay in lockstep without reloading.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param commentCount - Authoritative active comment count returned by API.
	 * @param updatedAt - Optional RFC3339 updated timestamp for the parent request.
	 */
	updateRequestCommentSummary(
		projectId: string,
		requestId: string,
		commentCount: number,
		updatedAt?: string
	): void {
		if (this.activeProjectId !== projectId) {
			return;
		}
		const idx = this.requests.findIndex((r) => r.id === requestId);
		if (idx === -1) {
			return;
		}
		const next = this.requests.map((r) =>
			r.id === requestId
				? {
						...r,
						comment_count: Math.max(0, commentCount),
						updated_at: updatedAt && updatedAt.trim() !== '' ? updatedAt : r.updated_at
					}
				: r
		);
		this.requests = sortRequestsByUpdatedDesc(next);
	}

	/**
	 * Applies a viewer-neutral real-time `request.created`, `request.updated`, or
	 * `request.status_changed` WebSocket payload idempotently to {@link requests},
	 * computing viewer-scoped `can_edit`/`can_withdraw` locally without trusting
	 * another actor's permission flags.
	 *
	 * @param incoming - Viewer-neutral broadcast DTO from WebSocket.
	 * @param viewerId - Currently authenticated user UUID.
	 * @param projectArchived - Whether the active project is archived/read-only.
	 * @param options - Set `pulse: true` for remote updates to trigger a 600ms border highlight.
	 */
	applyRealtimeRequestUpsert(
		incoming: RequestBroadcastDTO,
		viewerId: string | null,
		projectArchived: boolean,
		options?: { pulse?: boolean }
	): void {
		if (this.activeProjectId !== incoming.project_id) {
			return;
		}
		const canModify =
			!projectArchived &&
			incoming.status === 'submitted' &&
			Boolean(viewerId && incoming.submitted_by === viewerId);

		const mapped: ProjectRequest = {
			...incoming,
			withdrawn_at: null,
			can_edit: canModify,
			can_withdraw: canModify
		};

		const exists = this.requests.some((r) => r.id === mapped.id);
		const next = exists
			? this.requests.map((r) => (r.id === mapped.id ? mapped : r))
			: [mapped, ...this.requests];
		this.requests = sortRequestsByUpdatedDesc(next);

		if (
			incoming.updated_at &&
			(!this.lastSyncedAt || Date.parse(incoming.updated_at) > Date.parse(this.lastSyncedAt))
		) {
			this.lastSyncedAt = incoming.updated_at;
		}

		if (options?.pulse) {
			this.triggerPulse(mapped.id);
		}
	}

	/**
	 * Removes a withdrawn request immediately upon receiving a live
	 * `request.withdrawn` WebSocket event.
	 *
	 * @param projectId - Project UUID owning the request.
	 * @param requestId - Withdrawn request UUID.
	 * @returns True if the request existed in the active board list and was removed.
	 */
	applyRealtimeRequestWithdrawn(projectId: string, requestId: string): boolean {
		if (this.activeProjectId !== projectId) {
			return false;
		}
		const hadItem = this.requests.some((r) => r.id === requestId);
		if (!hadItem) {
			return false;
		}
		this.requests = this.requests.filter((r) => r.id !== requestId);
		this.clearPulse(requestId);
		return true;
	}

	/** Marks requestId for a 600ms visual pulse on remote live updates. */
	private triggerPulse(requestId: string): void {
		const existing = this.pulseTimers.get(requestId);
		if (existing) {
			clearTimeout(existing);
		}
		this.recentlyUpdatedIds = { ...this.recentlyUpdatedIds, [requestId]: true };
		const timer = setTimeout(() => {
			this.clearPulse(requestId);
		}, REMOTE_UPDATE_PULSE_MS);
		this.pulseTimers.set(requestId, timer);
	}

	/** Clears any active highlight pulse for requestId. */
	private clearPulse(requestId: string): void {
		const existing = this.pulseTimers.get(requestId);
		if (existing) {
			clearTimeout(existing);
			this.pulseTimers.delete(requestId);
		}
		if (this.recentlyUpdatedIds[requestId]) {
			const rest = { ...this.recentlyUpdatedIds };
			delete rest[requestId];
			this.recentlyUpdatedIds = rest;
		}
	}

	/** Resets all cached request state cleanly (used on sign-out and between tests). */
	resetForTests(): void {
		this.requestSeq++;
		for (const timer of this.pulseTimers.values()) {
			clearTimeout(timer);
		}
		this.pulseTimers.clear();
		this.requests = [];
		this.activeProjectId = null;
		this.loading = false;
		this.loaded = false;
		this.error = null;
		this.lastSyncedAt = null;
		this.movingIds = {};
		this.recentlyUpdatedIds = {};
	}
}

/** Singleton reactive project requests store shared across workspace views. */
export const requestsStore = new RequestsStore();
