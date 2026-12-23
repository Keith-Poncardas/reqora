<script lang="ts">
	import { untrack } from 'svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import Lock from '@lucide/svelte/icons/lock';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import ProjectChatPanel from '$lib/components/chat/ProjectChatPanel.svelte';
	import ProjectMembersPanel from '$lib/components/projects/ProjectMembersPanel.svelte';
	import ProjectSettingsPanel from '$lib/components/projects/ProjectSettingsPanel.svelte';
	import WorkspaceChrome from '$lib/components/projects/WorkspaceChrome.svelte';
	import DeclineRequestDialog from '$lib/components/requests/DeclineRequestDialog.svelte';
	import KanbanBoard from '$lib/components/requests/KanbanBoard.svelte';
	import RequestDetailSheet from '$lib/components/requests/RequestDetailSheet.svelte';
	import RequestFormDialog from '$lib/components/requests/RequestFormDialog.svelte';
	import WithdrawRequestDialog from '$lib/components/requests/WithdrawRequestDialog.svelte';
	import { Button } from '$lib/components/ui/button';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { authStore } from '$lib/stores/auth.svelte';
	import { chatStore } from '$lib/stores/chat.svelte';
	import { notificationsStore } from '$lib/stores/notifications.svelte';
	import { onboardingStore } from '$lib/stores/onboarding.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { realtimeStore } from '$lib/stores/realtime.svelte';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import {
		REQUEST_STATUS_LABELS,
		type Project,
		type ProjectRequest,
		type RequestStatus,
		type WorkspaceTab,
		type WorkspaceTabId,
		type WSProjectRoomPayload,
		type WSRequestWithdrawnPayload
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	const projectId = $derived(page.params.projectId ?? '');

	let project = $state<Project | null>(null);
	let loading = $state(true);
	let notFound = $state(false);
	let loadError = $state<string | null>(null);
	let activeTab = $state<WorkspaceTabId>('board');
	let requestFormOpen = $state(false);
	let editingRequest = $state<ProjectRequest | null>(null);
	let withdrawDialogOpen = $state(false);
	let withdrawingRequest = $state<ProjectRequest | null>(null);
	let detailSheetOpen = $state(false);
	let selectedRequestId = $state<string | null>(null);
	let pendingDeepLinkRequestId = $state<string | null>(null);
	let declineDialogOpen = $state(false);
	let decliningRequest = $state<ProjectRequest | null>(null);

	/** Parses a validated workspace tab identifier from URL query params. */
	function parseDeepLinkTab(raw: string | null): WorkspaceTabId | null {
		if (raw === 'board' || raw === 'chat' || raw === 'members' || raw === 'settings') {
			return raw;
		}
		return null;
	}

	const isOwner = $derived(authStore.user?.global_role === 'owner');
	const isDevOrOwner = $derived(
		isOwner || project?.my_role === 'owner' || project?.my_role === 'developer'
	);
	const isArchived = $derived(project?.archived_at !== null);
	const canManageStatus = $derived(isDevOrOwner && !isArchived);
	const selectedRequest = $derived(
		selectedRequestId
			? (requestsStore.requests.find((r) => r.id === selectedRequestId) ?? null)
			: null
	);

	/** Role-gated workspace tabs matching docs/design/design-system.md Section 5. */
	const tabs = $derived.by((): WorkspaceTab[] => {
		if (!project) return [];
		const list: WorkspaceTab[] = [
			{ id: 'board', label: 'Board' },
			{
				id: 'chat',
				label: 'Chat',
				hasUnread: chatStore.activeProjectId === project.id && chatStore.hasUnread
			}
		];
		if (isDevOrOwner) {
			list.push({ id: 'members', label: 'Members' });
		}
		if (isOwner) {
			list.push({ id: 'settings', label: 'Settings' });
		}
		return list;
	});

	/** Ensures the active tab always stays within the caller's permitted tabs. */
	$effect(() => {
		if (tabs.length > 0 && !tabs.some((t) => t.id === activeTab)) {
			activeTab = 'board';
		}
	});

	/** Loads project metadata whenever the authenticated user or route projectId changes. */
	async function loadProject(id: string): Promise<void> {
		if (!id) {
			notFound = true;
			loading = false;
			return;
		}
		loading = true;
		notFound = false;
		loadError = null;
		try {
			project = await projectsStore.fetchProject(id);
		} catch (err) {
			project = null;
			if (err instanceof ApiError && (err.status === 404 || err.status === 403)) {
				notFound = true;
			} else {
				loadError =
					err instanceof ApiError
						? err.message
						: 'Unable to load this project right now. Please try again.';
			}
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		if (authStore.status === 'authenticated' && projectId) {
			const queryTab = parseDeepLinkTab(untrack(() => page.url.searchParams.get('tab')));
			const queryReq = untrack(() => page.url.searchParams.get('request'));
			activeTab = queryTab ?? 'board';
			detailSheetOpen = false;
			selectedRequestId = null;
			pendingDeepLinkRequestId = queryReq ? queryReq.trim() : null;
			declineDialogOpen = false;
			decliningRequest = null;
			void loadProject(projectId);
		}
	});

	/**
	 * Applies in-page notification deep-link query params (`?tab=` and `?request=`)
	 * when navigating within the same project workspace.
	 */
	$effect(() => {
		const tabParam = parseDeepLinkTab(page.url.searchParams.get('tab'));
		const reqParam = page.url.searchParams.get('request')?.trim() ?? null;
		if (tabParam) {
			activeTab = tabParam;
		}
		if (reqParam) {
			pendingDeepLinkRequestId = reqParam;
		}
	});

	/**
	 * Opens the RequestDetailSheet automatically once a deep-linked `?request=<id>`
	 * is available in `requestsStore`, then cleans the consumed query parameter.
	 */
	$effect(() => {
		const targetReqId = pendingDeepLinkRequestId;
		const loadedProjectId = project?.id;
		if (!targetReqId || !loadedProjectId) return;
		if (requestsStore.activeProjectId !== loadedProjectId) return;

		const match = requestsStore.requests.find((r) => r.id === targetReqId);
		if (match) {
			selectedRequestId = match.id;
			detailSheetOpen = true;
			pendingDeepLinkRequestId = null;
			if (page.url.searchParams.has('request')) {
				const cleanURL = new URL(page.url.href);
				cleanURL.searchParams.delete('request');
				void goto(`${cleanURL.pathname}${cleanURL.search}`, {
					replaceState: true
				});
			}
		} else if (!requestsStore.loading) {
			pendingDeepLinkRequestId = null;
		}
	});

	/** Tracks whether this project's Chat tab is actively visible to suppress duplicate chat toasts. */
	$effect(() => {
		const id = project?.id ?? null;
		const isChatOpen = activeTab === 'chat';
		notificationsStore.setActiveChatContext(id, isChatOpen);
		return () => {
			notificationsStore.setActiveChatContext(null, false);
		};
	});

	/**
	 * Subscribes the active project room over the multiplexed WebSocket,
	 * initializes chat unread badge tracking for this project, and reacts
	 * immediately to remote request withdrawals and access revocation.
	 */
	$effect(() => {
		const id = project?.id;
		const archived = isArchived;
		if (authStore.status !== 'authenticated' || !id) {
			return;
		}
		return untrack(() => {
			chatStore.bindProject(id, archived);
			if (activeTab !== 'chat') {
				void chatStore.checkUnreadStatus(id);
			}
			realtimeStore.subscribeProject(id);
			const offWithdrawn = realtimeStore.onEvent('request.withdrawn', (ev) => {
				if (ev.project_id !== id) return;
				const payload = ev.payload as WSRequestWithdrawnPayload | undefined;
				if (!payload?.request_id) return;
				if (selectedRequestId === payload.request_id) {
					detailSheetOpen = false;
					selectedRequestId = null;
					if (payload.actor_id !== authStore.user?.id) {
						toast.info('This request was withdrawn.');
					}
				}
			});
			const offRevoked = realtimeStore.onEvent('project.access_revoked', (ev) => {
				const payload = ev.payload as WSProjectRoomPayload | undefined;
				const revokedId = payload?.project_id || ev.project_id;
				if (revokedId !== id) return;
				project = null;
				notFound = true;
				detailSheetOpen = false;
				selectedRequestId = null;
				requestFormOpen = false;
				withdrawDialogOpen = false;
				declineDialogOpen = false;
				onboardingStore.pauseForContextExit();
				chatStore.clearProject(id);
				toast.error('Your access to this project was removed.');
			});
			return () => {
				offWithdrawn();
				offRevoked();
				realtimeStore.unsubscribeProject(id);
				chatStore.clearProject(id);
			};
		});
	});

	/** Registers the project workspace UI bridge strictly scoped to the mounted project lifecycle. */
	$effect(() => {
		const loadedProject = project;
		const isLoadingProject = loading;
		if (isLoadingProject || !loadedProject) {
			return;
		}
		const pid = loadedProject.id;
		const archived = loadedProject.archived_at !== null;
		return untrack(() =>
			onboardingStore.registerProjectBridge({
				projectId: pid,
				archived,
				setActiveTab: (tab) => {
					activeTab = tab;
				},
				setRequestFormOpen: (open) => {
					if (open) {
						editingRequest = null;
					}
					requestFormOpen = open;
				}
			})
		);
	});

	/** Evaluates client onboarding auto-launch or pending replay when an active project loads. */
	$effect(() => {
		const loadedProject = project;
		const isLoadingProject = loading;
		const currentUser = authStore.user;
		if (isLoadingProject || !loadedProject) {
			return;
		}
		const pid = loadedProject.id;
		const archived = loadedProject.archived_at !== null;
		untrack(() => {
			onboardingStore.evaluateProjectEntry({
				projectId: pid,
				archived,
				user: currentUser
			});
		});
	});

	/** Handles updates from ProjectSettingsPanel (edit, archive, unarchive). */
	function handleProjectUpdated(updated: Project): void {
		project = updated;
	}

	/** Opens the RequestFormDialog in create mode. */
	function handleOpenNewRequest(): void {
		if (!project || isArchived) return;
		editingRequest = null;
		requestFormOpen = true;
		onboardingStore.notifyRequestFormOpened();
	}

	/** Opens the 560px RequestDetailSheet for a clicked Kanban card. */
	function handleSelectRequest(req: ProjectRequest): void {
		selectedRequestId = req.id;
		detailSheetOpen = true;
	}

	/** Opens the RequestFormDialog in edit mode for a submitter-owned Submitted request. */
	function handleEditRequest(req: ProjectRequest): void {
		if (!project || isArchived) return;
		editingRequest = req;
		requestFormOpen = true;
	}

	/** Closes the RequestDetailSheet after editing a request so changes are immediately visible on the board. */
	function handleRequestSaved(): void {
		const wasCreating = editingRequest === null;
		if (editingRequest) {
			detailSheetOpen = false;
			selectedRequestId = null;
		}
		editingRequest = null;
		if (wasCreating) {
			onboardingStore.notifyRequestCreated();
		}
	}

	/** Opens the WithdrawRequestDialog confirmation modal. */
	function handleWithdrawRequest(req: ProjectRequest): void {
		if (!project || isArchived) return;
		withdrawingRequest = req;
		withdrawDialogOpen = true;
	}

	/** Closes the detail drawer if the currently inspected request was withdrawn. */
	function handleRequestWithdrawn(removedId: string): void {
		if (selectedRequestId === removedId) {
			detailSheetOpen = false;
			selectedRequestId = null;
		}
	}

	/**
	 * Handles a Developer/Owner status move from drag-and-drop, a card keyboard
	 * menu, or the RequestDetailSheet header dropdown. Moving to `declined` opens
	 * the mandatory DeclineRequestDialog; all other statuses transition directly
	 * (with optimistic board placement when invoked from a tactile card drop).
	 */
	async function handleRequestStatusChange(
		req: ProjectRequest,
		targetStatus: RequestStatus,
		options?: { optimistic?: boolean }
	): Promise<void> {
		if (!project || !canManageStatus) return;

		if (targetStatus === 'declined') {
			decliningRequest = req;
			declineDialogOpen = true;
			return;
		}
		if (req.status === targetStatus) {
			return;
		}

		try {
			await requestsStore.transitionRequestStatus(
				project.id,
				req.id,
				{
					status: targetStatus
				},
				{ optimistic: options?.optimistic }
			);
			toast.success(`Moved to ${REQUEST_STATUS_LABELS[targetStatus]}.`);
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to update request status right now. Please try again.';
			toast.error(message);
		}
	}

	/** Navigates cleanly back to Workspace after permanent archived project deletion. */
	function handleProjectDeleted(): void {
		project = null;
		void goto('/', { replaceState: true });
	}
