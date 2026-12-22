<script lang="ts">
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronLeft from '@lucide/svelte/icons/chevron-left';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import { Popover, PopoverContent, PopoverTrigger } from '$lib/components/ui/popover';
	import { cn } from '$lib/utils';

	/**
	 * Reusable shadcn-style Calendar Date Picker backed by Bits UI Popover.
	 * Uses timezone-safe `YYYY-MM-DD` local calendar strings with zero native
	 * `<input type="date">` browser chrome and zero extra npm dependencies.
	 */
	interface Props {
		/** Selected date in `YYYY-MM-DD` format (empty string when unset). */
		value?: string;
		/** Placeholder displayed on the trigger when no date is selected. */
		placeholder?: string;
		/** Accessible label for the trigger button. */
		ariaLabel?: string;
		/** Optional button `id` for associating an external label. */
		id?: string;
		/** Optional extra Tailwind classes applied to the trigger button. */
		class?: string;
		/** Alignment of the floating calendar popover. */
		align?: 'start' | 'center' | 'end';
		/** Callback invoked whenever the user selects or clears a date. */
		onChange?: (nextValue: string) => void;
	}

	interface CalendarCell {
		iso: string;
		day: number;
		inCurrentMonth: boolean;
		isToday: boolean;
		fullLabel: string;
	}

	const WEEKDAYS = ['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa'] as const;

	let {
		value = $bindable(''),
		placeholder = 'Pick a date',
		ariaLabel = 'Pick a date',
		id,
		class: className,
		align = 'start',
		onChange
	}: Props = $props();

	let open = $state(false);

	/** Formats a local year/month/day triple as `YYYY-MM-DD`. */
	function toISODate(year: number, monthIndex: number, day: number): string {
		const m = String(monthIndex + 1).padStart(2, '0');
		const d = String(day).padStart(2, '0');
		return `${year}-${m}-${d}`;
	}

	/** Parses a `YYYY-MM-DD` string into a local Date, or null when invalid. */
	function parseISODate(raw: string): Date | null {
		const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(raw.trim());
		if (!m) return null;
		const year = Number(m[1]);
		const month = Number(m[2]) - 1;
		const day = Number(m[3]);
		const date = new Date(year, month, day);
		if (
			date.getFullYear() !== year ||
			date.getMonth() !== month ||
			date.getDate() !== day
		) {
			return null;
		}
		return date;
	}

	/** Returns today's local `YYYY-MM-DD` key. */
	function getTodayISO(): string {
		const now = new Date();
		return toISODate(now.getFullYear(), now.getMonth(), now.getDate());
	}

	const initialDate = parseISODate(value) ?? new Date();
	let viewYear = $state(initialDate.getFullYear());
	let viewMonth = $state(initialDate.getMonth());

	const todayISO = $derived(getTodayISO());

	/** Human-readable month and year heading (e.g. `December 2026`). */
	const monthHeading = $derived(
		new Intl.DateTimeFormat(undefined, { month: 'long', year: 'numeric' }).format(
			new Date(viewYear, viewMonth, 1)
		)
	);

	/** Formatted trigger label (e.g. `Dec 22, 2026`) when a date is selected. */
	const formattedValue = $derived.by(() => {
		const parsed = parseISODate(value);
		if (!parsed) return '';
		return new Intl.DateTimeFormat(undefined, {
			month: 'short',
			day: 'numeric',
			year: 'numeric'
		}).format(parsed);
	});

	/** Builds the 6-week (42-cell) calendar grid for `(viewYear, viewMonth)`. */
	const calendarCells = $derived.by((): CalendarCell[] => {
		const firstOfMonth = new Date(viewYear, viewMonth, 1);
		const startOffset = firstOfMonth.getDay(); // 0 (Sun) .. 6 (Sat)
		const daysInMonth = new Date(viewYear, viewMonth + 1, 0).getDate();
		const daysInPrevMonth = new Date(viewYear, viewMonth, 0).getDate();
		const fullFormatter = new Intl.DateTimeFormat(undefined, {
			month: 'long',
			day: 'numeric',
			year: 'numeric'
		});

		const cells: CalendarCell[] = [];

		// Leading days from previous month
		const prevMonthDate = new Date(viewYear, viewMonth - 1, 1);
		const prevYear = prevMonthDate.getFullYear();
		const prevMonth = prevMonthDate.getMonth();
		for (let i = startOffset - 1; i >= 0; i--) {
			const day = daysInPrevMonth - i;
			const iso = toISODate(prevYear, prevMonth, day);
			cells.push({
				iso,
				day,
				inCurrentMonth: false,
				isToday: iso === todayISO,
				fullLabel: fullFormatter.format(new Date(prevYear, prevMonth, day))
			});
		}

		// Current month days
		for (let day = 1; day <= daysInMonth; day++) {
			const iso = toISODate(viewYear, viewMonth, day);
			cells.push({
				iso,
				day,
				inCurrentMonth: true,
				isToday: iso === todayISO,
				fullLabel: fullFormatter.format(new Date(viewYear, viewMonth, day))
			});
		}

		// Trailing days from next month to fill 6 rows (42 cells)
		const nextMonthDate = new Date(viewYear, viewMonth + 1, 1);
		const nextYear = nextMonthDate.getFullYear();
		const nextMonth = nextMonthDate.getMonth();
		const remaining = 42 - cells.length;
		for (let day = 1; day <= remaining; day++) {
			const iso = toISODate(nextYear, nextMonth, day);
			cells.push({
				iso,
				day,
				inCurrentMonth: false,
				isToday: iso === todayISO,
				fullLabel: fullFormatter.format(new Date(nextYear, nextMonth, day))
			});
		}

		return cells;
	});

	/** Syncs visible calendar month to the active date whenever opened. */
	function handleOpenChange(nextOpen: boolean): void {
		open = nextOpen;
		if (nextOpen) {
			const target = parseISODate(value) ?? new Date();
			viewYear = target.getFullYear();
			viewMonth = target.getMonth();
		}
	}

	/** Navigates the calendar view backward by one month. */
	function goPrevMonth(): void {
		const prev = new Date(viewYear, viewMonth - 1, 1);
		viewYear = prev.getFullYear();
		viewMonth = prev.getMonth();
	}

	/** Navigates the calendar view forward by one month. */
	function goNextMonth(): void {
		const next = new Date(viewYear, viewMonth + 1, 1);
		viewYear = next.getFullYear();
		viewMonth = next.getMonth();
	}

	/** Selects a day cell, updates value, closes the popover, and notifies parent. */
	function handleSelectDate(iso: string): void {
		value = iso;
		open = false;
		onChange?.(iso);
	}

	/** Clears the selected date and closes the popover. */
	function handleClear(): void {
		value = '';
		open = false;
		onChange?.('');
	}
