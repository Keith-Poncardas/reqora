<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn } from '$lib/utils';

	/** Header stack for AlertDialogTitle and AlertDialogDescription. */
	type Props = HTMLAttributes<HTMLDivElement> & {
		children?: Snippet;
	};

	let { class: className, children, ...restProps }: Props = $props();
</script>

<div
	data-slot="alert-dialog-header"
	class={cn('flex flex-col gap-1.5 text-left', className)}
	{...restProps}
>
	{@render children?.()}
</div>
