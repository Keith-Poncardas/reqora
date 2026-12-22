<script lang="ts">
	import { Avatar as AvatarPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/**
	 * Circular read-only avatar frame used exclusively to display Google profile
	 * avatars or initials fallback (no custom upload controls exist in Reqora).
	 */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: AvatarPrimitive.RootProps = $props();
</script>

<AvatarPrimitive.Root
	bind:ref
	data-slot="avatar"
	class={cn('relative flex h-8 w-8 shrink-0 overflow-hidden rounded-full border border-border', className)}
	{...restProps}
/>
