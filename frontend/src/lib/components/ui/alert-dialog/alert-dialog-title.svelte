<script lang="ts">
	import type { Snippet } from 'svelte';
	import { AlertDialog as AlertDialogPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Accessible heading for AlertDialog confirmations. */
	type Props = AlertDialogPrimitive.TitleProps & {
		children?: Snippet;
	};

	let { ref = $bindable(null), class: className, children, ...restProps }: Props = $props();
</script>

<AlertDialogPrimitive.Title
	bind:ref
	data-slot="alert-dialog-title"
	class={cn('text-heading-lg text-foreground', className)}
	{...restProps}
>
	{@render children?.()}
</AlertDialogPrimitive.Title>
