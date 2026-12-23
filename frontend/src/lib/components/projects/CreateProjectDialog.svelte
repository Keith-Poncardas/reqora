<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import { Button } from '$lib/components/ui/button';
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

	/** Maximum character lengths matching PostgreSQL chk_projects_* constraints. */
	const MAX_NAME_LENGTH = 120;
	const MAX_DESCRIPTION_LENGTH = 2000;

	/** Props accepted by the Owner-only CreateProjectDialog modal. */
	interface Props {
		/** Controls modal visibility (bindable). */
		open?: boolean;
		/** Optional callback invoked with the newly created project after success. */
		onCreated?: (project: Project) => void;
	}

	let { open = $bindable(false), onCreated }: Props = $props();

	let name = $state('');
	let description = $state('');
	let submitting = $state(false);
	let validationError = $state<string | null>(null);

	const trimmedNameLength = $derived(normalizeProjectName(name).length);
	const descriptionLength = $derived(description.trim().length);

	/**
	 * Formats the project name input into real-time Title Case while preserving
	 * caret position and intermediate/trailing spaces during typing.
	 *
	 * @param event - Native input event from the project name field.
	 */
	function handleNameInput(event: Event): void {
		name = applyTitleCaseToInput(event.currentTarget as HTMLInputElement);
	}

	/** Resets form fields whenever the modal opens fresh. */
	$effect(() => {
		if (open) {
			name = '';
			description = '';
			validationError = null;
		}
	});

	/**
	 * Validates input bounds and submits `POST /api/projects` via {@link projectsStore}.
	 *
	 * @param event - Form submission event.
	 */
	async function handleSubmit(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (submitting) {
			return;
		}

		const normalizedName = normalizeProjectName(name);
		const trimmedDescription = description.trim();
		if (normalizedName.length === 0) {
			validationError = 'Project name is required.';
			return;
		}
		if (normalizedName.length > MAX_NAME_LENGTH) {
			validationError = `Project name must be ${MAX_NAME_LENGTH} characters or fewer.`;
			return;
		}
		if (trimmedDescription.length > MAX_DESCRIPTION_LENGTH) {
			validationError = `Project description must be ${MAX_DESCRIPTION_LENGTH} characters or fewer.`;
			return;
		}

		name = normalizedName;
		validationError = null;
		submitting = true;
		try {
			const created = await projectsStore.createProject({
				name: normalizedName,
				description: trimmedDescription
			});
			open = false;
			toast.success(`Project "${created.name}" created.`);
			onCreated?.(created);
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to create project right now. Please try again.';
			validationError = message;
			toast.error(message);
		} finally {
			submitting = false;
		}
	}
</script>

<Dialog bind:open>
	<DialogContent class="max-w-lg">
		<DialogHeader>
			<DialogTitle>Create Project</DialogTitle>
			<DialogDescription>
				Set up an isolated workspace with its own members, requests, and group chat.
			</DialogDescription>
		</DialogHeader>

		<form onsubmit={handleSubmit} class="space-y-4" novalidate>
			<div class="space-y-1.5">
				<div class="flex items-center justify-between">
					<Label for="create-project-name">Project name</Label>
					<span class="tabular-nums text-caption text-muted-foreground">
						{trimmedNameLength}/{MAX_NAME_LENGTH}
					</span>
				</div>
				<Input
					id="create-project-name"
					bind:value={name}
					oninput={handleNameInput}
					placeholder="e.g. Inventory System"
					maxlength={MAX_NAME_LENGTH}
					required
					disabled={submitting}
					aria-invalid={validationError ? 'true' : undefined}
				/>
			</div>

			<div class="space-y-1.5">
				<div class="flex items-center justify-between">
					<Label for="create-project-description">Description</Label>
					<span class="tabular-nums text-caption text-muted-foreground">
						{descriptionLength}/{MAX_DESCRIPTION_LENGTH}
					</span>
				</div>
				<Textarea
					id="create-project-description"
					bind:value={description}
					placeholder="Short overview of this client project (optional)"
					rows={3}
					maxlength={MAX_DESCRIPTION_LENGTH}
					disabled={submitting}
				/>
			</div>

			{#if validationError}
				<p role="alert" class="text-body-sm text-destructive">{validationError}</p>
			{/if}

			<DialogFooter>
				<Button type="button" variant="outline" disabled={submitting} onclick={() => (open = false)}>
					Cancel
				</Button>
				<Button type="submit" disabled={submitting}>
					{submitting ? 'Creating…' : 'Create Project'}
				</Button>
			</DialogFooter>
		</form>
	</DialogContent>
</Dialog>
