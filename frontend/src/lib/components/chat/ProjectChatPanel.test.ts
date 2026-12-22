import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import ProjectChatPanel from '$lib/components/chat/ProjectChatPanel.svelte';
import { authStore } from '$lib/stores/auth.svelte';
import { chatStore } from '$lib/stores/chat.svelte';
import type { ChatMessage, ChatReadReceipt, Project } from '$lib/types/domain';

function makeProject(overrides: Partial<Project> = {}): Project {
	return {
		id: 'proj-1',
		name: 'Inventory System',
		description: 'Stock tracker',
		created_by: 'user-owner',
		archived_at: null,
		created_at: '2026-12-22T00:00:00Z',
		updated_at: '2026-12-22T00:00:00Z',
		my_role: 'client',
		member_count: 3,
		...overrides
	};
}

function makeMessage(overrides: Partial<ChatMessage> = {}): ChatMessage {
	return {
		id: '01960000-0000-7000-8000-000000000001',
		project_id: 'proj-1',
		sender_id: 'user-dev',
		sender_name: 'Maya Dev',
		sender_avatar_url: 'https://lh3.googleusercontent.com/a/maya',
		sender_role: 'developer',
		body: 'Deployed the fix to staging.',
		is_deleted: false,
		edited_at: null,
		deleted_at: null,
		can_edit: false,
		can_delete: false,
		created_at: '2026-12-22T08:00:00Z',
		...overrides
	};
}

