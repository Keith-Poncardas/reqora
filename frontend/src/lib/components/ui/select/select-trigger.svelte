<script lang="ts">
	import { Select as SelectPrimitive } from 'bits-ui';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import { cn } from '$lib/utils';

	/**
	 * shadcn-svelte Select trigger styled with Reqora's Zinc tokens, rounded
	 * outline border, muted placeholder contrast, and trailing chevron indicator.
	 */
	let {
		ref = $bindable(null),
		class: className,
		children,
		...restProps
	}: SelectPrimitive.TriggerProps = $props();
</script>

<SelectPrimitive.Trigger
	bind:ref
	data-slot="select-trigger"
	class={cn(
		'flex h-9 w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-input bg-background px-3 py-2 text-body-sm text-foreground transition-colors duration-100 hover:bg-accent/60 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
		className
	)}
	{...restProps}
>
	<span class="min-w-0 flex-1 truncate text-left">
		{@render children?.()}
	</span>
	<ChevronDown
		class="h-4 w-4 shrink-0 text-muted-foreground transition-transform duration-150"
		strokeWidth={1.75}
		aria-hidden="true"
	/>
</SelectPrimitive.Trigger>
