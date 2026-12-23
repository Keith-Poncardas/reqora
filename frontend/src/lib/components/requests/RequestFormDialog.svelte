<script lang="ts">
	import { untrack } from 'svelte';
	import Bug from '@lucide/svelte/icons/bug';
	import CircleDot from '@lucide/svelte/icons/circle-dot';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import TrendingUp from '@lucide/svelte/icons/trending-up';
	import Wrench from '@lucide/svelte/icons/wrench';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import SafeMarkdown from '$lib/components/requests/SafeMarkdown.svelte';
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
	import { onboardingStore } from '$lib/stores/onboarding.svelte';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import {
		REQUEST_TYPE_LABELS,
		REQUEST_TYPES,
		type ProjectRequest,
		type RequestType
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';
	import { MAX_REFERENCE_URL_LENGTH, validateReferenceUrl } from '$lib/utils/markdown';

	/** Field length caps matching PostgreSQL chk_requests_* constraints. */
	const MAX_TITLE_LENGTH = 200;
	const MAX_DESCRIPTION_LENGTH = 10000;

	/**
	 * Accessible Create / Edit Request modal for Reqora.
	 *
	 * Hard Domain Invariants:
	 * - Never renders priority, urgency, or severity fields.
	 * - Never renders file or image upload inputs in v1.
	 */
	interface Props {
		/** Controls modal visibility (bindable). */
		open?: boolean;
		/** Target active project UUID. */
		projectId: string;
		/** Existing Submitted request to edit, or null for creating a new request. */
		editingRequest?: ProjectRequest | null;
		/** Optional callback fired after successful create or edit. */
		onSaved?: (saved: ProjectRequest) => void;
	}

	let { open = $bindable(false), projectId, editingRequest = null, onSaved }: Props = $props();

	let title = $state('');
	let description = $state('');
	let requestType = $state<RequestType>('bug_report');
	let referenceUrl = $state('');
	let descriptionTab = $state<'write' | 'preview'>('write');
	let submitting = $state(false);
	let formError = $state<string | null>(null);
	let urlError = $state<string | null>(null);

	const isEditMode = $derived(editingRequest !== null);
	const trimmedTitleLength = $derived(title.trim().length);
	const trimmedDescriptionLength = $derived(description.trim().length);

	/** Hydrates or resets form fields whenever the modal transitions to open. */
	$effect(() => {
		const isOpen = open;
		const target = editingRequest;
		if (isOpen) {
			untrack(() => {
				title = target?.title ?? '';
				description = target?.description ?? '';
				requestType = target?.request_type ?? 'bug_report';
				referenceUrl = target?.reference_url ?? '';
				descriptionTab = 'write';
				formError = null;
				urlError = null;
			});
		}
	});

	/** Validates the reference URL field inline whenever blurred or edited after an error. */
	function handleUrlInput(): void {
		if (!urlError && referenceUrl.trim().length === 0) {
			return;
		}
		const check = validateReferenceUrl(referenceUrl);
		urlError = check.valid ? null : check.error;
	}

	/**
	 * Validates all fields client-side and submits create (`POST`) or edit
	 * (`PATCH`) via {@link requestsStore}.
	 *
	 * @param event - Form submission event.
	 */
	async function handleSubmit(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (submitting) {
			return;
		}

		const trimmedTitle = title.trim();
		const trimmedDesc = description.trim();
		if (trimmedTitle.length === 0) {
			formError = 'Request title is required.';
			return;
		}
		if (trimmedTitle.length > MAX_TITLE_LENGTH) {
			formError = `Request title must be ${MAX_TITLE_LENGTH} characters or fewer.`;
			return;
		}
		if (trimmedDesc.length === 0) {
			formError = 'Request description is required.';
			return;
		}
		if (trimmedDesc.length > MAX_DESCRIPTION_LENGTH) {
			formError = `Request description must be ${MAX_DESCRIPTION_LENGTH} characters or fewer.`;
			return;
		}

		const urlCheck = validateReferenceUrl(referenceUrl);
		if (!urlCheck.valid) {
			urlError = urlCheck.error;
			formError = urlCheck.error;
			return;
		}

		urlError = null;
		formError = null;
		submitting = true;

		try {
			const saved = editingRequest
				? await requestsStore.updateRequest(projectId, editingRequest.id, {
						title: trimmedTitle,
						description: trimmedDesc,
						request_type: requestType,
						reference_url: urlCheck.normalized
					})
				: await requestsStore.createRequest(projectId, {
						title: trimmedTitle,
						description: trimmedDesc,
						request_type: requestType,
						reference_url: urlCheck.normalized
					});

			open = false;
			toast.success(isEditMode ? 'Request updated.' : 'Request submitted.');
			onSaved?.(saved);
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: isEditMode
						? 'Unable to update this request right now. Please try again.'
						: 'Unable to submit this request right now. Please try again.';
			formError = message;
			toast.error(message);
		} finally {
			submitting = false;
		}
	}
</script>

<Dialog bind:open>
	<DialogContent
		class="max-w-2xl"
		hideClose={onboardingStore.isMandatoryPhase}
		interactOutsideBehavior={onboardingStore.active ? 'ignore' : 'close'}
		escapeKeydownBehavior={onboardingStore.isMandatoryPhase ? 'ignore' : 'close'}
		trapFocus={!onboardingStore.active}
	>
		<DialogHeader>
			<DialogTitle>{isEditMode ? 'Edit Request' : 'New Request'}</DialogTitle>
			<DialogDescription>
				{isEditMode
					? 'Update your submitted request details while it is still in Submitted status.'
					: 'Share a bug report, feature idea, quick fix, or improvement with your project team.'}
			</DialogDescription>
		</DialogHeader>

		<form onsubmit={handleSubmit} class="space-y-4" novalidate>
			<!-- Request Type Selector (all 6 canonical types; zero priority controls) -->
			<fieldset class="space-y-2" data-tour="request-form-type" disabled={submitting}>
				<legend class="text-body-sm font-medium text-foreground">Request type</legend>
				<div
					role="radiogroup"
					aria-label="Request type"
					class="grid grid-cols-2 gap-2 sm:grid-cols-3"
				>
					{#each REQUEST_TYPES as typeOption (typeOption)}
						<button
							type="button"
							role="radio"
							aria-checked={requestType === typeOption}
							onclick={() => (requestType = typeOption)}
							class={cn(
								'flex min-h-10 cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-left text-body-sm font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
								requestType === typeOption
									? 'border-foreground bg-muted text-foreground'
									: 'border-border bg-background text-muted-foreground hover:bg-accent hover:text-accent-foreground'
							)}
						>
							{#if typeOption === 'bug_report'}
								<Bug class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{:else if typeOption === 'feature_request'}
								<Sparkles class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{:else if typeOption === 'quick_fix'}
								<Wrench class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{:else if typeOption === 'improvement'}
								<TrendingUp class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{:else if typeOption === 'general_concern'}
								<MessageSquare class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{:else}
								<CircleDot class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
							{/if}
							<span class="truncate">{REQUEST_TYPE_LABELS[typeOption]}</span>
						</button>
					{/each}
				</div>
			</fieldset>

			<!-- Title -->
			<div class="space-y-1.5" data-tour="request-form-title">
				<div class="flex items-center justify-between">
					<Label for="request-form-title">Title</Label>
					<span class="tabular-nums text-caption text-muted-foreground">
						{trimmedTitleLength}/{MAX_TITLE_LENGTH}
					</span>
				</div>
				<Input
					id="request-form-title"
					bind:value={title}
					placeholder="Short, clear summary of your request"
					maxlength={MAX_TITLE_LENGTH}
					required
					disabled={submitting}
					aria-invalid={formError && trimmedTitleLength === 0 ? 'true' : undefined}
				/>
			</div>

			<!-- Basic Markdown Description with Safe Write / Preview tabs -->
			<div class="space-y-1.5" data-tour="request-form-description">
				<div class="flex flex-wrap items-center justify-between gap-2">
					<Label for="request-form-description">Description</Label>
					<div class="flex items-center gap-3">
						<div
							role="tablist"
							aria-label="Description editor mode"
							class="inline-flex rounded-md border border-border bg-muted p-0.5"
						>
							<button
								type="button"
								role="tab"
								aria-selected={descriptionTab === 'write'}
								onclick={() => (descriptionTab = 'write')}
								class={cn(
									'cursor-pointer rounded-sm px-2.5 py-1 text-caption transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
									descriptionTab === 'write'
										? 'bg-background text-foreground'
										: 'text-muted-foreground hover:text-foreground'
								)}
							>
								Write
							</button>
							<button
								type="button"
								role="tab"
								aria-selected={descriptionTab === 'preview'}
								onclick={() => (descriptionTab = 'preview')}
								class={cn(
									'cursor-pointer rounded-sm px-2.5 py-1 text-caption transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
									descriptionTab === 'preview'
										? 'bg-background text-foreground'
										: 'text-muted-foreground hover:text-foreground'
								)}
							>
								Preview
							</button>
						</div>
						<span class="tabular-nums text-caption text-muted-foreground">
							{trimmedDescriptionLength}/{MAX_DESCRIPTION_LENGTH}
						</span>
					</div>
				</div>

				{#if descriptionTab === 'write'}
					<Textarea
						id="request-form-description"
						bind:value={description}
						placeholder="Describe what you need or steps to reproduce. Basic Markdown supported (**bold**, *italic*, - lists, `code`, [links](https://...))."
						rows={6}
						maxlength={MAX_DESCRIPTION_LENGTH}
						required
						disabled={submitting}
						aria-invalid={formError && trimmedDescriptionLength === 0 ? 'true' : undefined}
					/>
				{:else}
					<div
						data-slot="markdown-preview"
						class="min-h-36 rounded-md border border-border bg-muted/40 p-3"
					>
						{#if trimmedDescriptionLength === 0}
							<p class="text-body-sm text-muted-foreground">Nothing to preview yet.</p>
						{:else}
							<SafeMarkdown content={description} />
						{/if}
					</div>
				{/if}
			</div>

			<!-- Optional Reference URL (inert http(s) only; zero file uploads in v1) -->
			<div class="space-y-1.5" data-tour="request-form-reference-url">
				<Label for="request-form-reference-url">Reference URL (optional)</Label>
				<Input
					id="request-form-reference-url"
					type="url"
					bind:value={referenceUrl}
					oninput={handleUrlInput}
					onblur={handleUrlInput}
					placeholder="https://app.example.com/page"
					maxlength={MAX_REFERENCE_URL_LENGTH}
					disabled={submitting}
					aria-invalid={urlError ? 'true' : undefined}
				/>
				{#if urlError}
					<p role="alert" class="text-caption text-destructive">{urlError}</p>
				{:else}
					<p class="text-caption text-muted-foreground">
						Optional http:// or https:// link to the affected page. File attachments are not
						supported in v1.
					</p>
				{/if}
			</div>

			{#if formError && formError !== urlError}
				<p role="alert" class="text-body-sm text-destructive">{formError}</p>
			{/if}

			<DialogFooter>
				<Button
					type="button"
					variant="outline"
					disabled={submitting || onboardingStore.isMandatoryPhase}
					onclick={() => (open = false)}
				>
					Cancel
				</Button>
				<Button type="submit" data-tour="request-form-submit" disabled={submitting}>
					{#if submitting}
						{isEditMode ? 'Saving…' : 'Submitting…'}
					{:else}
						{isEditMode ? 'Save Changes' : 'Submit Request'}
					{/if}
				</Button>
			</DialogFooter>
		</form>
	</DialogContent>
</Dialog>
