/**
 * Safe, zero-`innerHTML` bidirectional bridge between Reqora's canonical basic
 * Markdown storage format and the client-friendly Rich Text Editor DOM.
 *
 * Security Invariants:
 * - Hydration strictly builds DOM elements via `document.createElement` and
 *   `document.createTextNode` from {@link parseSafeMarkdown} — never via
 *   `innerHTML` or Svelte `{@html}`.
 * - Links are validated exclusively with {@link validateReferenceUrl}
 *   (`http://` and `https://` only); unsafe schemes (`javascript:`, `data:`,
 *   `vbscript:`) are neutralized to plain text on both hydration and serialization.
 * - Clipboard paste helper strips raw HTML and control characters to plain text.
 */

import {
	parseSafeMarkdown,
	validateReferenceUrl,
	type MarkdownInlineNode
} from '$lib/utils/markdown';

const BLOCK_TAGS = new Set([
	'H1',
	'H2',
	'H3',
	'H4',
	'H5',
	'H6',
	'P',
	'DIV',
	'UL',
	'OL',
	'LI',
	'BLOCKQUOTE',
	'PRE'
]);

/**
 * Strips raw control characters from pasted clipboard plain text while
 * preserving normal newlines and tabs.
 *
 * @param raw - Raw plain text read from clipboard data.
 * @returns Sanitized plain text safe for insertion into the editor.
 */
export function sanitizePlainText(raw: string): string {
	return raw
		.replace(/\r\n/g, '\n')
		.replace(/\r/g, '\n')
		.replace(/[\u0000-\u0008\u000B\u000C\u000E-\u001F\u007F]/g, '');
}

/**
 * Appends typed safe inline Markdown AST nodes as DOM children inside `parent`
 * without using `innerHTML`.
 *
 * @param doc - Owner document used to create nodes.
 * @param parent - Target block or list-item element.
 * @param inlines - Parsed safe inline AST nodes.
 */
function appendInlineNodes(doc: Document, parent: HTMLElement, inlines: MarkdownInlineNode[]): void {
	for (const node of inlines) {
		if (node.type === 'text') {
			parent.appendChild(doc.createTextNode(node.text));
		} else if (node.type === 'bold') {
			const strong = doc.createElement('strong');
			strong.textContent = node.text;
			parent.appendChild(strong);
		} else if (node.type === 'italic') {
			const em = doc.createElement('em');
			em.textContent = node.text;
			parent.appendChild(em);
		} else if (node.type === 'code') {
			const code = doc.createElement('code');
			code.textContent = node.text;
			parent.appendChild(code);
		} else if (node.type === 'link') {
			const checked = validateReferenceUrl(node.href);
			if (checked.valid && checked.normalized) {
				const anchor = doc.createElement('a');
				anchor.href = checked.normalized;
				anchor.target = '_blank';
				anchor.rel = 'noopener noreferrer nofollow';
				anchor.textContent = node.label;
				parent.appendChild(anchor);
			} else {
				parent.appendChild(doc.createTextNode(node.label));
			}
		}
	}
}

/**
 * Hydrates a `contenteditable` editor root element from a basic Markdown string
 * using pure DOM node construction (zero `innerHTML`).
 *
 * @param root - The `contenteditable` editor container element.
 * @param markdown - Stored basic Markdown description.
 */
export function populateEditorFromMarkdown(root: HTMLElement, markdown: string): void {
	const doc = root.ownerDocument;
	root.replaceChildren();

	if (markdown.trim().length === 0) {
		return;
	}

	const blocks = parseSafeMarkdown(markdown);
	for (const block of blocks) {
		if (block.type === 'heading') {
			const h2 = doc.createElement('h2');
			appendInlineNodes(doc, h2, block.inlines);
			root.appendChild(h2);
		} else if (block.type === 'paragraph') {
			const p = doc.createElement('p');
			appendInlineNodes(doc, p, block.inlines);
			root.appendChild(p);
		} else if (block.type === 'unordered_list') {
			const ul = doc.createElement('ul');
			for (const item of block.items) {
				const li = doc.createElement('li');
				appendInlineNodes(doc, li, item);
				ul.appendChild(li);
			}
			root.appendChild(ul);
		} else if (block.type === 'ordered_list') {
			const ol = doc.createElement('ol');
			for (const item of block.items) {
				const li = doc.createElement('li');
				appendInlineNodes(doc, li, item);
				ol.appendChild(li);
			}
			root.appendChild(ol);
		} else if (block.type === 'blockquote') {
			const bq = doc.createElement('blockquote');
			for (const line of block.lines) {
				const p = doc.createElement('p');
				appendInlineNodes(doc, p, line);
				bq.appendChild(p);
			}
			root.appendChild(bq);
		} else if (block.type === 'code_block') {
			const pre = doc.createElement('pre');
			const code = doc.createElement('code');
			code.textContent = block.code;
			pre.appendChild(code);
			root.appendChild(pre);
		}
	}
}

