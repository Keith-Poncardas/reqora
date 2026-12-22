<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/**
	 * Non-interactive section label rendered inside {@link DropdownMenuContent}.
	 * Implemented as a standalone styled container (matching shadcn-svelte v2)
	 * so it can be placed freely inside or outside a DropdownMenuGroup without
	 * requiring Bits UI's MenuGroup context.
	 */
	type Props = WithElementRef<HTMLAttributes<HTMLDivElement>> & {
		inset?: boolean;
		children?: Snippet;
	};

	let {
		ref = $bindable(null),
		class: className,
		inset = false,
		children,
		...restProps
	}: Props = $props();
</script>

<div
	bind:this={ref}
	data-slot="dropdown-menu-label"
	class={cn(
		'px-2 py-1.5 text-caption font-medium text-muted-foreground',
		inset && 'pl-8',
		className
	)}
	{...restProps}
>
	{@render children?.()}
</div>
