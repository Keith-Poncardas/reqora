/**
 * Reactive Svelte 5 authentication and user-settings store backed by Reqora's
 * same-origin HttpOnly session cookie (`/api/auth/me`, `/api/auth/logout`,
 * `/api/users/me/settings`) and session-bound `X-CSRF-Token`.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import type {
	AuthenticatedUser,
	AuthMeResponse,
	AuthStatus,
	ShellUserSummary,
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
	/** Safe non-technical error message shown during transient cold-start/network failures. */
	errorMessage = $state<string | null>(null);

	private inflightHydration: Promise<AuthStatus> | null = null;

	/**
	 * Hydrates the active session via `GET /api/auth/me`. Deduplicates concurrent
	 * calls and preserves a calm `'error'` state on transient 5xx/network outages
	 * (such as Render free-tier cold starts) instead of falsely signing the user out.
	 *
	 * @param options - Optional force flag and custom fetch implementation for tests.
	 * @returns Resulting {@link AuthStatus}.
	 */
	async hydrateSession(options?: { force?: boolean; fetchImpl?: typeof fetch }): Promise<AuthStatus> {
		const force = options?.force ?? false;
		if (!force && this.inflightHydration) {
			return this.inflightHydration;
		}
		if (!force && this.status !== 'loading') {
			return this.status;
		}

		this.status = 'loading';
		this.errorMessage = null;

		const run = (async (): Promise<AuthStatus> => {
			try {
				const res = await apiFetch<AuthMeResponse>('/api/auth/me', {
					method: 'GET',
					fetchImpl: options?.fetchImpl
				});
				this.user = res.user;
				this.csrfToken = res.csrf_token;
				this.status = 'authenticated';
				this.errorMessage = null;
				return 'authenticated';
			} catch (err) {
				if (err instanceof ApiError && err.status === 401) {
					this.user = null;
					this.csrfToken = null;
					this.status = 'unauthenticated';
					this.errorMessage = null;
					return 'unauthenticated';
				}
				this.status = 'error';
				this.errorMessage =
					err instanceof ApiError
						? err.message
						: 'Unable to reach Reqora right now. The server may be waking up—please retry.';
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
	 * Resets all store state back to initial `'loading'` defaults for isolated
	 * unit and component tests.
	 */
	resetForTests(): void {
		this.status = 'loading';
		this.user = null;
		this.csrfToken = null;
		this.errorMessage = null;
		this.inflightHydration = null;
	}
}

/** Singleton reactive authentication store for the Reqora SPA. */
export const authStore = new AuthStore();
