<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/** Flat, 1px-bordered Zinc Card container per Reqora design system. */
	type Props = WithElementRef<HTMLAttributes<HTMLDivElement>> & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<div
	bind:this={ref}
	data-slot="card"
	class={cn('rounded-lg border border-border bg-card text-card-foreground', className)}
	{...restProps}
>
	{@render children?.()}
</div>
