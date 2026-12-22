<script lang="ts">
	import { Popover as PopoverPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Floating popover surface themed with Reqora's Zinc popover tokens,
	 * hairline structural border, and subtle elevation shadow.
	 */
	let {
		ref = $bindable(null),
		class: className,
		align = 'end',
		sideOffset = 6,
		...restProps
	}: PopoverPrimitive.ContentProps = $props();
</script>

<PopoverPrimitive.Portal>
	<PopoverPrimitive.Content
		bind:ref
		data-slot="popover-content"
		{align}
		{sideOffset}
		class={cn(
			'z-50 overflow-hidden rounded-lg border border-border bg-popover text-popover-foreground shadow-[var(--shadow-popover)] outline-none',
			className
		)}
		{...restProps}
	/>
</PopoverPrimitive.Portal>
