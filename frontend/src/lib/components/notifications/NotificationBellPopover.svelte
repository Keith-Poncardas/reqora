<script lang="ts">
	import ArrowRightLeft from '@lucide/svelte/icons/arrow-right-left';
	import Bell from '@lucide/svelte/icons/bell';
	import CheckCheck from '@lucide/svelte/icons/check-check';
	import Inbox from '@lucide/svelte/icons/inbox';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import MessageCircle from '@lucide/svelte/icons/message-circle';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import UserCheck from '@lucide/svelte/icons/user-check';
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import UserPlus from '@lucide/svelte/icons/user-plus';
	import UserX from '@lucide/svelte/icons/user-x';
	import { toast } from 'svelte-sonner';
	import { Button } from '$lib/components/ui/button';
	import { Popover, PopoverContent, PopoverTrigger } from '$lib/components/ui/popover';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { notificationsStore } from '$lib/stores/notifications.svelte';
	import type { NotificationFilter, NotificationItem } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Props for the header Notification Bell trigger and floating Popover tray.
	 */
	interface Props {
		/** Callback invoked after clicking a notification item to deep-link into the target view. */
		onSelectNotification?: (item: NotificationItem) => void | Promise<void>;
	}

	let { onSelectNotification }: Props = $props();

	let open = $state(false);

	const unreadCount = $derived(notificationsStore.unreadCount);
	const formattedUnreadCount = $derived(unreadCount > 9 ? '9+' : String(unreadCount));

	/**
	 * Formats an ISO timestamp into a compact, accessible relative or short date label.
	 *
	 * @param iso - UTC ISO-8601 timestamp string.
	 * @returns Short human-readable relative time label.
	 */
	function formatRelativeTime(iso: string): string {
		const ts = Date.parse(iso);
		if (Number.isNaN(ts)) return '';
		const diffSec = Math.max(0, Math.floor((Date.now() - ts) / 1000));
		if (diffSec < 60) return 'Just now';
		const diffMin = Math.floor(diffSec / 60);
		if (diffMin < 60) return `${diffMin}m ago`;
		const diffHr = Math.floor(diffMin / 60);
		if (diffHr < 24) return `${diffHr}h ago`;
		const diffDay = Math.floor(diffHr / 24);
		if (diffDay < 7) return `${diffDay}d ago`;
		return new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' }).format(
			new Date(ts)
		);
	}

	/** Loads the latest notifications whenever the popover transitions to open. */
	function handleOpenChange(nextOpen: boolean): void {
		open = nextOpen;
		if (nextOpen) {
			void notificationsStore.loadNotifications(notificationsStore.filter);
		}
	}

	/** Switches between `All` and `Unread` tray filters. */
	function handleSelectFilter(nextFilter: NotificationFilter): void {
		if (notificationsStore.filter === nextFilter && notificationsStore.loaded) return;
		void notificationsStore.loadNotifications(nextFilter);
	}

	/** Marks all unread notifications read with sanitized error handling. */
	async function handleMarkAllRead(): Promise<void> {
		try {
			await notificationsStore.markAllRead();
		} catch {
			toast.error('Unable to mark notifications as read right now.');
		}
	}

	/**
	 * Marks a clicked notification as read, closes the popover, and invokes
	 * the caller's deep-link handler.
	 */
	async function handleItemClick(item: NotificationItem): Promise<void> {
		open = false;
		if (item.read_at === null) {
			void notificationsStore.markRead(item.id).catch(() => {
				// Non-fatal: item navigation still proceeds cleanly.
			});
		}
		await onSelectNotification?.(item);
	}
</script>

