<script lang="ts">
	import { untrack } from 'svelte';
	import Check from '@lucide/svelte/icons/check';
	import Clock from '@lucide/svelte/icons/clock';
	import X from '@lucide/svelte/icons/x';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Button } from '$lib/components/ui/button';
	import {
		Card,
		CardContent,
		CardDescription,
		CardHeader,
		CardTitle
	} from '$lib/components/ui/card';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { invitesStore } from '$lib/stores/invites.svelte';
	import { realtimeStore } from '$lib/stores/realtime.svelte';
	import type { AccessRequest, Project, WSAccessRequestSyncPayload } from '$lib/types/domain';

	/** Props accepted by PendingAccessRequestsCard inside ProjectMembersPanel. */
	interface Props {
		/** Project whose pending client access requests are displayed. */
		project: Project;
		/** Optional callback invoked after an access request is approved. */
		onApproved?: (request: AccessRequest) => void;
	}

	let { project, onApproved }: Props = $props();

	let requests = $state<AccessRequest[]>([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);
	let busyRequestId = $state<string | null>(null);

	const isArchived = $derived(project.archived_at !== null);

	/** Derives 1–2 uppercase initials from a user's Google display name. */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/** Formats an ISO timestamp into a concise readable date. */
	function formatRequestedDate(iso: string): string {
		const date = new Date(iso);
		if (Number.isNaN(date.getTime())) return '';
		return date.toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric'
		});
	}

	/** Loads pending access requests for the target project. */
	async function loadPending(projectId: string, silent = false): Promise<void> {
		if (!silent) {
			loading = true;
			loadError = null;
		}
		try {
			requests = await invitesStore.fetchProjectAccessRequests(projectId, 'pending');
			loadError = null;
		} catch (err) {
			if (!silent) {
				loadError =
					err instanceof ApiError
						? err.message
						: 'Unable to load pending access requests right now.';
			}
		} finally {
			if (!silent) {
				loading = false;
			}
		}
	}

	/** Reloads pending access requests cleanly whenever project.id changes. */
	$effect(() => {
		const pid = project.id;
		untrack(() => {
			void loadPending(pid);
		});
	});

	/** Keeps the project pending queue synchronized across admin tabs in real time. */
	$effect(() => {
		const pid = project.id;
		return untrack(() => {
			const handleSync = (ev: { project_id?: string; payload?: unknown }) => {
				const payload = ev.payload as WSAccessRequestSyncPayload | undefined;
				const targetProjectId = payload?.project_id || ev.project_id;
				if (targetProjectId !== pid) return;
				void loadPending(pid, true);
			};
			const offCreated = realtimeStore.onEvent('access_request.created', handleSync);
			const offUpdated = realtimeStore.onEvent('access_request.updated', handleSync);
			return () => {
				offCreated();
				offUpdated();
			};
		});
	});

	/** Approves a pending client request and notifies parent to refresh member roster. */
	async function handleApprove(item: AccessRequest): Promise<void> {
		if (isArchived || busyRequestId) return;
		busyRequestId = item.id;
		try {
			const approved = await invitesStore.approveAccessRequest(project.id, item.id);
			requests = requests.filter((r) => r.id !== item.id);
			toast.success(`${item.full_name} approved and added as a Client.`);
			onApproved?.(approved);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to approve access request right now.'
			);
		} finally {
			busyRequestId = null;
		}
	}

	/** Declines a pending client request without granting access. */
	async function handleDecline(item: AccessRequest): Promise<void> {
		if (isArchived || busyRequestId) return;
		busyRequestId = item.id;
		try {
			await invitesStore.declineAccessRequest(project.id, item.id);
			requests = requests.filter((r) => r.id !== item.id);
			toast.success(`Access request from ${item.full_name} declined.`);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to decline access request right now.'
			);
		} finally {
			busyRequestId = null;
		}
	}
</script>

<Card data-slot="pending-access-requests-card">
	<CardHeader>
		<div class="flex items-center justify-between gap-2">
			<div>
				<CardTitle>Pending Access Requests</CardTitle>
				<CardDescription>
					Clients who opened this project's invite link and are waiting for approval.
				</CardDescription>
			</div>
			<span
				class="tabular-nums inline-flex items-center gap-1 rounded-md border border-border bg-muted px-2 py-0.5 text-caption text-muted-foreground"
			>
				<Clock class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
				{requests.length}
			</span>
		</div>
	</CardHeader>
	<CardContent>
		{#if loading}
			<div class="space-y-3" aria-busy="true">
				<Skeleton class="h-14 w-full" />
			</div>
		{:else if loadError}
			<div
				role="alert"
				class="flex items-center justify-between gap-3 rounded-md border border-border bg-muted px-4 py-3 text-body-sm"
			>
				<span class="text-foreground">{loadError}</span>
				<Button variant="outline" size="sm" onclick={() => void loadPending(project.id)}>
					Retry
				</Button>
			</div>
		{:else if requests.length === 0}
			<p class="py-3 text-body-sm text-muted-foreground">
				No pending client access requests right now.
			</p>
		{:else}
			<ul class="divide-y divide-border" data-slot="pending-requests-list">
				{#each requests as req (req.id)}
					<li class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
						<div class="flex min-w-0 items-center gap-3">
							<Avatar class="h-9 w-9 shrink-0">
								{#if req.avatar_url}
									<AvatarImage
										src={req.avatar_url}
										alt={req.full_name}
										referrerpolicy="no-referrer"
									/>
								{/if}
								<AvatarFallback>{getInitials(req.full_name)}</AvatarFallback>
							</Avatar>
							<div class="min-w-0">
								<p class="truncate text-body font-medium text-foreground">{req.full_name}</p>
								<p class="truncate text-body-sm text-muted-foreground">
									{req.email}
									{#if req.created_at}
										<span class="mx-1">·</span>
										<span class="tabular-nums">Requested {formatRequestedDate(req.created_at)}</span>
									{/if}
								</p>
							</div>
						</div>

						<div class="flex shrink-0 items-center gap-2">
							<Button
								size="sm"
								disabled={isArchived || busyRequestId === req.id}
								onclick={() => void handleApprove(req)}
								aria-label={`Approve ${req.full_name}`}
							>
								<Check class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
								<span>Approve</span>
							</Button>
							<Button
								variant="outline"
								size="sm"
								disabled={isArchived || busyRequestId === req.id}
								onclick={() => void handleDecline(req)}
								aria-label={`Decline ${req.full_name}`}
							>
								<X class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
								<span>Decline</span>
							</Button>
						</div>
					</li>
				{/each}
			</ul>
		{/if}
	</CardContent>
</Card>
