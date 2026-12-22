<script lang="ts">
	import type { Snippet } from 'svelte';
	import '../app.css';
	import { Toaster } from '$lib/components/ui/sonner';
	import { TooltipProvider } from '$lib/components/ui/tooltip';
	import { themeStore } from '$lib/stores/theme.svelte';

	/**
	 * Root SvelteKit SPA layout:
	 * - Loads self-hosted Inter / JetBrains Mono fonts and Zinc design tokens via app.css.
	 * - Initializes the reactive theme store (OS prefers-color-scheme + cross-tab sync).
	 * - Smoothly fades out the pre-hydration `#reqora-boot-loader` (or removes it immediately
	 *   under `prefers-reduced-motion: reduce`) once mounted.
	 * - Mounts global TooltipProvider and themed Sonner Toaster once.
	 */
	let { children }: { children?: Snippet } = $props();

	$effect(() => {
		const cleanupTheme = themeStore.initTheme();
		// Hand surface colors back to CSS custom properties in app.css once mounted.
		document.documentElement.style.backgroundColor = '';
		document.documentElement.style.color = '';

		const bootLoader = document.getElementById('reqora-boot-loader');
		let removeTimer: ReturnType<typeof setTimeout> | undefined;
		let rafId: number | undefined;

		if (bootLoader) {
			const prefersReducedMotion =
				typeof window.matchMedia === 'function' &&
				window.matchMedia('(prefers-reduced-motion: reduce)').matches;

			if (prefersReducedMotion) {
				bootLoader.remove();
			} else {
				const finishRemove = () => {
					if (removeTimer !== undefined) {
						clearTimeout(removeTimer);
						removeTimer = undefined;
					}
					bootLoader.remove();
				};
				bootLoader.addEventListener('transitionend', finishRemove, { once: true });
				rafId = requestAnimationFrame(() => {
					bootLoader.classList.add('reqora-boot-loader-exit');
				});
				removeTimer = setTimeout(finishRemove, 220);
			}
		}

		return () => {
			if (rafId !== undefined) {
				cancelAnimationFrame(rafId);
			}
			if (removeTimer !== undefined) {
				clearTimeout(removeTimer);
			}
			cleanupTheme();
		};
	});
</script>

<TooltipProvider delayDuration={250}>
	{@render children?.()}
	<Toaster position="bottom-right" richColors={false} />
</TooltipProvider>