<Popover {open} onOpenChange={handleOpenChange}>
	<PopoverTrigger
		type="button"
		data-slot="notification-bell-trigger"
		data-tour="notifications-bell"
		aria-label={unreadCount > 0 ? `Notifications (${unreadCount} unread)` : 'Notifications'}
		class="relative inline-flex h-10 w-10 cursor-pointer items-center justify-center rounded-md border border-border bg-background text-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
	>
		<Bell class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
		{#if unreadCount > 0}
			<span
				data-slot="notification-unread-badge"
				aria-live="polite"
				class="tabular-nums absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 text-[10px] font-semibold leading-none text-primary-foreground"
			>
				{formattedUnreadCount}
			</span>
		{/if}
	</PopoverTrigger>

	<PopoverContent
		data-slot="notification-popover"
		align="end"
		sideOffset={8}
		class="w-[360px] max-w-[calc(100vw-1rem)] p-0"
	>
		<!-- Tray Header -->
		<div class="flex items-center justify-between gap-2 border-b border-border px-4 py-3">
			<div class="flex items-center gap-2">
				<h2 class="text-heading-sm text-foreground">Notifications</h2>
				{#if unreadCount > 0}
					<span
						class="tabular-nums inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[11px] font-medium text-foreground"
					>
						{unreadCount}
					</span>
				{/if}
			</div>

			<button
				type="button"
				onclick={() => void handleMarkAllRead()}
				disabled={unreadCount === 0 || notificationsStore.markingAll}
				class="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-caption font-medium text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-45"
			>
				<CheckCheck class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
				<span>Mark all as read</span>
			</button>
		</div>

		<!-- Filter Pills -->
		<div
			role="tablist"
			aria-label="Filter notifications"
			class="flex items-center gap-1 border-b border-border px-3 py-2"
		>
			<button
				type="button"
				role="tab"
				aria-selected={notificationsStore.filter === 'all'}
				onclick={() => handleSelectFilter('all')}
				class={cn(
					'inline-flex h-7 cursor-pointer items-center rounded-md px-2.5 text-caption font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
					notificationsStore.filter === 'all'
						? 'bg-muted text-foreground'
						: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
				)}
			>
				All
			</button>
			<button
				type="button"
				role="tab"
				aria-selected={notificationsStore.filter === 'unread'}
				onclick={() => handleSelectFilter('unread')}
				class={cn(
					'inline-flex h-7 cursor-pointer items-center rounded-md px-2.5 text-caption font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
					notificationsStore.filter === 'unread'
						? 'bg-muted text-foreground'
						: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
				)}
			>
				Unread
			</button>
		</div>

		<!-- Scrollable Notification Feed -->
		<div class="max-h-[420px] overflow-y-auto" aria-live="polite">
			{#if notificationsStore.loading && notificationsStore.items.length === 0}
				<div class="space-y-3 p-4" aria-busy="true" aria-label="Loading notifications">
					<Skeleton class="h-14 w-full" />
					<Skeleton class="h-14 w-full" />
					<Skeleton class="h-14 w-full" />
				</div>
			{:else if notificationsStore.error && notificationsStore.items.length === 0}
				<div class="flex flex-col items-center justify-center px-6 py-10 text-center" role="alert">
					<p class="text-body-sm text-foreground">{notificationsStore.error}</p>
					<Button
						variant="outline"
						size="sm"
						class="mt-3"
						onclick={() => void notificationsStore.loadNotifications(notificationsStore.filter)}
					>
						Retry
					</Button>
				</div>
			{:else if notificationsStore.items.length === 0}
				<div
					data-slot="notifications-empty"
					class="flex flex-col items-center justify-center px-6 py-10 text-center"
				>
					<Bell
						class="h-6 w-6 text-muted-foreground/70"
						strokeWidth={1.75}
						aria-hidden="true"
					/>
					<p class="mt-2.5 text-body-sm font-medium text-foreground">
						{notificationsStore.filter === 'unread'
							? 'No unread notifications'
							: "You're all caught up"}
					</p>
					<p class="mt-1 text-caption text-muted-foreground">
						Updates on requests, comments, access approvals, and project chat will appear here.
					</p>
				</div>
			{:else}
				<ul class="divide-y divide-border" role="list">
					{#each notificationsStore.items as item (item.id)}
						<li>
							<button
								type="button"
								onclick={() => void handleItemClick(item)}
								data-unread={item.read_at === null ? 'true' : 'false'}
								class={cn(
									'flex w-full cursor-pointer items-start gap-3 px-4 py-3 text-left transition-colors duration-100 hover:bg-accent/60 focus-visible:bg-accent/60 focus-visible:outline-none',
									item.read_at === null ? 'bg-muted/35' : 'bg-transparent'
								)}
							>
								<div
									class={cn(
										'mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border',
										item.type === 'security_alert'
											? 'border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] text-[var(--status-declined-text)]'
											: 'border-border bg-background text-muted-foreground'
									)}
								>
									{#if item.type === 'request_created'}
										<Inbox class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'request_status_changed'}
										<ArrowRightLeft class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'request_commented'}
										<MessageSquare class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'access_requested'}
										<UserPlus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'access_approved'}
										<UserCheck class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'access_declined'}
										<UserX class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'chat_message'}
										<MessageCircle class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'member_removed'}
										<UserMinus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else if item.type === 'security_alert'}
										<ShieldAlert class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{:else}
										<Bell class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
									{/if}
								</div>

								<div class="min-w-0 flex-1">
									<div class="flex items-start justify-between gap-2">
										<p
											class={cn(
												'truncate text-body-sm text-foreground',
												item.read_at === null ? 'font-semibold' : 'font-medium'
											)}
										>
											{item.title}
										</p>
										{#if item.read_at === null}
											<span
												class="mt-1.5 h-2 w-2 shrink-0 rounded-full bg-[var(--status-in-progress-dot)]"
												aria-label="Unread"
											></span>
										{/if}
									</div>

									<p class="mt-0.5 line-clamp-2 text-caption text-muted-foreground">
										{item.body}
									</p>

									<div class="mt-1.5 flex items-center gap-2 text-[11px] text-muted-foreground">
										{#if item.project_name}
											<span class="truncate font-medium">{item.project_name}</span>
											<span aria-hidden="true">&middot;</span>
										{/if}
										<time class="tabular-nums shrink-0" datetime={item.created_at}>
											{formatRelativeTime(item.created_at)}
										</time>
									</div>
								</div>
							</button>
						</li>
					{/each}
				</ul>

				{#if notificationsStore.hasMore}
					<div class="border-t border-border p-2">
						<button
							type="button"
							disabled={notificationsStore.loadingMore}
							onclick={() => void notificationsStore.loadOlder()}
							class="flex w-full cursor-pointer items-center justify-center gap-1.5 rounded-md px-3 py-2 text-caption font-medium text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50"
						>
							{#if notificationsStore.loadingMore}
								<LoaderCircle class="h-3.5 w-3.5 animate-spin" strokeWidth={1.75} aria-hidden="true" />
								<span>Loading…</span>
							{:else}
								<span>Load older notifications</span>
							{/if}
						</button>
					</div>
				{/if}
			{/if}
		</div>
	</PopoverContent>
</Popover>
