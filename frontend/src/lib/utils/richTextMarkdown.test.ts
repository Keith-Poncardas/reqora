import { describe, expect, it } from 'vitest';
import {
	populateEditorFromMarkdown,
	sanitizePlainText,
	serializeEditorToMarkdown
} from './richTextMarkdown';

describe('richTextMarkdown safe hydration & serialization', () => {
	it('hydrates headings, normal text, bold, bulleted/numbered lists, and http(s) links without innerHTML', () => {
		const root = document.createElement('div');
		const markdown = [
			'## Summary',
			'Please check **CSV export** on [Reports](https://app.example.com/reports).',
			'- Open reports\n- Click **Export**',
			'1. First step\n2. Second step'
		].join('\n\n');

		populateEditorFromMarkdown(root, markdown);

		expect(root.querySelector('h2')?.textContent).toBe('Summary');
		expect(root.querySelector('strong')?.textContent).toBe('CSV export');
		const link = root.querySelector('a');
		expect(link?.getAttribute('href')).toBe('https://app.example.com/reports');
		expect(link?.getAttribute('rel')).toBe('noopener noreferrer nofollow');
		expect(root.querySelectorAll('ul > li')).toHaveLength(2);
		expect(root.querySelectorAll('ol > li')).toHaveLength(2);

		expect(serializeEditorToMarkdown(root)).toBe(markdown);
	});

	it('strips raw HTML/script payloads and neutralizes javascript: links on both hydration and serialization', () => {
		const root = document.createElement('div');
		populateEditorFromMarkdown(
			root,
			'<script>alert(1)</script>Check **CSV** [bad](javascript:alert(1))'
		);

		expect(root.querySelector('script')).toBeNull();
		expect(root.querySelector('a')).toBeNull();
		expect(root.querySelector('strong')?.textContent).toBe('CSV');
		expect(serializeEditorToMarkdown(root)).toBe('Check **CSV** bad');

		// Also neutralize malicious DOM anchors if injected before serialization.
		const p = document.createElement('p');
		const badAnchor = document.createElement('a');
		badAnchor.setAttribute('href', 'javascript:alert(1)');
		badAnchor.textContent = 'click me';
		p.appendChild(badAnchor);
		root.replaceChildren(p);

		expect(serializeEditorToMarkdown(root)).toBe('click me');
	});

	it('preserves legacy inline code, italic, blockquote, and fenced code blocks on Edit round-trip', () => {
		const root = document.createElement('div');
		const legacy = 'Press `N` for *quick* entry.\n\n> Quoted note\n\n```\nconst x = 1;\n```';
		populateEditorFromMarkdown(root, legacy);

		expect(serializeEditorToMarkdown(root)).toBe(legacy);
	});

	it('cleans zero-width helpers, non-breaking spaces, and plain-text paste payloads', () => {
		const root = document.createElement('div');
		const p = document.createElement('p');
		const strong = document.createElement('strong');
		strong.textContent = 'Bold\u00A0text\u200B ';
		p.appendChild(strong);
		root.appendChild(p);

		expect(serializeEditorToMarkdown(root)).toBe('**Bold text**');
		expect(sanitizePlainText('Line 1\r\nLine 2\u0000\rLine 3')).toBe('Line 1\nLine 2\nLine 3');
	});
});
