<script lang="ts">
	import { REQUEST_STATUS_LABELS, type RequestStatus } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Maps each of the 6 canonical Kanban workflow statuses to its CSS variable
	 * stem defined in src/app.css and docs/design/tokens.json.
	 */
	const STATUS_TOKEN_STYLES: Record<RequestStatus, { pill: string; dot: string }> = {
		submitted: {
			pill: 'bg-[var(--status-submitted-bg)] text-[var(--status-submitted-text)] border-[var(--status-submitted-border)]',
			dot: 'bg-[var(--status-submitted-dot)]'
		},
		under_review: {
			pill: 'bg-[var(--status-under-review-bg)] text-[var(--status-under-review-text)] border-[var(--status-under-review-border)]',
			dot: 'bg-[var(--status-under-review-dot)]'
		},
		in_progress: {
			pill: 'bg-[var(--status-in-progress-bg)] text-[var(--status-in-progress-text)] border-[var(--status-in-progress-border)]',
			dot: 'bg-[var(--status-in-progress-dot)]'
		},
		ready_for_testing: {
			pill: 'bg-[var(--status-ready-for-testing-bg)] text-[var(--status-ready-for-testing-text)] border-[var(--status-ready-for-testing-border)]',
			dot: 'bg-[var(--status-ready-for-testing-dot)]'
		},
		completed: {
			pill: 'bg-[var(--status-completed-bg)] text-[var(--status-completed-text)] border-[var(--status-completed-border)]',
			dot: 'bg-[var(--status-completed-dot)]'
		},
		declined: {
			pill: 'bg-[var(--status-declined-bg)] text-[var(--status-declined-text)] border-[var(--status-declined-border)]',
			dot: 'bg-[var(--status-declined-dot)]'
		}
	};

	/** Props accepted by the WCAG 2.1 AA workflow StatusBadge pill. */
	interface Props {
		/** Canonical Kanban workflow status enum value. */
		status: RequestStatus;
		/** Optional additional classes. */
		class?: string;
	}

	let { status, class: className }: Props = $props();

	const tokenStyle = $derived(STATUS_TOKEN_STYLES[status]);
	const label = $derived(REQUEST_STATUS_LABELS[status]);
</script>

<span
	data-slot="status-badge"
	data-status={status}
	class={cn(
		'inline-flex w-fit shrink-0 items-center gap-1.5 rounded-sm border px-2 py-0.5 text-caption whitespace-nowrap',
		tokenStyle.pill,
		className
	)}
>
	<span class={cn('h-2 w-2 shrink-0 rounded-full', tokenStyle.dot)} aria-hidden="true"></span>
	<span>{label}</span>
</span>
