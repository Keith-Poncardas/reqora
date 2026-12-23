/**
 * Reactive Svelte 5 store managing Reqora's shareable project invite links,
 * public invite previews, Turnstile-verified access request submission, and
 * Owner/Developer approval queues (per-project and cross-project).
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	AccessRequest,
	AccessRequestStatus,
	InvitePreview,
	PendingAccessRequestsResponse,
	ProjectInvite
} from '$lib/types/domain';

/** Internal reactive invites and pending approvals state container. */
class InvitesStore {
	/** Cross-project pending client access requests visible to Owner/Developer. */
	pendingRequests = $state<AccessRequest[]>([]);
	/** Live count rendered on the sidebar "Access Requests" badge. */
	pendingCount = $state<number>(0);
	/** True while cross-project pending requests are loading. */
	loadingPending = $state<boolean>(false);
	/** True once pending approvals have been hydrated at least once. */
	pendingLoaded = $state<boolean>(false);
	/** Safe non-technical error message if pending queue loading failed. */
	pendingError = $state<string | null>(null);

	private inflightPending: Promise<AccessRequest[]> | null = null;
	private pendingLoadSeq = 0;

	/**
	 * Loads the active invite link for a project (`GET /api/projects/{id}/invite`, Owner-only).
	 *
	 * @param projectId - Target project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Active {@link ProjectInvite} or null if none exists.
	 */
	async fetchProjectInvite(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectInvite | null> {
		const res = await apiFetch<{ invite: ProjectInvite | null }>(
			`/api/projects/${encodeURIComponent(projectId)}/invite`,
			{
				method: 'GET',
				fetchImpl: options?.fetchImpl
			}
		);
		return res.invite;
	}

	/**
	 * Generates the initial shareable invite link (`POST /api/projects/{id}/invite`, Owner-only).
	 *
	 * @param projectId - Active project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Newly created {@link ProjectInvite}.
	 */
	async createProjectInvite(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectInvite> {
		const res = await apiFetch<{ invite: ProjectInvite }>(
			`/api/projects/${encodeURIComponent(projectId)}/invite`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		return res.invite;
	}

	/**
	 * Atomically revokes the existing invite and generates a new 256-bit link
	 * (`POST /api/projects/{id}/invite/rotate`, Owner-only).
	 *
	 * @param projectId - Active project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Replacement {@link ProjectInvite}.
	 */
	async rotateProjectInvite(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectInvite> {
		const res = await apiFetch<{ invite: ProjectInvite }>(
			`/api/projects/${encodeURIComponent(projectId)}/invite/rotate`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		return res.invite;
	}

	/**
	 * Revokes the project's active invite link (`DELETE /api/projects/{id}/invite`, Owner-only).
	 *
	 * @param projectId - Active project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 */
	async revokeProjectInvite(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<void> {
		await apiFetch<void>(`/api/projects/${encodeURIComponent(projectId)}/invite`, {
			method: 'DELETE',
			csrfToken: authStore.csrfToken,
			fetchImpl: options?.fetchImpl
		});
	}

	/**
	 * Fetches minimal invite preview metadata (`GET /api/invites/{token}`).
	 * Works for both unauthenticated and authenticated visitors.
	 *
	 * @param token - Shareable 256-bit invite token.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Minimal {@link InvitePreview}.
	 */
	async fetchInvitePreview(
		token: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<InvitePreview> {
		return apiFetch<InvitePreview>(`/api/invites/${encodeURIComponent(token)}`, {
			method: 'GET',
			fetchImpl: options?.fetchImpl
		});
	}

	/**
	 * Submits a Cloudflare Turnstile-verified client access request
	 * (`POST /api/invites/{token}/request`).
	 *
	 * @param token - Active shareable invite token.
	 * @param turnstileToken - Fresh Cloudflare Turnstile widget response token.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Created pending {@link AccessRequest}.
	 */
	async submitAccessRequest(
		token: string,
		turnstileToken: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<AccessRequest> {
		const res = await apiFetch<{ access_request: AccessRequest }>(
			`/api/invites/${encodeURIComponent(token)}/request`,
			{
				method: 'POST',
				json: { turnstile_token: turnstileToken },
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		return res.access_request;
	}

	/**
	 * Fetches access requests scoped to a single project
	 * (`GET /api/projects/{id}/access-requests`, Owner & assigned Developers).
	 *
	 * @param projectId - Target project UUID.
	 * @param status - Optional status filter (defaults to `'pending'`).
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Matching {@link AccessRequest} rows.
	 */
	async fetchProjectAccessRequests(
		projectId: string,
		status: AccessRequestStatus | 'all' = 'pending',
		options?: { fetchImpl?: typeof fetch }
	): Promise<AccessRequest[]> {
		const res = await apiFetch<{ access_requests: AccessRequest[] }>(
			`/api/projects/${encodeURIComponent(projectId)}/access-requests?status=${encodeURIComponent(status)}`,
			{
				method: 'GET',
				fetchImpl: options?.fetchImpl
			}
		);
		return res.access_requests;
	}

	/**
	 * Loads all pending access requests across projects managed by the signed-in
	 * Owner or Developer (`GET /api/access-requests/pending`) and updates
	 * {@link pendingCount} for the sidebar badge.
	 *
	 * @param options - Optional force flag and custom fetch implementation for tests.
	 * @returns Pending {@link AccessRequest} list.
	 */
	async loadPendingApprovals(options?: {
		force?: boolean;
		fetchImpl?: typeof fetch;
	}): Promise<AccessRequest[]> {
		const force = options?.force ?? false;
		if (!force && this.inflightPending) {
			return this.inflightPending;
		}
		if (!force && this.pendingLoaded) {
			return this.pendingRequests;
		}

		const seq = ++this.pendingLoadSeq;
		this.loadingPending = true;
		this.pendingError = null;

		const run = (async (): Promise<AccessRequest[]> => {
			try {
				const res = await apiFetch<PendingAccessRequestsResponse>('/api/access-requests/pending', {
					method: 'GET',
					fetchImpl: options?.fetchImpl
				});
				if (seq !== this.pendingLoadSeq) {
					return this.pendingRequests;
				}
				this.pendingRequests = res.access_requests;
				this.pendingCount = res.total_count;
				this.pendingLoaded = true;
				this.pendingError = null;
				return this.pendingRequests;
			} catch (err) {
				if (seq === this.pendingLoadSeq) {
					this.pendingError =
						err instanceof ApiError
							? err.message
							: 'Unable to load pending access requests right now.';
				}
				throw err;
			} finally {
				if (seq === this.pendingLoadSeq) {
					this.loadingPending = false;
					this.inflightPending = null;
				}
			}
		})();

		this.inflightPending = run;
		return run;
	}

	/**
	 * Approves a pending client access request, granting active client access
	 * and decrementing the local pending queue count.
	 *
	 * @param projectId - Target project UUID.
	 * @param requestId - Target access request UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated approved {@link AccessRequest}.
	 */
	async approveAccessRequest(
		projectId: string,
		requestId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<AccessRequest> {
		const res = await apiFetch<{ access_request: AccessRequest }>(
			`/api/projects/${encodeURIComponent(projectId)}/access-requests/${encodeURIComponent(requestId)}/approve`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.removeFromPendingCache(requestId);
		return res.access_request;
	}

	/**
	 * Declines a pending client access request without granting project access
	 * and removes it from the local pending queue cache.
	 *
	 * @param projectId - Target project UUID.
	 * @param requestId - Target access request UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated declined {@link AccessRequest}.
	 */
	async declineAccessRequest(
		projectId: string,
		requestId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<AccessRequest> {
		const res = await apiFetch<{ access_request: AccessRequest }>(
			`/api/projects/${encodeURIComponent(projectId)}/access-requests/${encodeURIComponent(requestId)}/decline`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.removeFromPendingCache(requestId);
		return res.access_request;
	}

	private removeFromPendingCache(requestId: string): void {
		const next = this.pendingRequests.filter((r) => r.id !== requestId);
		const removed = next.length !== this.pendingRequests.length;
		this.pendingRequests = next;
		if (removed) {
			this.pendingCount = Math.max(0, this.pendingCount - 1);
		} else if (this.pendingCount > 0) {
			this.pendingCount = Math.max(0, this.pendingCount - 1);
		}
	}

	/** Resets all cached invite/approval state on sign-out or between tests. */
	resetForTests(): void {
		this.pendingLoadSeq++;
		this.pendingRequests = [];
		this.pendingCount = 0;
		this.loadingPending = false;
		this.pendingLoaded = false;
		this.pendingError = null;
		this.inflightPending = null;
	}
}

/** Singleton reactive invites and access approvals store for the Reqora SPA. */
export const invitesStore = new InvitesStore();
