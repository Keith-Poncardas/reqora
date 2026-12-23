<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import Archive from '@lucide/svelte/icons/archive';
	import Clock from '@lucide/svelte/icons/clock';
	import Link2Off from '@lucide/svelte/icons/link-2-off';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import ShieldX from '@lucide/svelte/icons/shield-x';
	import { toast } from 'svelte-sonner';
	import { ApiError, isWakeableBackendError } from '$lib/api/client';
	import ReqoraLogo from '$lib/components/brand/ReqoraLogo.svelte';
	import TurnstileWidget from '$lib/components/invites/TurnstileWidget.svelte';
	import ServerWakeupScreen from '$lib/components/layout/ServerWakeupScreen.svelte';
	import ThemeSwitcher from '$lib/components/layout/ThemeSwitcher.svelte';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Button } from '$lib/components/ui/button';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { authStore } from '$lib/stores/auth.svelte';
	import { invitesStore } from '$lib/stores/invites.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import { realtimeStore } from '$lib/stores/realtime.svelte';
	import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';
	import type {
		InvitePreview,
		WSNotificationCreatedPayload
	} from '$lib/types/domain';

	const token = $derived(page.params.token ?? '');

	let preview = $state<InvitePreview | null>(null);
	let loading = $state(true);
	let invalidInvite = $state(false);
	let loadError = $state<string | null>(null);
	let wakingForInvite = $state(false);
	let wakeupError = $state(false);
	let pendingGoogleRedirect = $state(false);

	let turnstileToken = $state<string | null>(null);
	let turnstileResetKey = $state(0);
	let submitting = $state(false);
	let submitError = $state<string | null>(null);
	let syncingDecision = false;

	const googleStartHref = $derived(
		`/api/auth/google/start?next=${encodeURIComponent(`/invite/${token}`)}`
	);

	/** Derives 1–2 uppercase initials from a Google display name. */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/**
	 * Loads session state (if signed in) and the minimal invite preview for token.
	 * Automatically wakes a sleeping backend on wakeable errors and retries without
	 * requiring manual refreshes. Immediately redirects approved members to
	 * `/projects/{project_id}`.
	 */
	async function loadInviteState(currentToken: string, allowAutoWakeup = true): Promise<void> {
		if (!currentToken) {
			invalidInvite = true;
			loading = false;
			return;
		}
		loading = true;
		invalidInvite = false;
		loadError = null;
		wakeupError = false;
		submitError = null;
		turnstileToken = null;

		try {
			// Hydrate optional session in parallel with public invite preview.
			const [, fetchedPreview] = await Promise.all([
				authStore.hydrateSession().catch(() => 'unauthenticated' as const),
				invitesStore.fetchInvitePreview(currentToken)
			]);
			serverWakeupStore.markReady();

			if (fetchedPreview.viewer_state === 'member' && fetchedPreview.project_id) {
				await goto(`/projects/${encodeURIComponent(fetchedPreview.project_id)}`, {
					replaceState: true
				});
				return;
			}
			preview = fetchedPreview;
		} catch (err) {
			preview = null;
			if (err instanceof ApiError && err.status === 404) {
				serverWakeupStore.markReady();
				invalidInvite = true;
			} else if (allowAutoWakeup && isWakeableBackendError(err)) {
				wakingForInvite = true;
				loading = false;
				const wakeupResult = await serverWakeupStore.ensureBackendReady({
					startInWaking: true
				});
				wakingForInvite = false;
				if (wakeupResult === 'ready') {
					await loadInviteState(currentToken, false);
					return;
				}
				wakeupError = true;
				return;
			} else {
				loadError =
					err instanceof ApiError
						? err.message
						: 'Unable to load this invite right now. Please try again.';
			}
		} finally {
			loading = false;
		}
	}

	/** Retries automatic backend wake-up after a 90s timeout on the invite route. */
	async function handleWakeupRetry(): Promise<void> {
		wakeupError = false;
		wakingForInvite = true;
		const result = await serverWakeupStore.retry();
		wakingForInvite = false;
		if (result === 'ready') {
			if (pendingGoogleRedirect) {
				pendingGoogleRedirect = false;
				if (typeof window !== 'undefined') {
					window.location.assign(googleStartHref);
				}
				return;
			}
			await loadInviteState(token, false);
			return;
		}
		wakeupError = true;
	}

	/** Guards Google OAuth redirect from the invite card if backend readiness lapsed. */
	async function handleInviteGoogleClick(event: MouseEvent): Promise<void> {
		if (serverWakeupStore.isRecentlyReady()) {
			return;
		}
		event.preventDefault();
		pendingGoogleRedirect = true;
		wakingForInvite = true;
		const result = await serverWakeupStore.ensureBackendReady();
		wakingForInvite = false;
		if (result === 'ready') {
			pendingGoogleRedirect = false;
			if (typeof window !== 'undefined') {
				window.location.assign(googleStartHref);
			}
			return;
		}
		wakeupError = true;
	}

	/** Reloads invite onboarding state whenever the route token changes. */
	$effect(() => {
		const currentToken = token;
		untrack(() => {
			void loadInviteState(currentToken);
		});
	});

	/**
	 * Authoritatively re-checks invite status after a real-time access decision
	 * frame arrives while the client is waiting on the pending screen.
	 */
	async function syncPendingDecision(currentToken: string): Promise<void> {
		if (!currentToken || syncingDecision) return;
		syncingDecision = true;
		try {
			const updated = await invitesStore.fetchInvitePreview(currentToken);
			if (updated.viewer_state === 'member' && updated.project_id) {
				try {
					await projectsStore.loadProjects({ force: true });
				} catch {
					// Proceed into the approved project even if sidebar refresh fails transiently.
				}
				toast.success(`Access approved for ${updated.project_name}!`);
				await goto(`/projects/${encodeURIComponent(updated.project_id)}`, {
					replaceState: true
				});
				return;
			}
			if (updated.viewer_state === 'declined') {
				preview = updated;
				toast.info(`Your access request for ${updated.project_name} was declined.`);
			}
		} catch {
			// Best-effort re-check; keep current pending view intact on transient error.
		} finally {
			syncingDecision = false;
		}
	}

	/**
	 * Keeps authenticated clients on the pending invite screen connected to the
	 * multiplexed WebSocket so approval immediately refreshes projects and
	 * navigates into the project workspace without a manual reload.
	 */
	$effect(() => {
		const isAuthed = authStore.status === 'authenticated';
		const isPending = preview?.viewer_state === 'pending';
		const currentToken = token;
		if (!isAuthed || !isPending || !currentToken) {
			return;
		}
		return untrack(() => {
			realtimeStore.connect();
			const offGranted = realtimeStore.onEvent('project.access_granted', () => {
				void syncPendingDecision(currentToken);
			});
			const offUpdated = realtimeStore.onEvent('access_request.updated', () => {
				void syncPendingDecision(currentToken);
			});
			const offNotification = realtimeStore.onEvent('notification.created', (ev) => {
				const payload = ev.payload as WSNotificationCreatedPayload | undefined;
				const notifType = payload?.notification?.type;
				if (notifType === 'access_approved' || notifType === 'access_declined') {
					void syncPendingDecision(currentToken);
				}
			});
			return () => {
				offGranted();
				offUpdated();
				offNotification();
			};
		});
	});

	/** Submits the Turnstile-verified client access request to the backend. */
	async function handleRequestAccess(): Promise<void> {
		if (!preview || !turnstileToken || submitting) return;

		submitting = true;
		submitError = null;
		try {
			await invitesStore.submitAccessRequest(token, turnstileToken);
			preview = { ...preview, viewer_state: 'pending' };
			turnstileToken = null;
			toast.success('Access request submitted. Waiting for approval.');
		} catch (err) {
			const msg =
				err instanceof ApiError
					? err.message
					: 'Unable to submit your access request right now. Please try again.';
			submitError = msg;
			turnstileToken = null;
			turnstileResetKey += 1;
			toast.error(msg);
		} finally {
			submitting = false;
		}
	}
