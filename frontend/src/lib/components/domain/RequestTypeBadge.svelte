<script lang="ts">
	import Bug from '@lucide/svelte/icons/bug';
	import CircleDot from '@lucide/svelte/icons/circle-dot';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import TrendingUp from '@lucide/svelte/icons/trending-up';
	import Wrench from '@lucide/svelte/icons/wrench';
	import { REQUEST_TYPE_LABELS, type RequestType } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Props accepted by the neutral bordered RequestTypeBadge chip. */
	interface Props {
		/** Canonical client request category enum value. */
		type: RequestType;
		/** Optional additional utility classes. */
		class?: string;
	}

	let { type, class: className }: Props = $props();

	const label = $derived(REQUEST_TYPE_LABELS[type]);
</script>

<span
	data-slot="request-type-badge"
	data-request-type={type}
	class={cn(
		'inline-flex w-fit shrink-0 items-center gap-1.5 rounded-sm border border-border bg-background px-2 py-0.5 text-caption text-muted-foreground whitespace-nowrap',
		className
	)}
>
	{#if type === 'bug_report'}
		<Bug class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{:else if type === 'feature_request'}
		<Sparkles class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{:else if type === 'quick_fix'}
		<Wrench class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{:else if type === 'improvement'}
		<TrendingUp class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{:else if type === 'general_concern'}
		<MessageSquare class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{:else}
		<CircleDot class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
	{/if}
	<span>{label}</span>
</span>
