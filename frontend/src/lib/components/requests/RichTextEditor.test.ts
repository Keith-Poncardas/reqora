import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it } from 'vitest';
import RichTextEditor from './RichTextEditor.svelte';

/** Selects the full text contents of a target node inside the jsdom Selection API. */
function selectNodeText(node: Node): void {
	const range = document.createRange();
	range.selectNodeContents(node);
	const sel = window.getSelection();
	sel?.removeAllRanges();
	sel?.addRange(range);
}

describe('RichTextEditor', () => {
	afterEach(() => {
		cleanup();
	});

	it('exposes strictly the 6 essential formatting tools and zero file inputs', () => {
		render(RichTextEditor, { props: { value: '' } });

		const toolbar = screen.getByRole('toolbar', { name: 'Text formatting' });
		const buttons = within(toolbar).getAllByRole('button');
		expect(buttons).toHaveLength(6);

		expect(within(toolbar).getByRole('button', { name: 'Heading' })).toBeInTheDocument();
		expect(within(toolbar).getByRole('button', { name: 'Normal text' })).toBeInTheDocument();
		expect(within(toolbar).getByRole('button', { name: 'Bold' })).toBeInTheDocument();
		expect(within(toolbar).getByRole('button', { name: 'Bulleted list' })).toBeInTheDocument();
		expect(within(toolbar).getByRole('button', { name: 'Numbered list' })).toBeInTheDocument();
		expect(within(toolbar).getByRole('button', { name: 'Link' })).toBeInTheDocument();
		expect(document.querySelector('input[type="file"]')).toBeNull();
	});

	it('hydrates existing Markdown safely and supports Heading, Normal text, Bold, and Lists', async () => {
		render(RichTextEditor, {
			props: { value: 'Initial summary' }
		});

		const surface = screen.getByRole('textbox');
		const p = surface.querySelector('p')!;
		expect(p).not.toBeNull();
		expect(p.textContent).toBe('Initial summary');

		// Convert paragraph -> Heading (<h2>)
		selectNodeText(p);
		await fireEvent.click(screen.getByRole('button', { name: 'Heading' }));
		expect(surface.querySelector('h2')?.textContent).toBe('Initial summary');

		// Convert Heading -> Bulleted list (<ul><li>)
		selectNodeText(surface.querySelector('h2')!);
		await fireEvent.click(screen.getByRole('button', { name: 'Bulleted list' }));
		expect(surface.querySelector('ul > li')?.textContent).toBe('Initial summary');

		// Convert Bulleted list -> Numbered list (<ol><li>)
		selectNodeText(surface.querySelector('ul > li')!);
		await fireEvent.click(screen.getByRole('button', { name: 'Numbered list' }));
		expect(surface.querySelector('ol > li')?.textContent).toBe('Initial summary');

		// Convert Numbered list -> Normal text (<p>)
		selectNodeText(surface.querySelector('ol > li')!);
		await fireEvent.click(screen.getByRole('button', { name: 'Normal text' }));
		expect(surface.querySelector('p')?.textContent).toBe('Initial summary');
		expect(surface.querySelector('ol')).toBeNull();

		// Bold selected text
		selectNodeText(surface.querySelector('p')!.firstChild!);
		await fireEvent.click(screen.getByRole('button', { name: 'Bold' }));
		expect(surface.querySelector('strong')?.textContent).toBe('Initial summary');
	});

	it('validates Link URLs via inline Popover, inserts safe http(s) links, and supports Remove link', async () => {
		render(RichTextEditor, {
			props: { value: 'Visit docs' }
		});

		const surface = screen.getByRole('textbox');
		const p = surface.querySelector('p')!;
		selectNodeText(p.firstChild!);

		await fireEvent.click(screen.getByRole('button', { name: 'Link' }));

		const popover = await waitFor(() => {
			const el = document.querySelector('[data-slot="rich-text-link-popover"]') as HTMLElement | null;
			expect(el).not.toBeNull();
			return el!;
		});

		const urlInput = within(popover).getByLabelText(/web address/i);
		const applyBtn = within(popover).getByRole('button', { name: 'Apply' });

		// Block non-http(s) URLs inline
		await fireEvent.input(urlInput, { target: { value: 'javascript:alert(1)' } });
		await fireEvent.click(applyBtn);
		expect(within(popover).getByRole('alert')).toHaveTextContent(/http:\/\/ or https:\/\//i);
		expect(surface.querySelector('a')).toBeNull();

		// Apply valid https:// URL
		await fireEvent.input(urlInput, { target: { value: 'https://docs.example.com' } });
		await fireEvent.click(applyBtn);

		await waitFor(() => {
			const anchor = surface.querySelector('a');
			expect(anchor).not.toBeNull();
			expect(anchor?.getAttribute('href')).toBe('https://docs.example.com');
			expect(anchor?.textContent).toBe('Visit docs');
		});

		// Reopen on existing link and remove it
		const anchor = surface.querySelector('a')!;
		selectNodeText(anchor);
		await fireEvent.click(screen.getByRole('button', { name: 'Link' }));

		const editPopover = await waitFor(() => {
			const el = document.querySelector('[data-slot="rich-text-link-popover"]') as HTMLElement | null;
			expect(el).not.toBeNull();
			return el!;
		});
		await fireEvent.click(within(editPopover).getByRole('button', { name: /remove link/i }));

		expect(surface.querySelector('a')).toBeNull();
		expect(surface.textContent).toContain('Visit docs');
	});

	it('sanitizes pasted HTML to plain text', async () => {
		render(RichTextEditor, { props: { value: '' } });

		const surface = screen.getByRole('textbox');
		surface.focus();

		const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as ClipboardEvent;
		Object.defineProperty(pasteEvent, 'clipboardData', {
			value: {
				getData: (type: string) =>
					type === 'text/plain' ? 'Plain pasted note' : '<script>alert(1)</script><b>HTML</b>'
			}
		});
		surface.dispatchEvent(pasteEvent);

		expect(document.querySelector('script')).toBeNull();
		expect(surface.textContent).toContain('Plain pasted note');
	});

	it('hides the placeholder immediately when adding an empty bulleted or numbered list and restores it when returning to normal text', async () => {
		render(RichTextEditor, { props: { value: '' } });

		expect(document.querySelector('[data-slot="rich-text-placeholder"]')).not.toBeNull();

		// Numbered list hides placeholder immediately so "1." never overlaps placeholder text.
		await fireEvent.click(screen.getByRole('button', { name: 'Numbered list' }));
		expect(document.querySelector('[data-slot="rich-text-placeholder"]')).toBeNull();

		// Switching to Bulleted list keeps placeholder hidden.
		await fireEvent.click(screen.getByRole('button', { name: 'Bulleted list' }));
		expect(document.querySelector('[data-slot="rich-text-placeholder"]')).toBeNull();

		// Returning to Normal text on an empty editor restores the placeholder cleanly.
		await fireEvent.click(screen.getByRole('button', { name: 'Normal text' }));
		expect(document.querySelector('[data-slot="rich-text-placeholder"]')).not.toBeNull();
	});
});
