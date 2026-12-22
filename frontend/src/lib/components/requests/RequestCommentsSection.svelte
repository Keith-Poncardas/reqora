<script lang="ts">
	import { untrack } from 'svelte';
	import Lock from '@lucide/svelte/icons/lock';
	import MessageSquare from '@lucide/svelte/icons/message-square';
	import Send from '@lucide/svelte/icons/send';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { toast } from 'svelte-sonner';
	import { ApiError } from '$lib/api/client';
	import RoleBadge from '$lib/components/domain/RoleBadge.svelte';
	import SafeMarkdown from '$lib/components/requests/SafeMarkdown.svelte';
	import { formatRequestTimestamp, getInitials } from '$lib/components/requests/status-styles';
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
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { Textarea } from '$lib/components/ui/textarea';
	import { commentsStore } from '$lib/stores/comments.svelte';
	import type { RequestComment } from '$lib/types/domain';

	/**
	 * Chronological per-request clarification comment thread and lightweight
	 * composer mounted inside RequestDetailSheet.
	 *
	 * - Displays read-only Google avatars (initials fallback), author names,
	 *   WCAG AA RoleBadges, tabular-nums timestamps, and SafeMarkdown bodies
	 *   (strictly zero `{@html}`).
	 * - Author-only soft-delete uses an AlertDialog confirmation and is hidden
	 *   on archived projects and on other members' comments.
	 * - Zero file/image upload inputs and zero priority/urgency fields.
	 */
	interface Props {
		/** Parent project UUID. */
		projectId: string;
		/** Parent request UUID. */
		requestId: string;
		/** Authoritative active comment count from the parent request DTO. */
		commentCount: number;
		/** True when the enclosing RequestDetailSheet is open. */
		open: boolean;
		/** True when the parent project is archived (read-only). */
		isArchived?: boolean;
	}

	const MAX_COMMENT_CHARS = 4000;

	let { projectId, requestId, commentCount, open, isArchived = false }: Props = $props();

	let draftBody = $state('');
	let validationError = $state<string | null>(null);
	let deleteDialogOpen = $state(false);
	let pendingDelete = $state<RequestComment | null>(null);

	const trimmedLength = $derived(draftBody.trim().length);
	const charCount = $derived(Array.from(draftBody).length);
	const displayCount = $derived(
		commentsStore.loaded &&
			commentsStore.activeProjectId === projectId &&
			commentsStore.activeRequestId === requestId
			? commentsStore.comments.length
			: commentCount
	);

	/**
	 * Loads comments whenever the drawer opens or switches to a different
	 * request. Uses untrack() so reactive store mutations inside loadComments
	 * never re-trigger this effect.
	 */
	$effect(() => {
		const isOpen = open;
		const pid = projectId;
		const rid = requestId;
		if (!isOpen || !pid || !rid) {
			return;
		}
		draftBody = '';
		validationError = null;
		pendingDelete = null;
		deleteDialogOpen = false;
		untrack(() => {
			void commentsStore.loadComments(pid, rid).catch(() => {
				// Error state is surfaced declaratively via commentsStore.error.
			});
		});
	});

	/** Retries loading comments after a transient network/server error. */
	function handleRetry(): void {
		void commentsStore.loadComments(projectId, requestId).catch(() => {
			// Handled via commentsStore.error.
		});
	}

	/** Validates and posts a new comment via commentsStore.createComment. */
	async function handleSubmit(event?: SubmitEvent): Promise<void> {
		event?.preventDefault();
		if (isArchived || commentsStore.submitting) {
			return;
		}

		const trimmed = draftBody.trim();
		if (trimmed.length === 0) {
			validationError = 'Write a comment before posting.';
			return;
		}
		if (Array.from(trimmed).length > MAX_COMMENT_CHARS) {
			validationError = `Comment must be ${MAX_COMMENT_CHARS.toLocaleString()} characters or fewer.`;
			return;
		}

		validationError = null;
		try {
			await commentsStore.createComment(projectId, requestId, draftBody);
			draftBody = '';
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to post your comment right now. Please try again.';
			validationError = message;
			toast.error(message);
		}
	}

	/** Submits the composer on Ctrl+Enter or Cmd+Enter for keyboard efficiency. */
	function handleKeyDown(event: KeyboardEvent): void {
		if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') {
			event.preventDefault();
			void handleSubmit();
		}
	}

	/** Opens the author soft-delete confirmation AlertDialog for a comment. */
	function handleRequestDelete(comment: RequestComment): void {
		if (isArchived || !comment.can_delete) {
			return;
		}
		pendingDelete = comment;
		deleteDialogOpen = true;
	}

	/** Confirms author soft-deletion via commentsStore.deleteComment. */
	async function handleConfirmDelete(): Promise<void> {
		const target = pendingDelete;
		if (!target || commentsStore.deletingIds[target.id]) {
			return;
		}
		try {
			await commentsStore.deleteComment(projectId, requestId, target.id);
			deleteDialogOpen = false;
			pendingDelete = null;
			toast.success('Comment deleted.');
		} catch (err) {
			const message =
				err instanceof ApiError
					? err.message
					: 'Unable to delete this comment right now. Please try again.';
			toast.error(message);
		}
	}
</script>

