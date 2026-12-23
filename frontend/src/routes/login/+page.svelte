<script lang="ts">
	import { untrack } from 'svelte';
	import AlertCircle from '@lucide/svelte/icons/alert-circle';
	import { goto } from '$app/navigation';
	import ReqoraLogo from '$lib/components/brand/ReqoraLogo.svelte';
	import ServerWakeupScreen from '$lib/components/layout/ServerWakeupScreen.svelte';
	import ThemeSwitcher from '$lib/components/layout/ThemeSwitcher.svelte';
	import { authStore } from '$lib/stores/auth.svelte';
	import { serverWakeupStore } from '$lib/stores/server-wakeup.svelte';
	import { buildGoogleStartHref, sanitizeNextPath } from '$lib/utils/redirect';

	/**
	 * Hardcoded allowlist mapping backend OAuth callback error codes to safe,
	 * non-technical user messages. Arbitrary `?error=` values are never rendered
	 * verbatim to prevent reflected content spoofing or XSS.
	 */
	const LOGIN_ERROR_MESSAGES: Record<string, string> = {
		oauth_cancelled: 'Google sign-in was cancelled. You can try again whenever you are ready.',
		oauth_failed: 'We could not complete Google sign-in. Please try again.',
		account_conflict:
			'This email address is already linked to another Reqora account. Please sign in with your original Google account.',
		session_expired: 'Your session expired. Please sign in with Google again.'
	};

	/** Props optionally injected in tests for deterministic route/query handling. */
	interface Props {
		/** Optional query string override (e.g. "?next=/invite/abc&error=oauth_failed"). */
		initialSearch?: string;
		/** Optional navigation callback overriding SvelteKit goto in tests. */
		onNavigate?: (path: string) => void;
		/** Optional redirect callback overriding window.location.assign for Google OAuth start. */
		onGoogleRedirect?: (href: string) => void;
	}

	let { initialSearch, onNavigate, onGoogleRedirect }: Props = $props();

	let wakeupActive = $state(false);
	let wakeupAttemptedForError = $state(false);
	let pendingGoogleRedirect = $state(false);

	/** Reads URLSearchParams safely from initialSearch or browser location. */
	function readSearchParams(): URLSearchParams {
		if (initialSearch !== undefined) {
			return new URLSearchParams(initialSearch);
		}
		if (typeof window !== 'undefined') {
			return new URLSearchParams(window.location.search);
		}
		return new URLSearchParams();
	}

	const searchParams = $derived(readSearchParams());
	const nextPath = $derived(sanitizeNextPath(searchParams.get('next')));
	const googleStartHref = $derived(buildGoogleStartHref(nextPath));
	const errorCode = $derived((searchParams.get('error') ?? '').trim());
	const errorBannerMessage = $derived(LOGIN_ERROR_MESSAGES[errorCode] ?? null);

	/** Navigates cleanly to Google OAuth start once backend readiness is confirmed. */
	function navigateToGoogleStart(href: string): void {
		if (onGoogleRedirect) {
			onGoogleRedirect(href);
		} else if (typeof window !== 'undefined') {
			window.location.assign(href);
		}
	}

	/**
	 * Automatically wakes a sleeping backend and resumes hydration or OAuth
	 * redirect. Preserves `wakeupAttemptedForError` so repeated `/api/auth/me`
	 * 503 responses while `/api/healthz` is 200 never loop into HTTP 429s.
	 */
	async function runLoginWakeup(options: { isRetry?: boolean; redirectAfter?: boolean }): Promise<void> {
		wakeupActive = true;
		try {
			const result = options.isRetry
				? await serverWakeupStore.retry()
				: await serverWakeupStore.ensureBackendReady({
						startInWaking: !options.redirectAfter
					});
			if (result === 'ready') {
				if (options.redirectAfter || pendingGoogleRedirect) {
					pendingGoogleRedirect = false;
					navigateToGoogleStart(googleStartHref);
					return;
				}
				await authStore.hydrateSession({ force: true });
			}
		} finally {
			wakeupActive = false;
		}
	}

	/**
	 * Ensures the backend is awake before following `/api/auth/google/start` so
	 * clicking "Continue with Google" on a cold instance never lands on a raw
	 * proxy 502/504 error page. Proceeds natively with zero delay when awake.
	 */
	function handleGoogleStartClick(event: MouseEvent): void {
		if (serverWakeupStore.isRecentlyReady()) {
			return;
		}
		event.preventDefault();
		pendingGoogleRedirect = true;
		void runLoginWakeup({ redirectAfter: true });
	}

	/** Retries wake-up after a bounded 90s timeout error. */
	function handleWakeupRetry(): void {
		wakeupAttemptedForError = true;
		void runLoginWakeup({ isRetry: true, redirectAfter: pendingGoogleRedirect });
	}

	$effect(() => {
		untrack(() => {
			void authStore.hydrateSession();
		});
	});

	/** Auto-wakes backend if initial session check on /login hits a sleeping server. */
	$effect(() => {
		if (authStore.status === 'authenticated' || authStore.status === 'unauthenticated') {
			wakeupAttemptedForError = false;
			return;
		}
		if (
			authStore.status === 'error' &&
			authStore.lastErrorWakeable &&
			!wakeupActive &&
			!wakeupAttemptedForError
		) {
			wakeupAttemptedForError = true;
			untrack(() => {
				void runLoginWakeup({ redirectAfter: false });
			});
		}
	});

	$effect(() => {
		if (authStore.status === 'authenticated') {
			if (onNavigate) {
				onNavigate(nextPath);
			} else {
				void goto(nextPath, { replaceState: true });
			}
		}
	});

	const showWakeupLoader = $derived(
		(wakeupActive && serverWakeupStore.phase === 'waking') ||
			(authStore.status === 'error' &&
				authStore.lastErrorWakeable &&
				!wakeupAttemptedForError &&
				serverWakeupStore.phase !== 'error')
	);
	const showWakeupError = $derived(
		(serverWakeupStore.phase === 'error' &&
			(pendingGoogleRedirect || (authStore.status === 'error' && authStore.lastErrorWakeable))) ||
			(wakeupAttemptedForError &&
				!wakeupActive &&
				authStore.status === 'error' &&
				authStore.lastErrorWakeable)
	);
