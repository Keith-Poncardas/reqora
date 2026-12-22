<script lang="ts">
	import type { Snippet } from 'svelte';
	import { Dialog as DialogPrimitive } from 'bits-ui';
	import X from '@lucide/svelte/icons/x';
	import { cn } from '$lib/utils';

	/** Props accepted by the centered modal DialogContent surface. */
	type Props = DialogPrimitive.ContentProps & {
		hideClose?: boolean;
		children?: Snippet;
	};

	let {
		ref = $bindable(null),
		class: className,
		hideClose = false,
		children,
		...restProps
	}: Props = $props();
</script>

<DialogPrimitive.Portal>
	<DialogPrimitive.Overlay
		data-slot="dialog-overlay"
		class="fixed inset-0 z-50 bg-black/50 backdrop-blur-[1px] transition-opacity duration-150"
	/>
	<DialogPrimitive.Content
		bind:ref
		data-slot="dialog-content"
		class={cn(
			'fixed top-1/2 left-1/2 z-50 grid w-[calc(100%-2rem)] max-w-md -translate-x-1/2 -translate-y-1/2 gap-4 rounded-xl border border-border bg-card p-6 text-card-foreground shadow-[var(--shadow-dialog)] outline-none transition-all duration-200',
			className
		)}
		{...restProps}
	>
		{@render children?.()}
		{#if !hideClose}
			<DialogPrimitive.Close
				aria-label="Close dialog"
				class="absolute top-3.5 right-3.5 inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<X class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</DialogPrimitive.Close>
		{/if}
	</DialogPrimitive.Content>
</DialogPrimitive.Portal>
