<script lang="ts">
	import { untrack } from 'svelte';
	import ArrowLeft from '@lucide/svelte/icons/arrow-left';
	import ArrowRight from '@lucide/svelte/icons/arrow-right';
	import Check from '@lucide/svelte/icons/check';
	import Compass from '@lucide/svelte/icons/compass';
	import SkipForward from '@lucide/svelte/icons/skip-forward';
	import X from '@lucide/svelte/icons/x';
	import { Button } from '$lib/components/ui/button';
	import type {
		OnboardingStepDefinition,
		OnboardingTooltipPlacement
	} from '$lib/onboarding/steps';
	import { onboardingStore } from '$lib/stores/onboarding.svelte';

	/** Measured viewport bounding box of the currently spotlighted UI element. */
	interface SpotlightRect {
		top: number;
		left: number;
		width: number;
		height: number;
	}

	const SPOTLIGHT_PADDING = 8;
	const VIEWPORT_MARGIN = 12;
	const TOOLTIP_GAP = 14;
	const DESKTOP_BREAKPOINT = 768;
	const MOBILE_NAV_BREAKPOINT = 1024;
	const DEFAULT_CARD_WIDTH = 368;
	const DEFAULT_CARD_HEIGHT = 290;

	let viewportWidth = $state(typeof window !== 'undefined' ? window.innerWidth : 1280);
	let viewportHeight = $state(typeof window !== 'undefined' ? window.innerHeight : 800);
	let targetRect = $state<SpotlightRect | null>(null);
	let portalRootEl = $state<HTMLDivElement | null>(null);
	let cardEl = $state<HTMLDivElement | null>(null);
	let cardWidth = $state(DEFAULT_CARD_WIDTH);
	let cardHeight = $state(DEFAULT_CARD_HEIGHT);

	/**
	 * Svelte 5 attachment that mounts the tour layer directly under `document.body`
	 * so it sits outside the SvelteKit app root when Bits UI Dialog portals
	 * apply `aria-hidden` and `body { pointer-events: none }`.
	 */
	function portalToBody(node: HTMLElement): () => void {
		if (typeof document === 'undefined') {
			return () => {};
		}
		document.body.appendChild(node);
		const keepAccessible = () => {
			if (node.getAttribute('aria-hidden') === 'true') {
				node.removeAttribute('aria-hidden');
			}
			if (node.hasAttribute('inert')) {
				node.removeAttribute('inert');
			}
		};
		keepAccessible();
		const obs =
			typeof MutationObserver !== 'undefined'
				? new MutationObserver(() => keepAccessible())
				: null;
		obs?.observe(node, { attributes: true, attributeFilter: ['aria-hidden', 'inert'] });
		return () => {
			obs?.disconnect();
			node.remove();
		};
	}

	const active = $derived(onboardingStore.active);
	const step = $derived(onboardingStore.currentStep);
	const isMobileViewport = $derived(viewportWidth < DESKTOP_BREAKPOINT);
	const isCompactNavViewport = $derived(viewportWidth < MOBILE_NAV_BREAKPOINT);

	const progressPercent = $derived.by(() => {
		const total = onboardingStore.phaseTotalSteps;
		if (total <= 0) return 0;
		return Math.min(100, Math.round((onboardingStore.phaseStepNumber / total) * 100));
	});

	const stepSummary = $derived.by(() => {
		if (!step) return '';
		if (isCompactNavViewport && step.mobileSummary) {
			return step.mobileSummary;
		}
		return step.summary;
	});

	/** Returns true when user prefers reduced motion so scrolling/animations stay instant. */
	function prefersReducedMotion(): boolean {
		if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
			return false;
		}
		return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
	}

	/**
	 * Finds the first visible DOM element matching the step's ordered desktop or
	 * mobile selector list.
	 */
	function resolveTargetElement(current: OnboardingStepDefinition): HTMLElement | null {
		if (typeof document === 'undefined') {
			return null;
		}
		const selectors =
			isCompactNavViewport && current.mobileTargetSelectors?.length
				? [...current.mobileTargetSelectors, ...current.targetSelectors]
				: [...current.targetSelectors];

		for (const selector of selectors) {
			const nodes = document.querySelectorAll<HTMLElement>(selector);
			for (const el of nodes) {
				const rect = el.getBoundingClientRect();
				if (rect.width > 0 && rect.height > 0) {
					const styles = window.getComputedStyle(el);
					if (styles.visibility !== 'hidden' && styles.display !== 'none') {
						return el;
					}
				}
			}
		}
		return null;
	}

	/** Measures the active target element and clamps its padded spotlight box to the viewport. */
	function measureTarget(current: OnboardingStepDefinition, shouldScroll: boolean): HTMLElement | null {
		if (typeof window === 'undefined') {
			return null;
		}
		viewportWidth = window.innerWidth;
		viewportHeight = window.innerHeight;

		const el = resolveTargetElement(current);
		if (!el) {
			targetRect = null;
			return null;
		}

		if (shouldScroll && typeof el.scrollIntoView === 'function') {
			const preRect = el.getBoundingClientRect();
			const outOfView =
				preRect.top < VIEWPORT_MARGIN ||
				preRect.bottom > viewportHeight - VIEWPORT_MARGIN ||
				preRect.left < VIEWPORT_MARGIN ||
				preRect.right > viewportWidth - VIEWPORT_MARGIN;
			if (outOfView) {
				try {
					el.scrollIntoView({
						behavior: prefersReducedMotion() ? 'auto' : 'smooth',
						block: 'nearest',
						inline: 'nearest'
					});
				} catch {
					el.scrollIntoView();
				}
			}
		}

		const rect = el.getBoundingClientRect();
		if (rect.width <= 0 || rect.height <= 0) {
			targetRect = null;
			return el;
		}

		const paddedTop = Math.max(0, rect.top - SPOTLIGHT_PADDING);
		const paddedLeft = Math.max(0, rect.left - SPOTLIGHT_PADDING);
		const paddedRight = Math.min(viewportWidth, rect.right + SPOTLIGHT_PADDING);
		const paddedBottom = Math.min(viewportHeight, rect.bottom + SPOTLIGHT_PADDING);

		targetRect = {
			top: paddedTop,
			left: paddedLeft,
			width: Math.max(0, paddedRight - paddedLeft),
			height: Math.max(0, paddedBottom - paddedTop)
		};

		return el;
	}

	/** Updates measured card dimensions whenever the floating tooltip resizes. */
	function measureCard(): void {
		if (!cardEl) return;
		const rect = cardEl.getBoundingClientRect();
		if (rect.width > 0) cardWidth = rect.width;
		if (rect.height > 0) cardHeight = rect.height;
	}

	/**
	 * Computes responsive floating card inline positioning:
	 * - Mobile (< 768px): full-width docked bottom card, flipping to top when the
	 *   highlighted control sits in the lower half of the viewport.
	 * - Desktop (>= 768px): smart placement around the spotlight cutout clamped
	 *   strictly within viewport bounds.
	 */
	const cardPositionStyle = $derived.by(() => {
		const vw = viewportWidth;
		const vh = viewportHeight;
		const cw = Math.min(cardWidth || DEFAULT_CARD_WIDTH, vw - VIEWPORT_MARGIN * 2);
		const ch = cardHeight || DEFAULT_CARD_HEIGHT;

		if (isMobileViewport) {
			const targetInLowerHalf =
				targetRect !== null && targetRect.top + targetRect.height / 2 > vh * 0.52;
			if (targetInLowerHalf) {
				return `top: ${VIEWPORT_MARGIN}px; left: ${VIEWPORT_MARGIN}px; right: ${VIEWPORT_MARGIN}px;`;
			}
			return `bottom: ${VIEWPORT_MARGIN}px; left: ${VIEWPORT_MARGIN}px; right: ${VIEWPORT_MARGIN}px;`;
		}

		if (!targetRect || !step) {
			const top = Math.max(VIEWPORT_MARGIN, Math.round((vh - ch) / 2));
			const left = Math.max(VIEWPORT_MARGIN, Math.round((vw - cw) / 2));
			return `top: ${top}px; left: ${left}px; width: ${cw}px;`;
		}

		const hole = targetRect;
		const holeRight = hole.left + hole.width;
		const holeBottom = hole.top + hole.height;

		const candidates: OnboardingTooltipPlacement[] = [
			step.preferredPlacement,
			'bottom',
			'top',
			'right',
			'left'
		].filter((p, idx, arr) => arr.indexOf(p) === idx) as OnboardingTooltipPlacement[];

		const clampX = (x: number) =>
			Math.max(VIEWPORT_MARGIN, Math.min(vw - cw - VIEWPORT_MARGIN, Math.round(x)));
		const clampY = (y: number) =>
			Math.max(VIEWPORT_MARGIN, Math.min(vh - ch - VIEWPORT_MARGIN, Math.round(y)));

		for (const placement of candidates) {
			if (placement === 'bottom' && holeBottom + TOOLTIP_GAP + ch <= vh - VIEWPORT_MARGIN) {
				return `top: ${Math.round(holeBottom + TOOLTIP_GAP)}px; left: ${clampX(hole.left + hole.width / 2 - cw / 2)}px; width: ${cw}px;`;
			}
			if (placement === 'top' && hole.top - TOOLTIP_GAP - ch >= VIEWPORT_MARGIN) {
				return `top: ${Math.round(hole.top - TOOLTIP_GAP - ch)}px; left: ${clampX(hole.left + hole.width / 2 - cw / 2)}px; width: ${cw}px;`;
			}
			if (placement === 'right' && holeRight + TOOLTIP_GAP + cw <= vw - VIEWPORT_MARGIN) {
				return `top: ${clampY(hole.top + hole.height / 2 - ch / 2)}px; left: ${Math.round(holeRight + TOOLTIP_GAP)}px; width: ${cw}px;`;
			}
			if (placement === 'left' && hole.left - TOOLTIP_GAP - cw >= VIEWPORT_MARGIN) {
				return `top: ${clampY(hole.top + hole.height / 2 - ch / 2)}px; left: ${Math.round(hole.left - TOOLTIP_GAP - cw)}px; width: ${cw}px;`;
			}
		}

		// Fallback for very large targets (e.g., full board area or tall modal):
		// anchor cleanly in the bottom-right corner inside viewport bounds.
		const fallbackTop = clampY(vh - ch - VIEWPORT_MARGIN * 2);
		const fallbackLeft = clampX(vw - cw - VIEWPORT_MARGIN * 2);
		return `top: ${fallbackTop}px; left: ${fallbackLeft}px; width: ${cw}px;`;
	});

	/** Re-measures spotlight target on step changes, dialog mounts, scroll, and resize. */
	$effect(() => {
		const isOpen = active;
		const current = step;
		if (!isOpen || !current || typeof window === 'undefined') {
			targetRect = null;
			return;
		}

		return untrack(() => {
			let rafId: number | null = null;
			let settleTimer1: ReturnType<typeof setTimeout> | null = null;
			let settleTimer2: ReturnType<typeof setTimeout> | null = null;
			let resizeObs: ResizeObserver | null = null;
			let mutationObs: MutationObserver | null = null;
			let observedTarget: HTMLElement | null = null;

			const syncMeasure = (scroll: boolean) => {
				const found = measureTarget(current, scroll);
				measureCard();
				if (found && found !== observedTarget && typeof ResizeObserver !== 'undefined') {
					resizeObs?.disconnect();
					resizeObs = new ResizeObserver(() => {
						measureTarget(current, false);
						measureCard();
					});
					resizeObs.observe(found);
					if (cardEl) {
						resizeObs.observe(cardEl);
					}
					observedTarget = found;
				}
			};

			const scheduleMeasure = () => {
				if (rafId !== null) return;
				rafId = window.requestAnimationFrame(() => {
					rafId = null;
					syncMeasure(false);
				});
			};

			// Initial measure + short settle passes while Bits UI Dialog portals mount.
			syncMeasure(true);
			settleTimer1 = setTimeout(() => syncMeasure(true), 60);
			settleTimer2 = setTimeout(() => syncMeasure(false), 220);

			window.addEventListener('resize', scheduleMeasure, { passive: true });
			window.addEventListener('scroll', scheduleMeasure, { capture: true, passive: true });

			if (typeof MutationObserver !== 'undefined') {
				mutationObs = new MutationObserver(scheduleMeasure);
				mutationObs.observe(document.body, {
					childList: true,
					subtree: true,
					attributes: true,
					attributeFilter: ['data-state', 'class', 'style']
				});
			}

			return () => {
				if (rafId !== null) window.cancelAnimationFrame(rafId);
				if (settleTimer1 !== null) clearTimeout(settleTimer1);
				if (settleTimer2 !== null) clearTimeout(settleTimer2);
				window.removeEventListener('resize', scheduleMeasure);
				window.removeEventListener('scroll', scheduleMeasure, { capture: true });
				resizeObs?.disconnect();
				mutationObs?.disconnect();
			};
		});
	});

	/** Handles Escape key dismissal strictly outside the mandatory first-time required phase. */
	$effect(() => {
		if (!active || typeof window === 'undefined') {
			return;
		}
		const onKeyDown = (event: KeyboardEvent) => {
			if (event.key === 'Escape') {
				if (onboardingStore.isMandatoryPhase) {
					event.preventDefault();
					event.stopPropagation();
					return;
				}
				onboardingStore.dismiss();
			}
		};
		window.addEventListener('keydown', onKeyDown, { capture: true });
		return () => {
			window.removeEventListener('keydown', onKeyDown, { capture: true });
		};
	});

	const holeTop = $derived(targetRect ? Math.round(targetRect.top) : 0);
	const holeLeft = $derived(targetRect ? Math.round(targetRect.left) : 0);
	const holeWidth = $derived(targetRect ? Math.round(targetRect.width) : 0);
	const holeHeight = $derived(targetRect ? Math.round(targetRect.height) : 0);
	const holeRight = $derived(holeLeft + holeWidth);
	const holeBottom = $derived(holeTop + holeHeight);
