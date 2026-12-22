<script lang="ts">
	import { Dialog as DialogPrimitive } from 'bits-ui';

	/** Root accessible modal Dialog primitive backed by Bits UI. */
	let { open = $bindable(false), ...restProps }: DialogPrimitive.RootProps = $props();
</script>

<DialogPrimitive.Root bind:open {...restProps} />
