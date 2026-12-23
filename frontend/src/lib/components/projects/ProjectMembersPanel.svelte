<script lang="ts">
	import { untrack } from 'svelte';
	import Archive from '@lucide/svelte/icons/archive';
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import UserPlus from '@lucide/svelte/icons/user-plus';
	import Users from '@lucide/svelte/icons/users';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import PendingAccessRequestsCard from '$lib/components/invites/PendingAccessRequestsCard.svelte';
	import {
		AlertDialog,
		AlertDialogAction,
		AlertDialogCancel,
		AlertDialogContent,
		AlertDialogDescription,
		AlertDialogFooter,
		AlertDialogHeader,
		AlertDialogTitle
	} from '$lib/components/ui/alert-dialog';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Button } from '$lib/components/ui/button';
	import {
		Card,
		CardContent,
		CardDescription,
		CardHeader,
		CardTitle
	} from '$lib/components/ui/card';
	import { Label } from '$lib/components/ui/label';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { realtimeStore } from '$lib/stores/realtime.svelte';
	import {
		USER_ROLE_LABELS,
		type PlatformUser,
		type Project,
		type ProjectMember,
		type UserRole,
		type WSAccessRequestSyncPayload
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Role badge classes matching docs/design/design-system.md Section 3.3. */
	const ROLE_BADGE_CLASSES: Record<UserRole, string> = {
		owner: 'border-border bg-primary/10 text-foreground',
		developer:
			'border-[var(--status-in-progress-border)] bg-[var(--status-in-progress-bg)] text-[var(--status-in-progress-text)]',
		client: 'border-border bg-muted text-muted-foreground'
	};

	/** Props accepted by ProjectMembersPanel (Owner & assigned Developers). */
	interface Props {
		/** Active project being viewed. */
		project: Project;
		/** Whether the signed-in user is the platform Owner. */
		isOwner: boolean;
		/** Optional callback invoked when membership changes to sync project counts. */
		onMembershipChanged?: () => void;
	}

	let { project, isOwner, onMembershipChanged }: Props = $props();

	let members = $state<ProjectMember[]>([]);
	let loadingMembers = $state(true);
	let loadError = $state<string | null>(null);

	let globalDevelopers = $state<PlatformUser[]>([]);
	let loadingDevelopers = $state(false);
	let selectedDeveloperId = $state('');
	let assigning = $state(false);

	let memberPendingRemoval = $state<ProjectMember | null>(null);
	let removeDialogOpen = $state(false);
	let removing = $state(false);

	const isArchived = $derived(project.archived_at !== null);

	/** Global developers who do not yet hold an active developer role on this project. */
	const assignableDevelopers = $derived.by(() => {
		const activeDevIds = new Set(
			members.filter((m) => m.role === 'developer' || m.role === 'owner').map((m) => m.user_id)
		);
		return globalDevelopers.filter((u) => !activeDevIds.has(u.id));
	});

	/**
	 * Derives 1–2 uppercase initials from a user's Google display name.
	 *
	 * @param name - Full display name.
	 * @returns Uppercase initials fallback.
	 */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/** Formats an ISO timestamp into a concise readable calendar date. */
	function formatJoinedDate(iso: string): string {
		const date = new Date(iso);
		if (Number.isNaN(date.getTime())) return '';
		return date.toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric'
		});
	}

	/** Loads the active member roster for the current project. */
	async function loadMembers(silent = false): Promise<void> {
		if (!silent) {
			loadingMembers = true;
			loadError = null;
		}
		try {
			members = await projectsStore.fetchMembers(project.id);
			loadError = null;
		} catch (err) {
			if (!silent) {
				loadError =
					err instanceof ApiError
						? err.message
						: 'Unable to load project members right now.';
			}
		} finally {
			if (!silent) {
				loadingMembers = false;
			}
		}
	}

	/** Loads global developer accounts for the Owner assignment dropdown. */
	async function loadGlobalDevelopers(): Promise<void> {
		if (!isOwner) return;
		loadingDevelopers = true;
		try {
			globalDevelopers = await projectsStore.fetchPlatformUsers({ role: 'developer' });
		} catch {
			// Non-fatal: assignment selector shows empty fallback if list fails.
			globalDevelopers = [];
		} finally {
			loadingDevelopers = false;
		}
	}

	/** Reloads members (and Owner developer pool) whenever the project ID changes. */
	$effect(() => {
		const _projectId = project.id;
		const _owner = isOwner;
		void _projectId;
		void _owner;
		selectedDeveloperId = '';
		void loadMembers();
		void loadGlobalDevelopers();
	});

	/** Refreshes the member roster live when another admin approves a client for this project. */
	$effect(() => {
		const pid = project.id;
		return untrack(() =>
			realtimeStore.onEvent('access_request.updated', (ev) => {
				const payload = ev.payload as WSAccessRequestSyncPayload | undefined;
				const targetProjectId = payload?.project_id || ev.project_id;
				if (targetProjectId !== pid || payload?.status !== 'approved') {
					return;
				}
				void loadMembers(true);
				onMembershipChanged?.();
			})
		);
	});

	/** Assigns the selected global Developer to this active project. */
	async function handleAssignDeveloper(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (!isOwner || isArchived || !selectedDeveloperId || assigning) {
			return;
		}
		assigning = true;
		try {
			const added = await projectsStore.assignDeveloper(project.id, selectedDeveloperId);
			members = [...members.filter((m) => m.user_id !== added.user_id), added];
			selectedDeveloperId = '';
			toast.success(`${added.full_name} assigned as Developer.`);
			onMembershipChanged?.();
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to assign developer right now.'
			);
		} finally {
			assigning = false;
		}
	}

	/** Opens the AlertDialog confirmation for removing a non-owner member. */
	function promptRemoveMember(member: ProjectMember): void {
		memberPendingRemoval = member;
		removeDialogOpen = true;
	}

	/** Executes soft-removal for the confirmed member. */
	async function confirmRemoveMember(): Promise<void> {
		const target = memberPendingRemoval;
		if (!target || removing) return;
		removing = true;
		try {
			await projectsStore.removeMember(project.id, target.user_id);
			members = members.filter((m) => m.user_id !== target.user_id);
			removeDialogOpen = false;
			memberPendingRemoval = null;
			toast.success(`${target.full_name} removed from project.`);
			onMembershipChanged?.();
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to remove member right now.'
			);
		} finally {
			removing = false;
		}
	}
