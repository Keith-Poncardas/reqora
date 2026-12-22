import { describe, expect, it } from 'vitest';
import { parseSafeMarkdown, validateReferenceUrl } from './markdown';

describe('validateReferenceUrl', () => {
	it('normalizes blank values to null and accepts valid http(s) URLs', () => {
		expect(validateReferenceUrl('')).toEqual({ valid: true, normalized: null, error: null });
		expect(validateReferenceUrl('   ')).toEqual({ valid: true, normalized: null, error: null });
		expect(validateReferenceUrl('https://app.example.com/reports?tab=1')).toEqual({
			valid: true,
			normalized: 'https://app.example.com/reports?tab=1',
			error: null
		});
		expect(validateReferenceUrl('http://localhost:5173/projects')).toEqual({
			valid: true,
			normalized: 'http://localhost:5173/projects',
			error: null
		});
	});

	it('rejects non-http(s) schemes, embedded credentials, spaces, and oversized URLs', () => {
		for (const bad of [
			'javascript:alert(1)',
			'JAVASCRIPT:alert(1)',
			'data:text/html,<script>alert(1)</script>',
			'vbscript:msgbox(1)',
			'file:///etc/passwd',
			'ftp://example.com/file',
			'https://user:pass@example.com/private',
			'https://example.com/with space',
			'not-a-url',
			`https://example.com/${'a'.repeat(2050)}`
		]) {
			const res = validateReferenceUrl(bad);
			expect(res.valid, `expected ${bad} to be rejected`).toBe(false);
			expect(res.normalized).toBeNull();
			expect(res.error).toBeTruthy();
		}
	});
});

describe('parseSafeMarkdown', () => {
	it('parses headings, paragraphs, lists, blockquotes, code blocks, inline formatting, and safe links', () => {
		const blocks = parseSafeMarkdown(
			[
				'## Steps to Reproduce',
				'',
				'Click **Export** on *Safari* using `CSV` format via [Docs](https://example.com/docs).',
				'',
				'- First step',
				'- Second step',
				'',
				'1. Ordered one',
				'2. Ordered two',
				'',
				'> Quoted note',
				'',
				'```ts',
				'const safe = "<script>alert(1)</script>";',
				'```'
			].join('\n')
		);

		expect(blocks.map((b) => b.type)).toEqual([
			'heading',
			'paragraph',
			'unordered_list',
			'ordered_list',
			'blockquote',
			'code_block'
		]);

		const para = blocks[1];
		expect(para.type).toBe('paragraph');
		if (para.type === 'paragraph') {
			expect(para.inlines).toContainEqual({ type: 'bold', text: 'Export' });
			expect(para.inlines).toContainEqual({ type: 'italic', text: 'Safari' });
			expect(para.inlines).toContainEqual({ type: 'code', text: 'CSV' });
			expect(para.inlines).toContainEqual({
				type: 'link',
				label: 'Docs',
				href: 'https://example.com/docs'
			});
		}
	});

	it('strips raw HTML/JS payloads and neutralizes unsafe link protocols and markdown images', () => {
		const blocks = parseSafeMarkdown(
			'<script>alert(1)</script><img src=x onerror=alert(2)>Safe text with [bad](javascript:alert(3)) and [data](data:text/html,x) and ![img](https://evil.test/p.png)'
		);

		expect(blocks).toHaveLength(1);
		const para = blocks[0];
		expect(para.type).toBe('paragraph');
		if (para.type === 'paragraph') {
			const combined = para.inlines.map((n) => (n.type === 'link' ? n.href : n.text)).join('');
			expect(combined).toBe('Safe text with bad and data and img');
			expect(para.inlines.some((n) => n.type === 'link')).toBe(false);
		}
	});
});