</script>

<svelte:head>
	<title>{project ? `${project.name} — Reqora` : 'Project — Reqora'}</title>
</svelte:head>

<WorkspaceChrome
	title={project ? project.name : loading ? 'Loading project…' : 'Project'}
	archived={project ? isArchived : false}
	activeProjectId={project?.id ?? projectId}
	{tabs}
	{activeTab}
	onSelectTab={(tabId) => (activeTab = tabId)}
	primaryActionLabel={project && activeTab === 'board' ? 'New Request' : undefined}
	onPrimaryAction={project && activeTab === 'board' ? handleOpenNewRequest : undefined}
>
	{#if loading}
		<div class="mx-auto w-full max-w-5xl space-y-4 px-4 py-8 md:px-6" aria-busy="true">
			<Skeleton class="h-8 w-56" />
			<Skeleton class="h-32 w-full" />
			<Skeleton class="h-48 w-full" />
		</div>
	{:else if notFound}
		<div class="mx-auto flex max-w-md flex-col items-center px-4 py-16 text-center">
			<div
				class="flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
			>
				<Lock class="h-6 w-6" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h2 class="mt-4 text-heading-lg text-foreground">Project unavailable</h2>
			<p class="mt-1.5 text-body-sm text-muted-foreground">
				This project does not exist or you no longer have access to it.
			</p>
			<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
				Back to Workspace
			</Button>
		</div>
	{:else if loadError}
		<div class="mx-auto flex max-w-md flex-col items-center px-4 py-16 text-center" role="alert">
			<p class="text-body-sm text-foreground">{loadError}</p>
			<Button variant="outline" class="mt-4" onclick={() => void loadProject(projectId)}>
				Retry
			</Button>
		</div>
	{:else if project}
		<!-- Mobile workspace tab switcher (AppHeader shows tabs at md+) -->
		{#if tabs.length > 0}
			<nav
				aria-label="Mobile workspace views"
				data-tour="mobile-workspace-tabs"
				class="flex items-center gap-1 overflow-x-auto border-b border-border bg-background px-4 py-2 md:hidden"
			>
				{#each tabs as tab (tab.id)}
					<button
						type="button"
						data-tour={tab.id === 'chat' ? 'mobile-workspace-tab-chat' : undefined}
						onclick={() => (activeTab = tab.id)}
						aria-current={tab.id === activeTab ? 'page' : undefined}
						class={cn(
							'inline-flex h-9 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-3 text-body-sm font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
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

		{#if activeTab === 'board'}
			<KanbanBoard
				{project}
				{canManageStatus}
				onCreateRequest={handleOpenNewRequest}
				onSelectRequest={handleSelectRequest}
				onRequestStatusChange={handleRequestStatusChange}
			/>
		{:else if activeTab === 'chat'}
			<ProjectChatPanel {project} />
		{:else if activeTab === 'members' && isDevOrOwner}
			<ProjectMembersPanel
				{project}
				{isOwner}
				onMembershipChanged={() => void loadProject(projectId)}
			/>
		{:else if activeTab === 'settings' && isOwner}
			<ProjectSettingsPanel
				{project}
				onUpdated={handleProjectUpdated}
				onDeleted={handleProjectDeleted}
			/>
		{/if}

		<RequestDetailSheet
			bind:open={detailSheetOpen}
			request={selectedRequest}
			{canManageStatus}
			{isArchived}
			onEditRequest={handleEditRequest}
			onWithdrawRequest={handleWithdrawRequest}
			onRequestStatusChange={handleRequestStatusChange}
		/>
		<DeclineRequestDialog
			bind:open={declineDialogOpen}
			projectId={project.id}
			request={decliningRequest}
		/>
		<RequestFormDialog
			bind:open={requestFormOpen}
			projectId={project.id}
			{editingRequest}
			onSaved={handleRequestSaved}
		/>
		<WithdrawRequestDialog
			bind:open={withdrawDialogOpen}
			projectId={project.id}
			request={withdrawingRequest}
			onWithdrawn={handleRequestWithdrawn}
		/>
	{/if}
</WorkspaceChrome>
