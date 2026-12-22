/**
 * Open-redirect-safe path sanitization helpers for post-login navigation.
 * Mirrors backend `auth.SanitizeNextPath` so client and server enforce the
 * exact same relative-path allowlist.
 */

const MAX_NEXT_PATH_LENGTH = 512;

/**
 * Validates an optional post-login destination path and rejects external URLs,
 * protocol-relative URLs, backslashes, control characters, and `/api/*` paths.
 *
 * @param raw - Untrusted `?next=` query value or route path.
 * @returns Safe in-app relative path starting with `/`, or `/` as fallback.
 */
export function sanitizeNextPath(raw: string | null | undefined): string {
	if (!raw) {
		return '/';
	}
	const trimmed = raw.trim();
	if (trimmed.length === 0 || trimmed.length > MAX_NEXT_PATH_LENGTH) {
		return '/';
	}
	if (!trimmed.startsWith('/') || trimmed.startsWith('//') || trimmed.startsWith('/\\')) {
		return '/';
	}
	if (trimmed.includes('\\')) {
		return '/';
	}
	for (let i = 0; i < trimmed.length; i++) {
		const code = trimmed.charCodeAt(i);
		if (code < 0x20 || code === 0x7f) {
			return '/';
		}
	}
	if (trimmed === '/api' || trimmed.startsWith('/api/') || trimmed.startsWith('/api?')) {
		return '/';
	}
	return trimmed;
}

/**
 * Builds a `/login` route path carrying a sanitized `?next=` parameter when
 * redirecting an unauthenticated user away from a protected route.
 *
 * @param currentPath - Current pathname + search string (e.g. "/projects/123?tab=chat").
 * @returns `/login` or `/login?next=<encodedPath>`.
 */
export function buildLoginRedirectPath(currentPath: string | null | undefined): string {
	const safe = sanitizeNextPath(currentPath);
	if (safe === '/' || safe === '/login' || safe.startsWith('/login?')) {
		return '/login';
	}
	return `/login?next=${encodeURIComponent(safe)}`;
}

/**
 * Builds the same-origin Google OAuth initiation endpoint path carrying an
 * optional sanitized `?next=` target.
 *
 * @param nextPath - Desired post-login destination.
 * @returns `/api/auth/google/start` with optional `?next=...`.
 */
export function buildGoogleStartHref(nextPath: string | null | undefined): string {
	const safe = sanitizeNextPath(nextPath);
	if (safe === '/') {
		return '/api/auth/google/start';
	}
	return `/api/auth/google/start?next=${encodeURIComponent(safe)}`;
}
