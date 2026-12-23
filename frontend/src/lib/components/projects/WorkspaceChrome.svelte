<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { toast } from 'svelte-sonner';
	import AuthGuard from '$lib/components/auth/AuthGuard.svelte';
	import AppShell from '$lib/components/layout/AppShell.svelte';
	import NotificationBellPopover from '$lib/components/notifications/NotificationBellPopover.svelte';
	import OnboardingTour from '$lib/components/onboarding/OnboardingTour.svelte';
	import CreateProjectDialog from '$lib/components/projects/CreateProjectDialog.svelte';
	import UserSettingsDialog from '$lib/components/settings/UserSettingsDialog.svelte';
	import { authStore, toShellUserSummary } from '$lib/stores/auth.svelte';
	import { auditLogsStore } from '$lib/stores/audit-logs.svelte';
	import { chatStore } from '$lib/stores/chat.svelte';
	import { commentsStore } from '$lib/stores/comments.svelte';
	import { invitesStore } from '$lib/stores/invites.svelte';
	import { notificationsStore } from '$lib/stores/notifications.svelte';
	import { onboardingStore } from '$lib/stores/onboarding.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { realtimeStore } from '$lib/stores/realtime.svelte';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import { soundStore } from '$lib/stores/sound.svelte';
	import {
		toSidebarProjectItem,
		type NotificationItem,
		type Project,
		type WorkspaceTab,
		type WorkspaceTabId
	} from '$lib/types/domain';

	/**
	 * Shared authenticated workspace chrome composing AuthGuard, AppShell,
	 * live Sidebar Project Switcher, Owner CreateProjectDialog, UserSettingsDialog,
	 * and sign-out handling so routes stay DRY and consistent.
	 */
	interface Props {
		/** Page or active project heading rendered inside AppHeader <h1>. */
		title: string;
		/** Marks the current workspace view as archived/read-only. */
		archived?: boolean;
		/** Active project UUID highlighted in the sidebar switcher. */
		activeProjectId?: string | null;
		/** Active administration link highlighted in the sidebar. */
		activeAdminNav?: 'team' | 'audit-logs' | 'approvals' | null;
		/** Optional workspace view tabs rendered in AppHeader. */
		tabs?: WorkspaceTab[];
		/** Currently active workspace tab ID. */
		activeTab?: WorkspaceTabId;
		/** Callback invoked when switching workspace tabs. */
		onSelectTab?: (tabId: WorkspaceTabId) => void;
		/** Optional primary CTA label in AppHeader. */
		primaryActionLabel?: string;
		/** Optional primary CTA handler in AppHeader. */
		onPrimaryAction?: () => void;
		/** Bindable flag allowing child pages to open CreateProjectDialog. */
		createProjectOpen?: boolean;
		/** Bindable flag allowing child pages to open UserSettingsDialog. */
		settingsOpen?: boolean;
		/** Main page content snippet. */
		children?: Snippet;
	}

	let {
		title,
		archived = false,
		activeProjectId = null,
		activeAdminNav = null,
		tabs = [],
		activeTab,
		onSelectTab,
		primaryActionLabel,
		onPrimaryAction,
		createProjectOpen = $bindable(false),
		settingsOpen = $bindable(false),
		children
	}: Props = $props();

	const shellUser = $derived(toShellUserSummary(authStore.user));
	const isOwner = $derived(authStore.user?.global_role === 'owner');
	const isClient = $derived(authStore.user?.global_role === 'client');
	const canManageApprovals = $derived(
		authStore.user?.global_role === 'owner' || authStore.user?.global_role === 'developer'
	);
	const sidebarProjects = $derived(projectsStore.projects.map(toSidebarProjectItem));

	/** Registers WorkspaceChrome Settings dialog bridge with the onboarding tour store. */
	$effect(() => {
		return untrack(() =>
			onboardingStore.registerChromeBridge({
				setSettingsOpen: (open) => {
					settingsOpen = open;
				}
			})
		);
	});

	/** Hydrates the user's authorized project switcher list once authenticated. */
	$effect(() => {
		const status = authStore.status;
		if (status === 'authenticated') {
			untrack(() => {
				if (!projectsStore.loaded && !projectsStore.loading) {
					void projectsStore.loadProjects().catch(() => {
						// Errors are surfaced cleanly via projectsStore.error where needed.
					});
				}
			});
		}
	});

	/** Maintains the single multiplexed WebSocket connection while authenticated. */
	$effect(() => {
		const status = authStore.status;
		if (status === 'authenticated') {
			untrack(() => {
				realtimeStore.connect();
			});
		} else if (status === 'unauthenticated') {
			untrack(() => {
				realtimeStore.disconnect();
			});
		}
	});

	/** Unlocks Web Audio on first user gesture and syncs client-side sound mute across tabs. */
	$effect(() => {
		const status = authStore.status;
		if (status !== 'authenticated') {
			return;
		}
		return untrack(() => soundStore.init());
	});

	/** Hydrates the live pending approvals badge count for Owner & Developers. */
	$effect(() => {
		const status = authStore.status;
		const allowed = canManageApprovals;
		if (status === 'authenticated' && allowed) {
			untrack(() => {
				if (!invitesStore.pendingLoaded && !invitesStore.loadingPending) {
					void invitesStore.loadPendingApprovals().catch(() => {
						// Non-fatal for chrome shell; approvals view shows retry state.
					});
				}
			});
		}
	});

	/**
	 * Hydrates the unread notification badge on sign-in and listens for live
	 * incoming WebSocket notifications to surface Sonner toasts and refresh
	 * sidebar approvals/projects lists immediately.
	 */
	$effect(() => {
		const status = authStore.status;
		if (status !== 'authenticated') {
			return;
		}
		return untrack(() => {
			void notificationsStore.loadUnreadCount().catch(() => {
				// Best-effort initial unread count hydration.
			});
			return notificationsStore.onIncoming((item, { suppressToast }) => {
				if (!suppressToast) {
					const canOpen =
						(item.entity_type === 'request' && Boolean(item.project_id && item.entity_id)) ||
						(item.entity_type === 'chat' && Boolean(item.project_id)) ||
						(item.type === 'access_requested' && canManageApprovals) ||
						(item.type === 'access_approved' && Boolean(item.project_id)) ||
						(item.type === 'security_alert' && isOwner);
					toast(item.title, {
						description: item.body,
						action: canOpen
							? {
									label: 'View',
									onClick: () => {
										void handleSelectNotification(item);
									}
								}
							: undefined
					});
				}
			});
		});
	});

	/** Deep-links from a clicked notification item or live toast to the target view. */
	async function handleSelectNotification(item: NotificationItem): Promise<void> {
		if (item.entity_type === 'request' && item.project_id && item.entity_id) {
			await goto(
				`/projects/${encodeURIComponent(item.project_id)}?tab=board&request=${encodeURIComponent(item.entity_id)}`
			);
			return;
		}
		if (item.entity_type === 'chat' && item.project_id) {
			await goto(`/projects/${encodeURIComponent(item.project_id)}?tab=chat`);
			return;
		}
		if (item.type === 'access_requested' && canManageApprovals) {
			await goto('/admin/approvals');
			return;
		}
		if (item.type === 'access_approved' && item.project_id) {
			try {
				await projectsStore.loadProjects({ force: true });
			} catch {
				// Proceed to project route even if sidebar refresh fails transiently.
			}
			await goto(`/projects/${encodeURIComponent(item.project_id)}`);
			return;
		}
		if (item.type === 'security_alert' && isOwner) {
			await goto('/admin/audit-logs');
			return;
		}
		if (item.type === 'member_removed') {
			try {
				await projectsStore.loadProjects({ force: true });
			} catch {
				// Ignore transient refresh failures.
			}
			await goto('/');
		}
	}

	/** Navigates to the selected project workspace. */
	function handleSelectProject(projectId: string): void {
		void goto(`/projects/${encodeURIComponent(projectId)}`);
	}

	/** Navigates immediately into a newly created project. */
	function handleProjectCreated(project: Project): void {
		void goto(`/projects/${encodeURIComponent(project.id)}`);
	}

	/**
	 * Starts a non-destructive manual Replay of the client guided tour on the
	 * active project, or navigates to the client's first active approved project.
	 */
	async function handleReplayTour(): Promise<void> {
		if (!isClient) return;
		settingsOpen = false;
		if (activeProjectId && !archived) {
			onboardingStore.startReplay(activeProjectId);
			return;
		}
		const firstActive = projectsStore.projects.find((p) => p.archived_at === null);
		if (firstActive) {
			onboardingStore.queueReplay();
			await goto(`/projects/${encodeURIComponent(firstActive.id)}`);
			return;
		}
		toast.info('Open an active approved project to replay the guided tour.');
	}

	/** Signs out the active user session, disconnects WebSocket, resets caches, and routes to /login. */
	async function handleSignOut(): Promise<void> {
		try {
			realtimeStore.disconnect();
			await authStore.signOut();
			onboardingStore.resetForTests();
			projectsStore.resetForTests();
			invitesStore.resetForTests();
			requestsStore.resetForTests();
			commentsStore.clear();
			chatStore.resetForTests();
			notificationsStore.reset();
			auditLogsStore.resetForTests();
			await goto('/login', { replaceState: true });
		} catch {
			toast.error('Unable to sign out right now. Please try again.');
		}
	}
