<script lang="ts">
	import { untrack } from 'svelte';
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
	import { Label } from '$lib/components/ui/label';
	import { Textarea } from '$lib/components/ui/textarea';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import type { ProjectRequest } from '$lib/types/domain';

	/** Maximum rune length matching PostgreSQL chk_requests_decline_reason. */
	const MAX_DECLINE_REASON_LENGTH = 2000;

	/**
	 * Mandatory Decline Request explanation dialog shown whenever an Owner or
	 * assigned Developer moves a request into the `Declined` column (via pointer
	 * drag-and-drop, card keyboard menu, or Request Detail Sheet status selector).
	 */
	interface Props {
		/** Controls Dialog visibility (bindable). */
		open?: boolean;
		/** Active project UUID. */
		projectId: string;
		/** Request pending transition to Declined. */
		request: ProjectRequest | null;
		/** Optional callback fired after the declined status transition commits. */
		onDeclined?: (updated: ProjectRequest) => void;
	}

	let { open = $bindable(false), projectId, request, onDeclined }: Props = $props();

	let reason = $state('');
	let submitting = $state(false);
	let formError = $state<string | null>(null);

	const trimmedLength = $derived(reason.trim().length);
	const isValid = $derived(trimmedLength >= 1 && trimmedLength <= MAX_DECLINE_REASON_LENGTH);

	/** Resets or pre-fills the decline explanation whenever the dialog opens. */
	$effect(() => {
		const isOpen = open;
		const target = request;
		if (isOpen) {
			untrack(() => {
				reason = target?.status === 'declined' ? (target.decline_reason ?? '') : '';
				formError = null;
			});
		}
	});

	/**
	 * Validates the written explanation and submits `PATCH .../status` with
	 * `status: 'declined'` via {@link requestsStore}.
	 */
	async function handleSubmit(event: SubmitEvent): Promise<void> {
		event.preventDefault();
		if (!request || submitting) {
			return;
		}
		const trimmed = reason.trim();
		if (trimmed.length === 0) {
			formError = 'Please provide a written explanation before declining this request.';
			return;
		}
		if (trimmed.length > MAX_DECLINE_REASON_LENGTH) {
			formError = `Decline explanation must be ${MAX_DECLINE_REASON_LENGTH} characters or fewer.`;
			return;
		}

		submitting = true;
		formError = null;
		try {
			const updated = await requestsStore.transitionRequestStatus(projectId, request.id, {
				status: 'declined',
				decline_reason: trimmed
			});
			open = false;
			toast.success('Request marked as Declined.');
			onDeclined?.(updated);
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to decline this request right now. Please try again.';
			formError = message;
			toast.error(message);
		} finally {
			submitting = false;
		}
	}
</script>

<Dialog bind:open>
	<DialogContent class="sm:max-w-lg">
		<DialogHeader>
			<DialogTitle>Decline Request</DialogTitle>
			<DialogDescription>
				{#if request}
					Explain why <strong class="text-foreground">"{request.title}"</strong> will not be
					implemented. This explanation will be visible to project members on the request.
				{:else}
					Provide a written explanation before declining this request.
				{/if}
			</DialogDescription>
		</DialogHeader>

		<form onsubmit={(e) => void handleSubmit(e)} class="space-y-4">
			{#if formError}
				<div
					role="alert"
					class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-body-sm text-destructive"
				>
					{formError}
				</div>
			{/if}

			<div class="space-y-1.5">
				<div class="flex items-center justify-between gap-2">
					<Label for="decline-reason-input">Reason for declining</Label>
					<span class="tabular-nums text-caption text-muted-foreground">
						{trimmedLength} / {MAX_DECLINE_REASON_LENGTH}
					</span>
				</div>
				<Textarea
					id="decline-reason-input"
					name="decline_reason"
					bind:value={reason}
					oninput={() => {
						if (formError) formError = null;
					}}
					rows={4}
					maxlength={MAX_DECLINE_REASON_LENGTH}
					required
					disabled={submitting}
					placeholder="Share clear context or an alternative workaround for the client…"
					class="resize-y"
				/>
				<p class="text-caption text-muted-foreground">
					Required before moving a request to Declined.
				</p>
			</div>

			<DialogFooter>
				<Button
					type="button"
					variant="outline"
					disabled={submitting}
					onclick={() => (open = false)}
				>
					Cancel
				</Button>
				<Button
					type="submit"
					variant="destructive"
					disabled={submitting || !request || !isValid}
				>
					{submitting ? 'Declining…' : 'Decline Request'}
				</Button>
			</DialogFooter>
		</form>
	</DialogContent>
</Dialog>
