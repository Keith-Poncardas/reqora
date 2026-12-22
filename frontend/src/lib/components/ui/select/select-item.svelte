<script lang="ts">
	import { Select as SelectPrimitive } from 'bits-ui';
	import Check from '@lucide/svelte/icons/check';
	import { cn } from '$lib/utils';

	/**
	 * Individual shadcn-svelte Select option row with keyboard highlight state
	 * and trailing checkmark indicator when selected.
	 */
	let {
		ref = $bindable(null),
		class: className,
		label,
		children: itemChildren,
		...restProps
	}: SelectPrimitive.ItemProps = $props();
</script>

<SelectPrimitive.Item
	bind:ref
	data-slot="select-item"
	{label}
	class={cn(
		'relative flex w-full cursor-pointer select-none items-center rounded-lg py-1.5 pr-8 pl-2.5 text-body-sm text-popover-foreground outline-none transition-colors duration-100 data-[highlighted]:bg-accent data-[highlighted]:text-accent-foreground data-[disabled]:pointer-events-none data-[disabled]:opacity-50',
		className
	)}
	{...restProps}
>
	{#snippet children({ selected, highlighted })}
		<span class="min-w-0 flex-1 truncate">
			{#if itemChildren}
				{@render itemChildren({ selected, highlighted })}
			{:else}
				{label ?? restProps.value}
			{/if}
		</span>
		{#if selected}
			<span
				class="pointer-events-none absolute right-2.5 flex h-4 w-4 items-center justify-center text-foreground"
			>
				<Check class="h-3.5 w-3.5" strokeWidth={2} aria-hidden="true" />
			</span>
		{/if}
	{/snippet}
</SelectPrimitive.Item>