</script>

<AuthGuard>
	{#if authStore.user}
		<AppShell
			{title}
			{archived}
			connectionStatus={realtimeStore.connectionStatus}
			onRetryConnection={() => realtimeStore.retryNow()}
			projects={sidebarProjects}
			{activeProjectId}
			onSelectProject={handleSelectProject}
			onCreateProject={isOwner ? () => (createProjectOpen = true) : undefined}
			pendingApprovalsCount={canManageApprovals ? invitesStore.pendingCount : 0}
			onOpenPendingApprovals={canManageApprovals
				? () => void goto('/admin/approvals')
				: undefined}
			onOpenTeam={isOwner ? () => void goto('/admin/team') : undefined}
			onOpenAuditLogs={isOwner ? () => void goto('/admin/audit-logs') : undefined}
			{activeAdminNav}
			{tabs}
			{activeTab}
			{onSelectTab}
			{primaryActionLabel}
			{onPrimaryAction}
			user={shellUser}
			onOpenSettings={() => (settingsOpen = true)}
			onReplayTour={isClient ? () => void handleReplayTour() : undefined}
			onSignOut={() => {
				void handleSignOut();
			}}
		>
			{#snippet notificationsSlot()}
				<NotificationBellPopover onSelectNotification={handleSelectNotification} />
			{/snippet}
			{@render children?.()}
		</AppShell>

		<UserSettingsDialog
			bind:open={settingsOpen}
			user={authStore.user}
			onReplayTour={isClient ? () => void handleReplayTour() : undefined}
		/>

		{#if isOwner}
			<CreateProjectDialog bind:open={createProjectOpen} onCreated={handleProjectCreated} />
		{/if}

		<OnboardingTour />
	{/if}
</AuthGuard>
