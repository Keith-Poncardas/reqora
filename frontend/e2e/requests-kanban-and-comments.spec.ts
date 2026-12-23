import { expect, test } from '@playwright/test';
import {
	apiMutation,
	attachRuntimeGuards,
	completeClientOnboarding,
	E2E_OWNER_EMAIL,
	E2E_OWNER_SUB,
	E2E_VALID_TURNSTILE_TOKEN,
	loginViaStub,
	uniqueSuffix
} from './helpers';

test.describe('Client Request CRUD, Shared 6-Column Kanban, Drag-and-Drop, Decline Modal & Comments', () => {
	test('supports priority-free submission, edit/withdraw in Submitted, developer pointer DnD + keyboard transitions, mandatory Decline reason, client read-only board, and comments', async ({
		browser
	}) => {
		const ownerCtx = await browser.newContext();
		const devCtx = await browser.newContext();
		const clientCtx = await browser.newContext();

		const devPage = await devCtx.newPage();
		const clientPage = await clientCtx.newPage();

		const assertDevClean = attachRuntimeGuards(devPage);
		const assertClientClean = attachRuntimeGuards(clientPage);

		try {
			const ownerSess = await loginViaStub(ownerCtx, {
				google_sub: E2E_OWNER_SUB,
				email: E2E_OWNER_EMAIL,
				full_name: 'Kanban Owner'
			});
			const devSess = await loginViaStub(devCtx, {
				google_sub: uniqueSuffix('dev-kb'),
				email: `${uniqueSuffix('dev-kb')}@e2e.reqora.test`,
				full_name: 'Kanban Developer'
			});
			const clientSess = await loginViaStub(clientCtx, {
				google_sub: uniqueSuffix('client-kb'),
				email: `${uniqueSuffix('client-kb')}@e2e.reqora.test`,
				full_name: 'Kanban Client'
			});
			await completeClientOnboarding(clientCtx, clientSess.csrf_token);

			// Seed active project + assigned developer + approved client via real API.
			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'PATCH',
				`/api/admin/users/${devSess.user.id}/role`,
				{ global_role: 'developer' }
			);
			const projRes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Kanban Suite ${uniqueSuffix('k')}`,
				description: 'Kanban workflow project'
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
			const inviteToken = ((await invRes.json()) as { invite: { token: string } }).invite.token;
			const accessRes = await apiMutation(
				clientCtx,
				clientSess.csrf_token,
				'POST',
				`/api/invites/${inviteToken}/request`,
				{ turnstile_token: E2E_VALID_TURNSTILE_TOKEN }
			);
			const accessId = ((await accessRes.json()) as { access_request: { id: string } })
				.access_request.id;
			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/access-requests/${accessId}/approve`,
				{}
			);

			// 1. Client opens Board, submits a request, and verifies zero priority/urgency or file-upload fields.
			await clientPage.goto(`/projects/${projectId}`);
			await clientPage.getByRole('button', { name: 'New Request' }).first().click();

			const formDialog = clientPage.getByRole('dialog');
			await expect(formDialog.getByText(/priority|urgency|severity/i)).toHaveCount(0);
			await expect(formDialog.locator('input[type="file"]')).toHaveCount(0);

			const reqTitle = `Export CSV button broken ${uniqueSuffix('r')}`;
			await formDialog.getByRole('radio', { name: 'Bug Report' }).click();
			await formDialog.locator('#request-form-title').fill(reqTitle);
			await formDialog
				.locator('#request-form-description')
				.fill('Clicking **Export CSV** fails on Safari.');
			await formDialog.locator('#request-form-reference-url').fill('https://example.com/reports');
			await formDialog.getByRole('button', { name: 'Submit Request' }).click();

			const submittedCol = clientPage.locator(
				'[data-slot="kanban-column"][data-layout="desktop"][data-status="submitted"]'
			);
			const clientCard = submittedCol.locator('[data-slot="kanban-card"]', { hasText: reqTitle });
			await expect(clientCard).toBeVisible();

			// Client cards MUST be read-only (zero drag handles or Change Status menus).
			await expect(clientCard.locator('[data-slot="drag-handle"]')).toHaveCount(0);
			await expect(clientCard.locator('[data-slot="card-status-menu-trigger"]')).toHaveCount(0);

			// 2. Client edits own Submitted request via Request Detail Sheet.
			await clientCard.getByText(reqTitle).click();
			const updatedTitle = `${reqTitle} edited`;
			await clientPage.getByRole('button', { name: `Edit request: ${reqTitle}` }).click();
			await clientPage.locator('#request-form-title').fill(updatedTitle);
			await clientPage.getByRole('button', { name: 'Save Changes' }).click();
			await expect(submittedCol.locator('[data-slot="kanban-card"]', { hasText: updatedTitle })).toBeVisible();
			await clientPage.keyboard.press('Escape');

			// Client submits and withdraws a second request while in Submitted.
			const withdrawTitle = `Duplicate note ${uniqueSuffix('w')}`;
			await clientPage.getByRole('button', { name: 'New Request' }).first().click();
			await clientPage.locator('#request-form-title').fill(withdrawTitle);
			await clientPage.locator('#request-form-description').fill('Submitted by mistake.');
			await clientPage.getByRole('button', { name: 'Submit Request' }).click();

			const withdrawCard = submittedCol.locator('[data-slot="kanban-card"]', {
				hasText: withdrawTitle
			});
			await expect(withdrawCard).toBeVisible();
			await withdrawCard.getByText(withdrawTitle).click();
			await clientPage
				.getByRole('button', { name: `Withdraw request: ${withdrawTitle}` })
				.click();
			await clientPage.getByRole('alertdialog').getByRole('button', { name: 'Withdraw Request' }).click();
			await expect(submittedCol.locator('[data-slot="kanban-card"]', { hasText: withdrawTitle })).toHaveCount(0);

			// 3. Developer drags the request card from Submitted -> Under Review using Trello-style pointer DnD.
			await devPage.goto(`/projects/${projectId}`);
			const devSubmittedCard = devPage
				.locator('[data-slot="kanban-column"][data-layout="desktop"][data-status="submitted"]')
				.locator('[data-slot="kanban-card"]', { hasText: updatedTitle });
			await expect(devSubmittedCard).toBeVisible();

			const targetCol = devPage.locator(
				'[data-slot="kanban-column"][data-layout="desktop"][data-status="under_review"]'
			);
			const cardBox = await devSubmittedCard.boundingBox();
			const colBox = await targetCol.boundingBox();
			expect(cardBox).not.toBeNull();
			expect(colBox).not.toBeNull();

			await devPage.mouse.move(cardBox!.x + cardBox!.width / 2, cardBox!.y + 24);
			await devPage.mouse.down();
			await devPage.mouse.move(cardBox!.x + cardBox!.width / 2 + 16, cardBox!.y + 24, {
				steps: 4
			});
			await devPage.mouse.move(colBox!.x + colBox!.width / 2, colBox!.y + 96, { steps: 10 });
			await devPage.mouse.up();

			await expect(
				targetCol.locator('[data-slot="kanban-card"]', { hasText: updatedTitle })
			).toBeVisible();

			// Client can no longer edit or withdraw once moved out of Submitted.
			await clientPage.reload();
			const clientMovedCard = clientPage
				.locator('[data-slot="kanban-column"][data-layout="desktop"][data-status="under_review"]')
				.locator('[data-slot="kanban-card"]', { hasText: updatedTitle });
			await expect(clientMovedCard).toBeVisible();
			await clientMovedCard.getByText(updatedTitle).click();
			await expect(clientPage.getByRole('button', { name: /Edit request:/ })).toHaveCount(0);
			await expect(clientPage.getByRole('button', { name: /Withdraw request:/ })).toHaveCount(0);

			// 4. Developer transitions card to Declined via keyboard-accessible Change Status menu & mandatory Decline modal.
			const movedDevCard = targetCol.locator('[data-slot="kanban-card"]', {
				hasText: updatedTitle
			});
			await movedDevCard.locator('[data-slot="card-status-menu-trigger"]').click();
			await devPage.getByRole('menuitem', { name: 'Declined' }).click();

			const declineDialog = devPage.getByRole('dialog');
			await expect(declineDialog.getByRole('heading', { name: 'Decline Request' })).toBeVisible();
			const declineReason = 'Superseded by the upcoming v2 reporting exporter.';
			await declineDialog.locator('#decline-reason-input').fill(declineReason);
			await declineDialog.getByRole('button', { name: 'Decline Request' }).click();

			const declinedCol = devPage.locator(
				'[data-slot="kanban-column"][data-layout="desktop"][data-status="declined"]'
			);
			const declinedCard = declinedCol.locator('[data-slot="kanban-card"]', {
				hasText: updatedTitle
			});
			await expect(declinedCard).toBeVisible();

			// Open Request Detail Sheet, confirm written decline reason, post comment, and soft-delete own comment.
			await declinedCard.getByText(updatedTitle).click();
			await expect(devPage.locator('[data-slot="declined-explanation-callout"]')).toContainText(
				declineReason
			);

			const commentText = 'Happy to walk through the new export flow once ready.';
			await devPage.getByRole('textbox', { name: /Add a comment/i }).fill(commentText);
			await devPage.getByRole('button', { name: 'Post Comment' }).click();
			await expect(devPage.locator('[data-slot="detail-comments-section"]')).toContainText(
				commentText
			);

			await devPage.getByRole('button', { name: /Delete comment/i }).click();
			await devPage.getByRole('alertdialog').getByRole('button', { name: 'Delete', exact: true }).click();
			await expect(devPage.locator('[data-slot="detail-comments-section"]')).not.toContainText(
				commentText
			);

			assertDevClean();
			assertClientClean();
		} finally {
			await ownerCtx.close();
			await devCtx.close();
			await clientCtx.close();
		}
	});
});
