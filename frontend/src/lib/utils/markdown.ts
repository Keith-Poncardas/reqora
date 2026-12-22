/**
 * Pure TypeScript basic Markdown AST parser and inert `http(s)` reference URL
 * validator for Reqora.
 *
 * Security Invariants:
 * - Never outputs raw HTML strings and never requires Svelte `{@html}`.
 * - Strips raw HTML tags/comments outside code spans/blocks so client-side
 *   preview faithfully mirrors server-side sanitization.
 * - Accepts strictly `http://` and `https://` URLs with a non-empty hostname
 *   and zero embedded userinfo (`user:pass@`), neutralizing `javascript:`,
 *   `vbscript:`, `data:`, and obfuscated protocols.
 */

/** Maximum reference URL length matching PostgreSQL `chk_requests_reference_url`. */
export const MAX_REFERENCE_URL_LENGTH = 2048;

/** Inline AST node rendered safely via pure Svelte text interpolation. */
export type MarkdownInlineNode =
	| { type: 'text'; text: string }
	| { type: 'bold'; text: string }
	| { type: 'italic'; text: string }
	| { type: 'code'; text: string }
	| { type: 'link'; label: string; href: string };

/** Block AST node rendered safely by {@link SafeMarkdown}. */
export type MarkdownBlockNode =
	| { type: 'heading'; level: 1 | 2 | 3; inlines: MarkdownInlineNode[] }
	| { type: 'paragraph'; inlines: MarkdownInlineNode[] }
	| { type: 'code_block'; language: string; code: string }
	| { type: 'blockquote'; lines: MarkdownInlineNode[][] }
	| { type: 'unordered_list'; items: MarkdownInlineNode[][] }
	| { type: 'ordered_list'; items: MarkdownInlineNode[][] };

/** Result returned by {@link validateReferenceUrl}. */
export interface ReferenceUrlValidationResult {
	valid: boolean;
	normalized: string | null;
	error: string | null;
}

const HTML_COMMENT_RE = /<!--[\s\S]*?-->|<!--[\s\S]*$/gi;
const DANGEROUS_BLOCK_RE =
	/<\s*(script|style|iframe|object|embed|noscript|svg|math|template)\b[^>]*>[\s\S]*?<\s*\/\s*(script|style|iframe|object|embed|noscript|svg|math|template)\s*>/gi;
const DANGEROUS_OPEN_RE = /<\s*(script|style)\b[^>]*>[\s\S]*$/gi;
const RAW_HTML_TAG_RE = /<\/?[a-z][a-z0-9:-]*(?:\s[^<>]*|\/[^<>]*)?\/?>/gi;
const HTTP_AUTOLINK_RE = /<(https?:\/\/[^\s<>]+)>/gi;

/**
 * Validates an optional reference URL client-side using the same strict
 * `http://` / `https://` rules enforced by the Go backend (no embedded
 * credentials, no whitespace or control characters, max 2048 characters).
 *
 * @param raw - User-entered URL string.
 * @returns Validation result with normalized URL (or `null` when blank).
 */
export function validateReferenceUrl(raw: string): ReferenceUrlValidationResult {
	const trimmed = raw.trim();
	if (trimmed.length === 0) {
		return { valid: true, normalized: null, error: null };
	}
	if (trimmed.length > MAX_REFERENCE_URL_LENGTH) {
		return {
			valid: false,
			normalized: null,
			error: `Reference URL must be ${MAX_REFERENCE_URL_LENGTH} characters or fewer.`
		};
	}
	for (let i = 0; i < trimmed.length; i++) {
		const code = trimmed.charCodeAt(i);
		if (code <= 0x20 || code === 0x7f) {
			return {
				valid: false,
				normalized: null,
				error: 'Reference URL must not contain spaces or control characters.'
			};
		}
	}

	let parsed: URL;
	try {
		parsed = new URL(trimmed);
	} catch {
		return {
			valid: false,
			normalized: null,
			error: 'Reference URL must be a valid http:// or https:// URL.'
		};
	}

	const protocol = parsed.protocol.toLowerCase();
	if (protocol !== 'http:' && protocol !== 'https:') {
		return {
			valid: false,
			normalized: null,
			error: 'Reference URL must start with http:// or https://.'
		};
	}
	if (!parsed.hostname) {
		return {
			valid: false,
			normalized: null,
			error: 'Reference URL must include a valid hostname.'
		};
	}
	if (parsed.username !== '' || parsed.password !== '') {
		return {
			valid: false,
			normalized: null,
			error: 'Reference URL must not contain embedded credentials.'
		};
	}

	return { valid: true, normalized: trimmed, error: null };
}