</script>

<Popover {open} onOpenChange={handleOpenChange}>
	<PopoverTrigger
		{id}
		type="button"
		aria-label={formattedValue ? `${ariaLabel}: ${formattedValue}` : ariaLabel}
		data-slot="date-picker-trigger"
		class={cn(
			'flex h-9 w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-input bg-background px-3 py-2 text-body-sm transition-colors duration-100 hover:bg-accent/60 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
			formattedValue ? 'text-foreground' : 'text-muted-foreground',
			className
		)}
	>
		<span class="tabular-nums min-w-0 flex-1 truncate text-left">
			{formattedValue || placeholder}
		</span>
		<ChevronDown class="h-4 w-4 shrink-0 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
	</PopoverTrigger>

	<PopoverContent {align} sideOffset={6} class="w-[276px] rounded-xl p-3.5">
		<!-- Month Navigation Header -->
		<div class="mb-3 flex items-center justify-between gap-2">
			<button
				type="button"
				onclick={goPrevMonth}
				aria-label="Previous month"
				class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<ChevronLeft class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</button>

			<p class="text-body-sm font-semibold text-foreground">{monthHeading}</p>

			<button
				type="button"
				onclick={goNextMonth}
				aria-label="Next month"
				class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				<ChevronRight class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
			</button>
		</div>

		<!-- Weekday Labels -->
		<div class="mb-1.5 grid grid-cols-7 text-center" role="row">
			{#each WEEKDAYS as dayName (dayName)}
				<span class="text-caption font-normal text-muted-foreground" role="columnheader">
					{dayName}
				</span>
			{/each}
		</div>

		<!-- Day Grid -->
		<div class="grid grid-cols-7 gap-0.5 tabular-nums" role="grid" aria-label={monthHeading}>
			{#each calendarCells as cell (cell.iso)}
				<button
					type="button"
					onclick={() => handleSelectDate(cell.iso)}
					aria-label={cell.fullLabel}
					aria-pressed={value === cell.iso}
					class={cn(
						'inline-flex h-8 w-8 cursor-pointer items-center justify-center rounded-lg text-body-sm transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
						value === cell.iso
							? 'bg-primary font-semibold text-primary-foreground hover:bg-primary/90'
							: cell.isToday
								? 'bg-muted font-semibold text-foreground hover:bg-accent'
								: cell.inCurrentMonth
									? 'font-medium text-foreground hover:bg-accent hover:text-accent-foreground'
									: 'text-muted-foreground/45 hover:bg-accent/60 hover:text-foreground'
					)}
				>
					{cell.day}
				</button>
			{/each}
		</div>

		<!-- Quick Actions Footer -->
		<div class="mt-3 flex items-center justify-between border-t border-border pt-2.5">
			<button
				type="button"
				onclick={() => handleSelectDate(todayISO)}
				class="cursor-pointer rounded-md px-2 py-1 text-caption font-medium text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
			>
				Today
			</button>
			{#if value}
				<button
					type="button"
					onclick={handleClear}
					class="cursor-pointer rounded-md px-2 py-1 text-caption font-medium text-muted-foreground transition-colors duration-100 hover:bg-accent hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
				>
					Clear
				</button>
			{/if}
		</div>
	</PopoverContent>
</Popover>