</script>

<div class="mx-auto max-w-4xl space-y-6 px-4 py-6 md:px-6">
	<PendingAccessRequestsCard
		{project}
		onApproved={() => {
			void loadMembers();
			onMembershipChanged?.();
		}}
	/>

	{#if isOwner}
		<Card>
			<CardHeader>
				<CardTitle>Assign Developer</CardTitle>
				<CardDescription>
					Add an existing platform Developer to collaborate on this project. Promote users on the
					<a href="/admin/team" class="font-medium text-foreground underline underline-offset-4">
						Team &amp; Developers
					</a>
					page first if needed.
				</CardDescription>
			</CardHeader>
			<CardContent>
				{#if isArchived}
					<div
						class="flex items-center gap-2 rounded-md border border-border bg-muted px-3 py-2.5 text-body-sm text-muted-foreground"
					>
						<Archive class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						<span>Unarchive this project to assign developers or modify memberships.</span>
					</div>
				{:else if loadingDevelopers}
					<Skeleton class="h-9 w-full max-w-md" />
				{:else if assignableDevelopers.length === 0}
					<p class="text-body-sm text-muted-foreground">
						All current Developers are already assigned to this project (or none have been promoted
						yet).
					</p>
				{:else}
					<form
						onsubmit={handleAssignDeveloper}
						class="flex flex-col gap-3 sm:flex-row sm:items-end"
					>
						<div class="flex-1 space-y-1.5">
							<Label for="assign-developer-select">Select Developer</Label>
							<select
								id="assign-developer-select"
								bind:value={selectedDeveloperId}
								disabled={assigning}
								class="flex h-9 w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50"
							>
								<option value="">Choose a developer…</option>
								{#each assignableDevelopers as dev (dev.id)}
									<option value={dev.id}>{dev.full_name} ({dev.email})</option>
								{/each}
							</select>
						</div>
						<Button type="submit" disabled={!selectedDeveloperId || assigning}>
							<UserPlus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
							<span>{assigning ? 'Assigning…' : 'Assign Developer'}</span>
						</Button>
					</form>
				{/if}
			</CardContent>
		</Card>
	{/if}

	<Card>
		<CardHeader>
			<div class="flex items-center justify-between gap-2">
				<div>
					<CardTitle>Project Members</CardTitle>
					<CardDescription>
						Active Owners, Developers, and approved Clients with access to this workspace.
					</CardDescription>
				</div>
				<span
					class="tabular-nums inline-flex items-center gap-1 rounded-md border border-border bg-muted px-2 py-0.5 text-caption text-muted-foreground"
				>
					<Users class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
					{members.length}
				</span>
			</div>
		</CardHeader>
		<CardContent>
			{#if loadingMembers}
				<div class="space-y-3" aria-busy="true">
					<Skeleton class="h-14 w-full" />
					<Skeleton class="h-14 w-full" />
				</div>
			{:else if loadError}
				<div
					role="alert"
					class="flex items-center justify-between gap-3 rounded-md border border-border bg-muted px-4 py-3 text-body-sm"
				>
					<span class="text-foreground">{loadError}</span>
					<Button variant="outline" size="sm" onclick={() => void loadMembers()}>Retry</Button>
				</div>
			{:else if members.length === 0}
				<p class="py-6 text-center text-body-sm text-muted-foreground">
					No active members found for this project.
				</p>
			{:else}
				<ul class="divide-y divide-border" data-slot="members-list">
					{#each members as member (member.id)}
						<li class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
							<div class="flex min-w-0 items-center gap-3">
								<Avatar class="h-9 w-9 shrink-0">
									{#if member.avatar_url}
										<AvatarImage
											src={member.avatar_url}
											alt={member.full_name}
											referrerpolicy="no-referrer"
										/>
									{/if}
									<AvatarFallback>{getInitials(member.full_name)}</AvatarFallback>
								</Avatar>
								<div class="min-w-0">
									<div class="flex flex-wrap items-center gap-2">
										<p class="truncate text-body font-medium text-foreground">{member.full_name}</p>
										<span
											class={cn(
												'inline-flex items-center rounded-sm border px-1.5 py-px text-[11px] font-medium',
												ROLE_BADGE_CLASSES[member.role]
											)}
										>
											{USER_ROLE_LABELS[member.role]}
										</span>
									</div>
									<p class="truncate text-body-sm text-muted-foreground">
										{member.email}
										{#if member.joined_at}
											<span class="mx-1">·</span>
											<span class="tabular-nums">Joined {formatJoinedDate(member.joined_at)}</span>
										{/if}
									</p>
								</div>
							</div>

							{#if isOwner && member.role !== 'owner' && member.global_role !== 'owner'}
								<Button
									variant="outline"
									size="sm"
									disabled={isArchived}
									onclick={() => promptRemoveMember(member)}
									aria-label={`Remove ${member.full_name}`}
									title={isArchived ? 'Archived projects are read-only' : `Remove ${member.full_name}`}
								>
									<UserMinus class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
									<span>Remove</span>
								</Button>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</CardContent>
	</Card>
</div>

<AlertDialog bind:open={removeDialogOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Remove project member?</AlertDialogTitle>
			<AlertDialogDescription>
				{#if memberPendingRemoval}
					Removing <strong>{memberPendingRemoval.full_name}</strong> immediately revokes their access
					to <strong>{project.name}</strong>. Their historical requests, comments, and chat messages
					will remain preserved.
				{/if}
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={removing}>Cancel</AlertDialogCancel>
			<AlertDialogAction variant="destructive" disabled={removing} onclick={confirmRemoveMember}>
				{removing ? 'Removing…' : 'Remove Member'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
