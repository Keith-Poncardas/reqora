<script lang="ts">
	import type { Snippet } from 'svelte';
	import { AlertDialog as AlertDialogPrimitive } from 'bits-ui';
	import { buttonVariants, type ButtonVariant } from '$lib/components/ui/button';
	import { cn } from '$lib/utils';

	/** Primary confirmation button inside an AlertDialog. */
	type Props = AlertDialogPrimitive.ActionProps & {
		variant?: ButtonVariant;
		children?: Snippet;
	};

	let {
		ref = $bindable(null),
		variant = 'default',
		class: className,
		children,
		...restProps
	}: Props = $props();
</script>

<AlertDialogPrimitive.Action
	bind:ref
	data-slot="alert-dialog-action"
	class={cn(buttonVariants({ variant }), className)}
	{...restProps}
>
	{@render children?.()}
</AlertDialogPrimitive.Action>
