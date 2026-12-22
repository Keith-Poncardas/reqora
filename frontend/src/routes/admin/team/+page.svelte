<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import Lock from '@lucide/svelte/icons/lock';
	import Search from '@lucide/svelte/icons/search';
	import Shield from '@lucide/svelte/icons/shield';
	import UserMinus from '@lucide/svelte/icons/user-minus';
	import UserPlus from '@lucide/svelte/icons/user-plus';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import WorkspaceChrome from '$lib/components/projects/WorkspaceChrome.svelte';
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
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { authStore } from '$lib/stores/auth.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { USER_ROLE_LABELS, type PlatformUser, type UserRole } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Role badge classes matching docs/design/design-system.md Section 3.3. */
	const ROLE_BADGE_CLASSES: Record<UserRole, string> = {
		owner: 'border-border bg-primary/10 text-foreground',
		developer:
			'border-[var(--status-in-progress-border)] bg-[var(--status-in-progress-bg)] text-[var(--status-in-progress-text)]',
		client: 'border-border bg-muted text-muted-foreground'
	};

	type RoleFilter = 'all' | UserRole;

	const ROLE_FILTERS: { id: RoleFilter; label: string }[] = [
		{ id: 'all', label: 'All' },
		{ id: 'owner', label: 'Owner' },
		{ id: 'developer', label: 'Developers' },
		{ id: 'client', label: 'Clients' }
	];

	/** Debounce window (ms) preventing per-keystroke API storms while typing. */
	const SEARCH_DEBOUNCE_MS = 300;

	let users = $state<PlatformUser[]>([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);
	let roleFilter = $state<RoleFilter>('all');
	let searchQuery = $state('');
	let lastFetchedRole = $state<RoleFilter | null>(null);
	let lastFetchedQuery = $state<string | null>(null);

	let busyUserId = $state<string | null>(null);
	let userPendingDemotion = $state<PlatformUser | null>(null);
	let demoteDialogOpen = $state(false);

	let debounceTimer: ReturnType<typeof setTimeout> | null = null;
	let requestSeq = 0;

	const isOwner = $derived(authStore.user?.global_role === 'owner');
	const trimmedSearch = $derived(searchQuery.trim());
	const hasPendingSearchChange = $derived(
		lastFetchedQuery !== null && trimmedSearch !== lastFetchedQuery
	);

	/** Derives 1–2 uppercase initials for read-only AvatarFallback. */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/** Cancels any pending search debounce timer. */
	function clearSearchDebounce(): void {
		if (debounceTimer !== null) {
			clearTimeout(debounceTimer);
			debounceTimer = null;
		}
	}

	/**
	 * Loads registered platform users for an explicit `(role, query)` pair.
	 * Skips redundant fetches when the exact same filter/query was already loaded
	 * (unless `force` is true) and drops stale out-of-order responses.
	 *
	 * @param role - Role filter to apply.
	 * @param rawQuery - Search text to trim and send.
	 * @param force - When true, bypasses duplicate-query deduplication (e.g. Retry).
	 */
	async function loadUsers(role: RoleFilter, rawQuery: string, force = false): Promise<void> {
		if (!isOwner) {
			loading = false;
			return;
		}

		const normalizedQuery = rawQuery.trim();
		if (!force && lastFetchedRole === role && lastFetchedQuery === normalizedQuery) {
			return;
		}

		const seq = ++requestSeq;
		loading = true;
		loadError = null;
		try {
			const fetched = await projectsStore.fetchPlatformUsers({
				role,
				q: normalizedQuery
			});
			if (seq !== requestSeq) {
				return;
			}
			users = fetched;
			lastFetchedRole = role;
			lastFetchedQuery = normalizedQuery;
		} catch (err) {
			if (seq !== requestSeq) {
				return;
			}
			loadError =
				err instanceof ApiError
					? err.message
					: 'Unable to load platform users right now. Please try again.';
		} finally {
			if (seq === requestSeq) {
				loading = false;
			}
		}
	}

	/**
	 * Hydrates the initial user roster once when Owner authentication is ready.
	 * Uses untrack() so changes to searchQuery or roleFilter never re-run this
	 * bootstrap effect on every keystroke.
	 */
	$effect(() => {
		const authStatus = authStore.status;
		const ownerReady = isOwner;
		if (authStatus === 'authenticated') {
			untrack(() => {
				if (!ownerReady) {
					loading = false;
					return;
				}
				if (lastFetchedRole === null) {
					void loadUsers(roleFilter, searchQuery, true);
				}
			});
		}
	});

	/**
	 * Debounces live search input (300ms) after initial hydration so fast typing
	 * triggers at most one request and never spams the backend per keystroke.
	 */
	$effect(() => {
		const query = trimmedSearch;
		const hydrated = lastFetchedQuery !== null;
		const changed = hydrated && query !== lastFetchedQuery;

		clearSearchDebounce();
		if (!isOwner || !changed) {
			return;
		}

		const activeRole = untrack(() => roleFilter);
		debounceTimer = setTimeout(() => {
			debounceTimer = null;
			void loadUsers(activeRole, query);
		}, SEARCH_DEBOUNCE_MS);

		return () => {
			clearSearchDebounce();
		};
	});

	/** Switches role filter and refreshes only when the selected filter actually changes. */
	function handleSelectRoleFilter(next: RoleFilter): void {
		if (next === roleFilter && lastFetchedRole === next && !hasPendingSearchChange) {
			return;
		}
		clearSearchDebounce();
		roleFilter = next;
		void loadUsers(next, searchQuery);
	}

	/** Submits search immediately only when the trimmed query differs from the loaded query. */
	function handleSearchSubmit(event: SubmitEvent): void {
		event.preventDefault();
		clearSearchDebounce();
		if (!hasPendingSearchChange) {
			return;
		}
		void loadUsers(roleFilter, searchQuery);
	}

	/** Promotes a registered Client user to global Developer. */
	async function handlePromote(target: PlatformUser): Promise<void> {
		if (busyUserId) return;
		busyUserId = target.id;
		try {
			const res = await projectsStore.updateUserGlobalRole(target.id, 'developer');
			users = users.map((u) => (u.id === res.user.id ? res.user : u));
			toast.success(`${res.user.full_name} promoted to Developer.`);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to promote user right now.'
			);
		} finally {
			busyUserId = null;
		}
	}

	/** Opens the AlertDialog warning before demoting a Developer back to Client. */
	function promptDemote(target: PlatformUser): void {
		userPendingDemotion = target;
		demoteDialogOpen = true;
	}

	/** Executes Developer -> Client demotion, revoking active developer project assignments. */
	async function confirmDemote(): Promise<void> {
		const target = userPendingDemotion;
		if (!target || busyUserId) return;
		busyUserId = target.id;
		try {
			const res = await projectsStore.updateUserGlobalRole(target.id, 'client');
			users = users.map((u) => (u.id === res.user.id ? res.user : u));
			demoteDialogOpen = false;
			userPendingDemotion = null;
			const suffix =
				res.revoked_project_count > 0
					? ` Revoked ${res.revoked_project_count} developer project ${res.revoked_project_count === 1 ? 'assignment' : 'assignments'}.`
					: '';
			toast.success(`${res.user.full_name} demoted to Client.${suffix}`);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to demote developer right now.'
			);
		} finally {
			busyUserId = null;
		}
	}
