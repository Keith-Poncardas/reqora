/**
 * Reactive Svelte 5 store managing chronological per-request clarification
 * comments inside the Request Detail Sheet.
 *
 * Uses a monotonic sequence guard so rapidly switching between Kanban cards
 * never displays stale comments from a previous request, and immediately
 * synchronizes authoritative `comment_count` and `updated_at` values back to
 * {@link requestsStore}.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import { requestsStore } from '$lib/stores/requests.svelte';
import type {
	CommentBroadcastDTO,
	CreateRequestCommentResponse,
	DeleteRequestCommentResponse,
	RequestComment,
	RequestCommentListResponse
} from '$lib/types/domain';

/** Internal reactive container for the active request's comment thread. */
class CommentsStore {
	/** Chronological active comments (oldest first) for the inspected request. */
	comments = $state<RequestComment[]>([]);
	/** Project UUID currently bound to {@link comments}. */
	activeProjectId = $state<string | null>(null);
	/** Request UUID currently bound to {@link comments}. */
	activeRequestId = $state<string | null>(null);
	/** True while loading comments from the backend. */
	loading = $state<boolean>(false);
	/** True once the current request's thread has completed at least one load. */
	loaded = $state<boolean>(false);
	/** True while submitting a new comment. */
	submitting = $state<boolean>(false);
	/** Map of comment IDs currently undergoing author soft-deletion. */
	deletingIds = $state<Record<string, boolean>>({});
	/** Sanitized user-facing error message when loading fails. */
	error = $state<string | null>(null);

	/** Monotonic sequence counter dropping stale cross-request responses. */
	private requestSeq = 0;