/**
 * Strips dangerous HTML blocks, raw HTML tags, and comments from a non-code
 * prose chunk iteratively so nested tag tricks cannot survive preview rendering.
 *
 * @param input - Prose string outside code blocks/spans.
 * @returns Sanitized prose string.
 */
function stripUnsafeHtmlProse(input: string): string {
	let s = input.replace(HTTP_AUTOLINK_RE, (_m, candidate: string) => {
		const check = validateReferenceUrl(candidate);
		return check.valid && check.normalized ? check.normalized : '';
	});
	for (let pass = 0; pass < 8; pass++) {
		const prev = s;
		s = s
			.replace(HTML_COMMENT_RE, '')
			.replace(DANGEROUS_BLOCK_RE, '')
			.replace(DANGEROUS_OPEN_RE, '')
			.replace(RAW_HTML_TAG_RE, '');
		if (s === prev) break;
	}
	return s;
}

/**
 * Parses inline basic Markdown (`code`, `**bold**`, `*italic*`, `[label](url)`)
 * into typed AST nodes, neutralizing images and non-`http(s)` links safely.
 *
 * @param rawLine - Single line or paragraph text.
 * @returns Ordered list of safe inline AST nodes.
 */
export function parseSafeInlineMarkdown(rawLine: string): MarkdownInlineNode[] {
	const nodes: MarkdownInlineNode[] = [];
	const pushText = (text: string) => {
		if (!text) return;
		const last = nodes[nodes.length - 1];
		if (last && last.type === 'text') {
			last.text += text;
		} else {
			nodes.push({ type: 'text', text });
		}
	};

	// First split out inline backtick code spans so HTML inside backticks stays literal.
	let idx = 0;
	while (idx < rawLine.length) {
		const tick = rawLine.indexOf('`', idx);
		if (tick === -1) {
			parseProseInlines(stripUnsafeHtmlProse(rawLine.slice(idx)), nodes, pushText);
			break;
		}
		if (tick > idx) {
			parseProseInlines(stripUnsafeHtmlProse(rawLine.slice(idx, tick)), nodes, pushText);
		}
		const close = rawLine.indexOf('`', tick + 1);
		if (close === -1) {
			parseProseInlines(stripUnsafeHtmlProse(rawLine.slice(tick)), nodes, pushText);
			break;
		}
		const codeContent = rawLine.slice(tick + 1, close);
		if (codeContent.length > 0) {
			nodes.push({ type: 'code', text: codeContent });
		}
		idx = close + 1;
	}

	return nodes;
}

/**
 * Parses bold, italic, and safe `http(s)` links inside already HTML-stripped prose.
 */
function parseProseInlines(
	prose: string,
	nodes: MarkdownInlineNode[],
	pushText: (text: string) => void
): void {
	// Neutralize Markdown images ![alt](url) -> alt (v1 disallows embedded images).
	const normalized = prose.replace(/!\[([^\]]*)\]\(((?:[^()\n]|\([^()\n]*\))*)\)/g, '$1');
	const tokenRe =
		/(\*\*([^*\n]+)\*\*|\*([^*\n]+)\*|\[([^\]]+)\]\(((?:[^()\n]|\([^()\n]*\))*)\))/g;

	let lastIndex = 0;
	let match: RegExpExecArray | null;
	while ((match = tokenRe.exec(normalized)) !== null) {
		if (match.index > lastIndex) {
			pushText(normalized.slice(lastIndex, match.index));
		}

		if (match[2] !== undefined) {
			nodes.push({ type: 'bold', text: match[2] });
		} else if (match[3] !== undefined) {
			nodes.push({ type: 'italic', text: match[3] });
		} else if (match[4] !== undefined && match[5] !== undefined) {
			const label = match[4];
			const target = extractLinkTarget(match[5]);
			const checked = validateReferenceUrl(target);
			if (checked.valid && checked.normalized) {
				nodes.push({ type: 'link', label, href: checked.normalized });
			} else {
				pushText(label);
			}
		}

		lastIndex = tokenRe.lastIndex;
	}

	if (lastIndex < normalized.length) {
		pushText(normalized.slice(lastIndex));
	}
}

/**
 * Extracts the URL destination from a Markdown link target, trimming optional
 * angle brackets and trailing title text.
 */
