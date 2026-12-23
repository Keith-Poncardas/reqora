<script lang="ts">
	import Bold from '@lucide/svelte/icons/bold';
	import Heading2 from '@lucide/svelte/icons/heading-2';
	import Link from '@lucide/svelte/icons/link';
	import List from '@lucide/svelte/icons/list';
	import ListOrdered from '@lucide/svelte/icons/list-ordered';
	import Pilcrow from '@lucide/svelte/icons/pilcrow';
	import Unlink from '@lucide/svelte/icons/unlink';
	import { Button } from '$lib/components/ui/button';
	import { Input } from '$lib/components/ui/input';
	import { Label } from '$lib/components/ui/label';
	import { Popover, PopoverContent, PopoverTrigger } from '$lib/components/ui/popover';
	import { cn } from '$lib/utils';
	import { MAX_REFERENCE_URL_LENGTH, validateReferenceUrl } from '$lib/utils/markdown';
	import {
		populateEditorFromMarkdown,
		sanitizePlainText,
		serializeEditorToMarkdown
	} from '$lib/utils/richTextMarkdown';

	/**
	 * Clean, minimal, zero-dependency Rich Text Editor for non-technical clients.
	 *
	 * Exposes strictly 6 essential formatting controls (Heading, Normal text,
	 * Bold, Bulleted list, Numbered list, and inline http(s)-validated Link)
	 * while storing and hydrating canonical basic Markdown without `{@html}`
	 * or `innerHTML`.
	 */
	interface Props {
		/** DOM id applied to the editable surface (preserves label & E2E hooks). */
		id?: string;
		/** Canonical basic Markdown value (bindable). */
		value?: string;
		/** Helpful plain-English placeholder shown when the editor is empty. */
		placeholder?: string;
		/** Whether the editor and toolbar are disabled during submission. */
		disabled?: boolean;
		/** Marks the editor surface invalid for accessibility and border styling. */
		invalid?: boolean;
		/** Optional `aria-labelledby` element id connecting the Description label. */
		ariaLabelledBy?: string;
	}

	let {
		id = 'request-form-description',
		value = $bindable(''),
		placeholder = 'Describe what you need or what happened. Use the toolbar above to add headings, bold text, lists, or links.',
		disabled = false,
		invalid = false,
		ariaLabelledBy
	}: Props = $props();

	let editorEl = $state<HTMLDivElement | null>(null);
	let lastSyncedMarkdown = $state<string | null>(null);
	let hasListBlock = $state(false);

	// Live toolbar active indicators
	let activeBlock = $state<'paragraph' | 'heading' | 'ul' | 'ol'>('paragraph');
	let isBoldActive = $state(false);
	let isLinkActive = $state(false);

	// Inline Link Popover state
	let linkPopoverOpen = $state(false);
	let linkUrl = $state('');
	let linkText = $state('');
	let linkError = $state<string | null>(null);
	let savedRange = $state<Range | null>(null);
	let editingAnchor = $state<HTMLAnchorElement | null>(null);

	const showPlaceholder = $derived(value.trim().length === 0 && !hasListBlock);

	/** Focuses the editable surface programmatically (e.g., when clicking its Label). */
	export function focus(): void {
		editorEl?.focus();
	}

	/**
	 * Hydrates the editor DOM whenever `value` changes externally (such as
	 * opening Create vs. Edit mode), without clobbering user typing/caret state.
	 */
	$effect(() => {
		const el = editorEl;
		const nextValue = value;
		if (!el) return;
		if (lastSyncedMarkdown === nextValue) return;
		populateEditorFromMarkdown(el, nextValue);
		lastSyncedMarkdown = nextValue;
		refreshToolbarState();
	});

	/** Serializes current editor DOM back into the bound Markdown `value`. */
	function syncValueFromDom(): void {
		if (!editorEl) return;
		const serialized = serializeEditorToMarkdown(editorEl);
		lastSyncedMarkdown = serialized;
		value = serialized;
		refreshToolbarState();
	}

	/** Returns the active DOM Range if it resides inside the editor surface. */
	function getEditorRange(): Range | null {
		if (!editorEl) return null;
		const sel = window.getSelection();
		if (!sel || sel.rangeCount === 0) return null;
		const range = sel.getRangeAt(0);
		if (!editorEl.contains(range.commonAncestorContainer)) return null;
		return range;
	}

	/** Places a collapsed caret at the end of `node` (or inside an empty element). */
	function placeCaretAtEnd(node: Node): void {
		const sel = window.getSelection();
		if (!sel) return;
		const range = document.createRange();
		if (node.nodeType === Node.TEXT_NODE) {
			const len = node.textContent?.length ?? 0;
			range.setStart(node, len);
			range.collapse(true);
		} else {
			range.selectNodeContents(node);
			range.collapse(false);
		}
		sel.removeAllRanges();
		sel.addRange(range);
	}

	/** Finds the nearest ancestor matching `predicate` strictly inside `editorEl`. */
	function findAncestor(node: Node | null, predicate: (el: HTMLElement) => boolean): HTMLElement | null {
		if (!editorEl) return null;
		let cur: Node | null = node;
		while (cur && cur !== editorEl) {
			if (cur.nodeType === Node.ELEMENT_NODE && predicate(cur as HTMLElement)) {
				return cur as HTMLElement;
			}
			cur = cur.parentNode;
		}
		return null;
	}

	/** Updates toolbar pressed/active states and list-block presence from editor DOM. */
	function refreshToolbarState(): void {
		hasListBlock = editorEl ? editorEl.querySelector('ul, ol') !== null : false;
		const range = getEditorRange();
		if (!range) {
			activeBlock = 'paragraph';
			isBoldActive = false;
			isLinkActive = false;
			return;
		}

		const anchorNode = range.startContainer;
		const boldEl = findAncestor(anchorNode, (el) => {
			const tag = el.tagName.toUpperCase();
			return tag === 'STRONG' || tag === 'B';
		});
		const linkEl = findAncestor(anchorNode, (el) => el.tagName.toUpperCase() === 'A');
		const listEl = findAncestor(anchorNode, (el) => {
			const tag = el.tagName.toUpperCase();
			return tag === 'UL' || tag === 'OL';
		});
		const headingEl = findAncestor(anchorNode, (el) => /^H[1-6]$/.test(el.tagName.toUpperCase()));

		isBoldActive = boldEl !== null;
		isLinkActive = linkEl !== null;

		if (listEl) {
			activeBlock = listEl.tagName.toUpperCase() === 'OL' ? 'ol' : 'ul';
		} else if (headingEl) {
			activeBlock = 'heading';
		} else {
			activeBlock = 'paragraph';
		}
	}

	/**
	 * Ensures the editor has at least one editable block element (`<p>`, `<h2>`,
	 * or `<li>`) containing the active caret, wrapping loose root text nodes when needed.
	 */
	function ensureActiveBlock(): HTMLElement | null {
		if (!editorEl) return null;
		editorEl.focus();

		let range = getEditorRange();
		if (!range) {
			if (editorEl.lastElementChild) {
				placeCaretAtEnd(editorEl.lastElementChild);
			} else if (editorEl.childNodes.length > 0) {
				const p = document.createElement('p');
				while (editorEl.firstChild) {
					p.appendChild(editorEl.firstChild);
				}
				editorEl.appendChild(p);
				placeCaretAtEnd(p);
			} else {
				const p = document.createElement('p');
				p.appendChild(document.createElement('br'));
				editorEl.appendChild(p);
				placeCaretAtEnd(p);
			}
			range = getEditorRange();
		}

		if (!range) return null;

		const existingBlock = findAncestor(range.startContainer, (el) => {
			const tag = el.tagName.toUpperCase();
			return tag === 'LI' || tag === 'P' || tag === 'DIV' || /^H[1-6]$/.test(tag);
		});
		if (existingBlock) {
			return existingBlock;
		}

		// Wrap loose root-level text/inline node inside a clean <p>.
		const p = document.createElement('p');
		if (range.startContainer === editorEl) {
			if (editorEl.childNodes.length === 0) {
				p.appendChild(document.createElement('br'));
				editorEl.appendChild(p);
			} else {
				const target = editorEl.childNodes[range.startOffset] ?? editorEl.lastChild;
				if (target && target.nodeType === Node.ELEMENT_NODE) {
					const tag = (target as HTMLElement).tagName.toUpperCase();
					if (tag === 'P' || tag === 'DIV' || /^H[1-6]$/.test(tag)) {
						return target as HTMLElement;
					}
					if (tag === 'UL' || tag === 'OL') {
						const li = (target as HTMLElement).querySelector('li');
						if (li) return li;
					}
				}
				if (target) {
					editorEl.insertBefore(p, target);
					p.appendChild(target);
				} else {
					p.appendChild(document.createElement('br'));
					editorEl.appendChild(p);
				}
			}
		} else {
			let topNode: Node = range.startContainer;
			while (topNode.parentNode && topNode.parentNode !== editorEl) {
				topNode = topNode.parentNode;
			}
			editorEl.insertBefore(p, topNode);
			p.appendChild(topNode);
		}
		placeCaretAtEnd(p);
		return p;
	}

	/** Replaces a block element with a new tag name, preserving all child nodes. */
	function replaceBlockTag(block: HTMLElement, nextTag: 'h2' | 'p'): HTMLElement {
		const nextEl = document.createElement(nextTag);
		while (block.firstChild) {
			nextEl.appendChild(block.firstChild);
		}
		if (nextEl.childNodes.length === 0) {
			nextEl.appendChild(document.createElement('br'));
		}
		block.replaceWith(nextEl);
		placeCaretAtEnd(nextEl);
		return nextEl;
	}

	/**
	 * Lifts a list item `li` out of its parent `<ul>` or `<ol>` into a standalone
	 * `<p>` or `<h2>`, splitting the surrounding list cleanly if siblings remain.
	 */
	function liftListItem(li: HTMLElement, targetTag: 'p' | 'h2'): HTMLElement {
		const list = li.parentElement;
		const replacement = document.createElement(targetTag);
		while (li.firstChild) {
			replacement.appendChild(li.firstChild);
		}
		if (replacement.childNodes.length === 0) {
			replacement.appendChild(document.createElement('br'));
		}

		if (!list || (list.tagName.toUpperCase() !== 'UL' && list.tagName.toUpperCase() !== 'OL')) {
			li.replaceWith(replacement);
			placeCaretAtEnd(replacement);
			return replacement;
		}

		const items = Array.from(list.children);
		const idx = items.indexOf(li);
		const before = items.slice(0, idx);
		const after = items.slice(idx + 1);

		const parent = list.parentNode;
		if (!parent) {
			return replacement;
		}

		if (before.length === 0 && after.length === 0) {
			list.replaceWith(replacement);
		} else if (before.length === 0) {
			parent.insertBefore(replacement, list);
			li.remove();
		} else if (after.length === 0) {
			li.remove();
			list.after(replacement);
		} else {
			const secondList = document.createElement(list.tagName.toLowerCase());
			for (const item of after) {
				secondList.appendChild(item);
			}
			li.remove();
			list.after(replacement, secondList);
		}

		placeCaretAtEnd(replacement);
		return replacement;
	}

	/** Tool 1: Toggles the active block between Heading (`<h2>`) and Normal text (`<p>`). */
	function handleToggleHeading(): void {
		if (disabled) return;
		const block = ensureActiveBlock();
		if (!block) return;

		const tag = block.tagName.toUpperCase();
		if (/^H[1-6]$/.test(tag)) {
			replaceBlockTag(block, 'p');
		} else if (tag === 'LI') {
			liftListItem(block, 'h2');
		} else {
			replaceBlockTag(block, 'h2');
		}
		syncValueFromDom();
	}

	/** Tool 2: Converts the active block or list item into Normal text (`<p>`). */
	function handleNormalText(): void {
		if (disabled) return;
		const block = ensureActiveBlock();
		if (!block) return;

		const tag = block.tagName.toUpperCase();
		if (tag === 'LI') {
			liftListItem(block, 'p');
		} else if (tag !== 'P') {
			replaceBlockTag(block, 'p');
		}
		syncValueFromDom();
	}

	/** Unwraps an inline formatting element while preserving its child nodes. */
	function unwrapElement(el: HTMLElement): Node | null {
		const parent = el.parentNode;
		if (!parent) return null;
		let lastMoved: Node | null = null;
		while (el.firstChild) {
			lastMoved = el.firstChild;
			parent.insertBefore(el.firstChild, el);
		}
		el.remove();
		return lastMoved;
	}

	/** Tool 3: Toggles bold (`<strong>`) on the current selection or caret position. */
	function handleToggleBold(): void {
		if (disabled || !editorEl) return;
		editorEl.focus();

		let range = getEditorRange();
		if (!range) {
			ensureActiveBlock();
			range = getEditorRange();
		}
		if (!range) return;

		const existingBold = findAncestor(range.commonAncestorContainer, (el) => {
			const tag = el.tagName.toUpperCase();
			return tag === 'STRONG' || tag === 'B';
		});

		if (range.collapsed) {
			if (existingBold) {
				// Exit bold typing by moving caret just after the bold element (or unwrap if empty).
				if ((existingBold.textContent ?? '').replace(/\u200B/g, '').trim().length === 0) {
					const p = existingBold.parentNode;
					existingBold.remove();
					if (p) placeCaretAtEnd(p);
				} else {
					const spacer = document.createTextNode('\u200B');
					existingBold.after(spacer);
					placeCaretAtEnd(spacer);
				}
			} else {
				const strong = document.createElement('strong');
				const marker = document.createTextNode('\u200B');
				strong.appendChild(marker);
				range.insertNode(strong);
				placeCaretAtEnd(marker);
			}
			syncValueFromDom();
			return;
		}

		if (existingBold) {
			// Split or unwrap the existing bold element around the selected text.
			const selectedText = range.toString();
			const fullText = existingBold.textContent ?? '';
			if (selectedText === fullText) {
				const last = unwrapElement(existingBold);
				if (last) placeCaretAtEnd(last);
			} else {
				const beforeRange = document.createRange();
				beforeRange.setStart(existingBold, 0);
				beforeRange.setEnd(range.startContainer, range.startOffset);

				const afterRange = document.createRange();
				afterRange.setStart(range.endContainer, range.endOffset);
				afterRange.setEnd(existingBold, existingBold.childNodes.length);

				const beforeFrag = beforeRange.cloneContents();
				const selectedFrag = range.cloneContents();
				const afterFrag = afterRange.cloneContents();

				const parent = existingBold.parentNode;
				if (parent) {
					if ((beforeFrag.textContent ?? '').length > 0) {
						const beforeStrong = document.createElement('strong');
						beforeStrong.appendChild(beforeFrag);
						parent.insertBefore(beforeStrong, existingBold);
					}
					const insertedNodes = Array.from(selectedFrag.childNodes);
					parent.insertBefore(selectedFrag, existingBold);
					if ((afterFrag.textContent ?? '').length > 0) {
						const afterStrong = document.createElement('strong');
						afterStrong.appendChild(afterFrag);
						parent.insertBefore(afterStrong, existingBold);
					}
					existingBold.remove();
					const lastInserted = insertedNodes[insertedNodes.length - 1];
					if (lastInserted) placeCaretAtEnd(lastInserted);
				}
			}
			syncValueFromDom();
			return;
		}

		// Wrap the selected content in a clean <strong> element.
		const fragment = range.extractContents();
		for (const nested of Array.from(fragment.querySelectorAll('strong, b'))) {
			unwrapElement(nested as HTMLElement);
		}
		const strong = document.createElement('strong');
		strong.appendChild(fragment);
		range.insertNode(strong);

		const sel = window.getSelection();
		if (sel) {
			const nextRange = document.createRange();
			nextRange.selectNodeContents(strong);
			sel.removeAllRanges();
			sel.addRange(nextRange);
		}
		syncValueFromDom();
	}

	/** Tools 4 & 5: Toggles between a Bulleted list (`<ul>`) and Numbered list (`<ol>`). */
	function handleToggleList(targetTag: 'ul' | 'ol'): void {
		if (disabled) return;
		const block = ensureActiveBlock();
		if (!block) return;

		const tag = block.tagName.toUpperCase();
		if (tag === 'LI') {
			const parentList = block.parentElement;
			const parentTag = parentList?.tagName.toLowerCase();
			if (parentTag === targetTag) {
				liftListItem(block, 'p');
			} else if (parentList) {
				const converted = document.createElement(targetTag);
				while (parentList.firstChild) {
					converted.appendChild(parentList.firstChild);
				}
				parentList.replaceWith(converted);
				placeCaretAtEnd(block);
			}
			syncValueFromDom();
			return;
		}

		const list = document.createElement(targetTag);
		const li = document.createElement('li');
		while (block.firstChild) {
			li.appendChild(block.firstChild);
		}
		if (li.childNodes.length === 0) {
			li.appendChild(document.createElement('br'));
		}
		list.appendChild(li);

		const prev = block.previousElementSibling;
		if (prev && prev.tagName.toLowerCase() === targetTag) {
			prev.appendChild(li);
			block.remove();
		} else {
			block.replaceWith(list);
		}

		placeCaretAtEnd(li);
		syncValueFromDom();
	}

	/** Tool 6: Prepares saved selection and toggles the inline Link Popover. */
	function handleOpenLinkPopover(): void {
		if (disabled || !editorEl) return;
		if (linkPopoverOpen) {
			linkPopoverOpen = false;
			return;
		}
		const range = getEditorRange();
		if (range) {
			savedRange = range.cloneRange();
			const anchor = findAncestor(range.commonAncestorContainer, (el) => el.tagName.toUpperCase() === 'A');
			if (anchor) {
				editingAnchor = anchor as HTMLAnchorElement;
				linkUrl = anchor.getAttribute('href') ?? '';
				linkText = anchor.textContent ?? '';
			} else {
				editingAnchor = null;
				linkUrl = '';
				linkText = range.toString();
			}
		} else {
			savedRange = null;
			editingAnchor = null;
			linkUrl = '';
			linkText = '';
		}
		linkError = null;
		linkPopoverOpen = true;
	}

	/** Validates and applies an `http(s)` link into the editor DOM. */
	function handleApplyLink(): void {
		if (!editorEl) return;
		const trimmedUrl = linkUrl.trim();
		if (trimmedUrl.length === 0) {
			linkError = 'Please enter a web address starting with http:// or https://.';
			return;
		}
		const check = validateReferenceUrl(trimmedUrl);
		if (!check.valid || !check.normalized) {
			linkError = check.error ?? 'Link must start with http:// or https://.';
			return;
		}

		const safeUrl = check.normalized;
		const label = linkText.trim() || safeUrl;

		if (editingAnchor && editorEl.contains(editingAnchor)) {
			editingAnchor.href = safeUrl;
			editingAnchor.target = '_blank';
			editingAnchor.rel = 'noopener noreferrer nofollow';
			editingAnchor.textContent = label;
			placeCaretAtEnd(editingAnchor);
		} else {
			editorEl.focus();
			let range = savedRange && editorEl.contains(savedRange.commonAncestorContainer) ? savedRange : null;
			if (!range) {
				ensureActiveBlock();
				range = getEditorRange();
			}
			if (range) {
				const sel = window.getSelection();
				if (sel) {
					sel.removeAllRanges();
					sel.addRange(range);
				}
				range.deleteContents();
				const anchor = document.createElement('a');
				anchor.href = safeUrl;
				anchor.target = '_blank';
				anchor.rel = 'noopener noreferrer nofollow';
				anchor.textContent = label;
				range.insertNode(anchor);
				placeCaretAtEnd(anchor);
			}
		}

		linkPopoverOpen = false;
		linkError = null;
		savedRange = null;
		editingAnchor = null;
		syncValueFromDom();
	}

	/** Removes the active `<a>` wrapper while preserving its display text. */
	function handleRemoveLink(): void {
		if (editingAnchor && editorEl?.contains(editingAnchor)) {
			const last = unwrapElement(editingAnchor);
			if (last) placeCaretAtEnd(last);
			syncValueFromDom();
		}
		linkPopoverOpen = false;
		linkError = null;
		savedRange = null;
		editingAnchor = null;
	}

	/** Intercepts clipboard paste to insert sanitized plain text only (zero raw HTML). */
	function handlePaste(event: ClipboardEvent): void {
		if (disabled || !editorEl) return;
		event.preventDefault();
		const plain = sanitizePlainText(event.clipboardData?.getData('text/plain') ?? '');
		if (plain.length === 0) return;

		let range = getEditorRange();
		if (!range) {
			ensureActiveBlock();
			range = getEditorRange();
		}
		if (!range) return;

		range.deleteContents();
		const textNode = document.createTextNode(plain);
		range.insertNode(textNode);
		placeCaretAtEnd(textNode);
		syncValueFromDom();
	}

	/** Handles common keyboard shortcuts (`Ctrl/Cmd+B`, `Ctrl/Cmd+K`) and clean list/heading exits. */
	function handleKeyDown(event: KeyboardEvent): void {
		if (disabled) return;
		const mod = event.ctrlKey || event.metaKey;
		if (mod && event.key.toLowerCase() === 'b') {
			event.preventDefault();
			handleToggleBold();
			return;
		}
		if (mod && event.key.toLowerCase() === 'k') {
			event.preventDefault();
			handleOpenLinkPopover();
			return;
		}

		if (event.key === 'Enter' && !event.shiftKey) {
			const range = getEditorRange();
			if (range && range.collapsed) {
				const li = findAncestor(range.startContainer, (el) => el.tagName.toUpperCase() === 'LI');
				if (li && (li.textContent ?? '').replace(/\u200B/g, '').trim().length === 0) {
					event.preventDefault();
					liftListItem(li, 'p');
					syncValueFromDom();
				}
			}
			return;
		}

		if (event.key === 'Backspace') {
			const range = getEditorRange();
			if (range && range.collapsed && range.startOffset === 0) {
				const block = findAncestor(range.startContainer, (el) => {
					const tag = el.tagName.toUpperCase();
					return tag === 'LI' || /^H[1-6]$/.test(tag);
				});
				if (block && (block.textContent ?? '').replace(/\u200B/g, '').trim().length === 0) {
					event.preventDefault();
					if (block.tagName.toUpperCase() === 'LI') {
						liftListItem(block, 'p');
					} else {
						replaceBlockTag(block, 'p');
					}
					syncValueFromDom();
				}
			}
		}
	}

	/** Prevents toolbar clicks from collapsing selection inside the editor surface. */
	function keepEditorSelection(event: MouseEvent): void {
		event.preventDefault();
	}
