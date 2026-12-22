/**
 * Shared presentation helpers and WCAG 2.1 AA status dot token classes for
 * Reqora's Kanban board, cards, and Request Detail Sheet.
 */
import type { RequestStatus } from '$lib/types/domain';

/** Maps each finalized Kanban status to its `--status-*-dot` CSS token class. */
export const STATUS_DOT_CLASSES: Record<RequestStatus, string> = {
	submitted: 'bg-[var(--status-submitted-dot)]',
	under_review: 'bg-[var(--status-under-review-dot)]',
	in_progress: 'bg-[var(--status-in-progress-dot)]',
	ready_for_testing: 'bg-[var(--status-ready-for-testing-dot)]',
	completed: 'bg-[var(--status-completed-dot)]',
	declined: 'bg-[var(--status-declined-dot)]'
};

/**
 * Returns up to two uppercase initials from a Google display name for avatar
 * fallback circles when an avatar URL is unavailable.
 *
 * @param name - User display name.
 * @returns One or two uppercase initials (or `?` if empty).
 */
export function getInitials(name: string): string {
	const parts = name.trim().split(/\s+/).filter(Boolean);
	if (parts.length === 0) return '?';
	if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
	return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
}

/**
 * Formats an ISO-8601 UTC timestamp into a concise, localized date-time string
 * for request cards and detail views.
 *
 * @param iso - ISO-8601 timestamp string.
 * @returns Formatted timestamp or empty string if invalid.
 */
export function formatRequestTimestamp(iso: string | null | undefined): string {
	if (!iso) return '';
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) {
		return '';
	}
	return date.toLocaleString(undefined, {
		month: 'short',
		day: 'numeric',
		hour: 'numeric',
		minute: '2-digit'
	});
}
