<script lang="ts">
	import Archive from '@lucide/svelte/icons/archive';
	import ArchiveRestore from '@lucide/svelte/icons/archive-restore';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import ProjectInviteCard from '$lib/components/invites/ProjectInviteCard.svelte';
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
	import { Button } from '$lib/components/ui/button';
	import {
		Card,
		CardContent,
		CardDescription,
		CardFooter,
		CardHeader,
		CardTitle
	} from '$lib/components/ui/card';
	import {
		Dialog,
		DialogContent,
		DialogDescription,
		DialogFooter,
		DialogHeader,
		DialogTitle
	} from '$lib/components/ui/dialog';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Textarea } from '$lib/components/ui/textarea';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import type { Project } from '$lib/types/domain';
	import { applyTitleCaseToInput, normalizeProjectName } from '$lib/utils/projectName';

	const MAX_NAME_LENGTH = 120;
	const MAX_DESCRIPTION_LENGTH = 2000;

	/** Props accepted by the Owner-only ProjectSettingsPanel. */
	interface Props {
		/** Current project being configured. */
		project: Project;
		/** Callback invoked after a project update, archive, or unarchive succeeds. */
		onUpdated?: (project: Project) => void;
		/** Callback invoked after permanent archived project deletion succeeds. */
		onDeleted?: (projectId: string) => void;
	}

	let { project, onUpdated, onDeleted }: Props = $props();

	let name = $state('');
	let description = $state('');
	let saving = $state(false);
	let saveError = $state<string | null>(null);

	let archiveConfirmOpen = $state(false);
	let archiving = $state(false);

	let deleteDialogOpen = $state(false);
	let confirmName = $state('');
	let deleting = $state(false);
	let deleteError = $state<string | null>(null);

	const isArchived = $derived(project.archived_at !== null);
	const isDirty = $derived(
		name.trim() !== project.name || description.trim() !== project.description
	);
	const canConfirmDelete = $derived(isArchived && confirmName.trim() === project.name);

	/** Synchronizes local form state when switching projects or after server updates. */
	$effect(() => {
		name = project.name;
		description = project.description;
		saveError = null;
	});

	/**
	 * Formats the project name input into real-time Title Case while preserving
	 * caret position and spacing during typing.
	 *
	 * @param event - Native input event from the settings project name field.
	 */
	function handleNameInput(event: Event): void {
		name = applyTitleCaseToInput(event.currentTarget as HTMLInputElement);
	}

	/**
	 * Saves project name and description changes via `PATCH /api/projects/{id}`.
	 *
	 * @param event - Form submit event.
	 */
	async function handleSaveDetails(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (isArchived || saving) return;

		const normalizedName = normalizeProjectName(name);
		const trimmedDesc = description.trim();
		if (normalizedName.length === 0) {
			saveError = 'Project name is required.';
			return;
		}
		if (normalizedName.length > MAX_NAME_LENGTH) {
			saveError = `Project name must be ${MAX_NAME_LENGTH} characters or fewer.`;
			return;
		}
		if (trimmedDesc.length > MAX_DESCRIPTION_LENGTH) {
			saveError = `Project description must be ${MAX_DESCRIPTION_LENGTH} characters or fewer.`;
			return;
		}

		name = normalizedName;
		saveError = null;
		saving = true;
		try {
			const updated = await projectsStore.updateProject(project.id, {
				name: normalizedName,
				description: trimmedDesc
			});
			toast.success('Project settings updated.');
			onUpdated?.(updated);
		} catch (err) {
			const msg =
				err instanceof ApiError ? err.message : 'Unable to save project settings right now.';
			saveError = msg;
			toast.error(msg);
		} finally {
			saving = false;
		}
	}

	/** Archives the active project into read-only mode. */
	async function handleArchive(): Promise<void> {
		if (archiving) return;
		archiving = true;
		try {
			const updated = await projectsStore.archiveProject(project.id);
			archiveConfirmOpen = false;
			toast.success(`"${updated.name}" is now archived and read-only.`);
			onUpdated?.(updated);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to archive project right now.'
			);
		} finally {
			archiving = false;
		}
	}

	/** Restores an archived project back to active status. */
	async function handleUnarchive(): Promise<void> {
		if (archiving) return;
		archiving = true;
		try {
			const updated = await projectsStore.unarchiveProject(project.id);
			toast.success(`"${updated.name}" restored to active.`);
			onUpdated?.(updated);
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to unarchive project right now.'
			);
		} finally {
			archiving = false;
		}
	}

	/** Opens the gated typed-name deletion confirmation dialog (archived only). */
	function openDeleteDialog(): void {
		if (!isArchived) return;
		confirmName = '';
		deleteError = null;
		deleteDialogOpen = true;
	}

	/** Executes gated hard-delete after exact typed project name match. */
	async function handleDeleteProject(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (!canConfirmDelete || deleting) return;

		deleting = true;
		deleteError = null;
		try {
			const deletedId = project.id;
			const deletedName = project.name;
			await projectsStore.deleteArchivedProject(deletedId, confirmName.trim());
			deleteDialogOpen = false;
			toast.success(`Project "${deletedName}" permanently deleted.`);
			onDeleted?.(deletedId);
		} catch (err) {
			const msg =
				err instanceof ApiError ? err.message : 'Unable to delete project right now.';
			deleteError = msg;
			toast.error(msg);
		} finally {
			deleting = false;
		}
	}
</script>

