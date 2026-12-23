<script lang="ts">
	import Archive from '@lucide/svelte/icons/archive';
	import Compass from '@lucide/svelte/icons/compass';
	import FolderKanban from '@lucide/svelte/icons/folder-kanban';
	import Plus from '@lucide/svelte/icons/plus';
	import Settings from '@lucide/svelte/icons/settings';
	import Users from '@lucide/svelte/icons/users';
	import { goto } from '$app/navigation';
	import WorkspaceChrome from '$lib/components/projects/WorkspaceChrome.svelte';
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
	import { isClientOnboardingIncomplete } from '$lib/stores/onboarding.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { USER_ROLE_LABELS } from '$lib/types/domain';
	import { workspaceCardTitleClass } from '$lib/utils/projectName';

	let createProjectOpen = $state(false);
	let settingsOpen = $state(false);

	const isOwner = $derived(authStore.user?.global_role === 'owner');
	const showClientOrientationTip = $derived(isClientOnboardingIncomplete(authStore.user));
</script>

<svelte:head>
	<title>Workspace — Reqora</title>
</svelte:head>

<WorkspaceChrome
	title="Workspace"
	bind:createProjectOpen
	bind:settingsOpen
	primaryActionLabel={isOwner ? 'New Project' : undefined}
	onPrimaryAction={isOwner ? () => (createProjectOpen = true) : undefined}
>
	{#if authStore.user}
		<div class="mx-auto w-full max-w-6xl px-4 py-8 sm:px-6 lg:px-8">
			{#if projectsStore.loading && !projectsStore.loaded}
				<div class="grid gap-5 sm:grid-cols-2 lg:grid-cols-3" aria-busy="true">
					<Skeleton class="h-36 w-full" />
					<Skeleton class="h-36 w-full" />
					<Skeleton class="h-36 w-full" />
				</div>
			{:else if projectsStore.error && projectsStore.projects.length === 0}
				<div
					role="alert"
					class="mx-auto flex w-full max-w-md flex-col items-center px-4 py-16 text-center"
				>
					<p class="text-body-sm text-foreground">{projectsStore.error}</p>
					<Button
						variant="outline"
						size="sm"
						class="mt-4"
						onclick={() => void projectsStore.loadProjects({ force: true })}
					>
						Retry
					</Button>
				</div>
			{:else if projectsStore.projects.length === 0}
				<div class="mx-auto flex w-full max-w-xl flex-col items-center justify-center py-16 text-center">
					<div
						class="flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
					>
						<FolderKanban class="h-6 w-6" strokeWidth={1.75} aria-hidden="true" />
					</div>
					<h2 class="mt-4 text-heading-lg text-foreground">
						Welcome, {authStore.user.full_name}
					</h2>
					<p class="mt-1.5 max-w-md text-body-sm text-muted-foreground">
						{#if authStore.user.global_role === 'owner'}
							Create your first project workspace to organize client requests, assign developers,
							and collaborate in real time.
						{:else if authStore.user.global_role === 'developer'}
							You are signed in as {USER_ROLE_LABELS[authStore.user.global_role]}. Projects assigned
							to you by the Owner will appear here and in your sidebar.
						{:else}
							You have no approved projects yet. Open a project invite link shared by your
							developer team to request access.
						{/if}
					</p>
					<div class="mt-6 flex flex-wrap items-center justify-center gap-2">
						{#if isOwner}
							<Button onclick={() => (createProjectOpen = true)}>
								<Plus class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
								<span>Create Project</span>
							</Button>
							<Button variant="outline" onclick={() => void goto('/admin/team')}>
								<Users class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
								<span>Team &amp; Developers</span>
							</Button>
						{/if}
						<Button variant="outline" onclick={() => (settingsOpen = true)}>
							<Settings class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
							<span>Account Settings</span>
						</Button>
					</div>

					{#if showClientOrientationTip}
						<div
							role="status"
							data-slot="client-onboarding-tip"
							class="mt-8 w-full max-w-md rounded-xl border border-border bg-card p-4 text-left"
						>
							<div class="flex items-start gap-3">
								<div
									class="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border bg-muted text-foreground"
								>
									<Compass class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
								</div>
								<div class="space-y-1">
									<p class="text-body-sm font-medium text-foreground">
										New to Reqora? Here is what happens next
									</p>
									<p class="text-caption leading-relaxed text-muted-foreground">
										Once your team approves your project invite link, your project will appear right
										here. The first time you open an active project, a short interactive guide will
										walk you through sending requests and following updates step by step.
									</p>
								</div>
							</div>
						</div>
					{/if}
				</div>
			{:else}
				<div class="mb-6 flex flex-wrap items-center justify-between gap-4">
					<div>
						<h2 class="text-heading-lg text-foreground">Your Projects</h2>
						<p class="mt-1 text-body-sm text-muted-foreground">
							Select a workspace to view its board, chat, and team settings.
						</p>
					</div>
					{#if isOwner}
						<div class="flex items-center gap-2">
							<Button variant="outline" size="sm" onclick={() => void goto('/admin/team')}>
								<Users class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
								<span>Team &amp; Developers</span>
							</Button>
						</div>
					{/if}
				</div>

				<div class="grid gap-5 sm:grid-cols-2 lg:grid-cols-3">
					{#each projectsStore.projects as proj (proj.id)}
						<a
							href={`/projects/${encodeURIComponent(proj.id)}`}
							class="group block rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
						>
							<Card
								class="flex h-full flex-col justify-between transition-colors duration-100 group-hover:border-foreground/30"
							>
								<CardHeader class="space-y-1.5 pb-3">
									<div class="flex items-start justify-between gap-2">
										<CardTitle title={proj.name} class={workspaceCardTitleClass(proj.name)}>
											{proj.name}
										</CardTitle>
										{#if proj.archived_at !== null}
											<Badge variant="secondary" class="shrink-0 gap-1">
												<Archive class="h-3 w-3" strokeWidth={1.75} aria-hidden="true" />
												Archived
											</Badge>
										{/if}
									</div>
									<CardDescription class="line-clamp-2 min-h-[2.5rem]">
										{proj.description || 'No description added yet.'}
									</CardDescription>
								</CardHeader>
								<CardContent class="flex items-center justify-between pt-2 text-caption text-muted-foreground">
									<span class="tabular-nums inline-flex items-center gap-1.5">
										<Users class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
										{proj.member_count} {proj.member_count === 1 ? 'member' : 'members'}
									</span>
									<span>{USER_ROLE_LABELS[proj.my_role]}</span>
								</CardContent>
							</Card>
						</a>
					{/each}
				</div>
			{/if}
		</div>
	{/if}
</WorkspaceChrome>
