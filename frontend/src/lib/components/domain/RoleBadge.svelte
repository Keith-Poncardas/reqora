<script lang="ts">
	import { USER_ROLE_LABELS, type UserRole } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Reusable calm RBAC role badge (`Owner`, `Developer`, `Client`) following
	 * docs/design/design-system.md Section 3.3 with WCAG AA contrast across both
	 * Light and Dark modes.
	 */
	interface Props {
		/** Resolved project or platform role to display. */
		role: UserRole;
		/** Optional additional Tailwind utility classes. */
		class?: string;
	}

	let { role, class: className }: Props = $props();

	const ROLE_CLASSES: Record<UserRole, string> = {
		owner: 'border-border bg-primary/10 text-foreground',
		developer:
			'border-[var(--status-progress-border)] bg-[var(--status-progress-bg)] text-[var(--status-progress-text)]',
		client: 'border-border bg-muted text-muted-foreground'
	};
</script>

<span
	data-slot="role-badge"
	data-role={role}
	class={cn(
		'inline-flex items-center rounded-sm border px-1.5 py-0.5 text-[11px] leading-none font-medium tracking-wide',
		ROLE_CLASSES[role],
		className
	)}
>
	{USER_ROLE_LABELS[role]}
</span>