</script>

<div
	data-slot="rich-text-editor"
	class={cn(
		'overflow-hidden rounded-md border bg-background transition-colors duration-100 focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/20',
		invalid ? 'border-destructive' : 'border-input',
		disabled && 'cursor-not-allowed opacity-60'
	)}
>
	<!-- Strictly 6 essential formatting controls for non-technical clients -->
	<div
		role="toolbar"
		aria-label="Text formatting"
		class="flex flex-wrap items-center gap-1 border-b border-border bg-muted/40 px-2 py-1.5"
	>
		<button
			type="button"
			aria-label="Heading"
			aria-pressed={activeBlock === 'heading'}
			title="Heading"
			{disabled}
			onmousedown={keepEditorSelection}
			onclick={handleToggleHeading}
			class={cn(
				'inline-flex h-7 cursor-pointer items-center gap-1 rounded-sm px-2 text-caption font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
				activeBlock === 'heading'
					? 'bg-foreground text-background'
					: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
			)}
		>
			<Heading2 class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
			<span>Heading</span>
		</button>

		<button
			type="button"
			aria-label="Normal text"
			aria-pressed={activeBlock === 'paragraph'}
			title="Normal text"
			{disabled}
			onmousedown={keepEditorSelection}
			onclick={handleNormalText}
			class={cn(
				'inline-flex h-7 cursor-pointer items-center gap-1 rounded-sm px-2 text-caption font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
				activeBlock === 'paragraph'
					? 'bg-foreground text-background'
					: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
			)}
		>
			<Pilcrow class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
			<span>Normal</span>
		</button>

		<span class="mx-0.5 h-4 w-px bg-border" aria-hidden="true"></span>

		<button
			type="button"
			aria-label="Bold"
			aria-pressed={isBoldActive}
			title="Bold (Ctrl+B)"
			{disabled}
			onmousedown={keepEditorSelection}
			onclick={handleToggleBold}
			class={cn(
				'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
				isBoldActive
					? 'bg-foreground text-background'
					: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
			)}
		>
			<Bold class="h-3.5 w-3.5" strokeWidth={2} aria-hidden="true" />
		</button>

		<button
			type="button"
			aria-label="Bulleted list"
			aria-pressed={activeBlock === 'ul'}
			title="Bulleted list"
			{disabled}
			onmousedown={keepEditorSelection}
			onclick={() => handleToggleList('ul')}
			class={cn(
				'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
				activeBlock === 'ul'
					? 'bg-foreground text-background'
					: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
			)}
		>
			<List class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
		</button>

		<button
			type="button"
			aria-label="Numbered list"
			aria-pressed={activeBlock === 'ol'}
			title="Numbered list"
			{disabled}
			onmousedown={keepEditorSelection}
			onclick={() => handleToggleList('ol')}
			class={cn(
				'inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
				activeBlock === 'ol'
					? 'bg-foreground text-background'
					: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
			)}
		>
			<ListOrdered class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
		</button>

		<span class="mx-0.5 h-4 w-px bg-border" aria-hidden="true"></span>

		<!-- Inline Link Popover (reusing ui/popover; http(s) validated) -->
		<Popover bind:open={linkPopoverOpen}>
			<PopoverTrigger>
				{#snippet child({ props })}
					<button
						{...props}
						type="button"
						aria-label="Link"
						aria-pressed={isLinkActive}
						title="Add or edit link (Ctrl+K)"
						{disabled}
						onmousedown={keepEditorSelection}
						onclick={handleOpenLinkPopover}
						class={cn(
							'inline-flex h-7 cursor-pointer items-center gap-1 rounded-sm px-2 text-caption font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50',
							isLinkActive || linkPopoverOpen
								? 'bg-foreground text-background'
								: 'text-muted-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						<Link class="h-3.5 w-3.5 shrink-0" strokeWidth={1.75} aria-hidden="true" />
						<span>Link</span>
					</button>
				{/snippet}
			</PopoverTrigger>
			<PopoverContent align="start" side="bottom" class="w-80 max-w-[calc(100vw-2rem)] p-3">
				<div class="space-y-3" data-slot="rich-text-link-popover">
					<div class="space-y-1">
						<Label for={`${id}-link-url`} class="text-caption">Web address (URL)</Label>
						<Input
							id={`${id}-link-url`}
							type="url"
							bind:value={linkUrl}
							placeholder="https://example.com"
							maxlength={MAX_REFERENCE_URL_LENGTH}
							oninput={() => {
								if (linkError) linkError = null;
							}}
							onkeydown={(e) => {
								if (e.key === 'Enter') {
									e.preventDefault();
									handleApplyLink();
								}
							}}
							aria-invalid={linkError ? 'true' : undefined}
						/>
					</div>
					<div class="space-y-1">
						<Label for={`${id}-link-text`} class="text-caption">Display text (optional)</Label>
						<Input
							id={`${id}-link-text`}
							type="text"
							bind:value={linkText}
							placeholder="e.g. Sales report page"
							onkeydown={(e) => {
								if (e.key === 'Enter') {
									e.preventDefault();
									handleApplyLink();
								}
							}}
						/>
					</div>

					{#if linkError}
						<p role="alert" class="text-caption text-destructive">{linkError}</p>
					{/if}

					<div class="flex items-center justify-between gap-2 pt-0.5">
						{#if editingAnchor}
							<Button
								type="button"
								variant="ghost"
								size="sm"
								onclick={handleRemoveLink}
								class="h-7 px-2 text-caption text-destructive hover:text-destructive"
							>
								<Unlink class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
								<span>Remove link</span>
							</Button>
						{:else}
							<span></span>
						{/if}
						<div class="flex items-center gap-1.5">
							<Button
								type="button"
								variant="outline"
								size="sm"
								onclick={() => (linkPopoverOpen = false)}
								class="h-7 px-2.5 text-caption"
							>
								Cancel
							</Button>
							<Button
								type="button"
								size="sm"
								onclick={handleApplyLink}
								class="h-7 px-2.5 text-caption"
							>
								Apply
							</Button>
						</div>
					</div>
				</div>
			</PopoverContent>
		</Popover>
	</div>

	<!-- Editable Rich Text Surface -->
	<div class="relative">
		{#if showPlaceholder}
			<p
				aria-hidden="true"
				data-slot="rich-text-placeholder"
				class="pointer-events-none absolute inset-x-3 top-2.5 text-body-sm text-muted-foreground"
			>
				{placeholder}
			</p>
		{/if}
		<div
			bind:this={editorEl}
			{id}
			role="textbox"
			aria-multiline="true"
			aria-labelledby={ariaLabelledBy}
			aria-invalid={invalid ? 'true' : undefined}
			aria-disabled={disabled ? 'true' : undefined}
			contenteditable={!disabled}
			tabindex={disabled ? -1 : 0}
			oninput={syncValueFromDom}
			onkeyup={refreshToolbarState}
			onmouseup={refreshToolbarState}
			onfocus={refreshToolbarState}
			onpaste={handlePaste}
			onkeydown={handleKeyDown}
			data-slot="rich-text-surface"
			class="min-h-36 max-h-72 overflow-y-auto px-3 py-2.5 text-body-sm leading-relaxed text-foreground outline-none break-words [&_h2]:mb-1.5 [&_h2]:text-heading-sm [&_h2]:font-semibold [&_h2]:text-foreground [&_p]:mb-1.5 [&_p:last-child]:mb-0 [&_strong]:font-semibold [&_ul]:mb-1.5 [&_ul]:list-disc [&_ul]:space-y-0.5 [&_ul]:pl-5 [&_ol]:mb-1.5 [&_ol]:list-decimal [&_ol]:space-y-0.5 [&_ol]:pl-5 [&_a]:font-medium [&_a]:text-foreground [&_a]:underline [&_a]:decoration-border [&_a]:underline-offset-4 [&_code]:rounded-sm [&_code]:border [&_code]:border-border [&_code]:bg-muted [&_code]:px-1 [&_code]:py-0.5 [&_code]:font-mono [&_code]:text-mono-sm [&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground"
		></div>
	</div>
</div>
