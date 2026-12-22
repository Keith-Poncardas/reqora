<script lang="ts">
	import { parseSafeMarkdown, type MarkdownInlineNode } from '$lib/utils/markdown';
	import { cn } from '$lib/utils';

	/**
	 * Pure-Svelte basic Markdown renderer using typed AST nodes and standard
	 * text interpolation (strictly zero `{@html}`), guaranteeing immunity
	 * against HTML/JS injection while preserving strict CSP compatibility.
	 */
	interface Props {
		/** Raw basic Markdown string to parse and render safely. */
		content: string;
		/** Optional additional container utility classes. */
		class?: string;
	}

	let { content, class: className }: Props = $props();

	const blocks = $derived(parseSafeMarkdown(content));
</script>

{#snippet renderInlines(nodes: MarkdownInlineNode[])}
	{#each nodes as node, idx (idx)}
		{#if node.type === 'text'}
			{node.text}
		{:else if node.type === 'bold'}
			<strong class="font-semibold text-foreground">{node.text}</strong>
		{:else if node.type === 'italic'}
			<em class="italic">{node.text}</em>
		{:else if node.type === 'code'}
			<code
				class="rounded-sm border border-border bg-muted px-1 py-0.5 font-mono text-mono-sm text-foreground"
			>
				{node.text}
			</code>
		{:else if node.type === 'link'}
			<a
				href={node.href}
				target="_blank"
				rel="noopener noreferrer nofollow"
				class="font-medium text-foreground underline decoration-border underline-offset-4 transition-colors duration-100 hover:decoration-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				{node.label}
			</a>
		{/if}
	{/each}
{/snippet}

<div
	data-slot="safe-markdown"
	class={cn('space-y-2.5 text-body text-foreground break-words', className)}
>
	{#each blocks as block, bIdx (bIdx)}
		{#if block.type === 'heading'}
			{#if block.level === 1}
				<h3 class="text-heading-lg text-foreground">{@render renderInlines(block.inlines)}</h3>
			{:else if block.level === 2}
				<h4 class="text-heading-sm text-foreground">{@render renderInlines(block.inlines)}</h4>
			{:else}
				<h5 class="text-body font-semibold text-foreground">
					{@render renderInlines(block.inlines)}
				</h5>
			{/if}
		{:else if block.type === 'paragraph'}
			<p class="text-body leading-relaxed text-foreground">
				{@render renderInlines(block.inlines)}
			</p>
		{:else if block.type === 'code_block'}
			<pre
				class="overflow-x-auto rounded-md border border-border bg-muted p-3 font-mono text-mono-sm text-foreground"
			><code>{block.code}</code></pre>
		{:else if block.type === 'blockquote'}
			<blockquote
				class="space-y-1 border-l-2 border-border pl-3 text-body-sm text-muted-foreground"
			>
				{#each block.lines as line, lIdx (lIdx)}
					<p>{@render renderInlines(line)}</p>
				{/each}
			</blockquote>
		{:else if block.type === 'unordered_list'}
			<ul class="list-disc space-y-1 pl-5 text-body text-foreground">
				{#each block.items as item, iIdx (iIdx)}
					<li>{@render renderInlines(item)}</li>
				{/each}
			</ul>
		{:else if block.type === 'ordered_list'}
			<ol class="list-decimal space-y-1 pl-5 text-body text-foreground">
				{#each block.items as item, iIdx (iIdx)}
					<li>{@render renderInlines(item)}</li>
				{/each}
			</ol>
		{/if}
	{/each}
</div>
