<script lang="ts">
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/**
	 * Structural loading placeholder mirroring cards, list rows, and text blocks
	 * without introducing layout shift.
	 */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: WithElementRef<HTMLAttributes<HTMLDivElement>> = $props();
</script>

<div
	bind:this={ref}
	data-slot="skeleton"
	aria-hidden="true"
	class={cn('animate-pulse rounded-md bg-muted', className)}
	{...restProps}
></div>