</script>

<svelte:head>
	<title>Team &amp; Developers — Reqora</title>
</svelte:head>

<WorkspaceChrome title="Team & Developers" activeAdminNav="team">
	{#if authStore.user && !isOwner}
		<div class="mx-auto flex max-w-md flex-col items-center px-4 py-16 text-center">
			<div
				class="flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
			>
				<Lock class="h-6 w-6" strokeWidth={1.75} aria-hidden="true" />
			</div>
			<h2 class="mt-4 text-heading-lg text-foreground">Owner access required</h2>
			<p class="mt-1.5 text-body-sm text-muted-foreground">
				Only the platform Owner can manage global Developer accounts.
			</p>
			<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
				Back to Workspace
			</Button>
		</div>
	{:else if authStore.user}
		<div class="mx-auto w-full max-w-6xl space-y-6 px-4 py-6 sm:px-6 lg:px-8">
			<Card>
				<CardHeader>
					<CardTitle>Platform Users &amp; Developer Roles</CardTitle>
					<CardDescription>
						Users appear here automatically after signing in with Google. Promote trusted teammates
						to Developer to assign them to projects.
					</CardDescription>
				</CardHeader>
				<CardContent class="space-y-4">
					<!-- Search & Role filter bar -->
					<div class="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
						<div
							class="flex shrink-0 flex-wrap items-center gap-1.5"
							role="group"
							aria-label="Filter by role"
						>
							{#each ROLE_FILTERS as filter (filter.id)}
								<button
									type="button"
									onclick={() => handleSelectRoleFilter(filter.id)}
									aria-pressed={roleFilter === filter.id}
									class={cn(
										'inline-flex h-9 shrink-0 cursor-pointer items-center whitespace-nowrap rounded-md border px-3 text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
										roleFilter === filter.id
											? 'border-foreground/30 bg-muted font-medium text-foreground'
											: 'border-border bg-background text-muted-foreground hover:bg-accent hover:text-accent-foreground'
									)}
								>
									{filter.label}
								</button>
							{/each}
						</div>

						<form onsubmit={handleSearchSubmit} class="w-full md:w-72 md:shrink-0">
							<div
								class="flex h-9 w-full items-center gap-2 rounded-md border border-input bg-background px-3 transition-colors duration-100 focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring"
							>
								<Search
									class="h-4 w-4 shrink-0 text-muted-foreground"
									strokeWidth={1.75}
									aria-hidden="true"
								/>
								<input
									type="search"
									bind:value={searchQuery}
									placeholder="Search name or email…"
									aria-label="Search platform users"
									class="h-full w-full min-w-0 bg-transparent text-sm text-foreground outline-none placeholder:text-muted-foreground"
								/>
							</div>
						</form>
					</div>

					{#if loading}
						<div class="space-y-3" aria-busy="true">
							<Skeleton class="h-14 w-full" />
							<Skeleton class="h-14 w-full" />
							<Skeleton class="h-14 w-full" />
						</div>
					{:else if loadError}
						<div
							role="alert"
							class="flex items-center justify-between gap-3 rounded-md border border-border bg-muted px-4 py-3 text-body-sm"
						>
							<span class="text-foreground">{loadError}</span>
							<Button
								variant="outline"
								size="sm"
								onclick={() => void loadUsers(roleFilter, searchQuery, true)}
							>
								Retry
							</Button>
						</div>
					{:else if users.length === 0}
						<p class="py-8 text-center text-body-sm text-muted-foreground">
							No registered users match your current filter.
						</p>
					{:else}
						<ul class="divide-y divide-border" data-slot="platform-users-list">
							{#each users as account (account.id)}
								<li class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
									<div class="flex min-w-0 items-center gap-3">
										<Avatar class="h-9 w-9 shrink-0">
											{#if account.avatar_url}
												<AvatarImage
													src={account.avatar_url}
													alt={account.full_name}
													referrerpolicy="no-referrer"
												/>
											{/if}
											<AvatarFallback>{getInitials(account.full_name)}</AvatarFallback>
										</Avatar>
										<div class="min-w-0">
											<div class="flex flex-wrap items-center gap-2">
												<p class="truncate text-body font-medium text-foreground">
													{account.full_name}
												</p>
												<span
													class={cn(
														'inline-flex items-center rounded-sm border px-1.5 py-px text-[11px] font-medium',
														ROLE_BADGE_CLASSES[account.global_role]
													)}
												>
													{USER_ROLE_LABELS[account.global_role]}
												</span>
											</div>
											<p class="truncate text-body-sm text-muted-foreground">
												{account.email}
												<span class="mx-1">·</span>
												<span class="tabular-nums">
													{account.assigned_project_count}
													{account.assigned_project_count === 1 ? 'project' : 'projects'}
												</span>
											</p>
										</div>
									</div>

									<div class="flex shrink-0 items-center gap-2">
										{#if account.global_role === 'owner'}
											<span
												class="inline-flex items-center gap-1 text-caption text-muted-foreground"
											>
												<Shield class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
												Platform Owner
											</span>
										{:else if account.global_role === 'client'}
											<Button
												variant="outline"
												size="sm"
												disabled={busyUserId === account.id}
												onclick={() => void handlePromote(account)}
											>
												<UserPlus class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
												<span>
													{busyUserId === account.id ? 'Promoting…' : 'Promote to Developer'}
												</span>
											</Button>
										{:else if account.global_role === 'developer'}
											<Button
												variant="outline"
												size="sm"
												disabled={busyUserId === account.id}
												onclick={() => promptDemote(account)}
											>
												<UserMinus class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
												<span>Demote to Client</span>
											</Button>
										{/if}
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

<AlertDialog bind:open={demoteDialogOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Demote Developer to Client?</AlertDialogTitle>
			<AlertDialogDescription>
				{#if userPendingDemotion}
					Demoting <strong>{userPendingDemotion.full_name}</strong> to Client will immediately
					revoke all of their active Developer project assignments while preserving their historical
					activity.
				{/if}
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={busyUserId !== null}>Cancel</AlertDialogCancel>
			<AlertDialogAction
				variant="destructive"
				disabled={busyUserId !== null}
				onclick={confirmDemote}
			>
				{busyUserId !== null ? 'Demoting…' : 'Demote to Client'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
