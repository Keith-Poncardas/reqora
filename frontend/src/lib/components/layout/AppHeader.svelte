<script lang="ts">
	import type { Snippet } from 'svelte';
	import Bell from '@lucide/svelte/icons/bell';
	import Menu from '@lucide/svelte/icons/menu';
	import Plus from '@lucide/svelte/icons/plus';
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import type { WorkspaceTab, WorkspaceTabId } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Props for the 56px sticky Reqora top header bar.
	 */
	interface Props {
		/** Primary page or active project title rendered in the single view <h1>. */
		title: string;
		/** Marks the current project as archived and read-only, disabling primary CTA. */
		archived?: boolean;
		/** Optional workspace view tabs (Board, Chat, Members, Settings). */
		tabs?: WorkspaceTab[];
		/** Active workspace tab identifier. */
		activeTab?: WorkspaceTabId;
		/** Callback invoked when switching workspace tabs. */
		onSelectTab?: (tabId: WorkspaceTabId) => void;
		/** Unread notification badge count (displayed with tabular-nums, capped at 9+). */
		unreadNotificationsCount?: number;
		/** Callback invoked when clicking the Notification Bell trigger. */
		onOpenNotifications?: () => void;
		/** Optional custom Notification Bell popover slot replacing the fallback button. */
		notificationsSlot?: Snippet;
		/** Optional primary CTA label (e.g. "New Request"); disabled when archived. */
		primaryActionLabel?: string;
		/** Callback invoked when clicking the primary CTA. */
		onPrimaryAction?: () => void;
		/** Callback invoked when clicking the mobile navigation Sheet trigger (< 1024px). */
		onOpenMobileNav?: () => void;
	}

	let {
		title,
		archived = false,
		tabs = [],
		activeTab,
		onSelectTab,
		unreadNotificationsCount = 0,
		onOpenNotifications,
		notificationsSlot,
		primaryActionLabel,
		onPrimaryAction,
		onOpenMobileNav
	}: Props = $props();

	const formattedUnreadCount = $derived(
		unreadNotificationsCount > 9 ? '9+' : String(unreadNotificationsCount)
	);
</script>

<header
	data-slot="app-header"
	data-tour="workspace-header"
	class="sticky top-0 z-30 flex h-14 shrink-0 items-center justify-between gap-3 border-b border-border bg-background/95 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/80"
>
	<!-- Left: Mobile trigger, page/project heading, archived pill, workspace tabs -->
	<div class="flex min-w-0 items-center gap-3">
		{#if onOpenMobileNav}
			<button
				type="button"
				data-tour="mobile-nav-trigger"
				onclick={onOpenMobileNav}
				aria-label="Open navigation menu"
				class="inline-flex h-10 w-10 shrink-0 cursor-pointer items-center justify-center rounded-md text-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring lg:hidden"
			>
				<Menu class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
			</button>
		{/if}

		<div class="flex min-w-0 items-center gap-2">
			<h1 class="truncate text-heading-lg text-foreground">{title}</h1>
			{#if archived}
				<Badge variant="secondary">Archived</Badge>
			{/if}
		</div>

		{#if tabs.length > 0}
			<nav
				aria-label="Workspace views"
				data-tour="workspace-tabs"
				class="ml-2 hidden items-center gap-1 md:flex"
			>
				{#each tabs as tab (tab.id)}
					<button
						type="button"
						data-tour={tab.id === 'chat' ? 'workspace-tab-chat' : undefined}
						onclick={() => onSelectTab?.(tab.id)}
						aria-current={tab.id === activeTab ? 'page' : undefined}
						class={cn(
							'relative inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md px-2.5 text-body-sm font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							tab.id === activeTab
								? 'bg-muted text-foreground'
								: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<span>{tab.label}</span>
						{#if tab.hasUnread}
							<span
								class="h-1.5 w-1.5 rounded-full bg-[var(--status-in-progress-dot)]"
								aria-label="Unread updates"
							></span>
						{/if}
					</button>
				{/each}
			</nav>
		{/if}
	</div>

	<!-- Right: Notification bell + optional primary CTA -->
	<div class="flex shrink-0 items-center gap-2">
		{#if notificationsSlot}
			{@render notificationsSlot()}
		{:else if onOpenNotifications}
			<button
				type="button"
				onclick={onOpenNotifications}
				aria-label={unreadNotificationsCount > 0
					? `Notifications (${unreadNotificationsCount} unread)`
					: 'Notifications'}
				class="relative inline-flex h-10 w-10 cursor-pointer items-center justify-center rounded-md border border-border bg-background text-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<Bell class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
				{#if unreadNotificationsCount > 0}
					<span
						data-slot="notification-unread-badge"
						class="tabular-nums absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold leading-none text-primary-foreground"
					>
						{formattedUnreadCount}
					</span>
				{/if}
			</button>
		{/if}

		{#if primaryActionLabel && onPrimaryAction}
			<Button
				size="sm"
				data-tour={primaryActionLabel === 'New Request' ? 'new-request-button' : undefined}
				disabled={archived}
				onclick={onPrimaryAction}
				title={archived ? 'Archived projects are read-only' : primaryActionLabel}
			>
				<Plus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
				<span>{primaryActionLabel}</span>
			</Button>
		{/if}
	</div>
</header>
