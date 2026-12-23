<script lang="ts">
	import type { Snippet } from 'svelte';
	import Archive from '@lucide/svelte/icons/archive';
	import { Sheet, SheetContent } from '$lib/components/ui/sheet';
	import AppHeader from './AppHeader.svelte';
	import AppSidebar from './AppSidebar.svelte';
	import ConnectionBanner from './ConnectionBanner.svelte';
	import type {
		ConnectionStatus,
		ShellUserSummary,
		SidebarProjectItem,
		WorkspaceTab,
		WorkspaceTabId
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** LocalStorage key persisting the user's desktop sidebar collapse preference. */
	export const SIDEBAR_COLLAPSED_STORAGE_KEY = 'reqora-sidebar-collapsed';

	/**
	 * Safely reads the persisted desktop sidebar collapsed state from localStorage.
	 *
	 * @returns True if the user previously collapsed the desktop sidebar.
	 */
	function readStoredSidebarCollapsed(): boolean {
		if (typeof window === 'undefined') {
			return false;
		}
		try {
			return window.localStorage.getItem(SIDEBAR_COLLAPSED_STORAGE_KEY) === 'true';
		} catch {
			return false;
		}
	}

	/** Props accepted by the responsive Reqora AppShell layout container. */
	interface Props {
		/** Active project or view heading rendered inside AppHeader <h1>. */
		title: string;
		/** Marks the active project as archived and read-only. */
		archived?: boolean;
		/** Realtime backend/WebSocket connection status rendered in ConnectionBanner. */
		connectionStatus?: ConnectionStatus;
		/** Retry handler passed to ConnectionBanner when connectionStatus is "offline". */
		onRetryConnection?: () => void;
		/** Projects displayed inside the AppSidebar switcher. */
		projects?: SidebarProjectItem[];
		/** Currently active project ID. */
		activeProjectId?: string | null;
		/** Callback invoked when selecting a project. */
		onSelectProject?: (projectId: string) => void;
		/** Owner-only callback invoked when clicking "+ New Project". */
		onCreateProject?: () => void;
		/** Workspace view tabs shown in AppHeader. */
		tabs?: WorkspaceTab[];
		/** Currently selected workspace tab ID. */
		activeTab?: WorkspaceTabId;
		/** Callback invoked when switching workspace tabs. */
		onSelectTab?: (tabId: WorkspaceTabId) => void;
		/** Pending access request badge count (Owner/Developer only). */
		pendingApprovalsCount?: number;
		/** Callback invoked when opening Pending Access Requests. */
		onOpenPendingApprovals?: () => void;
		/** Owner-only callback invoked when opening Team & Developers. */
		onOpenTeam?: () => void;
		/** Active administration navigation item for aria-current styling. */
		activeAdminNav?: 'team' | 'audit-logs' | 'approvals' | null;
		/** Callback invoked when opening Owner-only Audit Logs. */
		onOpenAuditLogs?: () => void;
		/** Unread notification counter shown on the header bell button. */
		unreadNotificationsCount?: number;
		/** Callback invoked when opening the Notifications popover. */
		onOpenNotifications?: () => void;
		/** Optional custom Notification Bell popover slot mounted inside AppHeader. */
		notificationsSlot?: Snippet;
		/** Optional primary CTA label (e.g. "New Request"). */
		primaryActionLabel?: string;
		/** Callback invoked when clicking the primary CTA. */
		onPrimaryAction?: () => void;
		/** Read-only Google user profile summary shown in the sidebar footer. */
		user?: ShellUserSummary | null;
		/** Callback invoked when opening User Settings from the sidebar footer. */
		onOpenSettings?: () => void;
		/** Client-only callback invoked when clicking Guided Tour in the sidebar account menu. */
		onReplayTour?: () => void;
		/** Callback invoked when clicking Sign Out. */
		onSignOut?: () => void;
		/** Main workspace content snippet. */
		children?: Snippet;
	}

	let {
		title,
		archived = false,
		connectionStatus = 'connected',
		onRetryConnection,
		projects = [],
		activeProjectId = null,
		onSelectProject,
		onCreateProject,
		tabs = [],
		activeTab,
		onSelectTab,
		pendingApprovalsCount = 0,
		onOpenPendingApprovals,
		onOpenTeam,
		activeAdminNav = null,
		onOpenAuditLogs,
		unreadNotificationsCount = 0,
		onOpenNotifications,
		notificationsSlot,
		primaryActionLabel,
		onPrimaryAction,
		user = null,
		onOpenSettings,
		onReplayTour,
		onSignOut,
		children
	}: Props = $props();

	let sidebarCollapsed = $state<boolean>(readStoredSidebarCollapsed());
	let mobileNavOpen = $state<boolean>(false);

	/**
	 * Toggles the desktop sidebar between 240px expanded and 64px collapsed rail
	 * and persists the preference safely in localStorage.
	 */
	function handleToggleSidebar(): void {
		sidebarCollapsed = !sidebarCollapsed;
		if (typeof window !== 'undefined') {
			try {
				window.localStorage.setItem(SIDEBAR_COLLAPSED_STORAGE_KEY, String(sidebarCollapsed));
			} catch {
				// Ignore storage failures in restricted browsing contexts.
			}
		}
	}

	/**
	 * Selects a project and closes the mobile navigation drawer when open.
	 *
	 * @param projectId - Selected project identifier.
	 */
	function handleSelectProject(projectId: string): void {
		mobileNavOpen = false;
		onSelectProject?.(projectId);
	}
</script>

<div class="flex h-dvh w-full overflow-hidden bg-background text-foreground">
	<a
		href="#main-content"
		class="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
	>
		Skip to main content
	</a>

	<!-- Desktop left sidebar (240px expanded / 64px collapsed rail on lg+) -->
	<aside
		aria-label="Primary navigation"
		data-slot="desktop-sidebar"
		data-collapsed={sidebarCollapsed}
		class={cn(
			'hidden shrink-0 border-r border-border transition-[width] duration-200 lg:flex lg:flex-col',
			sidebarCollapsed ? 'w-[var(--sidebar-width-collapsed)]' : 'w-[var(--sidebar-width-expanded)]'
		)}
	>
		<AppSidebar
			collapsed={sidebarCollapsed}
			showCollapseToggle={true}
			onToggleCollapse={handleToggleSidebar}
			{projects}
			{activeProjectId}
			onSelectProject={handleSelectProject}
			{onCreateProject}
			{pendingApprovalsCount}
			{onOpenPendingApprovals}
			{onOpenTeam}
			{activeAdminNav}
			{onOpenAuditLogs}
			{user}
			{onOpenSettings}
			{onReplayTour}
			{onSignOut}
		/>
	</aside>

	<!-- Mobile / Tablet slide-over navigation Sheet (< 1024px) -->
	<Sheet bind:open={mobileNavOpen}>
		<SheetContent side="left" class="p-0">
			<AppSidebar
				collapsed={false}
				showCollapseToggle={false}
				{projects}
				{activeProjectId}
				onSelectProject={handleSelectProject}
				onCreateProject={onCreateProject
					? () => {
							mobileNavOpen = false;
							onCreateProject();
						}
					: undefined}
				{pendingApprovalsCount}
				onOpenPendingApprovals={() => {
					mobileNavOpen = false;
					onOpenPendingApprovals?.();
				}}
				onOpenTeam={onOpenTeam
					? () => {
							mobileNavOpen = false;
							onOpenTeam();
						}
					: undefined}
				{activeAdminNav}
				onOpenAuditLogs={() => {
					mobileNavOpen = false;
					onOpenAuditLogs?.();
				}}
				{user}
				onOpenSettings={onOpenSettings
					? () => {
							mobileNavOpen = false;
							onOpenSettings();
						}
					: undefined}
				onReplayTour={onReplayTour
					? () => {
							mobileNavOpen = false;
							onReplayTour();
						}
					: undefined}
				onSignOut={onSignOut
					? () => {
							mobileNavOpen = false;
							onSignOut();
						}
					: undefined}
			/>
		</SheetContent>
	</Sheet>

	<!-- Workspace column: Header + Archived strip + ConnectionBanner + Main -->
	<div class="flex min-w-0 flex-1 flex-col overflow-hidden">
		<AppHeader
			{title}
			{archived}
			{tabs}
			{activeTab}
			{onSelectTab}
			{unreadNotificationsCount}
			{onOpenNotifications}
			{notificationsSlot}
			{primaryActionLabel}
			{onPrimaryAction}
			onOpenMobileNav={() => (mobileNavOpen = true)}
		/>

		{#if archived}
			<div
				role="status"
				data-slot="archived-banner"
				class="flex items-center justify-center gap-2 border-b border-border bg-muted px-4 py-1.5 text-caption text-muted-foreground"
			>
				<Archive class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
				<span>This project is archived and read-only.</span>
			</div>
		{/if}

		<ConnectionBanner status={connectionStatus} onRetry={onRetryConnection} />

		<main id="main-content" tabindex="-1" class="flex min-h-0 flex-1 flex-col overflow-y-auto outline-none">
			{@render children?.()}
		</main>
	</div>
</div>
