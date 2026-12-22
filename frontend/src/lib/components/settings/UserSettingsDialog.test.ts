import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SOUND_STORAGE_KEY, soundStore } from '$lib/stores/sound.svelte';
import { themeStore } from '$lib/stores/theme.svelte';
import type { AuthenticatedUser } from '$lib/types/domain';
import UserSettingsDialog from './UserSettingsDialog.svelte';

const SAMPLE_USER: AuthenticatedUser = {
	id: '0194b1a2-0000-7000-8000-000000000001',
	email: 'alex@reqora.test',
	full_name: 'Alex Rivera',
	avatar_url: 'https://lh3.googleusercontent.com/a/alex',
	global_role: 'developer',
	email_notifications_enabled: true,
	created_at: '2026-12-21T12:00:00Z'
};

describe('UserSettingsDialog', () => {
	beforeEach(() => {
		window.localStorage.clear();
		themeStore.setTheme('light');
		soundStore.resetForTests();
	});

	afterEach(() => {
		cleanup();
	});

	it('renders read-only Google profile with zero avatar upload or profile edit inputs', () => {
		render(UserSettingsDialog, {
			props: { open: true, user: SAMPLE_USER }
		});

		expect(screen.getByRole('dialog')).toBeInTheDocument();
		expect(screen.getByText('Alex Rivera')).toBeInTheDocument();
		expect(screen.getByText('alex@reqora.test')).toBeInTheDocument();
		expect(screen.getByText('Developer')).toBeInTheDocument();

		// Hard invariants: zero file uploads, zero editable profile inputs.
		expect(document.querySelector('input[type="file"]')).toBeNull();
		expect(document.querySelector('input[type="text"]')).toBeNull();
		expect(document.querySelector('input[type="email"]')).toBeNull();
		expect(document.querySelector('input[type="password"]')).toBeNull();
	});

	it('switches themes via Appearance radio buttons and toggles email notifications', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		let currentUser = { ...SAMPLE_USER };
		const onUpdate = vi.fn(async (enabled: boolean) => {
			currentUser = { ...currentUser, email_notifications_enabled: enabled };
			return currentUser;
		});

		render(UserSettingsDialog, {
			props: {
				open: true,
				user: currentUser,
				onUpdateEmailNotifications: onUpdate
			}
		});

		await user.click(screen.getByRole('radio', { name: 'Dark' }));
		expect(themeStore.mode).toBe('dark');
		expect(document.documentElement.classList.contains('dark')).toBe(true);

		const emailSwitch = screen.getByRole('switch', { name: /email notifications/i });
		expect(emailSwitch).toHaveAttribute('aria-checked', 'true');

		await user.click(emailSwitch);
		expect(onUpdate).toHaveBeenCalledWith(false);
	});

	it('rolls back email notifications switch state when API update fails', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const onUpdate = vi.fn(async () => {
			throw new Error('network failed');
		});

		render(UserSettingsDialog, {
			props: {
				open: true,
				user: SAMPLE_USER,
				onUpdateEmailNotifications: onUpdate
			}
		});

		const emailSwitch = screen.getByRole('switch', { name: /email notifications/i });
		await user.click(emailSwitch);

		expect(onUpdate).toHaveBeenCalledWith(false);
		expect(emailSwitch).toHaveAttribute('aria-checked', 'true');
	});

	it('toggles client-side notification sounds in localStorage without calling backend email API', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const onUpdate = vi.fn(async () => SAMPLE_USER);

		render(UserSettingsDialog, {
			props: {
				open: true,
				user: SAMPLE_USER,
				onUpdateEmailNotifications: onUpdate
			}
		});

		const soundSwitch = screen.getByRole('switch', { name: /notification sounds/i });
		expect(soundSwitch).toHaveAttribute('aria-checked', 'true');
		expect(soundStore.enabled).toBe(true);

		await user.click(soundSwitch);
		expect(soundStore.enabled).toBe(false);
		expect(soundSwitch).toHaveAttribute('aria-checked', 'false');
		expect(window.localStorage.getItem(SOUND_STORAGE_KEY)).toBe('false');
		expect(onUpdate).not.toHaveBeenCalled();

		await user.click(soundSwitch);
		expect(soundStore.enabled).toBe(true);
		expect(soundSwitch).toHaveAttribute('aria-checked', 'true');
		expect(window.localStorage.getItem(SOUND_STORAGE_KEY)).toBe('true');
	});
});
