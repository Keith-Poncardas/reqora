<script lang="ts">
	import { Toaster as Sonner, type ToasterProps } from 'svelte-sonner';
	import { themeStore } from '$lib/stores/theme.svelte';

	/**
	 * Global Reqora toast notification host styled with Zinc popover tokens and
	 * synchronized automatically to the resolved Light/Dark theme.
	 */
	let { ...restProps }: ToasterProps = $props();
</script>

<Sonner
	theme={themeStore.resolved}
	class="toaster group"
	toastOptions={{
		classes: {
			toast:
				'group toast border border-border bg-popover text-popover-foreground shadow-[var(--shadow-popover)] rounded-lg text-sm',
			description: 'text-muted-foreground text-xs',
			actionButton: 'bg-primary text-primary-foreground rounded-md text-xs font-medium',
			cancelButton: 'bg-secondary text-secondary-foreground rounded-md text-xs font-medium'
		}
	}}
	{...restProps}
/>
