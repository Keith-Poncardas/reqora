import { clsx, type ClassValue } from 'clsx';
import { extendTailwindMerge } from 'tailwind-merge';

/**
 * Custom tailwind-merge configuration registering Reqora's typography scale
 * utilities (`text-display`, `text-heading-lg`, `text-heading-sm`, `text-body-sm`,
 * `text-caption`, `text-mono-sm`) in the `font-size` class group so they are
 * never stripped when combined with `text-*` color classes.
 */
export const twMergeConfig = {
	extend: {
		classGroups: {
			'font-size': [
				{
					text: ['display', 'heading-lg', 'heading-sm', 'body-sm', 'caption', 'mono-sm']
				}
			]
		}
	}
};

const customTwMerge = extendTailwindMerge(twMergeConfig);

/**
 * Merges conditional class lists and resolves conflicting Tailwind CSS utilities
 * deterministically while preserving custom Reqora typography scale tokens.
 *
 * @param inputs - Class strings, arrays, or conditional class maps.
 * @returns Deduplicated Tailwind class string.
 */
export function cn(...inputs: ClassValue[]): string {
	return customTwMerge(clsx(inputs));
}

/**
 * Helper type used by shadcn-svelte / Bits UI wrapper components that expose
 * an optional bindable DOM element reference.
 */
export type WithElementRef<T, U extends HTMLElement = HTMLElement> = T & {
	ref?: U | null;
};

/**
 * Helper type stripping Bits UI internal child/children snippets when a wrapper
 * component provides its own structured children contract.
 */
export type WithoutChildrenOrChild<T> = Omit<T, 'child' | 'children'>;
