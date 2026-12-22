import '@testing-library/jest-dom/vitest';

/**
 * Controllable matchMedia mock used by Vitest jsdom suites to simulate OS
 * prefers-color-scheme changes deterministically.
 */
export interface MatchMediaController {
	setMatches: (next: boolean) => void;
}

/**
 * Installs a deterministic window.matchMedia mock on the jsdom global object
 * and returns a controller for emitting live MediaQueryList change events.
 *
 * @param initialMatches - Initial value returned for `(prefers-color-scheme: dark)`.
 * @returns Controller allowing tests to flip OS dark-mode preference dynamically.
 */
export function installMatchMediaMock(initialMatches = false): MatchMediaController {
	let matches = initialMatches;
	const listeners = new Set<(event: MediaQueryListEvent) => void>();

	const mockMatchMedia = (query: string): MediaQueryList =>
		({
			get matches() {
				return query.includes('dark') ? matches : false;
			},
			media: query,
			onchange: null,
			addEventListener: (_type: string, listener: EventListenerOrEventListenerObject) => {
				if (typeof listener === 'function') {
					listeners.add(listener as (event: MediaQueryListEvent) => void);
				}
			},
			removeEventListener: (_type: string, listener: EventListenerOrEventListenerObject) => {
				if (typeof listener === 'function') {
					listeners.delete(listener as (event: MediaQueryListEvent) => void);
				}
			},
			addListener: () => {},
			removeListener: () => {},
			dispatchEvent: () => true
		}) as MediaQueryList;

	Object.defineProperty(window, 'matchMedia', {
		writable: true,
		configurable: true,
		value: mockMatchMedia
	});

	return {
		setMatches(next: boolean) {
			matches = next;
			const event = {
				matches: next,
				media: '(prefers-color-scheme: dark)'
			} as MediaQueryListEvent;
			for (const listener of listeners) {
				listener(event);
			}
		}
	};
}

// Install a baseline light-mode matchMedia mock for all jsdom component tests.
installMatchMediaMock(false);
