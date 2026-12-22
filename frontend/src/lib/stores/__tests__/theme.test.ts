import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
	THEME_STORAGE_KEY,
	readStoredTheme,
	resolveTheme,
	themeStore
} from '$lib/stores/theme.svelte';
import { installMatchMediaMock } from '../../../test/setup';

const themeInitScript = readFileSync(resolve(process.cwd(), 'static/theme-init.js'), 'utf8');

/**
 * Executes static/theme-init.js directly against the current jsdom document
 * to verify zero-FOUC pre-paint behavior under strict CSP external script rules.
 */
function runPrePaintScript(): void {
	new Function(themeInitScript)();
}

describe('themeStore & static/theme-init.js FOUC guard', () => {
	beforeEach(() => {
		window.localStorage.clear();
		document.documentElement.classList.remove('dark');
		document.documentElement.style.colorScheme = '';
		installMatchMediaMock(false);
		themeStore.setTheme('light');
		window.localStorage.clear();
	});

	it('resolves light, dark, and system modes accurately', () => {
		expect(resolveTheme('light', true)).toBe('light');
		expect(resolveTheme('dark', false)).toBe('dark');
		expect(resolveTheme('system', false)).toBe('light');
		expect(resolveTheme('system', true)).toBe('dark');
	});

	it('defaults to light when localStorage is empty or corrupted', () => {
		expect(readStoredTheme()).toBe('light');
		window.localStorage.setItem(THEME_STORAGE_KEY, 'neon-rainbow');
		expect(readStoredTheme()).toBe('light');
	});

	it('persists theme selection and toggles html.dark class dynamically', () => {
		themeStore.setTheme('dark');
		expect(themeStore.mode).toBe('dark');
		expect(themeStore.resolved).toBe('dark');
		expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('dark');
		expect(document.documentElement.classList.contains('dark')).toBe(true);
		expect(document.documentElement.style.colorScheme).toBe('dark');

		themeStore.setTheme('light');
		expect(themeStore.resolved).toBe('light');
		expect(document.documentElement.classList.contains('dark')).toBe(false);
		expect(document.documentElement.style.colorScheme).toBe('light');
	});

	it('tracks live OS prefers-color-scheme changes in system mode', () => {
		const media = installMatchMediaMock(false);
		window.localStorage.setItem(THEME_STORAGE_KEY, 'system');

		const cleanup = themeStore.initTheme();
		expect(themeStore.mode).toBe('system');
		expect(themeStore.resolved).toBe('light');
		expect(document.documentElement.classList.contains('dark')).toBe(false);

		media.setMatches(true);
		expect(themeStore.resolved).toBe('dark');
		expect(document.documentElement.classList.contains('dark')).toBe(true);

		media.setMatches(false);
		expect(themeStore.resolved).toBe('light');
		expect(document.documentElement.classList.contains('dark')).toBe(false);

		cleanup();
	});

	it('applies pre-paint theme cleanly via external static/theme-init.js', () => {
		runPrePaintScript();
		expect(document.documentElement.classList.contains('dark')).toBe(false);
		expect(document.documentElement.style.colorScheme).toBe('light');

		window.localStorage.setItem(THEME_STORAGE_KEY, 'dark');
		runPrePaintScript();
		expect(document.documentElement.classList.contains('dark')).toBe(true);
		expect(document.documentElement.style.colorScheme).toBe('dark');

		installMatchMediaMock(true);
		window.localStorage.setItem(THEME_STORAGE_KEY, 'system');
		runPrePaintScript();
		expect(document.documentElement.classList.contains('dark')).toBe(true);

		// Blocked localStorage must degrade cleanly to light mode without throwing.
		const getItemSpy = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
			throw new DOMException('Blocked', 'SecurityError');
		});
		expect(() => runPrePaintScript()).not.toThrow();
		expect(document.documentElement.classList.contains('dark')).toBe(false);
		getItemSpy.mockRestore();
	});
});
