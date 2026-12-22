import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { chatStore, MAX_WINDOW_MESSAGES } from '$lib/stores/chat.svelte';
import type { ChatMessage, WSClientMessage } from '$lib/types/domain';

function makeMessage(index: number, overrides: Partial<ChatMessage> = {}): ChatMessage {
	const id = `01960000-0000-7000-8000-${String(index).padStart(12, '0')}`;
	return {
		id,
		project_id: 'proj-1',
		sender_id: 'user-dev',
		sender_name: 'Maya Dev',
		sender_avatar_url: 'https://lh3.googleusercontent.com/a/maya',
		sender_role: 'developer',
		body: `Message #${index}`,
		is_deleted: false,
		edited_at: null,
		deleted_at: null,
		can_edit: false,
		can_delete: false,
		created_at: new Date(Date.UTC(2026, 11, 22, 8, 0, index)).toISOString(),
		...overrides
	};
}

function jsonResponse(payload: unknown, status = 200): Response {
	return new Response(JSON.stringify(payload), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('chatStore (P4-S2)', () => {
	beforeEach(() => {
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
		chatStore.resetForTests();
		authStore.user = {
			id: 'user-me',
			email: 'me@example.com',
			full_name: 'Alex Client',
			avatar_url: 'https://lh3.googleusercontent.com/a/alex',
			global_role: 'client',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
		authStore.csrfToken = 'csrf-test';
	});

	afterEach(() => {
		chatStore.resetForTests();
		authStore.user = null;
		vi.useRealTimers();
	});

	it('loads the most recent messages first and enforces the 200-message sliding window on upward scroll', async () => {
		const initialPage = Array.from({ length: 180 }, (_, i) => makeMessage(101 + i));
		const olderPage = Array.from({ length: 50 }, (_, i) => makeMessage(51 + i));

		const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
			const url = String(input);
			if (url.includes('before=')) {
				return jsonResponse({
					messages: olderPage,
					read_receipts: [],
					has_more: true,
					next_cursor: olderPage[0].id,
					server_time: '2026-12-22T08:05:00Z'
				});
			}
			return jsonResponse({
				messages: initialPage,
				read_receipts: [],
				has_more: true,
				next_cursor: initialPage[0].id,
				server_time: '2026-12-22T08:05:00Z'
			});
		});

		chatStore.bindProject('proj-1', false);
		await chatStore.loadLatest('proj-1', { fetchImpl: fetchMock as unknown as typeof fetch });

		expect(chatStore.messages).toHaveLength(180);
		expect(chatStore.hasOlder).toBe(true);
		expect(chatStore.hasNewer).toBe(false);
		expect(chatStore.freshAnimatedIds.size).toBe(0);

		const added = await chatStore.loadOlder({ fetchImpl: fetchMock as unknown as typeof fetch });
		expect(added).toBe(50);
		// Strictly capped at MAX_WINDOW_MESSAGES (200) -> 30 tail items pruned into detached history mode.
		expect(chatStore.messages).toHaveLength(MAX_WINDOW_MESSAGES);
		expect(chatStore.messages[0].id).toBe(olderPage[0].id);
		expect(chatStore.hasNewer).toBe(true);
	});

	it('prunes oldest head messages when live-tail arrivals exceed 200 and animates only live arrivals', async () => {
		const initialPage = Array.from({ length: MAX_WINDOW_MESSAGES }, (_, i) => makeMessage(1 + i));
		const fetchMock = vi.fn(async () =>
			jsonResponse({
				messages: initialPage,
				read_receipts: [],
				has_more: false,
				next_cursor: null,
				server_time: '2026-12-22T08:05:00Z'
			})
		);

		chatStore.bindProject('proj-1', false);
		chatStore.setChatTabActive(true);
		await chatStore.loadLatest('proj-1', { fetchImpl: fetchMock as unknown as typeof fetch });

		const liveMsg = makeMessage(201);
		chatStore.applyRealtimeMessageCreated(liveMsg);

		expect(chatStore.messages).toHaveLength(MAX_WINDOW_MESSAGES);
		expect(chatStore.messages[chatStore.messages.length - 1].id).toBe(liveMsg.id);
		expect(chatStore.hasOlder).toBe(true);
		expect(chatStore.freshAnimatedIds.has(liveMsg.id)).toBe(true);

		vi.advanceTimersByTime(400);
		expect(chatStore.freshAnimatedIds.has(liveMsg.id)).toBe(false);
	});

	it('marks unread tab dot when a remote message arrives on another tab and clears when opening Chat', () => {
		chatStore.bindProject('proj-1', false);
		chatStore.setChatTabActive(false);

		const remote = makeMessage(10, { sender_id: 'user-dev' });
		chatStore.applyRealtimeMessageCreated(remote);
		expect(chatStore.hasUnread).toBe(true);

		chatStore.setChatTabActive(true);
		expect(chatStore.hasUnread).toBe(false);
	});

	it('throttles outbound typing frames, ignores self typing, and auto-expires remote typers', () => {
		const sent: WSClientMessage[] = [];
		chatStore.setRealtimeSender((msg) => {
			sent.push(msg);
			return true;
		});
		chatStore.bindProject('proj-1', false);

		chatStore.notifyTyping(true);
		chatStore.notifyTyping(true); // throttled within 2000ms
		expect(sent).toHaveLength(1);
		expect(sent[0]).toEqual({
			type: 'chat.typing',
			project_id: 'proj-1',
			payload: { is_typing: true }
		});

		// Idle auto-stop emits is_typing: false after 3000ms.
		vi.advanceTimersByTime(3000);
		expect(sent).toHaveLength(2);
		expect(sent[1].payload).toEqual({ is_typing: false });

		// Self typing event is ignored; remote typer auto-expires after 4500ms.
		chatStore.applyRealtimeTyping('proj-1', {
			user_id: 'user-me',
			user_name: 'Alex Client',
			avatar_url: '',
			is_typing: true
		});
		expect(chatStore.typingUsers).toHaveLength(0);

		chatStore.applyRealtimeTyping('proj-1', {
			user_id: 'user-dev',
			user_name: 'Maya Dev',
			avatar_url: '',
			is_typing: true
		});
		expect(chatStore.typingUsers).toHaveLength(1);

		vi.advanceTimersByTime(4500);
		expect(chatStore.typingUsers).toHaveLength(0);
	});

	it('applies soft-delete body masking and clears retained memory on project switch', async () => {
		const m1 = makeMessage(1, { sender_id: 'user-me', can_edit: true, can_delete: true });
		const fetchMock = vi.fn(async () =>
			jsonResponse({
				messages: [m1],
				read_receipts: [],
				has_more: false,
				next_cursor: null,
				server_time: '2026-12-22T08:05:00Z'
			})
		);

		chatStore.bindProject('proj-1', false);
		await chatStore.loadLatest('proj-1', { fetchImpl: fetchMock as unknown as typeof fetch });

		chatStore.applyRealtimeMessageDeleted({
			...m1,
			body: 'should be masked',
			is_deleted: true,
			deleted_at: '2026-12-22T08:06:00Z'
		});
		expect(chatStore.messages[0].is_deleted).toBe(true);
		expect(chatStore.messages[0].body).toBe('');
		expect(chatStore.messages[0].can_edit).toBe(false);

		// Switching projects immediately releases the previous project's messages.
		chatStore.bindProject('proj-2', false);
		expect(chatStore.activeProjectId).toBe('proj-2');
		expect(chatStore.messages).toHaveLength(0);
	});
});
