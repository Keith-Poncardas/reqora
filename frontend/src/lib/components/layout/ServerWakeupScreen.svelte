<script lang="ts">
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import WifiOff from '@lucide/svelte/icons/wifi-off';
	import PageLoader from '$lib/components/layout/PageLoader.svelte';
	import { Button } from '$lib/components/ui/button';
	import {
		WAKEUP_INITIAL_MESSAGE,
		WAKEUP_TIMEOUT_ERROR_MESSAGE
	} from '$lib/stores/server-wakeup.svelte';

	/**
	 * Shared monochrome full-screen automatic server wake-up and timeout-recovery
	 * surface used across Reqora entry routes (`/`, `/projects/*`, `/admin/*`,
	 * `/login`, and `/invite/[token]`).
	 *
	 * - During `'waking'`: reuses `PageLoader` with calm, jargon-free progressive
	 *   reassurance copy (`"Preparing your workspace…"` -> `"Still getting things ready, almost there…"`).
	 * - During `'error'`: renders a clean centered Zinc card with a `"Try Again"`
	 *   button after the bounded wait budget expires.
	 */
	interface Props {
		/** Active wake-up visual state (`'waking'` or bounded `'error'`). */
		phase: 'waking' | 'error';
		/** Calm progressive status message displayed while waking. */
		statusMessage?: string;
		/** Safe non-technical error message displayed when wake-up times out. */
		errorMessage?: string | null;
		/** Callback invoked when the user clicks `"Try Again"` in `'error'` phase. */
		onRetry?: () => void;
		/** Optional `data-slot` override for test hooks. */
		dataSlot?: string;
	}

	let {
		phase,
		statusMessage = WAKEUP_INITIAL_MESSAGE,
		errorMessage = WAKEUP_TIMEOUT_ERROR_MESSAGE,
		onRetry,
		dataSlot
	}: Props = $props();
</script>

{#if phase === 'error'}
	<div
		role="alert"
		aria-live="assertive"
		data-slot={dataSlot ?? 'server-wakeup-error'}
		class="flex min-h-screen flex-col items-center justify-center bg-background px-4 text-foreground"
	>
		<div
			class="w-full max-w-sm rounded-xl border border-border bg-card p-6 text-center shadow-[var(--shadow-popover)]"
		>
			<div
				class="mx-auto flex h-10 w-10 items-center justify-center rounded-full bg-muted text-muted-foreground"
			>
				<WifiOff class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h1 class="mt-4 text-heading-lg text-foreground">Connection unavailable</h1>
			<p class="mt-1.5 text-body-sm text-muted-foreground">
				{errorMessage ?? WAKEUP_TIMEOUT_ERROR_MESSAGE}
			</p>
			{#if onRetry}
				<div class="mt-5">
					<Button onclick={onRetry} class="w-full">
						<RefreshCw class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						<span>Try Again</span>
					</Button>
				</div>
			{/if}
		</div>
	</div>
{:else}
	<PageLoader
		label={statusMessage}
		message={statusMessage}
		dataSlot={dataSlot ?? 'server-wakeup-loader'}
	/>
{/if}
