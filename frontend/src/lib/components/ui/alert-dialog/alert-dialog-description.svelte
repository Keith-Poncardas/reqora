<script lang="ts">
	import type { Snippet } from 'svelte';
	import { AlertDialog as AlertDialogPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Accessible descriptive copy explaining the impact of an AlertDialog action. */
	type Props = AlertDialogPrimitive.DescriptionProps & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<AlertDialogPrimitive.Description
	bind:ref
	data-slot="alert-dialog-description"
	class={cn('text-body-sm text-muted-foreground', className)}
	{...restProps}
>
	{@render children?.()}
</AlertDialogPrimitive.Description>
