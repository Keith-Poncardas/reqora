<script lang="ts">
	import { AlertDialog as AlertDialogPrimitive } from 'bits-ui';

	/** Root accessible destructive confirmation AlertDialog backed by Bits UI. */
	let { open = $bindable(false), ...restProps }: AlertDialogPrimitive.RootProps = $props();
</script>

<AlertDialogPrimitive.Root bind:open {...restProps} />
