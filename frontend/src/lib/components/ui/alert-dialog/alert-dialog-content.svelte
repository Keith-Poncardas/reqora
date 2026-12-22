<script lang="ts">
	import type { Snippet } from 'svelte';
	import { AlertDialog as AlertDialogPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Centered modal content surface for AlertDialog confirmations. */
	type Props = AlertDialogPrimitive.ContentProps & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<AlertDialogPrimitive.Portal>
	<AlertDialogPrimitive.Overlay
		data-slot="alert-dialog-overlay"
		class="fixed inset-0 z-50 bg-black/50 backdrop-blur-[1px] transition-opacity duration-150"
	/>
	<AlertDialogPrimitive.Content
		bind:ref
		data-slot="alert-dialog-content"
		class={cn(
			'fixed top-1/2 left-1/2 z-50 grid w-[calc(100%-2rem)] max-w-md -translate-x-1/2 -translate-y-1/2 gap-4 rounded-xl border border-border bg-card p-6 text-card-foreground shadow-[var(--shadow-dialog)] outline-none transition-all duration-200',
			className
		)}
		{...restProps}
	>
		{@render children?.()}
	</AlertDialogPrimitive.Content>
</AlertDialogPrimitive.Portal>
