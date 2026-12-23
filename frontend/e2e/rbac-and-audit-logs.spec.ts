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

test.describe('RBAC Isolation & Owner-Only Security Audit Logs Viewer', () => {
	test('isolates projects between clients, blocks non-owners from /admin/audit-logs, and lets Owner filter and inspect sanitized metadata', async ({
		browser
	}) => {
		const ownerCtx = await browser.newContext();
		const devCtx = await browser.newContext();
		const clientACtx = await browser.newContext();
		const clientBCtx = await browser.newContext();

		const ownerPage = await ownerCtx.newPage();
		const devPage = await devCtx.newPage();
		const clientBPage = await clientBCtx.newPage();

		const assertOwnerClean = attachRuntimeGuards(ownerPage);
		const assertDevClean = attachRuntimeGuards(devPage);
		const assertClientBClean = attachRuntimeGuards(clientBPage);

		try {
			const ownerSess = await loginViaStub(ownerCtx, {
				google_sub: E2E_OWNER_SUB,
				email: E2E_OWNER_EMAIL,
				full_name: 'Audit Owner'
			});
			const devSess = await loginViaStub(devCtx, {
				google_sub: uniqueSuffix('dev-rbac'),
				email: `${uniqueSuffix('dev-rbac')}@e2e.reqora.test`,
				full_name: 'Scoped Dev'
			});
			const clientASess = await loginViaStub(clientACtx, {
				google_sub: uniqueSuffix('clienta-rbac'),
				email: `${uniqueSuffix('clienta-rbac')}@e2e.reqora.test`,
				full_name: 'Client Alpha'
			});
			const clientBSess = await loginViaStub(clientBCtx, {
				google_sub: uniqueSuffix('clientb-rbac'),
				email: `${uniqueSuffix('clientb-rbac')}@e2e.reqora.test`,
				full_name: 'Client Beta'
			});
			await completeClientOnboarding(clientACtx, clientASess.csrf_token);
			await completeClientOnboarding(clientBCtx, clientBSess.csrf_token);

			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'PATCH',
				`/api/admin/users/${devSess.user.id}/role`,
				{ global_role: 'developer' }
			);

			const projARes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Secret Alpha ${uniqueSuffix('a')}`,
				description: 'Confidential A'
			});
			const projectAId = ((await projARes.json()) as { project: { id: string } }).project.id;

			const projBRes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Scoped Beta ${uniqueSuffix('b')}`,
				description: 'Confidential B'
			});
			const projectBId = ((await projBRes.json()) as { project: { id: string } }).project.id;

			// Onboard Client A to Project A and Client B to Project B.
			for (const [pid, ctx, sess] of [
				[projectAId, clientACtx, clientASess],
				[projectBId, clientBCtx, clientBSess]
			] as const) {
				const invRes = await apiMutation(
					ownerCtx,
					ownerSess.csrf_token,
					'POST',
					`/api/projects/${pid}/invite`,
					{}
				);
				const tok = ((await invRes.json()) as { invite: { token: string } }).invite.token;
				const accRes = await apiMutation(
					ctx,
					sess.csrf_token,
					'POST',
					`/api/invites/${tok}/request`,
					{ turnstile_token: E2E_VALID_TURNSTILE_TOKEN }
				);
				const accId = ((await accRes.json()) as { access_request: { id: string } }).access_request
					.id;
				await apiMutation(
					ownerCtx,
					ownerSess.csrf_token,
					'POST',
					`/api/projects/${pid}/access-requests/${accId}/approve`,
					{}
				);
			}

			// Client A creates a private request in Project A.
			const secretTitle = `Confidential Alpha Issue ${uniqueSuffix('sec')}`;
			await apiMutation(
				clientACtx,
				clientASess.csrf_token,
				'POST',
				`/api/projects/${projectAId}/requests`,
				{
					title: secretTitle,
					description: 'Client B must never see this.',
					request_type: 'general_concern'
				}
			);

			// 1. Client B cannot open Project A via UI or API and sees no Audit Logs nav.
			await clientBPage.goto(`/projects/${projectAId}`);
			await expect(clientBPage.getByText(secretTitle)).toHaveCount(0);
			await expect(clientBPage.getByRole('button', { name: 'Audit Logs' })).toHaveCount(0);

			const baseURL = `http://127.0.0.1:${process.env.E2E_WEB_PORT || '14173'}`;
			const forbiddenAuditClient = await clientBCtx.request.get(`${baseURL}/api/admin/audit-logs`);
			expect(forbiddenAuditClient.status()).toBe(403);

			// 2. Developer cannot see Audit Logs nav and gets access-restricted UI on direct visit.
			await devPage.goto('/admin/audit-logs');
			await expect(devPage.getByRole('button', { name: 'Audit Logs' })).toHaveCount(0);
			await expect(devPage.getByText(/Owner access required|restricted/i).first()).toBeVisible();

			const forbiddenAuditDev = await devCtx.request.get(`${baseURL}/api/admin/audit-logs`);
			expect(forbiddenAuditDev.status()).toBe(403);

			// 3. Owner opens Audit Logs viewer via sidebar, filters by event_type via URL deep-link, and expands sanitized JSON metadata.
			await ownerPage.goto('/');
			await ownerPage.getByRole('button', { name: 'Audit Logs' }).click();
			await expect(ownerPage).toHaveURL(/\/admin\/audit-logs/);
			await expect(ownerPage.getByRole('heading', { name: 'Audit Logs', exact: true })).toBeVisible();

			// Navigate with query filter for project.created and expand the first entry's metadata drawer.
			await ownerPage.goto(`/admin/audit-logs?event_type=project.created&project_id=${projectAId}`);
			await expect(ownerPage.getByText('project.created').first()).toBeVisible();

			const expandBtn = ownerPage.locator('button[aria-controls^="audit-detail-"]').first();
			await expect(expandBtn).toBeVisible();
			await expandBtn.click();
			await expect(ownerPage.locator('pre').first()).toBeVisible();

			assertOwnerClean();
			assertDevClean();
			assertClientBClean();
		} finally {
			await ownerCtx.close();
			await devCtx.close();
			await clientACtx.close();
			await clientBCtx.close();
		}
	});
});