<div class="mx-auto max-w-4xl space-y-6 px-4 py-6 md:px-6">
	<!-- General Settings -->
	<Card>
		<form onsubmit={handleSaveDetails} novalidate>
			<CardHeader>
				<CardTitle>General Settings</CardTitle>
				<CardDescription>
					Update this workspace's display name and description.
					{#if isArchived}
						Unarchive the project first to edit these fields.
					{/if}
				</CardDescription>
			</CardHeader>
			<CardContent class="space-y-4">
				<div class="space-y-1.5">
					<div class="flex items-center justify-between">
						<Label for="settings-project-name">Project name</Label>
						<span class="tabular-nums text-caption text-muted-foreground">
							{name.trim().length}/{MAX_NAME_LENGTH}
						</span>
					</div>
					<Input
						id="settings-project-name"
						bind:value={name}
						oninput={handleNameInput}
						maxlength={MAX_NAME_LENGTH}
						disabled={isArchived || saving}
						aria-invalid={saveError ? 'true' : undefined}
					/>
				</div>

				<div class="space-y-1.5">
					<div class="flex items-center justify-between">
						<Label for="settings-project-description">Description</Label>
						<span class="tabular-nums text-caption text-muted-foreground">
							{description.trim().length}/{MAX_DESCRIPTION_LENGTH}
						</span>
					</div>
					<Textarea
						id="settings-project-description"
						bind:value={description}
						rows={4}
						maxlength={MAX_DESCRIPTION_LENGTH}
						disabled={isArchived || saving}
					/>
				</div>

				{#if saveError}
					<p role="alert" class="text-body-sm text-destructive">{saveError}</p>
				{/if}
			</CardContent>
			<CardFooter>
				<Button type="submit" disabled={isArchived || !isDirty || saving}>
					{saving ? 'Saving…' : 'Save Changes'}
				</Button>
			</CardFooter>
		</form>
	</Card>

	<!-- Shareable Client Invite Link -->
	<ProjectInviteCard {project} />

	<!-- Archive / Unarchive Lifecycle -->
	<Card>
		<CardHeader>
			<CardTitle>{isArchived ? 'Restore Project' : 'Archive Project'}</CardTitle>
			<CardDescription>
				{#if isArchived}
					This project is currently read-only. Restoring it re-enables editing, member management,
					requests, and chat.
				{:else}
					Archiving switches this workspace to read-only mode while preserving all requests,
					comments, chat history, and member attribution.
				{/if}
			</CardDescription>
		</CardHeader>
		<CardContent>
			{#if isArchived}
				<Button variant="outline" disabled={archiving} onclick={handleUnarchive}>
					<ArchiveRestore class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					<span>{archiving ? 'Restoring…' : 'Unarchive Project'}</span>
				</Button>
			{:else}
				<Button variant="outline" disabled={archiving} onclick={() => (archiveConfirmOpen = true)}>
					<Archive class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					<span>Archive Project</span>
				</Button>
			{/if}
		</CardContent>
	</Card>

	<!-- Danger Zone: Gated Hard-Delete -->
	<Card class="border-destructive/40">
		<CardHeader>
			<CardTitle class="text-destructive">Danger Zone</CardTitle>
			<CardDescription>
				Permanently delete this project and all of its requests, comments, and chat history.
				Security audit logs are retained automatically.
			</CardDescription>
		</CardHeader>
		<CardContent class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
			<p class="text-body-sm text-muted-foreground">
				{#if isArchived}
					This project is archived and eligible for permanent deletion with typed-name confirmation.
				{:else}
					Active projects cannot be permanently deleted. Archive this project first before deleting.
				{/if}
			</p>
			<Button
				variant="destructive"
				disabled={!isArchived}
				onclick={openDeleteDialog}
				title={!isArchived ? 'Archive this project first before deleting' : 'Delete archived project'}
			>
				<Trash2 class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
				<span>Delete Project</span>
			</Button>
		</CardContent>
	</Card>
</div>

<!-- Archive confirmation AlertDialog -->
<AlertDialog bind:open={archiveConfirmOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Archive "{project.name}"?</AlertDialogTitle>
			<AlertDialogDescription>
				Authorized members will retain full read-only visibility, but all edits, member changes,
				new requests, comments, and chat messages will be disabled until you unarchive the project.
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={archiving}>Cancel</AlertDialogCancel>
			<AlertDialogAction disabled={archiving} onclick={handleArchive}>
				{archiving ? 'Archiving…' : 'Archive Project'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>

<!-- Gated typed-name hard-delete Dialog -->
<Dialog bind:open={deleteDialogOpen}>
	<DialogContent class="max-w-md">
		<DialogHeader>
			<DialogTitle>Delete Archived Project</DialogTitle>
			<DialogDescription>
				This action cannot be undone. Type
				<strong class="font-mono text-foreground">{project.name}</strong>
				below to permanently delete this project.
			</DialogDescription>
		</DialogHeader>

		<form onsubmit={handleDeleteProject} class="space-y-4" novalidate>
			<div class="space-y-1.5">
				<Label for="delete-project-confirm-name">Confirm project name</Label>
				<Input
					id="delete-project-confirm-name"
					bind:value={confirmName}
					placeholder={project.name}
					disabled={deleting}
					autocomplete="off"
				/>
			</div>

			{#if deleteError}
				<p role="alert" class="text-body-sm text-destructive">{deleteError}</p>
			{/if}

			<DialogFooter>
				<Button
					type="button"
					variant="outline"
					disabled={deleting}
					onclick={() => (deleteDialogOpen = false)}
				>
					Cancel
				</Button>
				<Button type="submit" variant="destructive" disabled={!canConfirmDelete || deleting}>
					{deleting ? 'Deleting…' : 'Delete Project Permanently'}
				</Button>
			</DialogFooter>
		</form>
	</DialogContent>
</Dialog>
