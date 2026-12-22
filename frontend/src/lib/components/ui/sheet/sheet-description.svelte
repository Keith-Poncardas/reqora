<script lang="ts">
	import { Dialog as DialogPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Supporting description rendered inside {@link SheetHeader}. */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: DialogPrimitive.DescriptionProps = $props();
</script>

<DialogPrimitive.Description
	bind:ref
	data-slot="sheet-description"
	class={cn('text-body-sm text-muted-foreground', className)}
	{...restProps}
/>
