<script lang="ts">
	import { Dialog as DialogPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Accessible dialog title rendered inside {@link SheetHeader}. */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: DialogPrimitive.TitleProps = $props();
</script>

<DialogPrimitive.Title
	bind:ref
	data-slot="sheet-title"
	class={cn('text-heading-lg text-foreground', className)}
	{...restProps}
/>
