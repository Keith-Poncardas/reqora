<script lang="ts">
	import { untrack } from 'svelte';
	import Archive from '@lucide/svelte/icons/archive';
	import Check from '@lucide/svelte/icons/check';
	import Copy from '@lucide/svelte/icons/copy';
	import Link2 from '@lucide/svelte/icons/link-2';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Trash2 from '@lucide/svelte/icons/trash-2';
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
	import { Button } from '$lib/components/ui/button';
	import {
		Card,
		CardContent,
		CardDescription,
		CardHeader,
		CardTitle
	} from '$lib/components/ui/card';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { invitesStore } from '$lib/stores/invites.svelte';
	import type { Project, ProjectInvite } from '$lib/types/domain';

	/** Props accepted by the Owner-only ProjectInviteCard embedded in ProjectSettingsPanel. */
	interface Props {
		/** Target project whose shareable invite link is being managed. */
		project: Project;
	}

	let { project }: Props = $props();

	let invite = $state<ProjectInvite | null>(null);
	let loading = $state(true);
	let loadError = $state<string | null>(null);
	let busy = $state(false);
	let copied = $state(false);

	let rotateConfirmOpen = $state(false);
	let revokeConfirmOpen = $state(false);

	const isArchived = $derived(project.archived_at !== null);
	const shareableUrl = $derived.by(() => {
		if (!invite) return '';
		const origin = typeof window !== 'undefined' ? window.location.origin : '';
		return `${origin}/invite/${invite.token}`;
	});

	/** Fetches the active invite link for project.id. */
	async function loadInvite(projectId: string): Promise<void> {
		loading = true;
		loadError = null;
		try {
			invite = await invitesStore.fetchProjectInvite(projectId);
		} catch (err) {
			loadError =
				err instanceof ApiError
					? err.message
					: 'Unable to load project invite link right now.';
		} finally {
			loading = false;
		}
	}

	/** Reloads invite link cleanly whenever project.id changes. */
	$effect(() => {
		const pid = project.id;
		untrack(() => {
			copied = false;
			void loadInvite(pid);
		});
	});

	/** Generates the initial shareable invite link for an active project. */
	async function handleGenerate(): Promise<void> {
		if (isArchived || busy) return;
		busy = true;
		try {
			invite = await invitesStore.createProjectInvite(project.id);
			toast.success('Shareable invite link generated.');
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to generate invite link right now.'
			);
		} finally {
			busy = false;
		}
	}

	/** Atomically revokes the existing link and generates a fresh 256-bit token. */
	async function handleRotate(): Promise<void> {
		if (isArchived || busy) return;
		busy = true;
		try {
			invite = await invitesStore.rotateProjectInvite(project.id);
			rotateConfirmOpen = false;
			copied = false;
			toast.success('Invite link rotated. The previous link is now invalid.');
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to rotate invite link right now.'
			);
		} finally {
			busy = false;
		}
	}

	/** Revokes the active invite link while preserving existing approved members. */
	async function handleRevoke(): Promise<void> {
		if (isArchived || busy) return;
		busy = true;
		try {
			await invitesStore.revokeProjectInvite(project.id);
			invite = null;
			revokeConfirmOpen = false;
			copied = false;
			toast.success('Invite link revoked. Existing members retain access.');
		} catch (err) {
			toast.error(
				err instanceof ApiError ? err.message : 'Unable to revoke invite link right now.'
			);
		} finally {
			busy = false;
		}
	}

	/** Copies the full shareable invite URL to the user's clipboard. */
	async function handleCopy(): Promise<void> {
		if (!shareableUrl) return;
		try {
			await navigator.clipboard.writeText(shareableUrl);
			copied = true;
			toast.success('Invite link copied to clipboard.');
			setTimeout(() => {
				copied = false;
			}, 2000);
		} catch {
			toast.error('Unable to copy automatically. Select and copy the link manually.');
		}
	}