</script>

<svelte:head>
	<title>Sign in — Reqora</title>
</svelte:head>

{#if showWakeupLoader}
	<ServerWakeupScreen
		phase="waking"
		statusMessage={serverWakeupStore.statusMessage}
		dataSlot="login-wakeup-loader"
	/>
{:else if showWakeupError}
	<ServerWakeupScreen
		phase="error"
		errorMessage={serverWakeupStore.phase === 'error'
			? serverWakeupStore.errorMessage
			: authStore.errorMessage}
		onRetry={handleWakeupRetry}
		dataSlot="login-wakeup-error"
	/>
{:else}
	<div
		class="relative flex min-h-screen flex-col items-center justify-center bg-background px-4 py-12 text-foreground"
	>
		<div class="fixed top-4 right-4">
			<ThemeSwitcher compact={true} />
		</div>

		<main class="reqora-surface-enter w-full max-w-[360px]">
			<section
				aria-labelledby="login-heading"
				class="rounded-xl border border-border bg-card px-7 py-8 text-card-foreground shadow-[var(--shadow-popover)] sm:px-8 sm:py-9"
			>
				<div class="flex flex-col items-center text-center">
					<ReqoraLogo size={24} showWordmark={true} />
					<h1 id="login-heading" class="mt-6 text-display text-foreground">Sign in to Reqora</h1>
					<p class="mt-1.5 text-body-sm text-muted-foreground">
						Continue to your project workspace.
					</p>
				</div>

				{#if errorBannerMessage}
					<div
						role="alert"
						data-slot="login-error-banner"
						class="mt-6 flex items-start gap-2.5 rounded-lg border border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] px-3 py-2.5 text-left text-body-sm text-[var(--status-declined-text)]"
					>
						<AlertCircle class="mt-0.5 h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						<span>{errorBannerMessage}</span>
					</div>
				{/if}

				<div class="mt-7">
					<a
						href={googleStartHref}
						data-sveltekit-reload
						onclick={handleGoogleStartClick}
						class="inline-flex h-11 w-full items-center justify-center gap-2.5 rounded-md bg-primary px-4 text-sm font-medium text-primary-foreground transition-colors duration-150 hover:bg-primary/90 active:bg-primary/85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					>
						<svg
							class="h-4 w-4 shrink-0"
							viewBox="0 0 24 24"
							fill="currentColor"
							aria-hidden="true"
						>
							<path
								d="M21.805 10.023h-9.72v3.954h5.588c-.242 1.298-.972 2.398-2.07 3.133v2.602h3.347c1.958-1.803 3.088-4.46 3.088-7.614 0-.707-.063-1.39-.233-2.075Z"
							/>
							<path
								d="M12.085 22c2.796 0 5.14-.927 6.854-2.512l-3.347-2.602c-.927.621-2.112.99-3.507.99-2.697 0-4.983-1.82-5.798-4.267H2.833v2.683C4.537 19.676 8.037 22 12.085 22Z"
							/>
							<path
								d="M6.287 13.609a6.038 6.038 0 0 1-.317-1.91c0-.663.114-1.307.317-1.91V7.106H2.833A10.015 10.015 0 0 0 1.77 11.7c0 1.613.386 3.139 1.063 4.593l3.454-2.684Z"
							/>
							<path
								d="M12.085 5.524c1.521 0 2.887.523 3.962 1.55l2.971-2.972C17.22 2.426 14.877 1.4 12.085 1.4 8.037 1.4 4.537 3.724 2.833 7.106l3.454 2.683c.815-2.446 3.101-4.265 5.798-4.265Z"
							/>
						</svg>
						<span>Continue with Google</span>
					</a>
				</div>
			</section>
		</main>
	</div>
{/if}
