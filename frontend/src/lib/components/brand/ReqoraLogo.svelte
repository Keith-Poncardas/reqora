<script lang="ts">
	import { cn } from '$lib/utils';

	/**
	 * Props for the custom geometric Reqora monogram and optional wordmark.
	 * Uses the exact 24x24 pixel grid geometry specified in docs/design/design-system.md.
	 */
	interface Props {
		/** Rendered square pixel size for the geometric SVG mark (16, 20, or 24). */
		size?: 16 | 20 | 24;
		/** Whether to display the "Reqora" Inter 600 wordmark beside the mark. */
		showWordmark?: boolean;
		/** Additional utility classes for the outer flex container. */
		class?: string;
	}

	let { size = 24, showWordmark = true, class: className }: Props = $props();
</script>

<span
	data-slot="reqora-logo"
	class={cn('inline-flex shrink-0 items-center gap-2 text-foreground select-none', className)}
>
	<svg
		xmlns="http://www.w3.org/2000/svg"
		viewBox="0 0 24 24"
		width={size}
		height={size}
		fill="none"
		role={showWordmark ? undefined : 'img'}
		aria-hidden={showWordmark ? 'true' : undefined}
		aria-label={showWordmark ? undefined : 'Reqora'}
		class="shrink-0"
	>
		<rect x="2" y="2" width="20" height="20" rx="5" fill="currentColor" />
		<path
			d="M7.5 7.5H13.25C15.0449 7.5 16.5 8.95507 16.5 10.75C16.5 12.2756 15.449 13.5557 14.0312 13.9062L16.75 17H13.9L11.55 14.15H9.75V17H7.5V7.5ZM9.75 9.55V12.1H13.05C13.7956 12.1 14.4 11.4956 14.4 10.75C14.4 10.0044 13.7956 9.55 13.05 9.55H9.75Z"
			fill="var(--background, #FFFFFF)"
		/>
	</svg>
	{#if showWordmark}
		<span class="text-[15px] leading-none font-semibold tracking-[-0.025em] text-foreground">
			Reqora
		</span>
	{/if}
</span>
