/**
 * Pre-paint theme initializer loaded synchronously from <head> to prevent FOUC
 * while remaining strictly compatible with CSP script-src 'self' (no inline script).
 *
 * Reads localStorage key "reqora-theme" ("light" | "dark" | "system"), defaults to
 * "light" when unset/invalid or storage is blocked, and updates <html class="dark">
 * and documentElement.style.colorScheme before first paint.
 */
(function applyInitialTheme() {
	var STORAGE_KEY = 'reqora-theme';
	var mode = 'light';

	try {
		var stored = window.localStorage.getItem(STORAGE_KEY);
		if (stored === 'light' || stored === 'dark' || stored === 'system') {
			mode = stored;
		}
	} catch {
		mode = 'light';
	}

	var prefersDark = false;
	if (mode === 'system' && typeof window.matchMedia === 'function') {
		try {
			prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
		} catch {
			prefersDark = false;
		}
	}

	var isDark = mode === 'dark' || (mode === 'system' && prefersDark);
	var root = document.documentElement;
	root.classList.toggle('dark', isDark);
	root.style.colorScheme = isDark ? 'dark' : 'light';
	root.style.backgroundColor = isDark ? '#09090b' : '#ffffff';
	root.style.color = isDark ? '#fafafa' : '#09090b';
})();
