<script lang="ts">
	import Archive from '@lucide/svelte/icons/archive';
	import ChevronsUpDown from '@lucide/svelte/icons/chevrons-up-down';
	import Compass from '@lucide/svelte/icons/compass';
	import FolderKanban from '@lucide/svelte/icons/folder-kanban';
	import LogOut from '@lucide/svelte/icons/log-out';
	import Monitor from '@lucide/svelte/icons/monitor';
	import Moon from '@lucide/svelte/icons/moon';
	import PanelLeftClose from '@lucide/svelte/icons/panel-left-close';
	import PanelLeftOpen from '@lucide/svelte/icons/panel-left-open';
	import Plus from '@lucide/svelte/icons/plus';
	import Settings from '@lucide/svelte/icons/settings';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import Sun from '@lucide/svelte/icons/sun';
	import UserCheck from '@lucide/svelte/icons/user-check';
	import Users from '@lucide/svelte/icons/users';
	import ReqoraLogo from '$lib/components/brand/ReqoraLogo.svelte';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Popover, PopoverContent, PopoverTrigger } from '$lib/components/ui/popover';
	import { Separator } from '$lib/components/ui/separator';
	import { themeStore } from '$lib/stores/theme.svelte';
	import ThemeSwitcher from './ThemeSwitcher.svelte';
	import {
		USER_ROLE_LABELS,
		type ShellUserSummary,
		type SidebarProjectItem,
		type ThemeMode,
		type UserRole
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Supported Reqora appearance modes rendered inline inside the account popover. */
	const THEME_OPTIONS: ReadonlyArray<{ mode: ThemeMode; label: string }> = [
		{ mode: 'light', label: 'Light' },
		{ mode: 'dark', label: 'Dark' },
		{ mode: 'system', label: 'System' }
	];

	/**
	 * Role badge styling per docs/design/design-system.md Section 3.3:
	 * - Owner: subtle inverted zinc pill
	 * - Developer: subtle blue-tinted outline pill
	 * - Client: subtle muted outline pill
	 */
	const ROLE_BADGE_CLASSES: Record<UserRole, string> = {
		owner: 'border-border bg-primary/10 text-foreground',
		developer:
			'border-[var(--status-in-progress-border)] bg-[var(--status-in-progress-bg)] text-[var(--status-in-progress-text)]',
		client: 'border-border bg-muted text-muted-foreground'
	};

	/** Props for the reusable Reqora sidebar rendered in desktop rail and mobile Sheet drawer. */
	interface Props {
		/** Whether the desktop sidebar is collapsed into its 64px icon rail. */
		collapsed?: boolean;
		/** Whether to display the desktop collapse/expand toggle button. */
		showCollapseToggle?: boolean;
		/** Callback invoked when toggling desktop sidebar collapse state. */
		onToggleCollapse?: () => void;
		/** Projects visible to the authenticated user (active & archived). */
		projects?: SidebarProjectItem[];
		/** Currently selected project UUID, if any. */
		activeProjectId?: string | null;
		/** Callback invoked when the user selects a project from the switcher. */
		onSelectProject?: (projectId: string) => void;
		/** Owner-only callback invoked when clicking "+ New Project". */
		onCreateProject?: () => void;
		/** Pending client access requests count (shown for Owner & Developer only). */
		pendingApprovalsCount?: number;
		/** Callback invoked when clicking Pending Approvals. */
		onOpenPendingApprovals?: () => void;
		/** Owner-only callback invoked when clicking Team & Developers. */
		onOpenTeam?: () => void;
		/** Optional active administration section for aria-current styling. */
		activeAdminNav?: 'team' | 'audit-logs' | 'approvals' | null;
		/** Callback invoked when clicking Owner-only Audit Logs. */
		onOpenAuditLogs?: () => void;
		/** Read-only Google user profile summary rendered in the sidebar footer. */
		user?: ShellUserSummary | null;
		/** Callback invoked when clicking User Settings in the sidebar footer. */
		onOpenSettings?: () => void;
		/** Client-only callback invoked when clicking Guided Tour in the account menu. */
		onReplayTour?: () => void;
		/** Callback invoked when clicking Sign Out. */
		onSignOut?: () => void;
	}

	let {
		collapsed = false,
		showCollapseToggle = true,
		onToggleCollapse,
		projects = [],
		activeProjectId = null,
		onSelectProject,
		onCreateProject,
		pendingApprovalsCount = 0,
		onOpenPendingApprovals,
		onOpenTeam,
		activeAdminNav = null,
		onOpenAuditLogs,
		user = null,
		onOpenSettings,
		onReplayTour,
		onSignOut
	}: Props = $props();

	/**
	 * Derives up to two uppercase initials from a user's Google display name
	 * for the read-only AvatarFallback.
	 *
	 * @param name - Full display name.
	 * @returns 1–2 character uppercase initials string.
	 */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) {
			return 'R';
		}
		if (parts.length === 1) {
			return parts[0].slice(0, 2).toUpperCase();
		}
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	const canManageApprovals = $derived(user?.role === 'owner' || user?.role === 'developer');
	const isOwner = $derived(user?.role === 'owner');

	let userMenuOpen = $state(false);

	/** Closes the sidebar account popover before invoking the Settings handler. */
	function handleOpenSettings(): void {
		userMenuOpen = false;
		onOpenSettings?.();
	}

	/** Closes the sidebar account popover before replaying the client guided tour. */
	function handleReplayTour(): void {
		userMenuOpen = false;
		onReplayTour?.();
	}

	/** Closes the sidebar account popover before invoking the Sign Out handler. */
	function handleSignOut(): void {
		userMenuOpen = false;
		onSignOut?.();
	}