	/**
	 * Fetches all active comments for `(projectId, requestId)` in chronological
	 * order (`GET /api/projects/{projectId}/requests/{requestId}/comments`).
	 *
	 * @param projectId - Target project UUID.
	 * @param requestId - Target request UUID.
	 * @param options - Optional custom fetch implementation for unit tests.
	 * @returns Ordered chronological list of {@link RequestComment} items.
	 */
	async loadComments(
		projectId: string,
		requestId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<RequestComment[]> {
		const seq = ++this.requestSeq;
		const switching =
			this.activeProjectId !== projectId || this.activeRequestId !== requestId;
		this.activeProjectId = projectId;
		this.activeRequestId = requestId;
		if (switching) {
			this.comments = [];
			this.loaded = false;
			this.deletingIds = {};
		}
		this.loading = true;
		this.error = null;

		const path = `/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}/comments`;
		try {
			const res = await apiFetch<RequestCommentListResponse>(path, {
				method: 'GET',
				fetchImpl: options?.fetchImpl
			});
			if (seq !== this.requestSeq) {
				return this.comments;
			}
			const list = res.comments ?? [];
			this.comments = list;
			this.loaded = true;
			return list;
		} catch (err) {
			if (seq === this.requestSeq) {
				this.error =
					err instanceof ApiError
						? err.message
						: 'Unable to load comments right now. Please try again.';
			}
			throw err;
		} finally {
			if (seq === this.requestSeq) {
				this.loading = false;
			}
		}
	}

	/**
	 * Posts a new clarification comment (`POST .../comments`), appends it to the
	 * active chronological thread, and synchronizes `comment_count` and
	 * `updated_at` back to {@link requestsStore}.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param body - Raw basic Markdown comment text (`1..4000` runes).
	 * @param options - Optional custom fetch implementation for unit tests.
	 * @returns Newly created {@link RequestComment}.
	 */
	async createComment(
		projectId: string,
		requestId: string,
		body: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<RequestComment> {
		this.submitting = true;
		try {
			const res = await apiFetch<CreateRequestCommentResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}/comments`,
				{
					method: 'POST',
					json: { body },
					csrfToken: authStore.csrfToken,
					fetchImpl: options?.fetchImpl
				}
			);
			if (this.activeProjectId === projectId && this.activeRequestId === requestId) {
				const exists = this.comments.some((c) => c.id === res.comment.id);
				this.comments = exists ? this.comments : [...this.comments, res.comment];
				this.loaded = true;
				this.error = null;
			}
			requestsStore.updateRequestCommentSummary(
				projectId,
				requestId,
				res.comment_count,
				res.request_updated_at
			);
			return res.comment;
		} finally {
			this.submitting = false;
		}
	}

	/**
	 * Soft-deletes an author-owned comment (`DELETE .../comments/{commentId}`),
	 * removes it from the active chronological thread, and synchronizes
	 * `comment_count` and `updated_at` back to {@link requestsStore}.
	 *
	 * @param projectId - Active project UUID.
	 * @param requestId - Target request UUID.
	 * @param commentId - Target comment UUID owned by the current user.
	 * @param options - Optional custom fetch implementation for unit tests.
	 * @returns Server delete response carrying updated `comment_count`.
	 */
	async deleteComment(
		projectId: string,
		requestId: string,
		commentId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<DeleteRequestCommentResponse> {
		this.deletingIds = { ...this.deletingIds, [commentId]: true };
		try {
			const res = await apiFetch<DeleteRequestCommentResponse>(
				`/api/projects/${encodeURIComponent(projectId)}/requests/${encodeURIComponent(requestId)}/comments/${encodeURIComponent(commentId)}`,
				{
					method: 'DELETE',
					csrfToken: authStore.csrfToken,
					fetchImpl: options?.fetchImpl
				}
			);
			if (this.activeProjectId === projectId && this.activeRequestId === requestId) {
				this.comments = this.comments.filter((c) => c.id !== res.deleted_comment_id);
			}
			requestsStore.updateRequestCommentSummary(
				projectId,
				requestId,
				res.comment_count,
				res.request_updated_at
			);
			return res;
		} finally {
			const next = { ...this.deletingIds };
			delete next[commentId];
			this.deletingIds = next;
		}
	}

	/**
	 * Applies a live `request.comment_created` WebSocket event: deduplicates by
	 * `comment.id` (so the author's own REST response + WS echo never duplicates),
	 * appends chronologically when the target request drawer is open, and always
	 * synchronizes the Kanban card's `comment_count` and `updated_at`.
	 *
	 * @param projectId - Project UUID owning the request.
	 * @param incoming - Viewer-neutral broadcast comment DTO.
	 * @param commentCount - Authoritative active comment count.
	 * @param requestUpdatedAt - Updated timestamp of the parent request.
	 * @param viewerId - Currently authenticated user UUID.
	 * @param projectArchived - Whether the project is archived/read-only.
	 */
	applyRealtimeCommentCreated(
		projectId: string,
		incoming: CommentBroadcastDTO,
		commentCount: number,
		requestUpdatedAt: string,
		viewerId: string | null,
		projectArchived: boolean
	): void {
		if (this.activeProjectId === projectId && this.activeRequestId === incoming.request_id) {
			const exists = this.comments.some((c) => c.id === incoming.id);
			if (!exists) {
				const mapped: RequestComment = {
					...incoming,
					can_delete: !projectArchived && Boolean(viewerId && incoming.author_id === viewerId)
				};
				this.comments = [...this.comments, mapped];
				this.loaded = true;
				this.error = null;
			}
		}
		requestsStore.updateRequestCommentSummary(
			projectId,
			incoming.request_id,
			commentCount,
			requestUpdatedAt
		);
	}

	/**
	 * Applies a live `request.comment_deleted` WebSocket event: removes the
	 * deleted comment from an open drawer thread if matching and always
	 * synchronizes the Kanban card's `comment_count` and `updated_at`.
	 *
	 * @param projectId - Project UUID owning the request.
	 * @param requestId - Parent request UUID.
	 * @param commentId - Soft-deleted comment UUID.
	 * @param commentCount - Authoritative remaining active comment count.
	 * @param requestUpdatedAt - Updated timestamp of the parent request.
	 */
	applyRealtimeCommentDeleted(
		projectId: string,
		requestId: string,
		commentId: string,
		commentCount: number,
		requestUpdatedAt: string
	): void {
		if (this.activeProjectId === projectId && this.activeRequestId === requestId) {
			this.comments = this.comments.filter((c) => c.id !== commentId);
		}
		requestsStore.updateRequestCommentSummary(
			projectId,
			requestId,
			commentCount,
			requestUpdatedAt
		);
	}

	/** Clears loaded thread state cleanly when the drawer closes or switches projects. */
	clear(): void {
		this.requestSeq++;
		this.comments = [];
		this.activeProjectId = null;
		this.activeRequestId = null;
		this.loading = false;
		this.loaded = false;
		this.submitting = false;
		this.deletingIds = {};
		this.error = null;
	}

	/** Resets all cached comment state between unit tests. */
	resetForTests(): void {
		this.clear();
	}
}

/** Singleton reactive store powering Request Detail Sheet comments. */
export const commentsStore = new CommentsStore();
