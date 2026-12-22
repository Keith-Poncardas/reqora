import type { ResolvedTheme, ThemeMode } from '$lib/types/domain';

/** LocalStorage key shared with static/theme-init.js for pre-paint FOUC prevention. */
export const THEME_STORAGE_KEY = 'reqora-theme';

/** Media query tracked when theme mode is set to "system". */
export const DARK_MEDIA_QUERY = '(prefers-color-scheme: dark)';

/**
 * Type guard verifying whether an unknown value is a valid Reqora theme mode.
 *
 * @param value - Value read from storage or user input.
 * @returns True if value is "light", "dark", or "system".
 */
export function isThemeMode(value: unknown): value is ThemeMode {
	return value === 'light' || value === 'dark' || value === 'system';
}

/**
 * Resolves a persisted ThemeMode into the concrete applied theme ("light" or "dark").
 *
 * @param mode - Selected theme preference.
 * @param systemPrefersDark - Whether the OS currently prefers dark appearance.
 * @returns Resolved concrete theme.
 */
export function resolveTheme(mode: ThemeMode, systemPrefersDark: boolean): ResolvedTheme {
	if (mode === 'dark') {
		return 'dark';
	}
	if (mode === 'system') {
		return systemPrefersDark ? 'dark' : 'light';
	}
	return 'light';
}

/**
 * Safely reads the saved theme preference from localStorage, falling back to
 * "light" when unset, malformed, or blocked by browser privacy controls.
 *
 * @returns Validated ThemeMode defaulting to "light".
 */
export function readStoredTheme(): ThemeMode {
	if (typeof window === 'undefined') {
		return 'light';
	}
	try {
		const raw = window.localStorage.getItem(THEME_STORAGE_KEY);
		return isThemeMode(raw) ? raw : 'light';
	} catch {
		return 'light';
	}
}

/**
 * Queries the current OS color-scheme preference safely across browsers and jsdom.
 *
 * @returns True when the OS prefers dark appearance.
 */
export function readSystemPrefersDark(): boolean {
	if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
		return false;
	}
	try {
		return window.matchMedia(DARK_MEDIA_QUERY).matches;
	} catch {
		return false;
	}
}

/**
 * Applies the resolved theme class and CSS color-scheme property directly on
 * document.documentElement so Light/Dark tokens switch without layout shift.
 *
 * @param resolved - Concrete theme to apply.
 */
export function applyThemeToDocument(resolved: ResolvedTheme): void {
	if (typeof document === 'undefined') {
		return;
	}
	const isDark = resolved === 'dark';
	document.documentElement.classList.toggle('dark', isDark);
	document.documentElement.style.colorScheme = isDark ? 'dark' : 'light';
}

/**
 * Creates the reactive Svelte 5 theme store managing Light (default), Dark, and
 * System modes, localStorage persistence, OS matchMedia reactivity, and cross-tab sync.
 */
function createThemeStore() {
	let mode = $state<ThemeMode>('light');
	let systemPrefersDark = $state<boolean>(false);
	const resolved = $derived<ResolvedTheme>(resolveTheme(mode, systemPrefersDark));

	/**
	 * Persists a new theme preference (best-effort) and updates the DOM immediately.
	 *
	 * @param nextMode - Desired theme preference ("light", "dark", or "system").
	 */
	function setTheme(nextMode: ThemeMode): void {
		const safeMode: ThemeMode = isThemeMode(nextMode) ? nextMode : 'light';
		mode = safeMode;
		systemPrefersDark = readSystemPrefersDark();

		if (typeof window !== 'undefined') {
			try {
				window.localStorage.setItem(THEME_STORAGE_KEY, safeMode);
			} catch {
				// Degrade gracefully to in-memory state when storage is blocked.
			}
		}

		applyThemeToDocument(resolveTheme(safeMode, systemPrefersDark));
	}

	/**
	 * Hydrates theme state from localStorage + matchMedia and subscribes to live
	 * OS appearance and cross-tab storage updates.
	 *
	 * @returns Idempotent cleanup function removing attached event listeners.
	 */
	function initTheme(): () => void {
		mode = readStoredTheme();
		systemPrefersDark = readSystemPrefersDark();
		applyThemeToDocument(resolveTheme(mode, systemPrefersDark));

		if (typeof window === 'undefined') {
			return () => {};
		}

		let mediaQuery: MediaQueryList | null = null;
		const handleMediaChange = (event: MediaQueryListEvent) => {
			systemPrefersDark = event.matches;
			applyThemeToDocument(resolveTheme(mode, systemPrefersDark));
		};

		if (typeof window.matchMedia === 'function') {
			try {
				mediaQuery = window.matchMedia(DARK_MEDIA_QUERY);
				if (typeof mediaQuery.addEventListener === 'function') {
					mediaQuery.addEventListener('change', handleMediaChange);
				}
			} catch {
				mediaQuery = null;
			}
		}

		const handleStorage = (event: StorageEvent) => {
			if (event.key !== THEME_STORAGE_KEY) {
				return;
			}
			mode = isThemeMode(event.newValue) ? event.newValue : 'light';
			systemPrefersDark = readSystemPrefersDark();
			applyThemeToDocument(resolveTheme(mode, systemPrefersDark));
		};

		window.addEventListener('storage', handleStorage);

		let disposed = false;
		return () => {
			if (disposed) {
				return;
			}
			disposed = true;
			if (mediaQuery && typeof mediaQuery.removeEventListener === 'function') {
				mediaQuery.removeEventListener('change', handleMediaChange);
			}
			window.removeEventListener('storage', handleStorage);
		};
	}

	return {
		/** Current selected preference ("light", "dark", or "system"). */
		get mode(): ThemeMode {
			return mode;
		},
		/** Concrete applied theme ("light" or "dark"). */
		get resolved(): ResolvedTheme {
			return resolved;
		},
		setTheme,
		initTheme
	};
}

/** Singleton reactive Reqora theme store consumed by root layout and ThemeSwitcher. */
export const themeStore = createThemeStore();
