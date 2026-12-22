<script lang="ts">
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
	import type { ChatMessage } from '$lib/types/domain';

	/**
	 * Confirmation dialog before an author soft-deletes their own group chat
	 * message (replacing it with a muted "This message was deleted" placeholder).
	 */
	interface Props {
		/** Controls AlertDialog visibility. */
		open: boolean;
		/** Target message selected for soft-deletion. */
		message: ChatMessage | null;
		/** True while the DELETE request is in flight. */
		deleting?: boolean;
		/** Callback invoked when the author confirms deletion. */
		onConfirm: (msg: ChatMessage) => void;
	}

	let { open = $bindable(false), message, deleting = false, onConfirm }: Props = $props();

	/** Invokes the confirm callback for the selected message. */
	function handleConfirm(): void {
		if (!message || deleting) return;
		onConfirm(message);
	}
</script>

<AlertDialog bind:open>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Delete message?</AlertDialogTitle>
			<AlertDialogDescription>
				This message will be replaced with &ldquo;This message was deleted&rdquo; for everyone in
				this project. This action cannot be undone.
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={deleting}>Cancel</AlertDialogCancel>
			<AlertDialogAction
				disabled={deleting}
				onclick={handleConfirm}
				class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
			>
				{deleting ? 'Deleting…' : 'Delete'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
