<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/** Section heading rendered inside CardHeader. */
	type Props = WithElementRef<HTMLAttributes<HTMLHeadingElement>> & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<h2
	bind:this={ref}
	data-slot="card-title"
	class={cn('text-heading-sm text-foreground', className)}
	{...restProps}
>
	{@render children?.()}
</h2>
