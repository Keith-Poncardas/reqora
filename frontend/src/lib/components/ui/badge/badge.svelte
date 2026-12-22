<script lang="ts" module>
	import { tv, type VariantProps } from 'tailwind-variants';

	/**
	 * Tailwind Variants style matrix for neutral and semantic Badge pills.
	 * Disables internal twMerge so custom Reqora typography scale classes
	 * (`text-caption`) are merged exclusively through `$lib/utils`'s `cn()`.
	 */
	export const badgeVariants = tv(
		{
			base: 'inline-flex w-fit shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-sm border px-2 py-0.5 text-caption transition-colors duration-150',
			variants: {
				variant: {
					default: 'border-transparent bg-primary text-primary-foreground',
					secondary: 'border-transparent bg-secondary text-secondary-foreground',
					outline: 'border-border bg-background text-muted-foreground',
					destructive: 'border-transparent bg-destructive text-destructive-foreground'
				}
			},
			defaultVariants: {
				variant: 'default'
			}
		},
		{ twMerge: false }
	);

	/** Supported visual style variants for {@link Badge}. */
	export type BadgeVariant = VariantProps<typeof badgeVariants>['variant'];
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HTMLAttributes } from 'svelte/elements';
	import { cn, type WithElementRef } from '$lib/utils';

	/** Props for the Reqora Badge primitive. */
	type Props = WithElementRef<HTMLAttributes<HTMLSpanElement>> & {
		variant?: BadgeVariant;
		children?: Snippet;
	};

	let {
		ref = $bindable(null),
		class: className,
		variant = 'default',
		children,
		...restProps
	}: Props = $props();
</script>

<span
	bind:this={ref}
	data-slot="badge"
	class={cn(badgeVariants({ variant }), className)}
	{...restProps}
>
	{@render children?.()}
</span>