<section aria-label="Request comments" data-slot="detail-comments-section" class="space-y-4">
	<div class="flex items-center justify-between gap-2">
		<h3 class="inline-flex items-center gap-1.5 text-heading-sm text-foreground">
			<MessageSquare class="h-4 w-4 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
			<span>Comments</span>
		</h3>
		<span
			data-slot="comments-count-badge"
			class="tabular-nums rounded-sm bg-muted px-2 py-0.5 text-caption text-muted-foreground"
		>
			{displayCount}
		</span>
	</div>

	<!-- Comment Thread State -->
	{#if commentsStore.loading && !commentsStore.loaded}
		<div class="space-y-4" aria-busy="true" aria-label="Loading comments">
			{#each [0, 1] as idx (idx)}
				<div class="flex items-start gap-2.5">
					<Skeleton class="h-6 w-6 shrink-0 rounded-full" />
					<div class="flex-1 space-y-2">
						<Skeleton class="h-3.5 w-40" />
						<Skeleton class="h-4 w-full" />
						<Skeleton class="h-4 w-3/4" />
					</div>
				</div>
			{/each}
		</div>
	{:else if commentsStore.error}
		<div role="alert" class="flex flex-col items-start gap-2 py-2">
			<p class="text-body-sm text-destructive">{commentsStore.error}</p>
			<Button variant="outline" size="sm" onclick={handleRetry}>Retry</Button>
		</div>
	{:else if commentsStore.comments.length === 0}
		<p data-slot="comments-empty-state" class="py-2 text-body-sm text-muted-foreground">
			{#if isArchived}
				No comments were posted on this request.
			{:else}
				No comments yet. Use comments to clarify details or share updates on this request.
			{/if}
		</p>
	{:else}
		<ol class="space-y-4" data-slot="comments-list">
			{#each commentsStore.comments as comment (comment.id)}
				<li
					data-slot="comment-item"
					data-comment-id={comment.id}
					class="group flex items-start gap-2.5"
				>
					{#if comment.author_avatar_url}
						<img
							src={comment.author_avatar_url}
							alt={comment.author_name}
							referrerpolicy="no-referrer"
							class="mt-0.5 h-6 w-6 shrink-0 rounded-full border border-border object-cover"
						/>
					{:else}
						<span
							class="mt-0.5 inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-full border border-border bg-muted text-[10px] font-semibold text-foreground"
							aria-hidden="true"
						>
							{getInitials(comment.author_name)}
						</span>
					{/if}

					<div class="min-w-0 flex-1 space-y-1">
						<div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
							<div class="flex min-w-0 flex-wrap items-center gap-1.5">
								<span class="truncate text-body-sm font-medium text-foreground">
									{comment.author_name}
								</span>
								<RoleBadge role={comment.author_role} />
								<time
									datetime={comment.created_at}
									class="tabular-nums text-caption text-muted-foreground"
								>
									{formatRequestTimestamp(comment.created_at)}
								</time>
							</div>

							{#if comment.can_delete && !isArchived}
								<button
									type="button"
									disabled={Boolean(commentsStore.deletingIds[comment.id])}
									onclick={() => handleRequestDelete(comment)}
									aria-label="Delete comment"
									data-slot="comment-delete-btn"
									class="inline-flex h-6 cursor-pointer items-center gap-1 rounded px-1.5 text-caption text-muted-foreground transition-colors duration-100 hover:bg-destructive/10 hover:text-destructive focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50"
								>
									<Trash2 class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
									<span class="sr-only sm:not-sr-only">Delete</span>
								</button>
							{/if}
						</div>

						<div class="rounded-lg border border-border bg-muted/30 px-3 py-2.5">
							<SafeMarkdown content={comment.body} class="text-body-sm" />
						</div>
					</div>
				</li>
			{/each}
		</ol>
	{/if}

	<!-- Comment Composer or Archived Read-Only Notice -->
	{#if isArchived}
		<div
			data-slot="comments-archived-notice"
			class="flex items-center gap-2 border-t border-border pt-3 text-body-sm text-muted-foreground"
		>
			<Lock class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
			<span>This project is archived and read-only. New comments are disabled.</span>
		</div>
	{:else}
		<form
			onsubmit={(e) => void handleSubmit(e)}
			data-slot="comment-composer-form"
			class="space-y-2 border-t border-border pt-4"
			novalidate
		>
			<Textarea
				bind:value={draftBody}
				aria-label="Add a comment"
				placeholder="Write a clarification or update… (basic Markdown supported)"
				rows={3}
				maxlength={MAX_COMMENT_CHARS}
				disabled={commentsStore.submitting}
				onkeydown={handleKeyDown}
				oninput={() => {
					if (validationError) validationError = null;
				}}
				class="min-h-[84px] resize-y text-body-sm"
			/>

			{#if validationError}
				<p role="alert" class="text-caption text-destructive">{validationError}</p>
			{/if}

			<div class="flex flex-wrap items-center justify-between gap-2">
				<span class="tabular-nums text-caption text-muted-foreground">
					{charCount.toLocaleString()} / {MAX_COMMENT_CHARS.toLocaleString()} · Ctrl/Cmd + Enter to post
				</span>
				<Button
					type="submit"
					size="sm"
					disabled={commentsStore.submitting || trimmedLength === 0}
				>
					<Send class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
					<span>{commentsStore.submitting ? 'Posting…' : 'Post Comment'}</span>
				</Button>
			</div>
		</form>
	{/if}
</section>

<!-- Author Soft-Delete Confirmation Dialog -->
<AlertDialog bind:open={deleteDialogOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Delete comment?</AlertDialogTitle>
			<AlertDialogDescription>
				This comment will be removed from the request thread. This action cannot be undone.
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel
				disabled={pendingDelete ? Boolean(commentsStore.deletingIds[pendingDelete.id]) : false}
			>
				Cancel
			</AlertDialogCancel>
			<AlertDialogAction
				disabled={!pendingDelete || Boolean(commentsStore.deletingIds[pendingDelete.id])}
				onclick={() => {
					void handleConfirmDelete();
				}}
				class="bg-destructive text-destructive-foreground hover:bg-destructive/90"
			>
				{pendingDelete && commentsStore.deletingIds[pendingDelete.id] ? 'Deleting…' : 'Delete'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