</script>

{#if active && step}
	<div
		bind:this={portalRootEl}
		{@attach portalToBody}
		data-slot="onboarding-tour-portal"
		data-tour-ui="true"
		class="pointer-events-none fixed inset-0 z-[70]"
	>
		<!-- 4-panel dim + blur spotlight scrim leaving the highlighted element crisp and unblurred -->
		{#if targetRect && holeWidth > 0 && holeHeight > 0}
			<div
				data-slot="onboarding-scrim-top"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-auto fixed top-0 right-0 left-0 z-[70] bg-zinc-950/55 backdrop-blur-[2px] transition-[height] duration-200 ease-out motion-reduce:transition-none dark:bg-black/70"
				style={`height: ${holeTop}px;`}
			></div>
			<div
				data-slot="onboarding-scrim-bottom"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-auto fixed right-0 bottom-0 left-0 z-[70] bg-zinc-950/55 backdrop-blur-[2px] transition-[top] duration-200 ease-out motion-reduce:transition-none dark:bg-black/70"
				style={`top: ${holeBottom}px;`}
			></div>
			<div
				data-slot="onboarding-scrim-left"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-auto fixed left-0 z-[70] bg-zinc-950/55 backdrop-blur-[2px] transition-[top,width,height] duration-200 ease-out motion-reduce:transition-none dark:bg-black/70"
				style={`top: ${holeTop}px; width: ${holeLeft}px; height: ${holeHeight}px;`}
			></div>
			<div
				data-slot="onboarding-scrim-right"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-auto fixed right-0 z-[70] bg-zinc-950/55 backdrop-blur-[2px] transition-[top,left,height] duration-200 ease-out motion-reduce:transition-none dark:bg-black/70"
				style={`top: ${holeTop}px; left: ${holeRight}px; height: ${holeHeight}px;`}
			></div>

			{#if !step.allowTargetInteraction}
				<div
					data-slot="onboarding-target-shield"
					data-tour-ui="true"
					aria-hidden="true"
					class="pointer-events-auto fixed z-[70] bg-transparent"
					style={`top: ${holeTop}px; left: ${holeLeft}px; width: ${holeWidth}px; height: ${holeHeight}px;`}
				></div>
			{/if}

			<!-- Crisp high-contrast focus frame around the active spotlight target -->
			<div
				data-slot="onboarding-spotlight-ring"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-none fixed z-[71] rounded-lg ring-2 ring-zinc-900 shadow-[0_0_0_4px_rgba(24,24,27,0.18)] transition-[top,left,width,height] duration-200 ease-out motion-reduce:transition-none dark:ring-zinc-100 dark:shadow-[0_0_0_4px_rgba(255,255,255,0.16)]"
				style={`top: ${holeTop}px; left: ${holeLeft}px; width: ${holeWidth}px; height: ${holeHeight}px;`}
			></div>
		{:else}
			<div
				data-slot="onboarding-scrim-full"
				data-tour-ui="true"
				aria-hidden="true"
				class="pointer-events-auto fixed inset-0 z-[70] bg-zinc-950/55 backdrop-blur-[2px] transition-opacity duration-200 ease-out motion-reduce:transition-none dark:bg-black/70"
			></div>
		{/if}

		<!-- Responsive anchored instructional card -->
		<div
			bind:this={cardEl}
			role="dialog"
			aria-modal="false"
			aria-labelledby="onboarding-tour-title"
			aria-describedby="onboarding-tour-summary"
			data-slot="onboarding-tour-card"
			data-step-id={step.id}
			data-step-phase={step.phase}
			data-tour-mode={onboardingStore.mode}
			data-tour-ui="true"
			class="pointer-events-auto fixed z-[80] max-h-[calc(100dvh-1.5rem)] overflow-y-auto rounded-xl border border-border bg-card p-4 text-card-foreground shadow-[var(--shadow-dialog)] transition-[top,left,bottom] duration-200 ease-out motion-reduce:transition-none sm:p-5"
			style={cardPositionStyle}
		>
		<!-- Top bar: Phase badge, step counter, and optional/replay Close button -->
		<div class="flex items-center justify-between gap-2">
			<div class="flex items-center gap-2">
				<span
					class="inline-flex items-center gap-1 rounded-md border border-border bg-muted px-2 py-0.5 text-[11px] font-medium text-foreground"
				>
					<Compass class="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />
					{#if onboardingStore.isReplay}
						Tour Replay
					{:else if step.phase === 'required'}
						Required Guide
					{:else}
						Optional Tip
					{/if}
				</span>
				<span
					data-slot="onboarding-step-counter"
					class="tabular-nums text-caption text-muted-foreground"
				>
					Step {onboardingStore.phaseStepNumber} of {onboardingStore.phaseTotalSteps}
				</span>
			</div>

			{#if !onboardingStore.isMandatoryPhase}
				<button
					type="button"
					onclick={() => onboardingStore.dismiss()}
					aria-label="Close guided tour"
					class="inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
				>
					<X class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
				</button>
			{/if}
		</div>

		<!-- Smooth progress bar -->
		<div
			class="mt-2.5 h-1 w-full overflow-hidden rounded-full bg-muted"
			role="progressbar"
			aria-label="Onboarding step progress"
			aria-valuenow={onboardingStore.phaseStepNumber}
			aria-valuemin={1}
			aria-valuemax={onboardingStore.phaseTotalSteps}
		>
			<div
				class="h-full rounded-full bg-foreground transition-[width] duration-200 ease-out motion-reduce:transition-none"
				style={`width: ${progressPercent}%;`}
			></div>
		</div>

		<!-- Plain-English instruction content -->
		<div class="mt-3.5 space-y-2.5">
			<h2 id="onboarding-tour-title" class="text-heading-sm text-foreground">
				{step.title}
			</h2>
			<p id="onboarding-tour-summary" class="text-body-sm leading-relaxed text-muted-foreground">
				{stepSummary}
			</p>
			<div class="rounded-lg border border-border bg-muted/50 px-3 py-2">
				<p class="text-caption font-medium text-foreground">What to do</p>
				<p class="mt-0.5 text-body-sm leading-snug text-foreground">
					{step.actionHint}
				</p>
			</div>
			<p class="text-caption leading-relaxed text-muted-foreground">
				<span class="font-medium text-foreground">What happens next:</span>
				{step.outcome}
			</p>
		</div>

		{#if onboardingStore.completionError}
			<div
				role="alert"
				class="mt-3 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-caption text-destructive"
			>
				<p>{onboardingStore.completionError}</p>
			</div>
		{/if}

		<!-- Action footer: Strictly zero Skip button during required steps -->
		<div class="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
			<div class="flex items-center gap-1.5">
				{#if onboardingStore.canGoBack}
					<Button
						type="button"
						variant="outline"
						size="sm"
						class="h-10 sm:h-9"
						disabled={onboardingStore.savingCompletion}
						onclick={() => onboardingStore.back()}
					>
						<ArrowLeft class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
						<span>Back</span>
					</Button>
				{/if}

				{#if onboardingStore.isOptionalPhase}
					<Button
						type="button"
						variant="ghost"
						size="sm"
						class="h-10 text-muted-foreground sm:h-9"
						onclick={() => onboardingStore.skipOptionalStep()}
					>
						<SkipForward class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
						<span>Skip step</span>
					</Button>
				{/if}
			</div>

			<div class="flex items-center gap-1.5">
				{#if onboardingStore.isOptionalPhase && onboardingStore.phaseStepNumber < onboardingStore.phaseTotalSteps}
					<Button
						type="button"
						variant="outline"
						size="sm"
						class="h-10 sm:h-9"
						onclick={() => onboardingStore.dismiss()}
					>
						Done
					</Button>
				{/if}

				{#if onboardingStore.completionError}
					<Button
						type="button"
						size="sm"
						class="h-10 sm:h-9"
						disabled={onboardingStore.savingCompletion}
						onclick={() => void onboardingStore.retrySaveCompletion()}
					>
						Try again
					</Button>
				{:else}
					<Button
						type="button"
						size="sm"
						class="h-10 sm:h-9"
						disabled={onboardingStore.savingCompletion}
						onclick={() => void onboardingStore.next()}
					>
						{#if onboardingStore.savingCompletion}
							<span>Saving…</span>
						{:else}
							<span>{step.nextLabel ?? 'Next'}</span>
							{#if step.nextLabel === 'Finish Tour' || step.nextLabel === 'Finish Core Guide'}
								<Check class="h-3.5 w-3.5" strokeWidth={2} aria-hidden="true" />
							{:else}
								<ArrowRight class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
							{/if}
						{/if}
					</Button>
				{/if}
			</div>
		</div>
	</div>
	</div>
{/if}
