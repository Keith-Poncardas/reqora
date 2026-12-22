<script lang="ts">
	import { Avatar as AvatarPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Read-only Google profile avatar image rendered inside {@link Avatar}. */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: AvatarPrimitive.ImageProps = $props();
</script>

<AvatarPrimitive.Image
	bind:ref
	data-slot="avatar-image"
	referrerpolicy="no-referrer"
	class={cn('aspect-square h-full w-full object-cover', className)}
	{...restProps}
/>