describe('ProjectChatPanel (P4-S2)', () => {
	const originalFetch = globalThis.fetch;

	beforeEach(() => {
		chatStore.resetForTests();
		authStore.user = {
			id: 'user-me',
			email: 'alex@example.com',
			full_name: 'Alex Client',
			avatar_url: 'https://lh3.googleusercontent.com/a/alex',
			global_role: 'client',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
		authStore.csrfToken = 'csrf-token';
	});

	afterEach(() => {
		cleanup();
		chatStore.resetForTests();
		authStore.user = null;
		globalThis.fetch = originalFetch;
		vi.restoreAllMocks();
	});

	it('renders grouped messages, edited badge, deleted placeholder, Messenger-style seen avatars, and zero file upload inputs', async () => {
		const m1 = makeMessage({
			id: '01960000-0000-7000-8000-000000000001',
			body: 'First update from Maya',
			created_at: '2026-12-22T08:00:00Z'
		});
		const m2 = makeMessage({
			id: '01960000-0000-7000-8000-000000000002',
			body: 'Second grouped update within 5 minutes',
			edited_at: '2026-12-22T08:02:00Z',
			created_at: '2026-12-22T08:01:30Z'
		});
		const m3 = makeMessage({
			id: '01960000-0000-7000-8000-000000000003',
			sender_id: 'user-me',
			sender_name: 'Alex Client',
			sender_role: 'client',
			body: 'Thanks, testing now!',
			can_edit: true,
			can_delete: true,
			created_at: '2026-12-22T08:02:00Z'
		});
		const m4 = makeMessage({
			id: '01960000-0000-7000-8000-000000000004',
			sender_id: 'user-me',
			sender_name: 'Alex Client',
			sender_role: 'client',
			body: '',
			is_deleted: true,
			deleted_at: '2026-12-22T08:03:00Z',
			created_at: '2026-12-22T08:02:30Z'
		});
		const receipts: ChatReadReceipt[] = [
			{
				project_id: 'proj-1',
				user_id: 'user-dev',
				full_name: 'Maya Dev',
				avatar_url: 'https://lh3.googleusercontent.com/a/maya',
				last_read_message_id: m3.id,
				last_read_at: '2026-12-22T08:02:10Z'
			},
			{
				project_id: 'proj-1',
				user_id: 'user-me',
				full_name: 'Alex Client',
				avatar_url: 'https://lh3.googleusercontent.com/a/alex',
				last_read_message_id: m4.id,
				last_read_at: '2026-12-22T08:03:00Z'
			}
		];

		globalThis.fetch = vi.fn(async () => {
			return new Response(
				JSON.stringify({
					messages: [m1, m2, m3, m4],
					read_receipts: receipts,
					has_more: false,
					next_cursor: null,
					server_time: '2026-12-22T08:04:00Z'
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			);
		}) as unknown as typeof fetch;

		const { container } = render(ProjectChatPanel, { props: { project: makeProject() } });

		await waitFor(() => {
			expect(screen.getByText('First update from Maya')).toBeTruthy();
		});

		// Maya's two messages within 5 minutes share one sender name header and stack tightly (first -> last).
		expect(screen.getAllByText('Maya Dev')).toHaveLength(1);
		expect(container.querySelector(`[data-message-id="${m1.id}"]`)?.getAttribute('data-group-position')).toBe('first');
		expect(container.querySelector(`[data-message-id="${m2.id}"]`)?.getAttribute('data-group-position')).toBe('last');
		expect(screen.getByText('(edited)')).toBeTruthy();
		expect(screen.getByText('This message was deleted')).toBeTruthy();

		// Messenger-style seen avatar appears for Maya (excluding current viewer Alex).
		const seenCluster = screen.getByRole('group', { name: 'Seen by Maya Dev' });
		expect(seenCluster).toBeTruthy();
		expect(seenCluster.querySelector('img[alt="Maya Dev"]')).toBeTruthy();

		// Author edit & delete controls exist only for Alex's active message (m3).
		expect(screen.getAllByRole('button', { name: 'Edit message' })).toHaveLength(1);
		expect(screen.getAllByRole('button', { name: 'Delete message' })).toHaveLength(1);

		// Hard v1 anti-patterns: zero file upload inputs and zero priority inputs.
		expect(container.querySelector('input[type="file"]')).toBeNull();
		expect(screen.queryByText(/urgent|priority/i)).toBeNull();
	});

	it('displays ephemeral typing indicator and supports inline author editing', async () => {
		const ownMsg = makeMessage({
			id: '01960000-0000-7000-8000-000000000010',
			sender_id: 'user-me',
			sender_name: 'Alex Client',
			sender_role: 'client',
			body: 'Original message',
			can_edit: true,
			can_delete: true
		});

		globalThis.fetch = vi.fn(async (_url, init) => {
			if (init?.method === 'PATCH') {
				return new Response(
					JSON.stringify({
						message: {
							...ownMsg,
							body: 'Edited message text',
							edited_at: '2026-12-22T08:05:00Z'
						}
					}),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			}
			return new Response(
				JSON.stringify({
					messages: [ownMsg],
					read_receipts: [],
					has_more: false,
					next_cursor: null,
					server_time: '2026-12-22T08:04:00Z'
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			);
		}) as unknown as typeof fetch;

		render(ProjectChatPanel, { props: { project: makeProject() } });

		await waitFor(() => {
			expect(screen.getByText('Original message')).toBeTruthy();
		});

		// Ephemeral typing indicator renders in aria-live region.
		chatStore.applyRealtimeTyping('proj-1', {
			user_id: 'user-dev',
			user_name: 'Maya Dev',
			avatar_url: '',
			is_typing: true
		});
		await waitFor(() => {
			expect(screen.getByText('Maya Dev is typing…')).toBeTruthy();
		});

		// Inline author edit flow.
		await fireEvent.click(screen.getByRole('button', { name: 'Edit message' }));
		const editBox = screen.getByLabelText('Edit message text') as HTMLTextAreaElement;
		await fireEvent.input(editBox, { target: { value: 'Edited message text' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));

		await waitFor(() => {
			expect(screen.getByText('Edited message text')).toBeTruthy();
		});
	});

	it('disables composer and hides author mutation controls on archived projects', async () => {
		const ownMsg = makeMessage({
			sender_id: 'user-me',
			sender_name: 'Alex Client',
			sender_role: 'client',
			body: 'Historical message',
			can_edit: false,
			can_delete: false
		});

		globalThis.fetch = vi.fn(async () => {
			return new Response(
				JSON.stringify({
					messages: [ownMsg],
					read_receipts: [],
					has_more: false,
					next_cursor: null,
					server_time: '2026-12-22T08:04:00Z'
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			);
		}) as unknown as typeof fetch;

		render(ProjectChatPanel, {
			props: { project: makeProject({ archived_at: '2026-12-22T07:00:00Z' }) }
		});

		await waitFor(() => {
			expect(screen.getByText('Historical message')).toBeTruthy();
		});

		expect(
			screen.getByText('This project is archived and read-only. New messages are disabled.')
		).toBeTruthy();
		expect(screen.queryByLabelText('Write a project chat message')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Edit message' })).toBeNull();
		expect(screen.queryByRole('button', { name: 'Delete message' })).toBeNull();
	});
});
