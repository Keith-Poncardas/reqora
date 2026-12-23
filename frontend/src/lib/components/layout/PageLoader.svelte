<script lang="ts">
	import ReqoraLogo from '$lib/components/brand/ReqoraLogo.svelte';

	/**
	 * Minimal centered monochrome page loader matching the pre-hydration
	 * `#reqora-boot-loader` in `src/app.html` pixel-for-pixel so full-page
	 * refreshes transition seamlessly into SPA session hydration with zero jump.
	 */
	interface Props {
		/** Accessible screen-reader status label for the loading region. */
		label?: string;
		/** Optional calm visible status text rendered beneath the loader bar during wake-up. */
		message?: string | null;
		/** Optional `data-slot` attribute for test and styling hooks. */
		dataSlot?: string;
	}

	let {
		label = 'Loading Reqora',
		message = null,
		dataSlot = 'reqora-page-loader'
	}: Props = $props();
</script>

<div
	role="status"
	aria-live="polite"
	aria-busy="true"
	aria-label={label}
	data-slot={dataSlot}
	class="flex min-h-screen w-full flex-col items-center justify-center gap-4 bg-background px-4 text-center text-foreground"
>
	<div aria-hidden="true">
		<ReqoraLogo size={24} showWordmark={true} />
	</div>
	<div class="h-0.5 w-28 overflow-hidden rounded-full bg-border" aria-hidden="true">
		<div class="reqora-loader-bar"></div>
	</div>
	{#if message}
		<p data-slot="page-loader-message" class="text-body-sm text-muted-foreground">
			{message}
		</p>
	{/if}
</div>
