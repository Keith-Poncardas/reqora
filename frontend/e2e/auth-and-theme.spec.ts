import { expect, test } from '@playwright/test';
import {
	attachRuntimeGuards,
	E2E_OWNER_EMAIL,
	E2E_OWNER_SUB,
	loginViaStub
} from './helpers';

test.describe('Authentication, Exclusive Google OAuth UI & Theme Persistence', () => {
	test('redirects unauthenticated users to Google-only /login with zero password inputs', async ({
		page
	}) => {
		const assertNoRuntimeErrors = attachRuntimeGuards(page);

		await page.goto('/');
		await expect(page).toHaveURL(/\/login/);

		await expect(page.getByRole('heading', { name: 'Sign in to Reqora' })).toBeVisible();
		await expect(page.getByRole('link', { name: 'Continue with Google' })).toBeVisible();

		// Hard invariants: zero password, email, or file upload inputs on /login.
		await expect(page.locator('input[type="password"]')).toHaveCount(0);
		await expect(page.locator('input[type="email"]')).toHaveCount(0);
		await expect(page.locator('input[type="file"]')).toHaveCount(0);

		assertNoRuntimeErrors();
	});

	test('authenticates via non-prod stub, persists Light/Dark/System theme across reload, toggles email mute in Settings, and logs out', async ({
		context,
		page
	}) => {
		const assertNoRuntimeErrors = attachRuntimeGuards(page);

		await loginViaStub(context, {
			google_sub: E2E_OWNER_SUB,
			email: E2E_OWNER_EMAIL,
			full_name: 'Reqora Owner'
		});

		await page.goto('/');
		await expect(page.locator('[data-slot="sidebar-user-menu-trigger"]')).toBeVisible();

		// Open consolidated sidebar account popover and switch theme to Dark.
		await page.locator('[data-slot="sidebar-user-menu-trigger"]').click();
		await page.getByRole('radio', { name: 'Dark' }).click();
		await expect(page.locator('html')).toHaveClass(/\bdark\b/);

		// Reload page and confirm Dark theme persists pre-paint without flicker.
		await page.reload();
		await expect(page.locator('html')).toHaveClass(/\bdark\b/);
		await expect(page.locator('[data-slot="sidebar-user-menu-trigger"]')).toBeVisible();

		// Open Settings dialog from account popover and verify read-only Google profile & mute switch.
		await page.locator('[data-slot="sidebar-user-menu-trigger"]').click();
		await page.getByRole('button', { name: 'Settings', exact: true }).click();

		const dialog = page.getByRole('dialog');
		await expect(dialog.getByRole('heading', { name: 'Settings' })).toBeVisible();
		await expect(dialog.getByText(E2E_OWNER_EMAIL)).toBeVisible();
		await expect(dialog.locator('input[type="file"]')).toHaveCount(0);

		// Toggle email notifications mute switch and verify persistence across reload.
		const emailSwitch = dialog.locator('#email-notifications-switch');
		await expect(emailSwitch).toHaveAttribute('aria-checked', 'true');
		await emailSwitch.click();
		await expect(emailSwitch).toHaveAttribute('aria-checked', 'false');

		// Switch theme back to Light inside Settings modal and verify persistence.
		await dialog.getByRole('radio', { name: 'Light' }).click();
		await expect(page.locator('html')).not.toHaveClass(/\bdark\b/);

		await page.reload();
		await expect(page.locator('html')).not.toHaveClass(/\bdark\b/);

		// Re-open Settings and confirm email mute preference persisted in PostgreSQL.
		await page.locator('[data-slot="sidebar-user-menu-trigger"]').click();
		await page.getByRole('button', { name: 'Settings', exact: true }).click();
		await expect(page.getByRole('dialog').locator('#email-notifications-switch')).toHaveAttribute(
			'aria-checked',
			'false'
		);
		await page.keyboard.press('Escape');

		// Sign out cleanly and verify redirect to /login.
		await page.locator('[data-slot="sidebar-user-menu-trigger"]').click();
		await page.getByRole('button', { name: 'Sign out' }).click();
		await expect(page).toHaveURL(/\/login/);

		assertNoRuntimeErrors();
	});

	test('automatically wakes a simulated sleeping backend on initial load and enters workspace without manual clicks', async ({
		context,
		page
	}) => {
		const assertNoRuntimeErrors = attachRuntimeGuards(page);

		await loginViaStub(context, {
			google_sub: E2E_OWNER_SUB,
			email: E2E_OWNER_EMAIL,
			full_name: 'Reqora Owner'
		});

		let authAttempts = 0;
		let healthAttempts = 0;

		await page.route('**/api/auth/me', async (route) => {
			authAttempts++;
			if (authAttempts === 1) {
				await route.fulfill({
					status: 503,
					contentType: 'application/json',
					body: JSON.stringify({
						error: { code: 'service_unavailable', message: 'Service unavailable.' }
					})
				});
				return;
			}
			await route.continue();
		});

		await page.route('**/api/healthz', async (route) => {
			healthAttempts++;
			if (healthAttempts === 1) {
				await route.fulfill({
					status: 503,
					contentType: 'application/json',
					body: JSON.stringify({ status: 'degraded', database: 'unavailable' })
				});
				return;
			}
			await route.continue();
		});

		await page.goto('/');

		// Displays calm jargon-free automatic waking loader first.
		await expect(page.getByText('Preparing your workspace…')).toBeVisible();

		// Automatically proceeds into the authenticated workspace once /api/healthz returns 200 OK.
		await expect(page.locator('[data-slot="sidebar-user-menu-trigger"]')).toBeVisible({
			timeout: 15000
		});
		expect(authAttempts).toBeGreaterThanOrEqual(2);
		expect(healthAttempts).toBeGreaterThanOrEqual(2);

		assertNoRuntimeErrors();
	});
});
