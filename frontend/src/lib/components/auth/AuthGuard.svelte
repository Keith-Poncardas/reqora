<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import PageLoader from '$lib/components/layout/PageLoader.svelte';
	import ServerWakeupScreen from '$lib/components/layout/ServerWakeupScreen.svelte';
	import { authStore } from '$lib/stores/auth.svelte';
	import {
		WAKEUP_INITIAL_MESSAGE,
		WAKEUP_SLOW_THRESHOLD_MS,
		serverWakeupStore
	} from '$lib/stores/server-wakeup.svelte';
	import { buildLoginRedirectPath } from '$lib/utils/redirect';

	/**
	 * Reusable SPA route guard for authenticated Reqora workspaces:
	 * - Hydrates `/api/auth/me` once on mount (zero-delay fast path when awake).
	 * - Displays the unified minimal monochrome Reqora page loader during
	 *   initial hydration so reloads match `#reqora-boot-loader` seamlessly,
	 *   escalating smoothly to calm waking copy if initial hydration exceeds 1.5s.
	 * - Automatically wakes a sleeping backend via `serverWakeupStore` on wakeable
	 *   failures (`0`/`502`/`503`/`504`/timeout) and re-hydrates once ready with
	 *   zero manual refresh or clicks, falling back to a clean `"Try Again"` card
	 *   only if the 90s budget expires or a non-wakeable error occurs.
	 * - Redirects unauthenticated visitors to `/login?next=<sanitizedPath>`.
	 */
	interface Props {
		/** Optional current path override for deterministic unit tests. */
		currentPath?: string;
		/** Optional navigation callback overriding SvelteKit goto in tests. */
		onNavigate?: (path: string) => void;
		/** Protected workspace content rendered only when authenticated. */
		children?: Snippet;
	}

	let { currentPath, onNavigate, children }: Props = $props();

	let slowHydration = $state(false);
	let wakeupActive = $state(false);
	let wakeupAttemptedForError = $state(false);

	/** Resolves the current in-app path + query string for post-login return. */
	function resolveCurrentPath(): string {
		if (currentPath !== undefined) {
			return currentPath;
		}
		if (typeof window !== 'undefined') {
			return `${window.location.pathname}${window.location.search}`;
		}
		return '/';
	}

	/**
	 * Automatically wakes the backend via `serverWakeupStore` and re-hydrates
	 * the user session once `/api/healthz` confirms readiness. Keeps
	 * `wakeupAttemptedForError = true` across the re-hydration attempt so a
	 * persistent `/api/auth/me` 503 while `/api/healthz` is 200 never triggers
	 * an infinite retry loop into HTTP 429 rate limiting.
	 */
	async function runAutomaticWakeup(isManualRetry = false): Promise<void> {
		wakeupActive = true;
		try {
			const result = isManualRetry
				? await serverWakeupStore.retry()
				: await serverWakeupStore.ensureBackendReady({ startInWaking: true });
			if (result === 'ready') {
				await authStore.hydrateSession({ force: true });
			}
		} finally {
			wakeupActive = false;
		}
	}

	$effect(() => {
		untrack(() => {
			void authStore.hydrateSession();
		});
	});

	/** Surfaces calm reassurance copy if initial hydration hangs past 1.5s. */
	$effect(() => {
		if (authStore.status !== 'loading' || wakeupActive) {
			slowHydration = false;
			return;
		}
		const timer = setTimeout(() => {
			slowHydration = true;
		}, WAKEUP_SLOW_THRESHOLD_MS);
		return () => {
			clearTimeout(timer);
		};
	});

	/** Automatically initiates wake-up polling once on any wakeable hydration failure. */
	$effect(() => {
		const status = authStore.status;
		const wakeable = authStore.lastErrorWakeable;

		if (status === 'authenticated' || status === 'unauthenticated') {
			wakeupAttemptedForError = false;
			return;
		}

		if (status === 'error' && wakeable && !wakeupActive && !wakeupAttemptedForError) {
			wakeupAttemptedForError = true;
			untrack(() => {
				void runAutomaticWakeup(false);
			});
		}
	});

	$effect(() => {
		if (authStore.status === 'unauthenticated') {
			const target = buildLoginRedirectPath(resolveCurrentPath());
			if (onNavigate) {
				onNavigate(target);
			} else {
				void goto(target, { replaceState: true });
			}
		}
	});

	/** Restarts automatic wake-up (or direct hydration for non-wakeable errors). */
	function handleRetry(): void {
		if (authStore.lastErrorWakeable || serverWakeupStore.phase === 'error') {
			wakeupAttemptedForError = true;
			void runAutomaticWakeup(true);
			return;
		}
		wakeupAttemptedForError = false;
		void authStore.hydrateSession({ force: true });
	}
</script>

{#if authStore.status === 'authenticated' && authStore.user}
	{@render children?.()}
{:else if wakeupActive || (authStore.status === 'error' && authStore.lastErrorWakeable && !wakeupAttemptedForError && serverWakeupStore.phase !== 'error')}
	<ServerWakeupScreen
		phase="waking"
		statusMessage={serverWakeupStore.statusMessage}
		dataSlot="auth-wakeup-loader"
	/>
{:else if authStore.status === 'error'}
	<ServerWakeupScreen
		phase="error"
		errorMessage={authStore.lastErrorWakeable && serverWakeupStore.phase === 'error'
			? serverWakeupStore.errorMessage
			: authStore.errorMessage}
		onRetry={handleRetry}
		dataSlot="auth-retry-screen"
	/>
{:else}
	<PageLoader
		label="Loading Reqora workspace"
		message={slowHydration ? WAKEUP_INITIAL_MESSAGE : null}
		dataSlot="auth-loading-loader"
	/>
{/if}
