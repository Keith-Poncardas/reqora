<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/** Muted helper description rendered inside CardHeader. */
	type Props = WithElementRef<HTMLAttributes<HTMLParagraphElement>> & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<p
	bind:this={ref}
	data-slot="card-description"
	class={cn('text-body-sm text-muted-foreground', className)}
	{...restProps}
>
	{@render children?.()}
</p>
