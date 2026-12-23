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

test.describe('Real-Time WebSocket Kanban Sync, Project Group Chat & In-App Notifications', () => {
	test('delivers live Kanban status moves, real-time group chat edit/delete/typing/read receipts, live notifications, and instant member eviction', async ({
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
				full_name: 'Realtime Owner'
			});
			const devSess = await loginViaStub(devCtx, {
				google_sub: uniqueSuffix('dev-rt'),
				email: `${uniqueSuffix('dev-rt')}@e2e.reqora.test`,
				full_name: 'Realtime Dev'
			});
			const clientSess = await loginViaStub(clientCtx, {
				google_sub: uniqueSuffix('client-rt'),
				email: `${uniqueSuffix('client-rt')}@e2e.reqora.test`,
				full_name: 'Realtime Client'
			});
			await completeClientOnboarding(clientCtx, clientSess.csrf_token);

			// Seed active project with assigned Developer, approved Client, and 1 request.
			await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'PATCH',
				`/api/admin/users/${devSess.user.id}/role`,
				{ global_role: 'developer' }
			);
			const projRes = await apiMutation(ownerCtx, ownerSess.csrf_token, 'POST', '/api/projects', {
				name: `Realtime Hub ${uniqueSuffix('rt')}`,
				description: 'WebSocket live sync test'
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

			const reqTitle = `Live board item ${uniqueSuffix('req')}`;
			await apiMutation(
				clientCtx,
				clientSess.csrf_token,
				'POST',
				`/api/projects/${projectId}/requests`,
				{
					title: reqTitle,
					description: 'Should move live across WebSocket.',
					request_type: 'feature_request'
				}
			);

			// 1. Both Developer and Client open the same project board simultaneously.
			await Promise.all([
				devPage.goto(`/projects/${projectId}`),
				clientPage.goto(`/projects/${projectId}`)
			]);

			const devCard = devPage
				.locator('[data-slot="kanban-column"][data-layout="desktop"][data-status="submitted"]')
				.locator('[data-slot="kanban-card"]', { hasText: reqTitle });
			await expect(devCard).toBeVisible();
			await expect(
				clientPage
					.locator('[data-slot="kanban-column"][data-layout="desktop"][data-status="submitted"]')
					.locator('[data-slot="kanban-card"]', { hasText: reqTitle })
			).toBeVisible();

			// Developer moves card to In Progress -> Client's open board updates live WITHOUT page reload!
			await devCard.locator('[data-slot="card-status-menu-trigger"]').click();
			await devPage.getByRole('menuitem', { name: 'In Progress' }).click();

			await expect(
				clientPage
					.locator('[data-slot="kanban-column"][data-layout="desktop"][data-status="in_progress"]')
					.locator('[data-slot="kanban-card"]', { hasText: reqTitle })
			).toBeVisible();

			// Client receives live in-app notification badge increment, opens popover, and marks all read.
			await expect(clientPage.locator('[data-slot="notification-unread-badge"]')).toBeVisible();
			await clientPage.locator('[data-slot="notification-bell-trigger"]').click();
			await expect(clientPage.locator('[data-slot="notification-popover"]')).toContainText(
				reqTitle
			);
			await clientPage
				.locator('[data-slot="notification-popover"]')
				.getByRole('button', { name: 'Mark all as read' })
				.click();
			await expect(clientPage.locator('[data-slot="notification-unread-badge"]')).toHaveCount(0);
			await clientPage.keyboard.press('Escape');

			// 2. Both open the Project Chat tab and exchange live messages with typing, edit, read receipts, and soft-delete.
			await devPage.getByRole('button', { name: 'Chat', exact: true }).click();
			await clientPage.getByRole('button', { name: 'Chat', exact: true }).click();

			const devComposer = devPage.getByRole('textbox', { name: 'Write a project chat message' });
			const clientComposer = clientPage.getByRole('textbox', {
				name: 'Write a project chat message'
			});
			await expect(devComposer).toBeVisible();
			await expect(clientComposer).toBeVisible();

			// Ephemeral typing indicator broadcasts from Developer to Client over WebSocket.
			await devComposer.click();
			await devComposer.type('Starting work on this now');
			await expect(clientPage.locator('[data-slot="chat-typing-strip"]')).toContainText(
				'Realtime Dev is typing'
			);

			// Send message and verify real-time arrival on Client + read-receipt watermark back on Developer.
			await devPage.getByRole('button', { name: 'Send message' }).click();
			await expect(clientPage.locator('[data-slot="chat-bubble"]')).toContainText(
				'Starting work on this now'
			);
			await expect(devPage.locator('[data-slot="chat-seen-avatars"]')).toBeVisible();

			// Author edits own message -> both views display updated copy + (edited) indicator.
			const devMsgItem = devPage
				.locator('[data-slot="chat-message-item"]')
				.filter({ hasText: 'Starting work on this now' });
			await devMsgItem.hover();
			await devMsgItem.getByRole('button', { name: 'Edit message' }).click();
			await devPage
				.getByRole('textbox', { name: 'Edit message text' })
				.fill('Starting work on this right now!');
			await devPage.getByRole('button', { name: 'Save' }).click();

			await expect(clientPage.locator('[data-slot="chat-bubble"]')).toContainText(
				'Starting work on this right now!'
			);
			await expect(clientPage.locator('[data-slot="chat-edited-tag"]')).toBeVisible();

			// Author soft-deletes own message -> both views display muted deleted placeholder.
			const editedDevMsg = devPage
				.locator('[data-slot="chat-message-item"]')
				.filter({ hasText: 'Starting work on this right now!' });
			await editedDevMsg.hover();
			await editedDevMsg.getByRole('button', { name: 'Delete message' }).click();
			await devPage.getByRole('alertdialog').getByRole('button', { name: 'Delete', exact: true }).click();
			await expect(clientPage.locator('[data-slot="chat-deleted-placeholder"]')).toBeVisible();

			// 3. Owner removes Client from the project -> Client is evicted live over WebSocket immediately.
			const removeRes = await apiMutation(
				ownerCtx,
				ownerSess.csrf_token,
				'DELETE',
				`/api/projects/${projectId}/members/${clientSess.user.id}`
			);
			expect([200, 204]).toContain(removeRes.status());

			await expect(
				clientPage.getByRole('heading', { name: 'Project unavailable' })
			).toBeVisible();

			assertDevClean();
			assertClientClean();
		} finally {
			await ownerCtx.close();
			await devCtx.close();
			await clientCtx.close();
		}
	});
});
