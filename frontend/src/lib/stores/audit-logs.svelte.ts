/**
 * Singleton reactive Svelte 5 store backing the Owner-only Audit Logs viewer
 * (`/admin/audit-logs`). Manages filtered keyset-paginated fetches over
 * `GET /api/admin/audit-logs` with monotonic sequence guarding, UUID
 * deduplication, and zero background polling.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import type { AuditLogEntry, AuditLogsFilter, AuditLogsResponse } from '$lib/types/domain';

/** Default page size requested per keyset cursor fetch. */
export const AUDIT_LOGS_PAGE_LIMIT = 25;

/** Optional fetch override used in Vitest unit tests. */
export interface AuditLogsRequestOptions {
	fetchImpl?: typeof fetch;
}

/**
 * Serializes active filter values and optional keyset cursor into a clean
 * URL query string for `GET /api/admin/audit-logs`.
 *
 * @param filter - Normalized filter options.
 * @param beforeCursor - Optional UUIDv7 cursor to fetch older entries.
 * @returns Encoded query string without leading `?`.
 */
export function buildAuditLogsQueryString(
	filter: AuditLogsFilter,
	beforeCursor?: string | null
): string {
	const params = new URLSearchParams();
	const limit = filter.limit ?? AUDIT_LOGS_PAGE_LIMIT;
	params.set('limit', String(limit));

	const eventType = filter.event_type?.trim();
	if (eventType) params.set('event_type', eventType);

	const projectId = filter.project_id?.trim();
	if (projectId) params.set('project_id', projectId);

	const actorId = filter.actor_id?.trim();
	if (actorId) params.set('actor_id', actorId);

	const from = filter.from?.trim();
	if (from) params.set('from', from);

	const to = filter.to?.trim();
	if (to) params.set('to', to);

	const before = beforeCursor?.trim();
	if (before) params.set('before', before);

	return params.toString();
}

class AuditLogsStore {
	entries = $state<AuditLogEntry[]>([]);
	loading = $state<boolean>(false);
	loadingMore = $state<boolean>(false);
	loaded = $state<boolean>(false);
	error = $state<string | null>(null);
	hasMore = $state<boolean>(false);
	nextCursor = $state<string | null>(null);
	activeFilter = $state<AuditLogsFilter>({});

	private requestSeq = 0;

	/**
	 * Fetches the newest keyset page of audit logs matching `filter`,
	 * replacing the current list and dropping any stale in-flight responses.
	 *
	 * @param filter - Filter criteria (`event_type`, `project_id`, `actor_id`, `from`, `to`).
	 * @param opts - Optional fetch override for tests.
	 */
	async fetchAuditLogs(
		filter: AuditLogsFilter = {},
		opts: AuditLogsRequestOptions = {}
	): Promise<AuditLogEntry[]> {
		const normalized: AuditLogsFilter = {
			event_type: filter.event_type?.trim() || undefined,
			project_id: filter.project_id?.trim() || undefined,
			actor_id: filter.actor_id?.trim() || undefined,
			from: filter.from?.trim() || undefined,
			to: filter.to?.trim() || undefined,
			limit: filter.limit ?? AUDIT_LOGS_PAGE_LIMIT
		};

		const seq = ++this.requestSeq;
		this.activeFilter = normalized;
		this.loading = true;
		this.loadingMore = false;
		this.error = null;

		try {
			const qs = buildAuditLogsQueryString(normalized);
			const res = await apiFetch<AuditLogsResponse>(`/api/admin/audit-logs?${qs}`, {
				fetchImpl: opts.fetchImpl
			});
			if (seq !== this.requestSeq) {
				return this.entries;
			}
			this.entries = res.audit_logs ?? [];
			this.hasMore = Boolean(res.has_more);
			this.nextCursor = res.next_cursor ?? null;
			this.loaded = true;
			return this.entries;
		} catch (err) {
			if (seq !== this.requestSeq) {
				return this.entries;
			}
			this.error =
				err instanceof ApiError
					? err.message
					: 'Unable to load audit logs right now. Please try again.';
			throw err;
		} finally {
			if (seq === this.requestSeq) {
				this.loading = false;
			}
		}
	}

	/**
	 * Appends the next older keyset page using `nextCursor`, deduplicating by
	 * entry UUID so concurrent live events never create duplicate rows.
	 *
	 * @param opts - Optional fetch override for tests.
	 */
	async loadMore(opts: AuditLogsRequestOptions = {}): Promise<AuditLogEntry[]> {
		if (this.loading || this.loadingMore || !this.hasMore || !this.nextCursor) {
			return this.entries;
		}

		const seq = this.requestSeq;
		const cursor = this.nextCursor;
		this.loadingMore = true;
		this.error = null;

		try {
			const qs = buildAuditLogsQueryString(this.activeFilter, cursor);
			const res = await apiFetch<AuditLogsResponse>(`/api/admin/audit-logs?${qs}`, {
				fetchImpl: opts.fetchImpl
			});
			if (seq !== this.requestSeq) {
				return this.entries;
			}

			const existingIds = new Set(this.entries.map((entry) => entry.id));
			const incoming = (res.audit_logs ?? []).filter((entry) => !existingIds.has(entry.id));
			this.entries = [...this.entries, ...incoming];
			this.hasMore = Boolean(res.has_more);
			this.nextCursor = res.next_cursor ?? null;
			return this.entries;
		} catch (err) {
			if (seq !== this.requestSeq) {
				return this.entries;
			}
			this.error =
				err instanceof ApiError
					? err.message
					: 'Unable to load older audit logs right now. Please try again.';
			throw err;
		} finally {
			if (seq === this.requestSeq) {
				this.loadingMore = false;
			}
		}
	}

	/** Resets all state (invoked on sign-out and between Vitest runs). */
	resetForTests(): void {
		this.requestSeq++;
		this.entries = [];
		this.loading = false;
		this.loadingMore = false;
		this.loaded = false;
		this.error = null;
		this.hasMore = false;
		this.nextCursor = null;
		this.activeFilter = {};
	}
}

/** Singleton Owner Audit Logs store shared across admin UI routes. */
export const auditLogsStore = new AuditLogsStore();