</script>

<div class="flex h-full flex-col bg-background text-foreground">
	<!-- Brand header -->
	<div
		class={cn(
			'flex h-14 shrink-0 items-center border-b border-border',
			collapsed ? 'justify-center px-2' : 'justify-between px-3.5'
		)}
	>
		<a
			href="/"
			aria-label="Reqora home"
			class="inline-flex items-center rounded-md focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
		>
			<ReqoraLogo size={24} showWordmark={!collapsed} />
		</a>

		{#if showCollapseToggle && onToggleCollapse && !collapsed}
			<button
				type="button"
				onclick={onToggleCollapse}
				aria-label="Collapse sidebar"
				aria-expanded={!collapsed}
				class="inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<PanelLeftClose class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</button>
		{/if}
	</div>

	{#if showCollapseToggle && onToggleCollapse && collapsed}
		<div class="flex justify-center border-b border-border py-2">
			<button
				type="button"
				onclick={onToggleCollapse}
				aria-label="Expand sidebar"
				aria-expanded={!collapsed}
				class="inline-flex h-9 w-9 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<PanelLeftOpen class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</button>
		</div>
	{/if}

	<!-- Project switcher & role-gated navigation -->
	<nav aria-label="Workspace navigation" class="flex-1 space-y-4 overflow-y-auto px-2.5 py-3">
		<div data-tour="sidebar-projects">
			{#if !collapsed}
				<div class="mb-1.5 flex items-center justify-between px-2">
					<p class="text-caption uppercase tracking-wide text-muted-foreground">Projects</p>
					{#if isOwner && onCreateProject}
						<button
							type="button"
							onclick={onCreateProject}
							aria-label="New project"
							title="New project"
							class="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
						>
							<Plus class="h-3.5 w-3.5" strokeWidth={2} aria-hidden="true" />
						</button>
					{/if}
				</div>
			{:else if isOwner && onCreateProject}
				<button
					type="button"
					onclick={onCreateProject}
					aria-label="New project"
					title="New project"
					class="mb-1.5 flex h-9 w-full cursor-pointer items-center justify-center rounded-md border border-dashed border-border text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
				>
					<Plus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
				</button>
			{/if}

			{#if projects.length === 0}
				{#if !collapsed}
					<div
						class="rounded-md border border-dashed border-border px-2.5 py-3 text-body-sm text-muted-foreground"
					>
						No projects assigned yet.
					</div>
				{:else}
					<div
						class="flex h-9 w-full items-center justify-center rounded-md text-muted-foreground"
						title="No projects assigned yet"
					>
						<FolderKanban class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					</div>
				{/if}
			{:else}
				<ul class="space-y-1">
					{#each projects as project (project.id)}
						<li>
							<button
								type="button"
								onclick={() => onSelectProject?.(project.id)}
								aria-current={project.id === activeProjectId ? 'page' : undefined}
								aria-label={collapsed ? project.name : undefined}
								title={project.name}
								class={cn(
									'flex w-full cursor-pointer items-center gap-2.5 rounded-md text-left text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
									collapsed ? 'h-9 justify-center px-0' : 'px-2.5 py-1.5',
									project.id === activeProjectId
										? 'bg-muted font-medium text-foreground'
										: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
								)}
							>
								{#if project.archived}
									<Archive class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
								{:else}
									<FolderKanban class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
								{/if}
								{#if !collapsed}
									<span class="min-w-0 flex-1 truncate">{project.name}</span>
									{#if project.archived}
										<span
											class="rounded-sm border border-border bg-background px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground"
										>
											Archived
										</span>
									{/if}
								{/if}
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</div>

		{#if canManageApprovals || isOwner}
			<Separator />
			<div class="space-y-1">
				{#if !collapsed}
					<p class="mb-1.5 px-2 text-caption uppercase tracking-wide text-muted-foreground">
						Administration
					</p>
				{/if}

				{#if canManageApprovals}
					<button
						type="button"
						onclick={() => onOpenPendingApprovals?.()}
						aria-current={activeAdminNav === 'approvals' ? 'page' : undefined}
						aria-label={collapsed ? 'Pending Access Requests' : undefined}
						title="Pending Access Requests"
						class={cn(
							'flex w-full cursor-pointer items-center gap-2.5 rounded-md text-left text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							collapsed ? 'relative h-9 justify-center px-0' : 'px-2.5 py-1.5',
							activeAdminNav === 'approvals'
								? 'bg-muted font-medium text-foreground'
								: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<UserCheck class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						{#if !collapsed}
							<span class="min-w-0 flex-1 truncate">Access Requests</span>
							{#if pendingApprovalsCount > 0}
								<span
									class={cn(
										'tabular-nums rounded-full px-1.5 py-0.5 text-caption',
										activeAdminNav === 'approvals'
											? 'border border-border bg-background text-foreground'
											: 'bg-secondary text-secondary-foreground'
									)}
								>
									{pendingApprovalsCount > 99 ? '99+' : pendingApprovalsCount}
								</span>
							{/if}
						{:else if pendingApprovalsCount > 0}
							<span
								class="absolute top-1.5 right-2 h-2 w-2 rounded-full bg-primary"
								aria-hidden="true"
							></span>
						{/if}
					</button>
				{/if}

				{#if isOwner && onOpenTeam}
					<button
						type="button"
						onclick={() => onOpenTeam()}
						aria-current={activeAdminNav === 'team' ? 'page' : undefined}
						aria-label={collapsed ? 'Team & Developers' : undefined}
						title="Team & Developers"
						class={cn(
							'flex w-full cursor-pointer items-center gap-2.5 rounded-md text-left text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							collapsed ? 'h-9 justify-center px-0' : 'px-2.5 py-1.5',
							activeAdminNav === 'team'
								? 'bg-muted font-medium text-foreground'
								: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<Users class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						{#if !collapsed}
							<span class="min-w-0 flex-1 truncate">Team &amp; Developers</span>
						{/if}
					</button>
				{/if}

				{#if isOwner}
					<button
						type="button"
						onclick={() => onOpenAuditLogs?.()}
						aria-current={activeAdminNav === 'audit-logs' ? 'page' : undefined}
						aria-label={collapsed ? 'Audit Logs' : undefined}
						title="Audit Logs"
						class={cn(
							'flex w-full cursor-pointer items-center gap-2.5 rounded-md text-left text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							collapsed ? 'h-9 justify-center px-0' : 'px-2.5 py-1.5',
							activeAdminNav === 'audit-logs'
								? 'bg-muted font-medium text-foreground'
								: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<ShieldCheck class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						{#if !collapsed}
							<span class="min-w-0 flex-1 truncate">Audit Logs</span>
						{/if}
					</button>
				{/if}
			</div>
		{/if}
	</nav>

	<!-- Sidebar footer: Consolidated account & appearance popover -->
	<div class={cn('shrink-0 border-t border-border p-2', collapsed && 'flex justify-center')}>
		{#if user}
			<Popover bind:open={userMenuOpen}>
				<PopoverTrigger
					type="button"
					data-slot="sidebar-user-menu-trigger"
					data-tour="sidebar-account-trigger"
					aria-label={`Account menu for ${user.name}`}
					title={collapsed ? user.name : undefined}
					class={cn(
						'flex cursor-pointer items-center rounded-md text-left transition-colors duration-100 hover:bg-accent hover:text-accent-foreground data-[state=open]:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
						collapsed ? 'h-10 w-10 justify-center p-0' : 'w-full gap-2.5 px-2 py-1.5'
					)}
				>
					<Avatar class="h-8 w-8 shrink-0">
						{#if user.avatarUrl}
							<AvatarImage src={user.avatarUrl} alt={user.name} />
						{/if}
						<AvatarFallback>{getInitials(user.name)}</AvatarFallback>
					</Avatar>
					{#if !collapsed}
						<div class="min-w-0 flex-1">
							<p class="truncate text-body-sm font-medium text-foreground">{user.name}</p>
							<span
								class={cn(
									'mt-0.5 inline-flex items-center rounded-sm border px-1.5 py-px text-[11px] font-medium',
									ROLE_BADGE_CLASSES[user.role]
								)}
							>
								{USER_ROLE_LABELS[user.role]}
							</span>
						</div>
						<ChevronsUpDown
							class="h-4 w-4 shrink-0 text-muted-foreground"
							strokeWidth={1.75}
							aria-hidden="true"
						/>
					{/if}
				</PopoverTrigger>

				<PopoverContent
					side={showCollapseToggle ? 'right' : 'top'}
					align={showCollapseToggle ? 'end' : 'start'}
					sideOffset={showCollapseToggle ? (collapsed ? 18 : 14) : 8}
					collisionPadding={12}
					class="w-[272px] max-w-[calc(100vw-1rem)] p-2"
				>
					<div class="space-y-0.5 px-2.5 py-2">
						<div class="flex items-center justify-between gap-2">
							<p class="truncate text-body-sm font-medium text-foreground">{user.name}</p>
							<span
								class={cn(
									'inline-flex shrink-0 items-center rounded-sm border px-1.5 py-px text-[10px] font-medium',
									ROLE_BADGE_CLASSES[user.role]
								)}
							>
								{USER_ROLE_LABELS[user.role]}
							</span>
						</div>
						<p class="truncate text-caption text-muted-foreground">{user.email}</p>
					</div>

					<Separator class="my-1.5" />

					<div class="px-2 py-1.5">
						<p class="mb-2 text-caption text-muted-foreground">Appearance</p>
						<div
							role="radiogroup"
							aria-label="Color theme"
							class="grid grid-cols-3 gap-1 rounded-lg border border-border bg-muted/60 p-1"
						>
							{#each THEME_OPTIONS as option (option.mode)}
								<button
									type="button"
									role="radio"
									aria-checked={themeStore.mode === option.mode}
									onclick={() => themeStore.setTheme(option.mode)}
									class={cn(
										'inline-flex h-8 cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-md border px-2 text-xs font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-ring',
										themeStore.mode === option.mode
											? 'border-border bg-background text-foreground'
											: 'border-transparent text-muted-foreground hover:text-foreground'
									)}
								>
									{#if option.mode === 'light'}
										<Sun class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
									{:else if option.mode === 'dark'}
										<Moon class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
									{:else}
										<Monitor class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
									{/if}
									<span>{option.label}</span>
								</button>
							{/each}
						</div>
					</div>

					{#if onOpenSettings || (user.role === 'client' && onReplayTour) || onSignOut}
						<Separator class="my-1.5" />
						<div class="space-y-0.5">
							{#if user.role === 'client' && onReplayTour}
								<button
									type="button"
									onclick={handleReplayTour}
									class="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-body-sm text-popover-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
								>
									<Compass
										class="h-4 w-4 shrink-0 text-muted-foreground"
										strokeWidth={1.75}
										aria-hidden="true"
									/>
									<span>Guided Tour</span>
								</button>
							{/if}

							{#if onOpenSettings}
								<button
									type="button"
									onclick={handleOpenSettings}
									class="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-body-sm text-popover-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
								>
									<Settings
										class="h-4 w-4 shrink-0 text-muted-foreground"
										strokeWidth={1.75}
										aria-hidden="true"
									/>
									<span>Settings</span>
								</button>
							{/if}

							{#if onSignOut}
								<button
									type="button"
									onclick={handleSignOut}
									class="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 text-left text-body-sm text-popover-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
								>
									<LogOut
										class="h-4 w-4 shrink-0 text-muted-foreground"
										strokeWidth={1.75}
										aria-hidden="true"
									/>
									<span>Sign out</span>
								</button>
							{/if}
						</div>
					{/if}
				</PopoverContent>
			</Popover>
		{:else}
			<div class={cn('flex items-center', collapsed ? 'justify-center' : 'justify-between px-1')}>
				{#if !collapsed}
					<span class="text-caption text-muted-foreground">Appearance</span>
				{/if}
				<ThemeSwitcher compact={collapsed} />
			</div>
		{/if}
	</div>
</div>
