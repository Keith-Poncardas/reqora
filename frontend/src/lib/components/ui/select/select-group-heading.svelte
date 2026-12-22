<script lang="ts">
	import { Select as SelectPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Muted category section heading inside a grouped shadcn-svelte Select menu.
	 */
	let {
		ref = $bindable(null),
		class: className,
		children,
		...restProps
	}: SelectPrimitive.GroupHeadingProps = $props();
</script>

<SelectPrimitive.GroupHeading
	bind:ref
	data-slot="select-group-heading"
	class={cn('px-2.5 pt-2 pb-1 text-caption font-medium text-muted-foreground first:pt-1', className)}
	{...restProps}
>
	{@render children?.()}
</SelectPrimitive.GroupHeading>