/** Normalizes non-breaking spaces and strips zero-width caret helper markers. */
function cleanTextFragment(raw: string): string {
	return raw.replace(/\u00A0/g, ' ').replace(/\u200B/g, '');
}

/** Wraps inline markdown markers cleanly outside leading/trailing whitespace. */
function wrapInlineMarker(content: string, marker: string): string {
	const cleaned = cleanTextFragment(content);
	if (cleaned.trim().length === 0) {
		return cleaned;
	}
	const leading = cleaned.match(/^\s*/)?.[0] ?? '';
	const trailing = cleaned.match(/\s*$/)?.[0] ?? '';
	const core = cleaned.trim();
	return `${leading}${marker}${core}${marker}${trailing}`;
}

/** Detects whether an inline element carries an explicit bold font-weight style. */
function hasBoldInlineStyle(el: HTMLElement): boolean {
	const weight = el.style?.fontWeight?.trim().toLowerCase();
	if (!weight) return false;
	if (weight === 'bold' || weight === 'bolder') return true;
	const numeric = Number.parseInt(weight, 10);
	return Number.isFinite(numeric) && numeric >= 600;
}

/**
 * Serializes a list of inline DOM nodes into clean basic Markdown inline text,
 * neutralizing unsafe link protocols and stripping stray browser artifacts.
 */
function serializeInlineNodes(nodes: NodeListOf<ChildNode> | ChildNode[]): string {
	const arr = Array.from(nodes);
	let out = '';

	for (let i = 0; i < arr.length; i++) {
		const node = arr[i];
		if (node.nodeType === Node.TEXT_NODE) {
			out += cleanTextFragment(node.textContent ?? '');
			continue;
		}
		if (node.nodeType !== Node.ELEMENT_NODE) {
			continue;
		}
		const el = node as HTMLElement;
		const tag = el.tagName.toUpperCase();

		if (tag === 'BR') {
			// Ignore a lone trailing browser placeholder <br> at the end of a block.
			const isTrailing = arr.slice(i + 1).every((next) => {
				if (next.nodeType === Node.TEXT_NODE) {
					return cleanTextFragment(next.textContent ?? '').length === 0;
				}
				return false;
			});
			if (!isTrailing) {
				out += '\n';
			}
			continue;
		}

		if (tag === 'STRONG' || tag === 'B' || (tag === 'SPAN' && hasBoldInlineStyle(el))) {
			const inner = serializeInlineNodes(el.childNodes);
			out += wrapInlineMarker(inner, '**');
			continue;
		}

		if (tag === 'EM' || tag === 'I') {
			const inner = serializeInlineNodes(el.childNodes);
			out += wrapInlineMarker(inner, '*');
			continue;
		}

		if (tag === 'CODE') {
			const inner = cleanTextFragment(el.textContent ?? '');
			if (inner.length > 0) {
				out += `\`${inner}\``;
			}
			continue;
		}

		if (tag === 'A') {
			const label = cleanTextFragment(el.textContent ?? '').trim();
			const rawHref = el.getAttribute('href') ?? '';
			const checked = validateReferenceUrl(rawHref);
			if (checked.valid && checked.normalized) {
				const safeLabel = (label || checked.normalized).replace(/[[\]]/g, '');
				out += `[${safeLabel}](${checked.normalized})`;
			} else if (label.length > 0) {
				out += label;
			}
			continue;
		}

		// Ignore embedded scripts, styles, or images completely.
		if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'IMG' || tag === 'IFRAME' || tag === 'SVG') {
			continue;
		}

		out += serializeInlineNodes(el.childNodes);
	}

	return out;
}

