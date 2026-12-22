<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn } from '$lib/utils';

	/** Header layout container for DialogTitle and DialogDescription. */
	let {
		class: className,
		children,
		...restProps
	}: HTMLAttributes<HTMLDivElement> & { children?: Snippet } = $props();
</script>

<div data-slot="dialog-header" class={cn('flex flex-col gap-1 pr-6 text-left', className)} {...restProps}>
	{@render children?.()}
</div>
