<script lang="ts">
	import { untrack } from 'svelte';
	import { themeStore } from '$lib/stores/theme.svelte';

	const TURNSTILE_SCRIPT_ID = 'reqora-cf-turnstile-script';
	const TURNSTILE_SCRIPT_SRC =
		'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';

	/** Minimal Cloudflare Turnstile global runtime interface. */
	interface TurnstileRuntime {
		render: (
			container: HTMLElement,
			options: {
				sitekey: string;
				theme?: 'light' | 'dark' | 'auto';
				callback?: (token: string) => void;
				'expired-callback'?: () => void;
				'error-callback'?: () => void;
			}
		) => string;
		reset: (widgetId?: string) => void;
		remove: (widgetId?: string) => void;
	}

	/** Props accepted by the lazy-loaded Cloudflare Turnstile widget wrapper. */
	interface Props {
		/** Public Cloudflare Turnstile site key returned by `GET /api/invites/{token}`. */
		siteKey: string;
		/** Incrementing key that forces a widget reset after a failed submission. */
		resetKey?: number;
		/** Callback invoked with the fresh single-use Turnstile response token. */
		onVerify: (token: string) => void;
		/** Callback invoked when a previously issued challenge token expires. */
		onExpire?: () => void;
		/** Callback invoked when the Turnstile script or challenge encounters an error. */
		onError?: () => void;
	}

	let { siteKey, resetKey = 0, onVerify, onExpire, onError }: Props = $props();

	let containerEl = $state<HTMLElement | null>(null);
	let scriptError = $state(false);
	let widgetId: string | null = null;

	/** Reads the global Turnstile API if already loaded. */
	function getTurnstile(): TurnstileRuntime | undefined {
		if (typeof window === 'undefined') return undefined;
		return (window as unknown as { turnstile?: TurnstileRuntime }).turnstile;
	}

	/**
	 * Lazily injects the Cloudflare Turnstile explicit-render script once on
	 * `/invite/[token]` without polluting other Reqora routes.
	 */
	function ensureTurnstileScript(): Promise<TurnstileRuntime> {
		const existingApi = getTurnstile();
		if (existingApi) {
			return Promise.resolve(existingApi);
		}
		return new Promise((resolve, reject) => {
			let script = document.getElementById(TURNSTILE_SCRIPT_ID) as HTMLScriptElement | null;
			const handleLoad = () => {
				const api = getTurnstile();
				if (api) {
					resolve(api);
				} else {
					reject(new Error('Cloudflare Turnstile failed to initialize.'));
				}
			};
			const handleError = () => {
				reject(new Error('Failed to load Cloudflare Turnstile script.'));
			};

			if (!script) {
				script = document.createElement('script');
				script.id = TURNSTILE_SCRIPT_ID;
				script.src = TURNSTILE_SCRIPT_SRC;
				script.async = true;
				script.defer = true;
				document.head.appendChild(script);
			}
			script.addEventListener('load', handleLoad, { once: true });
			script.addEventListener('error', handleError, { once: true });
		});
	}

	/** Mounts and re-renders the Turnstile widget when siteKey or active theme changes. */
	$effect(() => {
		const el = containerEl;
		const key = siteKey.trim();
		const activeTheme = themeStore.resolved;
		if (!el || !key) {
			return;
		}

		let cancelled = false;
		scriptError = false;

		void ensureTurnstileScript()
			.then((api) => {
				if (cancelled || !el) return;
				if (widgetId) {
					try {
						api.remove(widgetId);
					} catch {
						// Ignore cleanup errors if DOM node already detached.
					}
					widgetId = null;
				}
				widgetId = api.render(el, {
					sitekey: key,
					theme: activeTheme,
					callback: (token: string) => onVerify(token),
					'expired-callback': () => onExpire?.(),
					'error-callback': () => onError?.()
				});
			})
			.catch(() => {
				if (!cancelled) {
					scriptError = true;
					onError?.();
				}
			});

		return () => {
			cancelled = true;
			const api = getTurnstile();
			if (api && widgetId) {
				try {
					api.remove(widgetId);
				} catch {
					// Ignore teardown errors on unmount.
				}
				widgetId = null;
			}
		};
	});

	/** Resets the rendered Turnstile widget whenever resetKey increments. */
	$effect(() => {
		const currentReset = resetKey;
		if (currentReset > 0) {
			untrack(() => {
				const api = getTurnstile();
				if (api && widgetId) {
					try {
						api.reset(widgetId);
					} catch {
						// Ignore reset errors if widget has not mounted yet.
					}
				}
			});
		}
	});
</script>

<div class="flex flex-col items-center gap-2" data-slot="turnstile-widget">
	<div bind:this={containerEl} class="min-h-[65px] w-full flex items-center justify-center"></div>
	{#if scriptError}
		<p role="alert" class="text-center text-caption text-destructive">
			Unable to load Cloudflare verification challenge. Check your network or content blocker and
			reload.
		</p>
	{/if}
</div>
