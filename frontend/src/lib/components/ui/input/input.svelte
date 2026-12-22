<script lang="ts">
	import type { HTMLInputAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/**
	 * Accessible Zinc-styled single-line Input primitive adhering to Reqora's
	 * 1px border-first design system and 2px focus-visible ring tokens.
	 */
	type Props = WithElementRef<HTMLInputAttributes>;

	let {
		ref = $bindable(null),
		value = $bindable(''),
		type = 'text',
		class: className,
		...restProps
	}: Props = $props();
</script>

<input
	bind:this={ref}
	bind:value
	{type}
	data-slot="input"
	class={cn(
		'flex h-9 w-full min-w-0 rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground transition-colors duration-100 placeholder:text-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive',
		className
	)}
	{...restProps}
/>
