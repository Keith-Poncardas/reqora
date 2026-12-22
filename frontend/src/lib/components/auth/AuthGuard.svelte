<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import WifiOff from '@lucide/svelte/icons/wifi-off';
	import { goto } from '$app/navigation';
	import PageLoader from '$lib/components/layout/PageLoader.svelte';
	import { Button } from '$lib/components/ui/button';
	import { authStore } from '$lib/stores/auth.svelte';
	import { buildLoginRedirectPath } from '$lib/utils/redirect';

	/**
	 * Reusable SPA route guard for authenticated Reqora workspaces:
	 * - Hydrates `/api/auth/me` once on mount.
	 * - Displays the unified minimal monochrome Reqora page loader during
	 *   initial hydration so reloads match `#reqora-boot-loader` seamlessly.
	 * - Preserves a non-destructive retry state on transient 5xx/network errors
	 *   (such as Render free-tier cold starts) rather than falsely logging out.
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

	$effect(() => {
		untrack(() => {
			void authStore.hydrateSession();
		});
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

	/** Retries session hydration after a cold-start or transient network error. */
	function handleRetry(): void {
		void authStore.hydrateSession({ force: true });
	}
</script>

{#if authStore.status === 'authenticated' && authStore.user}
	{@render children?.()}
{:else if authStore.status === 'error'}
	<div
		role="status"
		aria-live="polite"
		data-slot="auth-retry-screen"
		class="flex min-h-screen flex-col items-center justify-center bg-background px-4 text-foreground"
	>
		<div class="w-full max-w-sm rounded-xl border border-border bg-card p-6 text-center">
			<div class="mx-auto flex h-10 w-10 items-center justify-center rounded-full bg-muted text-muted-foreground">
				<WifiOff class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h1 class="mt-4 text-heading-lg text-foreground">Waking server</h1>
			<p class="mt-1.5 text-body-sm text-muted-foreground">
				{authStore.errorMessage ?? 'Unable to connect to Reqora right now. Please try again.'}
			</p>
			<div class="mt-5">
				<Button onclick={handleRetry} class="w-full">
					<RefreshCw class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					<span>Retry connection</span>
				</Button>
			</div>
		</div>
	</div>
{:else}
	<PageLoader label="Loading Reqora workspace" dataSlot="auth-loading-loader" />
{/if}
