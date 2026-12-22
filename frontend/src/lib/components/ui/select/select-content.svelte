<script lang="ts">
	import { Select as SelectPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Floating shadcn-svelte Select menu surface rendered in a portal with
	 * scrollable viewport and Reqora popover elevation/border tokens.
	 */
	let {
		ref = $bindable(null),
		class: className,
		sideOffset = 6,
		align = 'start',
		children,
		...restProps
	}: SelectPrimitive.ContentProps = $props();
</script>

<SelectPrimitive.Portal>
	<SelectPrimitive.Content
		bind:ref
		data-slot="select-content"
		{sideOffset}
		{align}
		class={cn(
			'z-50 min-w-[var(--bits-select-anchor-width)] overflow-hidden rounded-xl border border-border bg-popover p-1.5 text-popover-foreground shadow-[var(--shadow-popover)] outline-none',
			className
		)}
		{...restProps}
	>
		<SelectPrimitive.Viewport class="max-h-72 overflow-y-auto">
			{@render children?.()}
		</SelectPrimitive.Viewport>
	</SelectPrimitive.Content>
</SelectPrimitive.Portal>
