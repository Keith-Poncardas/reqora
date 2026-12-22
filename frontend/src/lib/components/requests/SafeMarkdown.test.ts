import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import SafeMarkdown from './SafeMarkdown.svelte';

describe('SafeMarkdown', () => {
	it('renders formatted basic Markdown and hardened external links without executing raw HTML', () => {
		const { container } = render(SafeMarkdown, {
			content: [
				'## Reproduction',
				'',
				'<script>window.__xss = true;</script><img src=x onerror="window.__xss=true">Check **Export** and [Spec](https://example.com/spec) and [Bad](javascript:alert(1)).'
			].join('\n')
		});

		expect(container.querySelector('script')).toBeNull();
		expect(container.querySelector('img')).toBeNull();
		expect(screen.getByText('Reproduction')).toBeInTheDocument();
		expect(screen.getByText('Export').tagName).toBe('STRONG');

		const safeLink = screen.getByRole('link', { name: 'Spec' });
		expect(safeLink).toHaveAttribute('href', 'https://example.com/spec');
		expect(safeLink).toHaveAttribute('target', '_blank');
		expect(safeLink).toHaveAttribute('rel', 'noopener noreferrer nofollow');

		// Malicious javascript: link must be neutralized to plain text, not an anchor.
		expect(screen.queryByRole('link', { name: 'Bad' })).toBeNull();
		expect(container.textContent).toContain('Bad');
	});

	it('renders literal HTML inside code blocks as escaped text only', () => {
		const { container } = render(SafeMarkdown, {
			content: '```html\n<script>alert(1)</script>\n```'
		});

		expect(container.querySelector('script')).toBeNull();
		expect(container.querySelector('pre code')?.textContent).toBe('<script>alert(1)</script>');
	});
});
