<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import Check from '@lucide/svelte/icons/check';
	import FolderKanban from '@lucide/svelte/icons/folder-kanban';
	import Lock from '@lucide/svelte/icons/lock';
	import X from '@lucide/svelte/icons/x';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import WorkspaceChrome from '$lib/components/projects/WorkspaceChrome.svelte';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Badge } from '$lib/components/ui/badge';
	import { Button } from '$lib/components/ui/button';
	import {
		Card,
		CardContent,
		CardDescription,
		CardHeader,
		CardTitle
	} from '$lib/components/ui/card';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { authStore } from '$lib/stores/auth.svelte';
	import { invitesStore } from '$lib/stores/invites.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import type { AccessRequest } from '$lib/types/domain';

	let busyRequestId = $state<string | null>(null);

	const canManageApprovals = $derived(
		authStore.user?.global_role === 'owner' || authStore.user?.global_role === 'developer'
	);

	/** Derives 1–2 uppercase initials from a Google display name. */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/** Formats an ISO timestamp into a concise readable calendar date. */
	function formatRequestedDate(iso: string): string {
		const date = new Date(iso);
		if (Number.isNaN(date.getTime())) return '';
		return date.toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric'
		});
	}

	/** Refreshes the cross-project pending approvals queue when authenticated. */
	$effect(() => {
		const status = authStore.status;
		const allowed = canManageApprovals;
		if (status === 'authenticated' && allowed) {
			untrack(() => {
				void invitesStore.loadPendingApprovals({ force: true }).catch(() => {
					// Surface errors cleanly via invitesStore.pendingError.
				});
			});
		}
	});

	/** Approves a pending client request for its project. */
	async function handleApprove(item: AccessRequest): Promise<void> {
		if (busyRequestId) return;
		busyRequestId = item.id;
		try {
			await invitesStore.approveAccessRequest(item.project_id, item.id);
			void projectsStore.loadProjects({ force: true }).catch(() => {});
			toast.success(`${item.full_name} approved for ${item.project_name}.`);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to approve access request right now.'
			);
		} finally {
			busyRequestId = null;
		}
	}

	/** Declines a pending client request for its project. */
	async function handleDecline(item: AccessRequest): Promise<void> {
		if (busyRequestId) return;
		busyRequestId = item.id;
		try {
			await invitesStore.declineAccessRequest(item.project_id, item.id);
			toast.success(`Declined access request from ${item.full_name}.`);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to decline access request right now.'
			);
		} finally {
			busyRequestId = null;
		}
	}
</script>

<svelte:head>
	<title>Access Requests — Reqora</title>
</svelte:head>

<WorkspaceChrome title="Access Requests" activeAdminNav="approvals">
	{#if authStore.user && !canManageApprovals}
		<div class="mx-auto flex max-w-md flex-col items-center px-4 py-16 text-center">
			<div
				class="flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
			>
				<Lock class="h-6 w-6" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h2 class="mt-4 text-heading-lg text-foreground">Developer or Owner access required</h2>
			<p class="mt-1.5 text-body-sm text-muted-foreground">
				Only the Owner and assigned Developers can review client project access requests.
			</p>
			<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
				Back to Workspace
			</Button>
		</div>
	{:else if authStore.user}
		<div class="mx-auto w-full max-w-6xl px-4 py-6 sm:px-6 lg:px-8">
			<Card>
				<CardHeader>
					<CardTitle>Pending Client Access Requests</CardTitle>
					<CardDescription>
						Review clients who requested access via a shareable project invite link across your
						active projects.
					</CardDescription>
				</CardHeader>
				<CardContent>
					{#if invitesStore.loadingPending && !invitesStore.pendingLoaded}
						<div class="space-y-3" aria-busy="true">
							<Skeleton class="h-16 w-full" />
							<Skeleton class="h-16 w-full" />
						</div>
					{:else if invitesStore.pendingError}
						<div
							role="alert"
							class="flex items-center justify-between gap-3 rounded-md border border-border bg-muted px-4 py-3 text-body-sm"
						>
							<span class="text-foreground">{invitesStore.pendingError}</span>
							<Button
								variant="outline"
								size="sm"
								onclick={() => void invitesStore.loadPendingApprovals({ force: true })}
							>
								Retry
							</Button>
						</div>
					{:else if invitesStore.pendingRequests.length === 0}
						<p class="py-8 text-center text-body-sm text-muted-foreground">
							No pending access requests right now.
						</p>
					{:else}
						<ul class="divide-y divide-border" data-slot="global-pending-requests-list">
							{#each invitesStore.pendingRequests as req (req.id)}
								<li class="flex flex-wrap items-center justify-between gap-3 py-3.5 first:pt-0 last:pb-0">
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
											<div class="flex flex-wrap items-center gap-2">
												<p class="truncate text-body font-medium text-foreground">
													{req.full_name}
												</p>
												<a href={`/projects/${encodeURIComponent(req.project_id)}`}>
													<Badge variant="secondary" class="gap-1">
														<FolderKanban class="h-3 w-3" strokeWidth={1.75} aria-hidden="true" />
														{req.project_name}
													</Badge>
												</a>
											</div>
											<p class="truncate text-body-sm text-muted-foreground">
												{req.email}
												{#if req.created_at}
													<span class="mx-1">·</span>
													<span class="tabular-nums">
														Requested {formatRequestedDate(req.created_at)}
													</span>
												{/if}
											</p>
										</div>
									</div>

									<div class="flex shrink-0 items-center gap-2">
										<Button
											size="sm"
											disabled={busyRequestId === req.id}
											onclick={() => void handleApprove(req)}
											aria-label={`Approve ${req.full_name}`}
										>
											<Check class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
											<span>Approve</span>
										</Button>
										<Button
											variant="outline"
											size="sm"
											disabled={busyRequestId === req.id}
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
		</div>
	{/if}
</WorkspaceChrome>
