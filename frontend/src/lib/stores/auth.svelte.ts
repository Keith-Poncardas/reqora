/**
 * Reactive Svelte 5 authentication and user-settings store backed by Reqora's
 * same-origin HttpOnly session cookie (`/api/auth/me`, `/api/auth/logout`,
 * `/api/users/me/settings`) and session-bound `X-CSRF-Token`.
 */
import { ApiError, apiFetch, isWakeableBackendError } from '$lib/api/client';
import {
	WAKEUP_PROBE_TIMEOUT_MS,
	serverWakeupStore
} from '$lib/stores/server-wakeup.svelte';
import type {
	AuthenticatedUser,
	AuthMeResponse,
	AuthStatus,
	ShellUserSummary,
	UpdateOnboardingRequest,
	UpdateOnboardingResponse,
	UpdateUserSettingsResponse
} from '$lib/types/domain';

/** Maps an AuthenticatedUser API DTO into the read-only AppShell user summary. */
export function toShellUserSummary(user: AuthenticatedUser | null): ShellUserSummary | null {
	if (!user) {
		return null;
	}
	return {
		name: user.full_name,
		email: user.email,
		avatarUrl: user.avatar_url || null,
		role: user.global_role
	};
}

/** Internal reactive authentication state container. */
class AuthStore {
	/** Current session hydration lifecycle state. */
	status = $state<AuthStatus>('loading');
	/** Authenticated user profile synced from Google OAuth, or null when signed out. */
	user = $state<AuthenticatedUser | null>(null);
	/** In-memory session-bound CSRF token sent via `X-CSRF-Token` on mutations. */
	csrfToken = $state<string | null>(null);
	/** Safe non-technical error message shown during transient network/server failures. */
	errorMessage = $state<string | null>(null);
	/** True when the most recent hydration error was a wakeable cold-start/transport failure. */
	lastErrorWakeable = $state<boolean>(false);

	private inflightHydration: Promise<AuthStatus> | null = null;

	/**
	 * Hydrates the active session via `GET /api/auth/me`. Deduplicates concurrent
	 * calls, marks the backend ready on responsive `200`/`401` results, and
	 * classifies transient 502/503/504/network/timeout failures as wakeable so
	 * entry routes can automatically wake the backend without falsely signing out.
	 *
	 * @param options - Optional force flag, timeout override, and custom fetch for tests.
	 * @returns Resulting {@link AuthStatus}.
	 */
	async hydrateSession(options?: {
		force?: boolean;
		timeoutMs?: number;
		fetchImpl?: typeof fetch;
	}): Promise<AuthStatus> {
		const force = options?.force ?? false;
		if (!force && this.inflightHydration) {
			return this.inflightHydration;
		}
		if (!force && this.status !== 'loading') {
			return this.status;
		}

		this.status = 'loading';
		this.errorMessage = null;
		this.lastErrorWakeable = false;

		const run = (async (): Promise<AuthStatus> => {
			try {
				const res = await apiFetch<AuthMeResponse>('/api/auth/me', {
					method: 'GET',
					timeoutMs: options?.timeoutMs ?? WAKEUP_PROBE_TIMEOUT_MS,
					fetchImpl: options?.fetchImpl
				});
				serverWakeupStore.markReady();
				this.user = res.user;
				this.csrfToken = res.csrf_token;
				this.status = 'authenticated';
				this.errorMessage = null;
				this.lastErrorWakeable = false;
				return 'authenticated';
			} catch (err) {
				if (err instanceof ApiError && err.status === 401) {
					serverWakeupStore.markReady();
					this.user = null;
					this.csrfToken = null;
					this.status = 'unauthenticated';
					this.errorMessage = null;
					this.lastErrorWakeable = false;
					return 'unauthenticated';
				}
				this.status = 'error';
				this.lastErrorWakeable = isWakeableBackendError(err);
				this.errorMessage =
					err instanceof ApiError
						? err.message
						: "We couldn't connect right now. Please try again in a moment.";
				return 'error';
			} finally {
				this.inflightHydration = null;
			}
		})();

		this.inflightHydration = run;
		return run;
	}

	/**
	 * Revokes the active session on the backend via `POST /api/auth/logout` with
	 * `X-CSRF-Token`, then clears local auth state regardless of already-expired
	 * server sessions.
	 *
	 * @param options - Optional custom fetch implementation for tests.
	 */
	async signOut(options?: { fetchImpl?: typeof fetch }): Promise<void> {
		try {
			await apiFetch<void>('/api/auth/logout', {
				method: 'POST',
				csrfToken: this.csrfToken,
				fetchImpl: options?.fetchImpl
			});
		} catch (err) {
			// Treat 401 as already signed out; rethrow unexpected failures after clearing if needed.
			if (!(err instanceof ApiError && err.status === 401)) {
				throw err;
			}
		} finally {
			this.user = null;
			this.csrfToken = null;
			this.status = 'unauthenticated';
			this.errorMessage = null;
		}
	}

	/**
	 * Persists the user's per-account email notification mute toggle via
	 * `PATCH /api/users/me/settings` and updates the reactive user profile.
	 *
	 * @param enabled - Whether outbound notification emails should be enabled.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated {@link AuthenticatedUser}.
	 */
	async updateEmailNotifications(
		enabled: boolean,
		options?: { fetchImpl?: typeof fetch }
	): Promise<AuthenticatedUser> {
		const res = await apiFetch<UpdateUserSettingsResponse>('/api/users/me/settings', {
			method: 'PATCH',
			json: { email_notifications_enabled: enabled },
			csrfToken: this.csrfToken,
			fetchImpl: options?.fetchImpl
		});
		this.user = res.user;
		return res.user;
	}

	/**
	 * Persists the client's guided onboarding progress or completion via
	 * `PATCH /api/users/me/onboarding` and updates the reactive user profile.
	 *
	 * @param payload - Validated onboarding state update.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated {@link AuthenticatedUser}.
	 */
	async updateOnboarding(
		payload: UpdateOnboardingRequest,
		options?: { fetchImpl?: typeof fetch }
	): Promise<AuthenticatedUser> {
		const res = await apiFetch<UpdateOnboardingResponse>('/api/users/me/onboarding', {
			method: 'PATCH',
			json: payload,
			csrfToken: this.csrfToken,
			fetchImpl: options?.fetchImpl
		});
		this.user = res.user;
		return res.user;
	}

	/**
	 * Resets all store state back to initial `'loading'` defaults for isolated
	 * unit and component tests.
	 */
	resetForTests(): void {
		this.status = 'loading';
		this.user = null;
		this.csrfToken = null;
		this.errorMessage = null;
		this.lastErrorWakeable = false;
		this.inflightHydration = null;
	}
}

/** Singleton reactive authentication store for the Reqora SPA. */
export const authStore = new AuthStore();
