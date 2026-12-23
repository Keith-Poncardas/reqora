<script lang="ts">
	import Compass from '@lucide/svelte/icons/compass';
	import Monitor from '@lucide/svelte/icons/monitor';
	import Moon from '@lucide/svelte/icons/moon';
	import Sun from '@lucide/svelte/icons/sun';
	import { toast } from 'svelte-sonner';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Button } from '$lib/components/ui/button';
	import {
		Dialog,
		DialogContent,
		DialogDescription,
		DialogHeader,
		DialogTitle
	} from '$lib/components/ui/dialog';
	import { Separator } from '$lib/components/ui/separator';
	import { Switch } from '$lib/components/ui/switch';
	import { authStore } from '$lib/stores/auth.svelte';
	import { onboardingStore } from '$lib/stores/onboarding.svelte';
	import { soundStore } from '$lib/stores/sound.svelte';
	import { themeStore } from '$lib/stores/theme.svelte';
	import {
		USER_ROLE_LABELS,
		type AuthenticatedUser,
		type ThemeMode,
		type UserRole
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * Role badge styling matching docs/design/design-system.md Section 3.3.
	 */
	const ROLE_BADGE_CLASSES: Record<UserRole, string> = {
		owner: 'border-border bg-primary/10 text-foreground',
		developer:
			'border-[var(--status-in-progress-border)] bg-[var(--status-in-progress-bg)] text-[var(--status-in-progress-text)]',
		client: 'border-border bg-muted text-muted-foreground'
	};

	const THEME_OPTIONS: ReadonlyArray<{ mode: ThemeMode; label: string }> = [
		{ mode: 'light', label: 'Light' },
		{ mode: 'dark', label: 'Dark' },
		{ mode: 'system', label: 'System' }
	];

	/**
	 * User Settings modal displaying:
	 * 1. Read-only Google profile summary (avatar, name, email, role — zero upload/edit controls).
	 * 2. Appearance theme selector (Light / Dark / System).
	 * 3. Email notifications mute switch persisted via `PATCH /api/users/me/settings`.
	 */
	interface Props {
		/** Controls modal open state (bindable). */
		open?: boolean;
		/** Authenticated user profile rendered read-only. */
		user: AuthenticatedUser;
		/** Optional override for updating email notifications (used in tests). */
		onUpdateEmailNotifications?: (enabled: boolean) => Promise<AuthenticatedUser>;
		/** Client-only handler to replay the interactive guided onboarding tour. */
		onReplayTour?: () => void;
	}

	let {
		open = $bindable(false),
		user,
		onUpdateEmailNotifications,
		onReplayTour
	}: Props = $props();

	let savingNotifications = $state(false);
	let optimisticEnabled = $state<boolean | null>(null);

	const emailNotificationsChecked = $derived(
		optimisticEnabled !== null ? optimisticEnabled : user.email_notifications_enabled
	);

	/**
	 * Derives up to 2 uppercase initials from the user's Google display name.
	 *
	 * @param name - Full display name.
	 * @returns Uppercase initials fallback.
	 */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/**
	 * Persists the updated email notification preference and rolls back cleanly
	 * with a sanitized toast if the API request fails.
	 *
	 * @param nextChecked - Target boolean preference value.
	 */
	async function handleToggleEmailNotifications(nextChecked: boolean): Promise<void> {
		if (savingNotifications) {
			return;
		}
		savingNotifications = true;
		optimisticEnabled = nextChecked;

		try {
			const updater =
				onUpdateEmailNotifications ?? ((enabled: boolean) => authStore.updateEmailNotifications(enabled));
			await updater(nextChecked);
			optimisticEnabled = null;
			toast.success(
				nextChecked ? 'Email notifications enabled.' : 'Email notifications muted.'
			);
		} catch {
			optimisticEnabled = null;
			toast.error('Could not update email notification settings. Please try again.');
		} finally {
			savingNotifications = false;
		}
	}
</script>

<Dialog bind:open>
	<DialogContent
		class="max-w-md"
		data-tour="settings-dialog-content"
		interactOutsideBehavior={onboardingStore.active ? 'ignore' : 'close'}
		trapFocus={!onboardingStore.active}
	>
		<DialogHeader>
			<DialogTitle>Settings</DialogTitle>
			<DialogDescription>
				Manage your appearance and notification preferences.
			</DialogDescription>
		</DialogHeader>

		<!-- Read-only Google Profile Summary (hard invariant: zero avatar upload or profile edit inputs) -->
		<section aria-labelledby="settings-profile-heading" class="space-y-3">
			<h3
				id="settings-profile-heading"
				class="text-caption uppercase tracking-wide text-muted-foreground"
			>
				Google Account
			</h3>
			<div class="flex items-center gap-3 rounded-lg border border-border bg-muted/40 p-3">
				<Avatar class="h-11 w-11">
					{#if user.avatar_url}
						<AvatarImage src={user.avatar_url} alt={user.full_name} />
					{/if}
					<AvatarFallback>{getInitials(user.full_name)}</AvatarFallback>
				</Avatar>
				<div class="min-w-0 flex-1">
					<div class="flex items-center gap-2">
						<p class="truncate text-sm font-medium text-foreground">{user.full_name}</p>
						<span
							class={cn(
								'inline-flex shrink-0 items-center rounded-sm border px-1.5 py-px text-[11px] font-medium',
								ROLE_BADGE_CLASSES[user.global_role]
							)}
						>
							{USER_ROLE_LABELS[user.global_role]}
						</span>
					</div>
					<p class="truncate text-body-sm text-muted-foreground">{user.email}</p>
				</div>
			</div>
			<p class="text-caption text-muted-foreground">
				Name, email, and profile picture are synced read-only from Google OAuth.
			</p>
		</section>

		<Separator />

		<!-- Appearance Theme Selector -->
		<section aria-labelledby="settings-appearance-heading" class="space-y-2.5">
			<h3
				id="settings-appearance-heading"
				class="text-caption uppercase tracking-wide text-muted-foreground"
			>
				Appearance
			</h3>
			<div role="radiogroup" aria-label="Theme preference" class="grid grid-cols-3 gap-2">
				{#each THEME_OPTIONS as option (option.mode)}
					<button
						type="button"
						role="radio"
						aria-checked={themeStore.mode === option.mode}
						onclick={() => themeStore.setTheme(option.mode)}
						class={cn(
							'inline-flex h-10 cursor-pointer items-center justify-center gap-1.5 rounded-md border px-3 text-body-sm font-medium transition-colors duration-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring',
							themeStore.mode === option.mode
								? 'border-primary bg-primary text-primary-foreground'
								: 'border-border bg-background text-foreground hover:bg-accent hover:text-accent-foreground'
						)}
					>
						{#if option.mode === 'light'}
							<Sun class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						{:else if option.mode === 'dark'}
							<Moon class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						{:else}
							<Monitor class="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
						{/if}
						<span>{option.label}</span>
					</button>
				{/each}
			</div>
		</section>

		<Separator />

		<!-- Per-User Notification Preferences (Email Mute & Client-Side Sounds) -->
		<section
			aria-labelledby="settings-notifications-heading"
			data-tour="settings-notifications"
			class="space-y-2.5"
		>
			<h3
				id="settings-notifications-heading"
				class="text-caption uppercase tracking-wide text-muted-foreground"
			>
				Notifications
			</h3>
			<div class="flex items-center justify-between gap-4 rounded-lg border border-border p-3">
				<div class="space-y-0.5">
					<label
						for="email-notifications-switch"
						class="text-sm font-medium text-foreground"
					>
						Email notifications
					</label>
					<p id="email-notifications-help" class="text-caption text-muted-foreground">
						Receive email alerts for request status updates, approvals, and offline chat digests.
						In-app notifications stay active when muted.
					</p>
				</div>
				<Switch
					id="email-notifications-switch"
					aria-describedby="email-notifications-help"
					checked={emailNotificationsChecked}
					disabled={savingNotifications}
					onCheckedChange={(next) => {
						void handleToggleEmailNotifications(next);
					}}
				/>
			</div>
			<div class="flex items-center justify-between gap-4 rounded-lg border border-border p-3">
				<div class="space-y-0.5">
					<label
						for="notification-sounds-switch"
						class="text-sm font-medium text-foreground"
					>
						Notification sounds
					</label>
					<p id="notification-sounds-help" class="text-caption text-muted-foreground">
						Play subtle audio cues for incoming group chat messages and real-time notifications in
						this browser.
					</p>
				</div>
				<Switch
					id="notification-sounds-switch"
					aria-describedby="notification-sounds-help"
					checked={soundStore.enabled}
					onCheckedChange={(next) => {
						soundStore.setEnabled(next);
					}}
				/>
			</div>
		</section>

		{#if user.global_role === 'client' && onReplayTour}
			<Separator />

			<section aria-labelledby="settings-tour-heading" class="space-y-2.5">
				<h3
					id="settings-tour-heading"
					class="text-caption uppercase tracking-wide text-muted-foreground"
				>
					Guided Tour
				</h3>
				<div class="flex items-center justify-between gap-4 rounded-lg border border-border p-3">
					<div class="space-y-0.5">
						<p class="text-sm font-medium text-foreground">Workspace walkthrough</p>
						<p class="text-caption text-muted-foreground">
							Replay the interactive step-by-step guide anytime you want a refresher.
						</p>
					</div>
					<Button
						type="button"
						variant="outline"
						size="sm"
						data-tour="settings-replay-tour"
						class="shrink-0"
						onclick={() => {
							open = false;
							onReplayTour();
						}}
					>
						<Compass class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
						<span>Replay Guided Tour</span>
					</Button>
				</div>
			</section>
		{/if}
	</DialogContent>
</Dialog>
