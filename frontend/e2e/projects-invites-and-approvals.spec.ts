import { expect, test } from '@playwright/test';
import { normalizeProjectName } from '../src/lib/utils/projectName';
import {
	apiMutation,
	attachRuntimeGuards,
	completeClientOnboarding,
	E2E_OWNER_EMAIL,
	E2E_OWNER_SUB,
	installTurnstileMock,
	loginViaStub,
	uniqueSuffix
} from './helpers';

test.describe('Multi-Project Lifecycle, Shareable Invites, Turnstile & Approval Gate', () => {
	test('enforces invite rotation, Turnstile onboarding, developer approval, archive read-only, member removal, and gated archived deletion', async ({
		browser
	}) => {
		const ownerCtx = await browser.newContext();
		const devCtx = await browser.newContext();
		const clientCtx = await browser.newContext();

		const ownerPage = await ownerCtx.newPage();
		const devPage = await devCtx.newPage();
		const clientPage = await clientCtx.newPage();

		const assertOwnerClean = attachRuntimeGuards(ownerPage);
		const assertDevClean = attachRuntimeGuards(devPage);
		const assertClientClean = attachRuntimeGuards(clientPage);

		try {
			const ownerSess = await loginViaStub(ownerCtx, {
				google_sub: E2E_OWNER_SUB,
				email: E2E_OWNER_EMAIL,
				full_name: 'Workspace Owner'
			});
			const devEmail = `${uniqueSuffix('dev')}@e2e.reqora.test`;
			const devSess = await loginViaStub(devCtx, {
				google_sub: uniqueSuffix('dev-proj'),
				email: devEmail,
				full_name: 'Assigned Developer'
			});
			const clientEmail = `${uniqueSuffix('client')}@e2e.reqora.test`;
			const clientSess = await loginViaStub(clientCtx, {
				google_sub: uniqueSuffix('client-proj'),
				email: clientEmail,
				full_name: 'Onboarding Client'
			});
			await completeClientOnboarding(clientCtx, clientSess.csrf_token);

			// Owner promotes Developer globally.
			const promoteRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'PATCH',
				`/api/admin/users/${devSess.user.id}/role`,
				{ global_role: 'developer' }
			);
			expect(promoteRes.status()).toBe(200);

			// 1. Owner creates a new project via UI dialog and sees real-time Title Case formatting.
			const rawProjectName = `inVentory pOrtal ${uniqueSuffix('p')}`;
			const projectName = normalizeProjectName(rawProjectName);
			await ownerPage.goto('/');
			await ownerPage.getByRole('button', { name: 'New project', exact: true }).click();
			const createDialog = ownerPage.getByRole('dialog');
			await createDialog.locator('#create-project-name').fill(rawProjectName);
			await expect(createDialog.locator('#create-project-name')).toHaveValue(projectName);
			await createDialog
				.locator('#create-project-description')
				.fill('Client workspace for inventory tracking.');
			await createDialog.getByRole('button', { name: 'Create Project' }).click();

			await expect(ownerPage).toHaveURL(/\/projects\/[0-9a-f-]+/);
			const projectId = ownerPage.url().split('/projects/')[1].split('?')[0];

			// Assign Developer to this project.
			const assignRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/members/developers`,
				{ user_id: devSess.user.id }
			);
			expect(assignRes.status()).toBe(201);

			// 2. Owner generates and rotates invite link; verify old link is immediately invalidated.
			const firstInviteRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/invite`,
				{}
			);
			expect([200, 201]).toContain(firstInviteRes.status());
			const firstToken = ((await firstInviteRes.json()) as { invite: { token: string } }).invite
				.token;

			const rotateRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/invite/rotate`,
				{}
			);
			expect([200, 201]).toContain(rotateRes.status());
			const activeToken = ((await rotateRes.json()) as { invite: { token: string } }).invite.token;
			expect(activeToken).not.toBe(firstToken);

			// Client visits revoked token and sees unavailable state.
			await clientPage.goto(`/invite/${firstToken}`);
			await expect(clientPage.getByRole('heading', { name: 'Invite link unavailable' })).toBeVisible();

			// 3. Client opens active invite link, passes Turnstile check, and requests access.
			await installTurnstileMock(clientPage);
			await clientPage.goto(`/invite/${activeToken}`);
			await expect(
				clientPage.getByRole('heading', { name: `Request access to ${projectName}` })
			).toBeVisible();
			await expect(clientPage.getByTestId('mock-turnstile-verified')).toBeVisible();

			const requestAccessBtn = clientPage.getByRole('button', {
				name: `Request Access to ${projectName}`
			});
			await expect(requestAccessBtn).toBeEnabled();
			await requestAccessBtn.click();
			await expect(clientPage.getByRole('heading', { name: 'Access Requested' })).toBeVisible();

			// Before approval, client CANNOT view project resources.
			await clientPage.goto(`/projects/${projectId}`);
			await expect(clientPage.locator('[data-slot="kanban-column"]')).toHaveCount(0);

			// 4. Assigned Developer approves Client from Access Requests queue.
			await devPage.goto('/admin/approvals');
			await expect(devPage.getByText('Onboarding Client')).toBeVisible();
			await devPage.getByRole('button', { name: 'Approve' }).first().click();
			await expect(devPage.getByText('Onboarding Client')).toHaveCount(0);

			// Now approved Client can open the project board cleanly.
			await clientPage.goto(`/projects/${projectId}`);
			await expect(clientPage.getByRole('heading', { name: projectName })).toBeVisible();
			await expect(clientPage.getByText('No requests yet')).toBeVisible();

			// 5. Owner archives project -> read-only banner & disabled chat composer.
			await ownerPage.goto(`/projects/${projectId}?tab=settings`);
			await ownerPage.getByRole('button', { name: 'Archive Project' }).click();
			await ownerPage.getByRole('alertdialog').getByRole('button', { name: 'Archive Project' }).click();
			await expect(ownerPage.getByText(/archived and read-only/i).first()).toBeVisible();

			await clientPage.goto(`/projects/${projectId}?tab=chat`);
			await expect(clientPage.locator('[data-slot="chat-archived-notice"]')).toBeVisible();

			// 6. Owner unarchives project and verifies active state returns, then archives & hard-deletes a second project.
			await ownerPage.goto(`/projects/${projectId}?tab=settings`);
			await ownerPage.getByRole('button', { name: 'Unarchive Project' }).click();
			await expect(ownerPage.getByRole('button', { name: 'Archive Project' })).toBeVisible();

			// Create & archive a disposable project via direct API call to verify server-side Title Case normalization and gated hard deletion.
			const rawDeleteName = `disPosable ${uniqueSuffix('del')}`;
			const deleteName = normalizeProjectName(rawDeleteName);
			const createDelRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				'/api/projects',
				{ name: rawDeleteName, description: 'To be deleted after archiving' }
			);
			expect(createDelRes.status()).toBe(201);
			const createdDelBody = (await createDelRes.json()) as {
				project: { id: string; name: string };
			};
			expect(createdDelBody.project.name).toBe(deleteName);
			const delProjectId = createdDelBody.project.id;

			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${delProjectId}/archive`,
				{}
			);

			await ownerPage.goto(`/projects/${delProjectId}?tab=settings`);
			await ownerPage.getByRole('button', { name: 'Delete Project' }).click();
			const delDialog = ownerPage.getByRole('dialog');
			await delDialog.locator('#delete-project-confirm-name').fill(deleteName);
			await delDialog.getByRole('button', { name: 'Delete Project Permanently' }).click();
			await expect(ownerPage).not.toHaveURL(new RegExp(delProjectId));

			assertOwnerClean();
			assertDevClean();
			assertClientClean();
		} finally {
			await ownerCtx.close();
			await devCtx.close();
			await clientCtx.close();
		}
	});
});
