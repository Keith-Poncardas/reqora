<script lang="ts">
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import WifiOff from '@lucide/svelte/icons/wifi-off';
	import type { ConnectionStatus } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Props for the slim 32px Render cold-start / WebSocket availability banner.
	 * Hidden completely while connected so normal workspace density stays calm.
	 */
	interface Props {
		/** Current realtime transport connection state. */
		status: ConnectionStatus;
		/** Optional callback triggered when the user clicks Retry in offline state. */
		onRetry?: () => void;
		/** Optional additional classes. */
		class?: string;
	}

	let { status, onRetry, class: className }: Props = $props();
</script>

{#if status !== 'connected'}
	<div
		role="status"
		aria-live="polite"
		data-slot="connection-banner"
		data-connection-status={status}
		class={cn(
			'flex h-8 shrink-0 items-center justify-center gap-2 border-b px-4 text-caption',
			status === 'offline'
				? 'border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] text-[var(--status-declined-text)]'
				: 'border-[var(--status-under-review-border)] bg-[var(--status-under-review-bg)] text-[var(--status-under-review-text)]',
			className
		)}
	>
		{#if status === 'offline'}
			<WifiOff class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
			<span>Connection lost — live updates are paused.</span>
			{#if onRetry}
				<button
					type="button"
					onclick={onRetry}
					class="ml-1 cursor-pointer rounded-sm border border-current/25 px-2 py-0.5 text-caption font-medium transition-colors duration-100 hover:bg-current/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
				>
					Retry
				</button>
			{/if}
		{:else}
			<LoaderCircle class="h-3.5 w-3.5 shrink-0 animate-spin" strokeWidth={1.75} aria-hidden="true" />
			<span>Waking server / Reconnecting...</span>
		{/if}
	</div>
{/if}
