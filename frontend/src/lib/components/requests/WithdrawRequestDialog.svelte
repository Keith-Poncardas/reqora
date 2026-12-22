<script lang="ts">
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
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
	import { requestsStore } from '$lib/stores/requests.svelte';
	import type { ProjectRequest } from '$lib/types/domain';

	/**
	 * Confirmation AlertDialog allowing the original submitter to withdraw a
	 * request while it is still in Submitted status.
	 */
	interface Props {
		/** Controls AlertDialog visibility (bindable). */
		open?: boolean;
		/** Active project UUID. */
		projectId: string;
		/** Request pending withdrawal confirmation. */
		request: ProjectRequest | null;
		/** Optional callback fired after withdrawal succeeds. */
		onWithdrawn?: (requestId: string) => void;
	}

	let { open = $bindable(false), projectId, request, onWithdrawn }: Props = $props();

	let withdrawing = $state(false);

	/** Confirms withdrawal via `POST /api/projects/{projectId}/requests/{requestId}/withdraw`. */
	async function handleConfirm(): Promise<void> {
		if (!request || withdrawing) {
			return;
		}
		withdrawing = true;
		try {
			await requestsStore.withdrawRequest(projectId, request.id);
			const removedId = request.id;
			open = false;
			toast.success('Request withdrawn.');
			onWithdrawn?.(removedId);
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to withdraw this request right now. Please try again.';
			toast.error(message);
		} finally {
			withdrawing = false;
		}
	}
</script>

<AlertDialog bind:open>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Withdraw request?</AlertDialogTitle>
			<AlertDialogDescription>
				{#if request}
					Withdrawing <strong class="text-foreground">"{request.title}"</strong> removes it from the
					project board. Only requests still in Submitted status can be withdrawn, and this action
					cannot be undone.
				{:else}
					This removes the request from the project board and cannot be undone.
				{/if}
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={withdrawing}>Keep Request</AlertDialogCancel>
			<AlertDialogAction
				disabled={withdrawing || !request}
				onclick={() => {
					void handleConfirm();
				}}
				class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
			>
				{withdrawing ? 'Withdrawing…' : 'Withdraw Request'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
