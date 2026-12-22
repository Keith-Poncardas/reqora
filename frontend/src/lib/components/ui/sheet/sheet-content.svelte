<script lang="ts" module>
	import { tv, type VariantProps } from 'tailwind-variants';

	/**
	 * Slide-over Sheet panel geometry presets:
	 * - "left": 240px/280px mobile sidebar navigation drawer (< 1024px)
	 * - "right": 560px desktop / full-width mobile Request Detail drawer (Phase 3)
	 */
	export const sheetVariants = tv({
		base: 'fixed z-50 flex flex-col bg-card text-card-foreground shadow-[var(--shadow-dialog)] outline-none transition-transform duration-200',
		variants: {
			side: {
				left: 'inset-y-0 left-0 h-full w-[264px] max-w-[85vw] border-r border-border',
				right: 'inset-y-0 right-0 h-full w-full sm:max-w-[560px] border-l border-border'
			}
		},
		defaultVariants: {
			side: 'right'
		}
	});

	/** Supported edge attachment sides for {@link SheetContent}. */
	export type SheetSide = VariantProps<typeof sheetVariants>['side'];
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { Dialog as DialogPrimitive } from 'bits-ui';
	import X from '@lucide/svelte/icons/x';
	import { cn } from '$lib/utils';
	import SheetOverlay from './sheet-overlay.svelte';

	/** Props accepted by the slide-over SheetContent drawer. */
	type Props = DialogPrimitive.ContentProps & {
		side?: SheetSide;
		hideClose?: boolean;
		children?: Snippet;
	};

	let {
		ref = $bindable(null),
		class: className,
		side = 'right',
		hideClose = false,
		children,
		...restProps
	}: Props = $props();
</script>

<DialogPrimitive.Portal>
	<SheetOverlay />
	<DialogPrimitive.Content
		bind:ref
		data-slot="sheet-content"
		class={cn(sheetVariants({ side }), className)}
		{...restProps}
	>
		{@render children?.()}
		{#if !hideClose}
			<DialogPrimitive.Close
				aria-label="Close panel"
				class="absolute top-3 right-3 inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<X class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</DialogPrimitive.Close>
		{/if}
	</DialogPrimitive.Content>
</DialogPrimitive.Portal>