</script>

<Card data-slot="project-invite-card">
	<CardHeader>
		<CardTitle>Shareable Client Invite Link</CardTitle>
		<CardDescription>
			Share this link with clients so they can sign in with Google and request access. All client
			requests require manual approval from you or an assigned Developer before granting access.
		</CardDescription>
	</CardHeader>
	<CardContent class="space-y-4">
		{#if loading}
			<Skeleton class="h-10 w-full" />
		{:else if loadError}
			<div
				role="alert"
				class="flex items-center justify-between gap-3 rounded-md border border-border bg-muted px-4 py-3 text-body-sm"
			>
				<span class="text-foreground">{loadError}</span>
				<Button variant="outline" size="sm" onclick={() => void loadInvite(project.id)}>
					Retry
				</Button>
			</div>
		{:else if !invite}
			<div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
				<p class="text-body-sm text-muted-foreground">
					{#if isArchived}
						No active invite link. Unarchive this project to generate a shareable invite link.
					{:else}
						No active invite link exists for this project yet.
					{/if}
				</p>
				<Button disabled={isArchived || busy} onclick={handleGenerate}>
					<Link2 class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
					<span>{busy ? 'Generating…' : 'Generate Invite Link'}</span>
				</Button>
			</div>
		{:else}
			<div class="flex flex-col gap-2 sm:flex-row sm:items-center">
				<input
					type="text"
					readonly
					value={shareableUrl}
					aria-label="Shareable project invite link"
					class="h-9 w-full min-w-0 flex-1 rounded-md border border-input bg-muted/50 px-3 font-mono text-xs text-foreground outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
				/>
				<Button variant="outline" onclick={handleCopy} aria-label="Copy invite link">
					{#if copied}
						<Check class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						<span>Copied</span>
					{:else}
						<Copy class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						<span>Copy Link</span>
					{/if}
				</Button>
			</div>

			{#if isArchived}
				<div
					class="flex items-center gap-2 rounded-md border border-border bg-muted px-3 py-2 text-body-sm text-muted-foreground"
				>
					<Archive class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
					<span>Unarchive this project to rotate or revoke its invite link.</span>
				</div>
			{/if}

			<div class="flex flex-wrap items-center gap-2">
				<Button
					variant="outline"
					size="sm"
					disabled={isArchived || busy}
					onclick={() => (rotateConfirmOpen = true)}
				>
					<RefreshCw class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
					<span>Rotate Link</span>
				</Button>
				<Button
					variant="outline"
					size="sm"
					disabled={isArchived || busy}
					onclick={() => (revokeConfirmOpen = true)}
				>
					<Trash2 class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
					<span>Revoke Link</span>
				</Button>
			</div>
		{/if}
	</CardContent>
</Card>

<AlertDialog bind:open={rotateConfirmOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Rotate invite link?</AlertDialogTitle>
			<AlertDialogDescription>
				Rotating generates a brand-new invite link and immediately invalidates the old link.
				Existing approved project members will keep their access.
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
			<AlertDialogAction disabled={busy} onclick={handleRotate}>
				{busy ? 'Rotating…' : 'Rotate Invite Link'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>

<AlertDialog bind:open={revokeConfirmOpen}>
	<AlertDialogContent>
		<AlertDialogHeader>
			<AlertDialogTitle>Revoke invite link?</AlertDialogTitle>
			<AlertDialogDescription>
				Anyone opening the current invite link will no longer be able to request access. Existing
				approved members will retain full access to <strong>{project.name}</strong>.
			</AlertDialogDescription>
		</AlertDialogHeader>
		<AlertDialogFooter>
			<AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
			<AlertDialogAction variant="destructive" disabled={busy} onclick={handleRevoke}>
				{busy ? 'Revoking…' : 'Revoke Link'}
			</AlertDialogAction>
		</AlertDialogFooter>
	</AlertDialogContent>
</AlertDialog>
