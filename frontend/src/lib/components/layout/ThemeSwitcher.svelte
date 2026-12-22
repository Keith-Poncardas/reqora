<script lang="ts">
	import Monitor from '@lucide/svelte/icons/monitor';
	import Moon from '@lucide/svelte/icons/moon';
	import Sun from '@lucide/svelte/icons/sun';
	import {
		DropdownMenu,
		DropdownMenuContent,
		DropdownMenuGroup,
		DropdownMenuLabel,
		DropdownMenuRadioGroup,
		DropdownMenuRadioItem,
		DropdownMenuTrigger
	} from '$lib/components/ui/dropdown-menu';
	import { isThemeMode, themeStore } from '$lib/stores/theme.svelte';
	import type { ThemeMode } from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Display labels for the three supported Reqora appearance modes. */
	const THEME_LABELS: Record<ThemeMode, string> = {
		light: 'Light',
		dark: 'Dark',
		system: 'System'
	};

	/** Props accepted by the keyboard-accessible ThemeSwitcher dropdown. */
	interface Props {
		/** Renders an icon-only compact trigger (used in collapsed 64px sidebar rail). */
		compact?: boolean;
		/** Optional additional classes for the trigger button. */
		class?: string;
	}

	let { compact = false, class: className }: Props = $props();

	/**
	 * Handles radio selection changes from Bits UI DropdownMenuRadioGroup,
	 * updating the singleton reactive theme store immediately.
	 *
	 * @param value - Newly chosen menu item value.
	 */
	function handleThemeChange(value: string): void {
		if (isThemeMode(value)) {
			themeStore.setTheme(value);
		}
	}
</script>

<DropdownMenu>
	<DropdownMenuTrigger
		aria-label={`Color theme: ${THEME_LABELS[themeStore.mode]}`}
		data-slot="theme-switcher-trigger"
		class={cn(
			'inline-flex cursor-pointer items-center justify-center gap-2 rounded-md border border-border bg-background text-sm font-medium text-foreground transition-colors duration-100 hover:bg-accent hover:text-accent-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
			compact ? 'h-9 w-9 p-0' : 'h-8 px-2.5 text-xs',
			className
		)}
	>
		{#if themeStore.mode === 'dark'}
			<Moon class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
		{:else if themeStore.mode === 'system'}
			<Monitor class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
		{:else}
			<Sun class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
		{/if}
		{#if !compact}
			<span>{THEME_LABELS[themeStore.mode]}</span>
		{/if}
	</DropdownMenuTrigger>

	<DropdownMenuContent align="end">
		<DropdownMenuGroup>
			<DropdownMenuLabel>Appearance</DropdownMenuLabel>
			<DropdownMenuRadioGroup value={themeStore.mode} onValueChange={handleThemeChange}>
				<DropdownMenuRadioItem value="light">
					<Sun class="h-3.5 w-3.5 shrink-0 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
					<span>Light</span>
				</DropdownMenuRadioItem>
				<DropdownMenuRadioItem value="dark">
					<Moon class="h-3.5 w-3.5 shrink-0 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
					<span>Dark</span>
				</DropdownMenuRadioItem>
				<DropdownMenuRadioItem value="system">
					<Monitor class="h-3.5 w-3.5 shrink-0 text-muted-foreground" strokeWidth={1.75} aria-hidden="true" />
					<span>System</span>
				</DropdownMenuRadioItem>
			</DropdownMenuRadioGroup>
		</DropdownMenuGroup>
	</DropdownMenuContent>
</DropdownMenu>