</script>

<svelte:head>
	<title>{preview ? `Join ${preview.project_name} — Reqora` : 'Project Invite — Reqora'}</title>
</svelte:head>

{#if wakingForInvite && serverWakeupStore.phase === 'waking'}
	<ServerWakeupScreen
		phase="waking"
		statusMessage={serverWakeupStore.statusMessage}
		dataSlot="invite-wakeup-loader"
	/>
{:else if wakeupError}
	<ServerWakeupScreen
		phase="error"
		errorMessage={serverWakeupStore.errorMessage}
		onRetry={() => {
			void handleWakeupRetry();
		}}
		dataSlot="invite-wakeup-error"
	/>
{:else}
<div class="relative flex min-h-screen flex-col items-center justify-center bg-background px-4 py-10">
	<div class="fixed top-4 right-4">
		<ThemeSwitcher compact={true} />
	</div>

	<main class="w-full max-w-md rounded-xl border border-border bg-card p-6 text-card-foreground sm:p-7">
		<div class="mb-6 flex justify-center">
			<ReqoraLogo size={24} showWordmark={true} />
		</div>

		{#if loading}
			<div
				class="flex flex-col items-center space-y-4 py-2 text-center"
				role="status"
				aria-live="polite"
				aria-busy="true"
				aria-label="Loading project invite"
			>
				<div class="flex items-center gap-2 text-body-sm text-muted-foreground">
					<LoaderCircle class="h-4 w-4 animate-spin" strokeWidth={1.75} aria-hidden="true" />
					<span>Checking invite link…</span>
				</div>
				<div class="w-full space-y-2.5 pt-1">
					<Skeleton class="mx-auto h-5 w-44" />
					<Skeleton class="mx-auto h-4 w-60" />
					<Skeleton class="h-10 w-full" />
				</div>
			</div>
		{:else if invalidInvite}
			<div class="flex flex-col items-center text-center">
				<div
					class="flex h-11 w-11 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
				>
					<Link2Off class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
				</div>
				<h1 class="mt-4 text-heading-lg text-foreground">Invite link unavailable</h1>
				<p class="mt-1.5 text-body-sm text-muted-foreground">
					This project invite link is invalid or has been revoked. Ask your project team for a
					fresh invite link.
				</p>
				<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
					Go to Workspace
				</Button>
			</div>
		{:else if loadError}
			<div class="flex flex-col items-center text-center" role="alert">
				<h1 class="text-heading-lg text-foreground">Unable to load invite</h1>
				<p class="mt-1.5 text-body-sm text-muted-foreground">{loadError}</p>
				<Button variant="outline" class="mt-6" onclick={() => void loadInviteState(token)}>
					Retry
				</Button>
			</div>
		{:else if preview}
			{#if preview.viewer_state === 'project_archived'}
				<div class="flex flex-col items-center text-center">
					<div
						class="flex h-11 w-11 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
					>
						<Archive class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
					</div>
					<h1 class="mt-4 max-w-full text-heading-lg break-words text-foreground">
						{preview.project_name}
					</h1>
					<p class="mt-1.5 text-body-sm text-muted-foreground">
						This project is archived and read-only, so it is no longer accepting new access
						requests.
					</p>
					<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
						Go to Workspace
					</Button>
				</div>
			{:else if preview.viewer_state === 'unauthenticated'}
				<div class="flex flex-col items-center text-center">
					<h1 class="max-w-full text-heading-lg break-words text-foreground">
						Join {preview.project_name}
					</h1>
					<p class="mt-1.5 text-body-sm text-muted-foreground">
						Sign in with your Google account to request access to this Reqora project workspace.
					</p>

					<Button
						href={googleStartHref}
						size="lg"
						class="mt-6 h-auto min-h-10 w-full whitespace-normal py-2.5 text-center"
						onclick={(e: MouseEvent) => {
							void handleInviteGoogleClick(e);
						}}
					>
						<svg class="h-4 w-4 shrink-0" viewBox="0 0 24 24" aria-hidden="true">
							<path
								fill="currentColor"
								d="M21.35 11.1h-9.18v2.98h5.27c-.23 1.48-1.69 4.35-5.27 4.35-3.17 0-5.76-2.62-5.76-5.85s2.59-5.85 5.76-5.85c1.81 0 3.02.77 3.71 1.43l2.53-2.44C16.79 4.21 14.69 3.3 12.17 3.3 7.21 3.3 3.2 7.31 3.2 12.27s4.01 8.97 8.97 8.97c5.18 0 8.61-3.64 8.61-8.77 0-.59-.06-1.04-.14-1.37Z"
							/>
						</svg>
						<span>Continue with Google to request access</span>
					</Button>

					<p class="mt-4 text-caption text-muted-foreground">
						Access requires approval from the project Owner or an assigned Developer.
					</p>
				</div>
			{:else if preview.viewer_state === 'pending'}
				<div class="flex flex-col items-center text-center">
					<div
						class="flex h-11 w-11 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
					>
						<Clock class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
					</div>
					<h1 class="mt-4 text-heading-lg text-foreground">Access Requested</h1>
					<p class="mt-1.5 text-body-sm text-muted-foreground">
						Waiting for developer approval to join <strong class="text-foreground"
							>{preview.project_name}</strong
						>. You will be able to open the project once approved.
					</p>
					<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
						Go to Workspace
					</Button>
				</div>
			{:else if preview.viewer_state === 'declined'}
				<div class="flex flex-col items-center text-center">
					<div
						class="flex h-11 w-11 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
					>
						<ShieldX class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
					</div>
					<h1 class="mt-4 text-heading-lg text-foreground">Access Not Approved</h1>
					<p class="mt-1.5 text-body-sm text-muted-foreground">
						Your request to join <strong class="text-foreground">{preview.project_name}</strong> was
						not approved. Contact your project team if you believe this was a mistake.
					</p>
					<Button variant="outline" class="mt-6" onclick={() => void goto('/')}>
						Go to Workspace
					</Button>
				</div>
			{:else}
				<!-- Eligible authenticated visitor: Turnstile verification + Request Access CTA -->
				<div class="space-y-5">
					<div class="text-center">
						<h1 class="text-heading-lg break-words text-foreground">
							Request access to {preview.project_name}
						</h1>
						<p class="mt-1.5 text-body-sm text-muted-foreground">
							Complete the verification check below to submit your request for approval.
						</p>
					</div>

					{#if authStore.user}
						<div class="flex items-center gap-3 rounded-lg border border-border bg-muted/50 p-3">
							<Avatar class="h-9 w-9 shrink-0">
								{#if authStore.user.avatar_url}
									<AvatarImage
										src={authStore.user.avatar_url}
										alt={authStore.user.full_name}
										referrerpolicy="no-referrer"
									/>
								{/if}
								<AvatarFallback>{getInitials(authStore.user.full_name)}</AvatarFallback>
							</Avatar>
							<div class="min-w-0">
								<p class="truncate text-body-sm font-medium text-foreground">
									{authStore.user.full_name}
								</p>
								<p class="truncate text-caption text-muted-foreground">{authStore.user.email}</p>
							</div>
						</div>
					{/if}

					<TurnstileWidget
						siteKey={preview.turnstile_site_key}
						resetKey={turnstileResetKey}
						onVerify={(tok) => {
							turnstileToken = tok;
							submitError = null;
						}}
						onExpire={() => {
							turnstileToken = null;
						}}
						onError={() => {
							turnstileToken = null;
						}}
					/>

					{#if submitError}
						<p role="alert" class="text-center text-body-sm text-destructive">{submitError}</p>
					{/if}

					<Button
						size="lg"
						class="h-auto min-h-10 w-full whitespace-normal py-2.5 text-center"
						disabled={!turnstileToken || submitting}
						onclick={handleRequestAccess}
					>
						{submitting ? 'Submitting request…' : 'Request Access'}
					</Button>
				</div>
			{/if}
		{/if}
	</main>
</div>
{/if}
