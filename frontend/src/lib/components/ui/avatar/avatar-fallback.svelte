<script lang="ts">
	import { Avatar as AvatarPrimitive } from 'bits-ui';
	import { cn } from '$lib/utils';

	/** Initials fallback rendered when a Google avatar URL is absent or loading. */
	let {
		ref = $bindable(null),
		class: className,
		...restProps
	}: AvatarPrimitive.FallbackProps = $props();
</script>

<AvatarPrimitive.Fallback
	bind:ref
	data-slot="avatar-fallback"
	class={cn(
		'flex h-full w-full items-center justify-center rounded-full bg-muted text-caption font-medium text-muted-foreground',
		className
	)}
	{...restProps}
/>