function extractLinkTarget(raw: string): string {
	let target = raw.trim();
	if (!target) return '';
	if (target.startsWith('<')) {
		const end = target.indexOf('>');
		if (end > 1) {
			target = target.slice(1, end).trim();
		}
	}
	const spaceIdx = target.search(/\s/);
	if (spaceIdx !== -1) {
		target = target.slice(0, spaceIdx);
	}
	return target.trim();
}

/**
 * Parses basic Markdown into a typed block AST safe for zero-`{@html}`
 * rendering via {@link SafeMarkdown}.
 *
 * Supported constructs: `#`/`##`/`###` headings, paragraphs, fenced code
 * blocks, blockquotes, unordered/ordered lists, bold, italic, inline code,
 * and strictly validated `http(s)` links.
 *
 * @param source - Basic Markdown source string.
 * @returns Ordered array of safe {@link MarkdownBlockNode} items.
 */
export function parseSafeMarkdown(source: string): MarkdownBlockNode[] {
	const normalized = source.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
	const lines = normalized.split('\n');
	const blocks: MarkdownBlockNode[] = [];

	let i = 0;
	while (i < lines.length) {
		const line = lines[i];
		const trimmed = line.trim();

		if (trimmed.length === 0) {
			i++;
			continue;
		}

		// Fenced code block (```lang ... ```)
		const fenceMatch = line.match(/^\s{0,3}```(.*)$/);
		if (fenceMatch) {
			const language = stripUnsafeHtmlProse(fenceMatch[1].trim());
			const codeLines: string[] = [];
			i++;
			while (i < lines.length && !/^\s{0,3}```\s*$/.test(lines[i])) {
				codeLines.push(lines[i]);
				i++;
			}
			if (i < lines.length) {
				i++; // consume closing fence
			}
			blocks.push({ type: 'code_block', language, code: codeLines.join('\n') });
			continue;
		}

		// Headings (#, ##, ###)
		const headingMatch = trimmed.match(/^(#{1,3})\s+(.+)$/);
		if (headingMatch) {
			const level = headingMatch[1].length as 1 | 2 | 3;
			const inlines = parseSafeInlineMarkdown(headingMatch[2]);
			if (inlines.length > 0) {
				blocks.push({ type: 'heading', level, inlines });
			}
			i++;
			continue;
		}

		// Blockquote (> ...)
		if (/^\s*>\s?/.test(line)) {
			const quoteLines: MarkdownInlineNode[][] = [];
			while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
				const content = lines[i].replace(/^\s*>\s?/, '');
				const inlines = parseSafeInlineMarkdown(content);
				if (inlines.length > 0) {
					quoteLines.push(inlines);
				}
				i++;
			}
			if (quoteLines.length > 0) {
				blocks.push({ type: 'blockquote', lines: quoteLines });
			}
			continue;
		}

		// Unordered list (- item or * item)
		if (/^\s*[-*]\s+/.test(line)) {
			const items: MarkdownInlineNode[][] = [];
			while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
				const content = lines[i].replace(/^\s*[-*]\s+/, '');
				const inlines = parseSafeInlineMarkdown(content);
				if (inlines.length > 0) {
					items.push(inlines);
				}
				i++;
			}
			if (items.length > 0) {
				blocks.push({ type: 'unordered_list', items });
			}
			continue;
		}

		// Ordered list (1. item)
		if (/^\s*\d+\.\s+/.test(line)) {
			const items: MarkdownInlineNode[][] = [];
			while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
				const content = lines[i].replace(/^\s*\d+\.\s+/, '');
				const inlines = parseSafeInlineMarkdown(content);
				if (inlines.length > 0) {
					items.push(inlines);
				}
				i++;
			}
			if (items.length > 0) {
				blocks.push({ type: 'ordered_list', items });
			}
			continue;
		}

		// Paragraph: group consecutive plain lines until blank line or next block opener.
		const paraLines: string[] = [];
		while (i < lines.length) {
			const cur = lines[i];
			const curTrim = cur.trim();
			if (
				curTrim.length === 0 ||
				/^\s{0,3}```/.test(cur) ||
				/^#{1,3}\s+/.test(curTrim) ||
				/^\s*>\s?/.test(cur) ||
				/^\s*[-*]\s+/.test(cur) ||
				/^\s*\d+\.\s+/.test(cur)
			) {
				break;
			}
			paraLines.push(cur);
			i++;
		}
		const inlines = parseSafeInlineMarkdown(paraLines.join(' '));
		if (inlines.length > 0) {
			blocks.push({ type: 'paragraph', inlines });
		}
	}

	return blocks;
}
