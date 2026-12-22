<script lang="ts">
	import { Tooltip as TooltipPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Floating tooltip content primitive using Reqora popover surfaces and
	 * crisp 1px borders.
	 */
	let {
		ref = $bindable(null),
		class: className,
		sideOffset = 6,
		...restProps
	}: TooltipPrimitive.ContentProps = $props();
</script>

<TooltipPrimitive.Portal>
	<TooltipPrimitive.Content
		bind:ref
		data-slot="tooltip-content"
		{sideOffset}
		class={cn(
			'z-50 overflow-hidden rounded-md border border-border bg-popover px-2.5 py-1 text-caption text-popover-foreground shadow-[var(--shadow-popover)]',
			className
		)}
		{...restProps}
	/>
</TooltipPrimitive.Portal>
