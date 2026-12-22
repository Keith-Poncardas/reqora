<script lang="ts">
	import { DropdownMenu as DropdownMenuPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Floating menu surface for keyboard-accessible dropdown actions, themed
	 * with Reqora popover elevation and hairline border.
	 */
	let {
		ref = $bindable(null),
		class: className,
		sideOffset = 4,
		...restProps
	}: DropdownMenuPrimitive.ContentProps = $props();
</script>

<DropdownMenuPrimitive.Portal>
	<DropdownMenuPrimitive.Content
		bind:ref
		data-slot="dropdown-menu-content"
		{sideOffset}
		class={cn(
			'z-50 min-w-44 overflow-hidden rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-[var(--shadow-popover)] outline-none',
			className
		)}
		{...restProps}
	/>
</DropdownMenuPrimitive.Portal>
