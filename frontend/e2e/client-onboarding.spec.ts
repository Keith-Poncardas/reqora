import { expect, test } from '@playwright/test';
import {
	apiMutation,
	attachRuntimeGuards,
	E2E_OWNER_EMAIL,
	E2E_OWNER_SUB,
	E2E_VALID_TURNSTILE_TOKEN,
	loginViaStub,
	uniqueSuffix
} from './helpers';

test.describe('Interactive Guided Onboarding Tour for New Clients (FEAT-009)', () => {
	test('guides a first-time client with 0-project tip, non-skippable required steps, reload resume, optional skip, completion lock, and non-destructive Replay', async ({
		browser
	}) => {
		const ownerCtx = await browser.newContext();
		const clientCtx = await browser.newContext();
		const clientPage = await clientCtx.newPage();
		const assertClientClean = attachRuntimeGuards(clientPage);

		try {
			const ownerSess = await loginViaStub(ownerCtx, {
				google_sub: E2E_OWNER_SUB,
				email: E2E_OWNER_EMAIL,
				full_name: 'Onboarding Owner'
			});
			const clientSess = await loginViaStub(clientCtx, {
				google_sub: uniqueSuffix('client-onboard'),
				email: `${uniqueSuffix('client-onboard')}@e2e.reqora.test`,
				full_name: 'First-Time Client'
			});
			expect(clientSess.user.onboarding?.status).toBe('not_started');

			// 1. With 0 approved projects, `/` shows a calm non-blocking orientation tip (no blocking modal).
			await clientPage.goto('/');
			await expect(clientPage.locator('[data-slot="client-onboarding-tip"]')).toBeVisible();
			await expect(clientPage.locator('[data-slot="onboarding-tour-card"]')).toHaveCount(0);

			// 2. Owner creates an active project and approves the client via real invite API.
			const projRes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Guided Tour Project ${uniqueSuffix('gt')}`,
				description: 'Project for verifying client guided onboarding'
			});
			expect(projRes.status()).toBe(201);
			const projectId = ((await projRes.json()) as { project: { id: string } }).project.id;

			const invRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/invite`,
				{}
			);
			expect(invRes.status()).toBe(201);
			const inviteToken = ((await invRes.json()) as { invite: { token: string } }).invite.token;

			const accessRes = await apiMutation(
				clientCtx,
				clientSess.csrf_token,
				'POST',
				`/api/invites/${inviteToken}/request`,
				{ turnstile_token: E2E_VALID_TURNSTILE_TOKEN }
			);
			expect(accessRes.status()).toBe(201);
			const accessReqId = (
				(await accessRes.json()) as { access_request: { id: string } }
			).access_request.id;

			const approveRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/access-requests/${accessReqId}/approve`,
				{}
			);
			expect(approveRes.status()).toBe(200);

			// 3. Opening the active project auto-launches Step 1 (non-skippable required phase).
			await clientPage.goto(`/projects/${projectId}`);
			const tourCard = clientPage.locator('[data-slot="onboarding-tour-card"]');
			await expect(tourCard).toBeVisible();
			await expect(tourCard).toHaveAttribute('data-step-id', 'workspace_overview');
			await expect(tourCard.getByText('Required Guide')).toBeVisible();
			await expect(tourCard.getByRole('button', { name: /skip/i })).toHaveCount(0);
			await expect(tourCard.getByRole('button', { name: /close guided tour/i })).toHaveCount(0);

			// Escape MUST NOT dismiss mandatory required steps.
			await clientPage.keyboard.press('Escape');
			await expect(tourCard).toBeVisible();

			// Advance to navigation -> new_request_button -> request_type (opens real RequestFormDialog) -> request_title.
			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'navigation');

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'new_request_button');

			await tourCard.getByRole('button', { name: 'Open Form & Continue' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_type');
			await expect(clientPage.getByRole('heading', { name: 'New Request' })).toBeVisible();
			// Hard invariant: zero priority/urgency fields in the form or onboarding instructions.
			await expect(clientPage.locator('text=/priority|urgency/i')).toHaveCount(0);

			// Advance to request_title and wait briefly for PATCH /api/users/me/onboarding persistence.
			const persistTitleResp = clientPage.waitForResponse(
				(res) =>
					res.url().includes('/api/users/me/onboarding') &&
					res.request().method() === 'PATCH' &&
					res.status() === 200
			);
			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_title');
			await persistTitleResp;

			// 4. Reload browser mid-required steps -> must resume cleanly at request_title (with dialog open).
			await clientPage.reload();
			await expect(tourCard).toBeVisible();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_title');
			await expect(clientPage.getByRole('heading', { name: 'New Request' })).toBeVisible();

			// Complete remaining required steps without forcing a dummy request submission.
			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_description');

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_reference_url');

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_submit');

			// Non-destructive advance: closes RequestFormDialog without creating a dummy request.
			await tourCard.getByRole('button', { name: 'Got it, Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'kanban_board');
			await expect(clientPage.getByRole('heading', { name: 'New Request' })).toHaveCount(0);

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'request_details_and_comments');

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'project_chat');

			await tourCard.getByRole('button', { name: 'Next' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'notifications_bell');

			// 5. Completing final required step persists status=completed and transitions into Optional Tips.
			await tourCard.getByRole('button', { name: 'Finish Core Guide' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'optional_appearance');
			await expect(tourCard.getByText('Optional Tip')).toBeVisible();

			// Optional steps can be individually skipped.
			await tourCard.getByRole('button', { name: 'Skip step' }).click();
			await expect(tourCard).toHaveAttribute('data-step-id', 'optional_settings');
			await expect(clientPage.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible();

			await tourCard.getByRole('button', { name: 'Skip step' }).click();
			await expect(tourCard).toHaveCount(0);
			await expect(clientPage.getByRole('heading', { name: 'Settings', exact: true })).toHaveCount(0);

			// 6. Subsequent reloads NEVER auto-launch onboarding again.
			await clientPage.reload();
			await expect(clientPage.getByRole('heading', { level: 1 })).toBeVisible();
			await clientPage.waitForTimeout(300);
			await expect(tourCard).toHaveCount(0);

			// 7. Client can manually Replay Guided Tour from Settings and close it non-destructively anytime.
			await clientPage.locator('[data-slot="sidebar-user-menu-trigger"]').click();
			await clientPage.getByRole('button', { name: 'Settings', exact: true }).click();
			await clientPage.getByRole('button', { name: 'Replay Guided Tour' }).click();

			await expect(tourCard).toBeVisible();
			await expect(tourCard).toHaveAttribute('data-tour-mode', 'replay');
			await expect(tourCard.getByText('Tour Replay')).toBeVisible();
			await tourCard.getByRole('button', { name: 'Close guided tour' }).click();
			await expect(tourCard).toHaveCount(0);

			// Reloading after closing Replay must STILL never auto-launch.
			await clientPage.reload();
			await expect(clientPage.getByRole('heading', { level: 1 })).toBeVisible();
			await clientPage.waitForTimeout(300);
			await expect(tourCard).toHaveCount(0);

			assertClientClean();
		} finally {
			await ownerCtx.close();
			await clientCtx.close();
		}
	});

	test('suppresses onboarding for Owners & Developers and renders responsively on mobile viewports', async ({
		browser
	}) => {
		const ownerCtx = await browser.newContext();
		const devCtx = await browser.newContext();
		const mobileClientCtx = await browser.newContext({
			viewport: { width: 390, height: 844 }
		});

		const ownerPage = await ownerCtx.newPage();
		const devPage = await devCtx.newPage();
		const mobilePage = await mobileClientCtx.newPage();

		const assertOwnerClean = attachRuntimeGuards(ownerPage);
		const assertDevClean = attachRuntimeGuards(devPage);
		const assertMobileClean = attachRuntimeGuards(mobilePage);

		try {
			const ownerSess = await loginViaStub(ownerCtx, {
				google_sub: E2E_OWNER_SUB,
				email: E2E_OWNER_EMAIL,
				full_name: 'Tour Guard Owner'
			});
			const devSess = await loginViaStub(devCtx, {
				google_sub: uniqueSuffix('dev-onboard'),
				email: `${uniqueSuffix('dev-onboard')}@e2e.reqora.test`,
				full_name: 'Tour Guard Developer'
			});
			const mobileClientSess = await loginViaStub(mobileClientCtx, {
				google_sub: uniqueSuffix('mobile-client'),
				email: `${uniqueSuffix('mobile-client')}@e2e.reqora.test`,
				full_name: 'Mobile New Client'
			});

			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'PATCH',
				`/api/admin/users/${devSess.user.id}/role`,
				{ global_role: 'developer' }
			);

			const projRes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Mobile & Role Guard ${uniqueSuffix('mr')}`,
				description: 'Verifies Owner/Dev suppression and mobile spotlight layout'
			});
			const projectId = ((await projRes.json()) as { project: { id: string } }).project.id;

			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/members/developers`,
				{ user_id: devSess.user.id }
			);

			const invRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/invite`,
				{}
			);
			expect(invRes.status()).toBe(201);
			const inviteToken = ((await invRes.json()) as { invite: { token: string } }).invite.token;
			const accessRes = await apiMutation(
				mobileClientCtx,
				mobileClientSess.csrf_token,
				'POST',
				`/api/invites/${inviteToken}/request`,
				{ turnstile_token: E2E_VALID_TURNSTILE_TOKEN }
			);
			expect(accessRes.status()).toBe(201);
			const accessReqId = (
				(await accessRes.json()) as { access_request: { id: string } }
			).access_request.id;
			const approveRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/access-requests/${accessReqId}/approve`,
				{}
			);
			expect(approveRes.status()).toBe(200);

			// Owner & Developer never see onboarding tour or Replay Guided Tour button.
			await ownerPage.goto(`/projects/${projectId}`);
			await expect(ownerPage.getByRole('heading', { level: 1 })).toBeVisible();
			await ownerPage.waitForTimeout(250);
			await expect(ownerPage.locator('[data-slot="onboarding-tour-card"]')).toHaveCount(0);

			await devPage.goto(`/projects/${projectId}`);
			await expect(devPage.getByRole('heading', { level: 1 })).toBeVisible();
			await devPage.waitForTimeout(250);
			await expect(devPage.locator('[data-slot="onboarding-tour-card"]')).toHaveCount(0);

			// Mobile client (390x844) sees responsive tour card cleanly within viewport bounds.
			await mobilePage.goto(`/projects/${projectId}`);
			const mobileCard = mobilePage.locator('[data-slot="onboarding-tour-card"]');
			await expect(mobileCard).toBeVisible();
			const box = await mobileCard.boundingBox();
			expect(box).not.toBeNull();
			if (box) {
				expect(box.x).toBeGreaterThanOrEqual(0);
				expect(box.y).toBeGreaterThanOrEqual(0);
				expect(box.x + box.width).toBeLessThanOrEqual(390);
				expect(box.y + box.height).toBeLessThanOrEqual(844);
			}

			assertOwnerClean();
			assertDevClean();
			assertMobileClean();
		} finally {
			await ownerCtx.close();
			await devCtx.close();
			await mobileClientCtx.close();
		}
	});
});