/** Reports whether an element contains any direct block-level child elements. */
function hasBlockChildren(el: HTMLElement): boolean {
	for (const child of Array.from(el.childNodes)) {
		if (child.nodeType === Node.ELEMENT_NODE) {
			if (BLOCK_TAGS.has((child as HTMLElement).tagName.toUpperCase())) {
				return true;
			}
		}
	}
	return false;
}

/** Recursively collects canonical Markdown blocks from a container element. */
function collectMarkdownBlocks(container: HTMLElement, blocks: string[]): void {
	let inlineBuffer: ChildNode[] = [];

	const flushInlineBuffer = () => {
		if (inlineBuffer.length === 0) return;
		const serialized = serializeInlineNodes(inlineBuffer)
			.split('\n')
			.map((line) => line.trim())
			.filter((line) => line.length > 0)
			.join('\n\n');
		inlineBuffer = [];
		if (serialized.length > 0) {
			blocks.push(serialized);
		}
	};

	for (const child of Array.from(container.childNodes)) {
		if (child.nodeType === Node.TEXT_NODE) {
			inlineBuffer.push(child);
			continue;
		}
		if (child.nodeType !== Node.ELEMENT_NODE) {
			continue;
		}

		const el = child as HTMLElement;
		const tag = el.tagName.toUpperCase();

		if (!BLOCK_TAGS.has(tag)) {
			inlineBuffer.push(child);
			continue;
		}

		flushInlineBuffer();

		if (tag === 'H1' || tag === 'H2' || tag === 'H3' || tag === 'H4' || tag === 'H5' || tag === 'H6') {
			const text = serializeInlineNodes(el.childNodes).replace(/\n+/g, ' ').trim();
			if (text.length > 0) {
				blocks.push(`## ${text}`);
			}
			continue;
		}

		if (tag === 'UL') {
			const items: string[] = [];
			for (const li of Array.from(el.children)) {
				if (li.tagName.toUpperCase() !== 'LI') continue;
				const text = serializeInlineNodes(li.childNodes).replace(/\n+/g, ' ').trim();
				if (text.length > 0) {
					items.push(`- ${text}`);
				}
			}
			if (items.length > 0) {
				blocks.push(items.join('\n'));
			}
			continue;
		}

		if (tag === 'OL') {
			const items: string[] = [];
			let num = 1;
			for (const li of Array.from(el.children)) {
				if (li.tagName.toUpperCase() !== 'LI') continue;
				const text = serializeInlineNodes(li.childNodes).replace(/\n+/g, ' ').trim();
				if (text.length > 0) {
					items.push(`${num}. ${text}`);
					num++;
				}
			}
			if (items.length > 0) {
				blocks.push(items.join('\n'));
			}
			continue;
		}

		if (tag === 'BLOCKQUOTE') {
			const nested: string[] = [];
			collectMarkdownBlocks(el, nested);
			const lines = nested
				.join('\n')
				.split('\n')
				.map((l) => l.trim())
				.filter((l) => l.length > 0)
				.map((l) => `> ${l}`);
			if (lines.length > 0) {
				blocks.push(lines.join('\n'));
			}
			continue;
		}

		if (tag === 'PRE') {
			const code = cleanTextFragment(el.textContent ?? '').replace(/\n+$/, '');
			if (code.length > 0) {
				blocks.push(`\`\`\`\n${code}\n\`\`\``);
			}
			continue;
		}

		if (tag === 'DIV' && hasBlockChildren(el)) {
			collectMarkdownBlocks(el, blocks);
			continue;
		}

		// Standard paragraph (<p>, leaf <div>, or stray <li>)
		const text = serializeInlineNodes(el.childNodes)
			.split('\n')
			.map((l) => l.trim())
			.filter((l) => l.length > 0)
			.join(' ')
			.trim();
		if (text.length > 0) {
			blocks.push(text);
		}
	}

	flushInlineBuffer();
}

/**
 * Serializes the live `contenteditable` editor DOM tree into clean, canonical
 * basic Markdown compatible with Reqora's backend sanitizer and {@link SafeMarkdown}.
 *
 * @param root - The `contenteditable` editor root element.
 * @returns Canonical basic Markdown string (trimmed).
 */
export function serializeEditorToMarkdown(root: HTMLElement): string {
	const blocks: string[] = [];
	collectMarkdownBlocks(root, blocks);
	return blocks.join('\n\n').trim();
}
