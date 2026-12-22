<script lang="ts">
	import { DropdownMenu as DropdownMenuPrimitive } from 'bits-ui';
	import Check from '@lucide/svelte/icons/check';
	import { cn } from '$lib/utils';
	import type { Snippet } from 'svelte';

	/** Radio-selectable menu item displaying a crisp checkmark when active. */
	type Props = Omit<DropdownMenuPrimitive.RadioItemProps, 'children'> & {
		children?: Snippet<[{ checked: boolean }]>;
	};

	let {
		ref = $bindable(null),
		class: className,
		children: childSnippet,
		...restProps
	}: Props = $props();
</script>

<DropdownMenuPrimitive.RadioItem
	bind:ref
	data-slot="dropdown-menu-radio-item"
	class={cn(
		'relative flex cursor-pointer select-none items-center gap-2 rounded-md py-1.5 pr-8 pl-2 text-sm outline-none transition-colors duration-100 data-[highlighted]:bg-accent data-[highlighted]:text-accent-foreground data-[disabled]:pointer-events-none data-[disabled]:opacity-50',
		className
	)}
	{...restProps}
>
	{#snippet children({ checked })}
		{@render childSnippet?.({ checked })}
		{#if checked}
			<span class="pointer-events-none absolute right-2 flex h-4 w-4 items-center justify-center">
				<Check class="h-3.5 w-3.5" strokeWidth={2} aria-hidden="true" />
			</span>
		{/if}
	{/snippet}
</DropdownMenuPrimitive.RadioItem>
