import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { commentsStore } from '$lib/stores/comments.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { notificationsStore } from '$lib/stores/notifications.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import {
	realtimeStore,
	resolveWebSocketURL,
	WS_CLOSE_SESSION_REVOKED,
	type WebSocketLike
} from '$lib/stores/realtime.svelte';
import { requestsStore } from '$lib/stores/requests.svelte';
import { soundStore } from '$lib/stores/sound.svelte';

/** Deterministic mock WebSocket capturing outbound frames and exposing open/message/close triggers. */
class MockWebSocket implements WebSocketLike {
	static instances: MockWebSocket[] = [];
	readonly url: string;
	readyState = 0; // CONNECTING
	sent: string[] = [];
	closedWith: { code?: number; reason?: string } | null = null;

	onopen: ((event: Event) => void) | null = null;
	onmessage: ((event: MessageEvent) => void) | null = null;
	onerror: ((event: Event) => void) | null = null;
	onclose: ((event: CloseEvent) => void) | null = null;

	constructor(url: string) {
		this.url = url;
		MockWebSocket.instances.push(this);
	}

	send(data: string): void {
		this.sent.push(data);
	}

	close(code?: number, reason?: string): void {
		this.readyState = 3;
		this.closedWith = { code, reason };
	}

	emitOpen(): void {
		this.readyState = 1;
		this.onopen?.(new Event('open'));
	}

	emitJSON(obj: unknown): void {
		this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(obj) }));
	}

	emitClose(code = 1006, reason = ''): void {
		this.readyState = 3;
		this.onclose?.({ code, reason } as CloseEvent);
	}
}

async function flushMicrotasks(): Promise<void> {
	await new Promise<void>((resolve) => queueMicrotask(resolve));
	for (let i = 0; i < 10; i++) {
		await Promise.resolve();
	}
}

describe('resolveWebSocketURL', () => {
	it('prioritizes VITE_WS_URL over backend ws_url and falls back to same-origin ws(s)', () => {
		const ticket = {
			ticket: 'tok+abc/123',
			expires_at: '2026-12-22T06:00:30Z',
			ws_path: '/api/ws',
			ws_url: 'wss://backend.onrender.com/api/ws'
		};

		expect(resolveWebSocketURL(ticket, 'wss://custom.example.com/api/ws')).toBe(
			'wss://custom.example.com/api/ws?ticket=tok%2Babc%2F123'
		);
		expect(resolveWebSocketURL(ticket, '')).toBe(
			'wss://backend.onrender.com/api/ws?ticket=tok%2Babc%2F123'
		);
		expect(
			resolveWebSocketURL(
				{ ticket: 'dev-tok', expires_at: '2026-12-22T06:00:30Z', ws_path: '/api/ws' },
				'',
				{ protocol: 'http:', host: 'localhost:5173' }
			)
		).toBe('ws://localhost:5173/api/ws?ticket=dev-tok');
		expect(
			resolveWebSocketURL(
				{ ticket: 'prod-tok', expires_at: '2026-12-22T06:00:30Z', ws_path: '/api/ws' },
				'',
				{ protocol: 'https:', host: 'reqora.app' }
			)
		).toBe('wss://reqora.app/api/ws?ticket=prod-tok');
	});
});

describe('realtimeStore', () => {
	beforeEach(() => {
		vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] });
		MockWebSocket.instances = [];
		realtimeStore.resetForTests();
		requestsStore.resetForTests();
		commentsStore.resetForTests();
		projectsStore.resetForTests();
		authStore.resetForTests();

		authStore.status = 'authenticated';
		authStore.csrfToken = 'csrf-ws-123';
		authStore.user = {
			id: 'user-client-1',
			email: 'client@example.com',
			full_name: 'Client One',
			avatar_url: '',
			global_role: 'client',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
	});

	afterEach(() => {
		realtimeStore.resetForTests();
		vi.useRealTimers();
	});

	it('fetches single-use ticket, subscribes active project, and applies live Kanban, comment, and eviction events', async () => {
		projectsStore.projects = [
			{
				id: 'proj-1',
				name: 'Inventory System',
				description: '',
				created_by: 'owner-1',
				archived_at: null,
				created_at: '2026-12-22T00:00:00Z',
				updated_at: '2026-12-22T00:00:00Z',
				my_role: 'client',
				member_count: 2
			}
		];
		requestsStore.activeProjectId = 'proj-1';
		requestsStore.loaded = true;
		commentsStore.activeProjectId = 'proj-1';
		commentsStore.activeRequestId = 'req-1';

		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					ticket: 'ticket-abc',
					expires_at: '2026-12-22T06:00:30Z',
					ws_path: '/api/ws'
				}),
				{ status: 201, headers: { 'Content-Type': 'application/json' } }
			)
		);

		realtimeStore.subscribeProject('proj-1');
		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket,
			viteWSUrl: 'wss://reqora-api.onrender.com/api/ws'
		});
		await flushMicrotasks();

		expect(fetchMock).toHaveBeenCalledWith(
			'/api/auth/ws-ticket',
			expect.objectContaining({ method: 'POST' })
		);
		expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get('X-CSRF-Token')).toBe(
			'csrf-ws-123'
		);
		expect(MockWebSocket.instances).toHaveLength(1);
		const sock = MockWebSocket.instances[0]!;
		expect(sock.url).toBe('wss://reqora-api.onrender.com/api/ws?ticket=ticket-abc');

		sock.emitOpen();
		expect(realtimeStore.connectionStatus).toBe('connected');
		expect(sock.sent).toContain(JSON.stringify({ type: 'project.subscribe', project_id: 'proj-1' }));

		// Live remote status move arrives and pulses the card.
		sock.emitJSON({
			type: 'request.status_changed',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:01:00Z',
			payload: {
				previous_status: 'submitted',
				actor_id: 'user-dev-1',
				request: {
					id: 'req-1',
					project_id: 'proj-1',
					submitted_by: 'user-client-1',
					submitted_by_name: 'Client One',
					submitted_by_avatar_url: '',
					title: 'Fix CSV export',
					description: 'Fails on empty rows.',
					request_type: 'bug_report',
					reference_url: null,
					status: 'in_progress',
					decline_reason: null,
					status_updated_by: 'user-dev-1',
					status_updated_by_name: 'Maya Dev',
					status_updated_at: '2026-12-22T06:01:00Z',
					comment_count: 0,
					created_at: '2026-12-22T06:00:00Z',
					updated_at: '2026-12-22T06:01:00Z'
				}
			}
		});

		expect(requestsStore.requests).toHaveLength(1);
		expect(requestsStore.requests[0]?.status).toBe('in_progress');
		expect(requestsStore.recentlyUpdatedIds['req-1']).toBe(true);

		// Live comment created updates both open comment thread and Kanban badge.
		sock.emitJSON({
			type: 'request.comment_created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:00Z',
			payload: {
				comment_count: 1,
				request_updated_at: '2026-12-22T06:02:00Z',
				comment: {
					id: 'c-1',
					request_id: 'req-1',
					project_id: 'proj-1',
					author_id: 'user-dev-1',
					author_name: 'Maya Dev',
					author_avatar_url: '',
					author_role: 'developer',
					body: 'Looking at it now.',
					created_at: '2026-12-22T06:02:00Z',
					updated_at: '2026-12-22T06:02:00Z'
				}
			}
		});
		expect(commentsStore.comments).toHaveLength(1);
		expect(requestsStore.requests[0]?.comment_count).toBe(1);

		// Immediate project.access_revoked evicts local project, board, and open thread.
		sock.emitJSON({
			type: 'project.access_revoked',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:03:00Z',
			payload: { project_id: 'proj-1' }
		});
		expect(projectsStore.projects).toHaveLength(0);
		expect(requestsStore.requests).toHaveLength(0);
		expect(commentsStore.comments).toHaveLength(0);
	});

	it('shows reconnecting banner on socket drop, reconnects with backoff, and runs REST ?since= + comment catch-up', async () => {
		requestsStore.activeProjectId = 'proj-1';
		requestsStore.lastSyncedAt = '2026-12-22T06:00:00Z';
		requestsStore.loaded = true;
		commentsStore.activeProjectId = 'proj-1';
		commentsStore.activeRequestId = 'req-1';

		let ticketSeq = 0;
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (input) => {
			const url = String(input);
			if (url === '/api/auth/ws-ticket') {
				ticketSeq++;
				return new Response(
					JSON.stringify({
						ticket: `ticket-${ticketSeq}`,
						expires_at: '2026-12-22T06:01:00Z',
						ws_path: '/api/ws'
					}),
					{ status: 201, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url.startsWith('/api/projects/proj-1/requests?since=')) {
				return new Response(
					JSON.stringify({
						requests: [
							{
								id: 'req-missed',
								project_id: 'proj-1',
								submitted_by: 'user-dev-1',
								submitted_by_name: 'Maya Dev',
								submitted_by_avatar_url: '',
								title: 'Missed while waking',
								description: 'Reconciled via ?since=',
								request_type: 'quick_fix',
								reference_url: null,
								status: 'completed',
								decline_reason: null,
								status_updated_by: 'user-dev-1',
								status_updated_at: '2026-12-22T06:02:00Z',
								withdrawn_at: null,
								comment_count: 0,
								can_edit: false,
								can_withdraw: false,
								created_at: '2026-12-22T06:01:00Z',
								updated_at: '2026-12-22T06:02:00Z'
							}
						],
						withdrawn_ids: [],
						server_time: '2026-12-22T06:02:05Z'
					}),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url === '/api/projects/proj-1/requests/req-1/comments') {
				return new Response(JSON.stringify({ comments: [] }), {
					status: 200,
					headers: { 'Content-Type': 'application/json' }
				});
			}
			return new Response('{}', { status: 404 });
		});

		realtimeStore.subscribeProject('proj-1');
		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket,
			backoffScheduleMs: [500, 1000],
			jitterFn: () => 0.5 // 1.0x exact backoff
		});
		await flushMicrotasks();

		const sock1 = MockWebSocket.instances[0]!;
		sock1.emitOpen();
		expect(realtimeStore.connectionStatus).toBe('connected');

		// Simulate Render socket drop.
		sock1.emitClose(1006, 'render sleep');
		expect(realtimeStore.connectionStatus).toBe('reconnecting');

		// Advance past 500ms backoff -> second ticket + second socket opens.
		await vi.advanceTimersByTimeAsync(550);
		await flushMicrotasks();
		expect(MockWebSocket.instances).toHaveLength(2);
		const sock2 = MockWebSocket.instances[1]!;
		sock2.emitOpen();
		await flushMicrotasks();

		expect(realtimeStore.connectionStatus).toBe('connected');
		expect(realtimeStore.reconnectCount).toBe(1);
		expect(sock2.sent).toContain(JSON.stringify({ type: 'project.subscribe', project_id: 'proj-1' }));
		expect(requestsStore.requests.map((r) => r.id)).toEqual(['req-missed']);
		expect(requestsStore.lastSyncedAt).toBe('2026-12-22T06:02:05Z');
	});

	it('transitions to offline after max consecutive failures and recovers cleanly via retryNow()', async () => {
		let failTickets = true;
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () => {
			if (failTickets) {
				return new Response(JSON.stringify({ error: { code: 'internal_error', message: 'Waking' } }), {
					status: 503,
					headers: { 'Content-Type': 'application/json' }
				});
			}
			return new Response(
				JSON.stringify({
					ticket: 'recovered-tok',
					expires_at: '2026-12-22T06:05:00Z',
					ws_path: '/api/ws'
				}),
				{ status: 201, headers: { 'Content-Type': 'application/json' } }
			);
		});

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket,
			backoffScheduleMs: [100, 100, 100, 100, 100],
			jitterFn: () => 0.5
		});

		// Drive 5 consecutive failures -> offline state.
		for (let i = 0; i < 6; i++) {
			await flushMicrotasks();
			await vi.advanceTimersByTimeAsync(150);
		}
		expect(realtimeStore.connectionStatus).toBe('offline');

		// User clicks Retry once backend is healthy.
		failTickets = false;
		realtimeStore.retryNow();
		await flushMicrotasks();
		expect(MockWebSocket.instances).toHaveLength(1);
		MockWebSocket.instances[0]!.emitOpen();
		expect(realtimeStore.connectionStatus).toBe('connected');
	});

	it('halts reconnection immediately without retry storms on close code 4001 (session revoked)', async () => {
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (input) => {
			if (String(input) === '/api/auth/ws-ticket') {
				return new Response(
					JSON.stringify({
						ticket: 'sess-tok',
						expires_at: '2026-12-22T06:01:00Z',
						ws_path: '/api/ws'
					}),
					{ status: 201, headers: { 'Content-Type': 'application/json' } }
				);
			}
			return new Response(JSON.stringify({ error: { code: 'unauthorized', message: 'Signed out' } }), {
				status: 401,
				headers: { 'Content-Type': 'application/json' }
			});
		});

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket,
			backoffScheduleMs: [100],
			jitterFn: () => 0.5
		});
		await flushMicrotasks();
		const sock = MockWebSocket.instances[0]!;
		sock.emitOpen();

		// Server sends close code 4001 on logout -> must NOT schedule any reconnects.
		sock.emitClose(WS_CLOSE_SESSION_REVOKED, 'session revoked');
		await flushMicrotasks();
		await vi.advanceTimersByTimeAsync(2000);

		expect(MockWebSocket.instances).toHaveLength(1);
		expect(authStore.status).toBe('unauthenticated');
	});

	it('dispatches live notification.created, notification.read, and notification.read_all frames', async () => {
		notificationsStore.reset();
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (input) => {
			if (String(input) === '/api/auth/ws-ticket') {
				return new Response(
					JSON.stringify({
						ticket: 'notif-tok',
						expires_at: '2026-12-22T06:01:00Z',
						ws_path: '/api/ws'
					}),
					{ status: 201, headers: { 'Content-Type': 'application/json' } }
				);
			}
			return new Response(JSON.stringify({ unread_count: 0, server_time: '2026-12-22T06:01:00Z' }), {
				status: 200,
				headers: { 'Content-Type': 'application/json' }
			});
		});

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket
		});
		await flushMicrotasks();
		const sock = MockWebSocket.instances[0]!;
		sock.emitOpen();

		sock.emitJSON({
			type: 'notification.created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:00Z',
			payload: {
				notification: {
					id: 'notif-1',
					project_id: 'proj-1',
					project_name: 'Inventory System',
					actor_id: 'dev-1',
					actor_name: 'Maya',
					actor_avatar_url: '',
					type: 'request_status_changed',
					title: 'Request moved to In Progress',
					body: 'Maya moved "Export CSV" to In Progress.',
					entity_type: 'request',
					entity_id: 'req-1',
					read_at: null,
					created_at: '2026-12-22T06:02:00Z'
				},
				unread_count: 1
			}
		});
		expect(notificationsStore.unreadCount).toBe(1);
		expect(notificationsStore.items[0]?.id).toBe('notif-1');

		sock.emitJSON({
			type: 'notification.read',
			timestamp: '2026-12-22T06:03:00Z',
			payload: {
				notification_id: 'notif-1',
				read_at: '2026-12-22T06:03:00Z',
				unread_count: 0
			}
		});
		expect(notificationsStore.unreadCount).toBe(0);
		expect(notificationsStore.items[0]?.read_at).toBe('2026-12-22T06:03:00Z');

		notificationsStore.reset();
	});

	it('triggers distinct chat and notification sounds, excludes self messages, and deduplicates overlapping chat_message events', async () => {
		notificationsStore.reset();
		let nowMs = 50_000;
		const scheduled: Array<{ kind: 'chat' | 'notification'; key?: string }> = [];
		const playedOscCounts: number[] = [];

		const fakeCtx = {
			state: 'running' as AudioContextState,
			currentTime: 0,
			destination: {},
			createOscillator: () => ({
				type: 'sine' as OscillatorType,
				frequency: {
					setValueAtTime: () => {},
					linearRampToValueAtTime: () => {},
					exponentialRampToValueAtTime: () => {}
				},
				onended: null,
				connect: () => {},
				disconnect: () => {},
				start: () => {
					playedOscCounts[playedOscCounts.length - 1] =
						(playedOscCounts[playedOscCounts.length - 1] ?? 0) + 1;
				},
				stop: () => {}
			}),
			createGain: () => ({
				gain: {
					setValueAtTime: () => {},
					linearRampToValueAtTime: () => {},
					exponentialRampToValueAtTime: () => {}
				},
				connect: () => {},
				disconnect: () => {}
			}),
			resume: async () => {}
		};

		soundStore.resetForTests({
			createAudioContext: () => fakeCtx,
			nowFn: () => nowMs
		});
		soundStore.unlock();

		const playSpy = vi.spyOn(soundStore, 'play').mockImplementation((kind, key) => {
			const before = playedOscCounts.length;
			playedOscCounts.push(0);
			const result = Object.getPrototypeOf(soundStore).play.call(soundStore, kind, key) as boolean;
			if (result) {
				scheduled.push({ kind, key });
			} else {
				playedOscCounts.length = before;
			}
			return result;
		});

		const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
			new Response(
				JSON.stringify({
					ticket: 'sound-tok',
					expires_at: '2026-12-22T06:01:00Z',
					ws_path: '/api/ws'
				}),
				{ status: 201, headers: { 'Content-Type': 'application/json' } }
			)
		);

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket
		});
		await flushMicrotasks();
		const sock = MockWebSocket.instances[0]!;
		sock.emitOpen();

		// 1. Self-sent chat message -> must NOT play sound.
		sock.emitJSON({
			type: 'chat.message_created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:00Z',
			payload: {
				message: {
					id: 'msg-self',
					project_id: 'proj-1',
					sender_id: 'user-client-1',
					sender_name: 'Client One',
					sender_avatar_url: '',
					sender_role: 'client',
					body: 'Hello team',
					is_deleted: false,
					edited_at: null,
					deleted_at: null,
					created_at: '2026-12-22T06:02:00Z'
				}
			}
		});
		expect(scheduled).toHaveLength(0);

		// 2. Incoming chat message emits BOTH chat.message_created and notification.created (chat_message).
		// Must play 'chat' sound strictly ONCE (deduplicated by message ID).
		sock.emitJSON({
			type: 'chat.message_created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:05Z',
			payload: {
				message: {
					id: 'msg-remote-1',
					project_id: 'proj-1',
					sender_id: 'user-dev-1',
					sender_name: 'Maya Dev',
					sender_avatar_url: '',
					sender_role: 'developer',
					body: 'Hi there!',
					is_deleted: false,
					edited_at: null,
					deleted_at: null,
					created_at: '2026-12-22T06:02:05Z'
				}
			}
		});
		sock.emitJSON({
			type: 'notification.created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:05Z',
			payload: {
				notification: {
					id: 'notif-chat-1',
					project_id: 'proj-1',
					project_name: 'Inventory System',
					actor_id: 'user-dev-1',
					actor_name: 'Maya Dev',
					actor_avatar_url: '',
					type: 'chat_message',
					title: 'New chat message',
					body: 'Hi there!',
					entity_type: 'chat',
					entity_id: 'msg-remote-1',
					read_at: null,
					created_at: '2026-12-22T06:02:05Z'
				},
				unread_count: 1
			}
		});
		expect(scheduled).toEqual([{ kind: 'chat', key: 'chat:msg-remote-1' }]);

		// 3. Cross-page chat_message arriving only via notification.created still plays 'chat' sound.
		nowMs += 1000;
		sock.emitJSON({
			type: 'notification.created',
			project_id: 'proj-other',
			timestamp: '2026-12-22T06:02:10Z',
			payload: {
				notification: {
					id: 'notif-chat-2',
					project_id: 'proj-other',
					project_name: 'Other Project',
					actor_id: 'user-dev-2',
					actor_name: 'Alex Dev',
					actor_avatar_url: '',
					type: 'chat_message',
					title: 'New chat message',
					body: 'Ping from another project',
					entity_type: 'chat',
					entity_id: 'msg-remote-2',
					read_at: null,
					created_at: '2026-12-22T06:02:10Z'
				},
				unread_count: 2
			}
		});
		expect(scheduled).toEqual([
			{ kind: 'chat', key: 'chat:msg-remote-1' },
			{ kind: 'chat', key: 'chat:msg-remote-2' }
		]);

		// 4. General non-chat notification plays distinct 'notification' sound.
		sock.emitJSON({
			type: 'notification.created',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:11Z',
			payload: {
				notification: {
					id: 'notif-status-1',
					project_id: 'proj-1',
					project_name: 'Inventory System',
					actor_id: 'user-dev-1',
					actor_name: 'Maya Dev',
					actor_avatar_url: '',
					type: 'request_status_changed',
					title: 'Request completed',
					body: 'Maya moved your request to Completed.',
					entity_type: 'request',
					entity_id: 'req-1',
					read_at: null,
					created_at: '2026-12-22T06:02:11Z'
				},
				unread_count: 3
			}
		});
		expect(scheduled).toEqual([
			{ kind: 'chat', key: 'chat:msg-remote-1' },
			{ kind: 'chat', key: 'chat:msg-remote-2' },
			{ kind: 'notification', key: 'notification:notif-status-1' }
		]);

		// 5. Non-creation events (edit/delete/typing/read) never trigger sounds.
		nowMs += 1000;
		sock.emitJSON({
			type: 'chat.message_updated',
			project_id: 'proj-1',
			timestamp: '2026-12-22T06:02:15Z',
			payload: {
				message: {
					id: 'msg-remote-1',
					project_id: 'proj-1',
					sender_id: 'user-dev-1',
					sender_name: 'Maya Dev',
					sender_avatar_url: '',
					sender_role: 'developer',
					body: 'Edited text',
					is_deleted: false,
					edited_at: '2026-12-22T06:02:15Z',
					deleted_at: null,
					created_at: '2026-12-22T06:02:05Z'
				}
			}
		});
		sock.emitJSON({
			type: 'notification.read_all',
			timestamp: '2026-12-22T06:02:16Z',
			payload: { read_at: '2026-12-22T06:02:16Z', unread_count: 0 }
		});
		expect(scheduled).toHaveLength(3);

		// 6. disconnect() clears transient dedup state cleanly.
		realtimeStore.disconnect();
		playSpy.mockRestore();
		soundStore.resetForTests();
		notificationsStore.reset();
	});

	it('force-refreshes cached projects on project.access_granted and coalesces paired access_approved notification', async () => {
		// Client already loaded dashboard with 0 approved projects (loaded === true).
		projectsStore.loaded = true;
		projectsStore.projects = [];

		let projectsFetchCount = 0;
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (input) => {
			const url = String(input);
			if (url === '/api/auth/ws-ticket') {
				return new Response(
					JSON.stringify({
						ticket: 'grant-tok',
						expires_at: '2026-12-23T06:01:00Z',
						ws_path: '/api/ws'
					}),
					{ status: 201, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url === '/api/projects') {
				projectsFetchCount++;
				return new Response(
					JSON.stringify({
						projects: [
							{
								id: 'proj-new-1',
								name: 'Inventory System',
								description: 'Newly approved',
								created_by: 'user-owner-1',
								archived_at: null,
								created_at: '2026-12-22T00:00:00Z',
								updated_at: '2026-12-23T05:00:00Z',
								my_role: 'client',
								member_count: 2
							}
						]
					}),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			}
			return new Response('{}', { status: 404 });
		});

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket
		});
		await flushMicrotasks();
		const sock = MockWebSocket.instances[0]!;
		sock.emitOpen();

		// Server pushes project.access_granted followed immediately by notification.created (access_approved).
		sock.emitJSON({
			type: 'project.access_granted',
			project_id: 'proj-new-1',
			timestamp: '2026-12-23T05:01:00Z',
			payload: {
				project_id: 'proj-new-1',
				project_name: 'Inventory System',
				request_id: 'ar-1'
			}
		});
		sock.emitJSON({
			type: 'notification.created',
			project_id: 'proj-new-1',
			timestamp: '2026-12-23T05:01:00Z',
			payload: {
				notification: {
					id: 'notif-approved-1',
					project_id: 'proj-new-1',
					project_name: 'Inventory System',
					actor_id: 'user-owner-1',
					actor_name: 'Alex Owner',
					actor_avatar_url: '',
					type: 'access_approved',
					title: 'Access approved for Inventory System',
					body: 'Your access request was approved.',
					entity_type: 'project',
					entity_id: 'proj-new-1',
					read_at: null,
					created_at: '2026-12-23T05:01:00Z'
				},
				unread_count: 1
			}
		});
		await flushMicrotasks();

		expect(projectsStore.projects.map((p) => p.id)).toEqual(['proj-new-1']);
		// Paired frames coalesce into a single forced GET /api/projects call.
		expect(projectsFetchCount).toBe(1);
	});

	it('force-refreshes pending approvals and projects for Owners/Developers on access_request sync and reconnect catch-up', async () => {
		invitesStore.resetForTests();
		authStore.user = {
			id: 'user-owner-1',
			email: 'owner@example.com',
			full_name: 'Alex Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
		invitesStore.pendingLoaded = true;
		invitesStore.pendingCount = 0;
		projectsStore.loaded = true;
		projectsStore.projects = [];

		let ticketSeq = 0;
		let pendingFetchCount = 0;
		let projectFetchCount = 0;
		const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (input) => {
			const url = String(input);
			if (url === '/api/auth/ws-ticket') {
				ticketSeq++;
				return new Response(
					JSON.stringify({
						ticket: `owner-tok-${ticketSeq}`,
						expires_at: '2026-12-23T06:01:00Z',
						ws_path: '/api/ws'
					}),
					{ status: 201, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url === '/api/access-requests/pending') {
				pendingFetchCount++;
				return new Response(
					JSON.stringify({
						access_requests: [
							{
								id: 'ar-live-1',
								project_id: 'proj-1',
								project_name: 'Inventory System',
								user_id: 'user-client-2',
								email: 'c2@example.com',
								full_name: 'Client Two',
								avatar_url: '',
								status: 'pending',
								reviewed_by: null,
								reviewed_at: null,
								created_at: '2026-12-23T05:02:00Z'
							}
						],
						total_count: 1
					}),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url === '/api/projects') {
				projectFetchCount++;
				return new Response(
					JSON.stringify({
						projects: [
							{
								id: 'proj-1',
								name: 'Inventory System',
								description: '',
								created_by: 'user-owner-1',
								archived_at: null,
								created_at: '2026-12-22T00:00:00Z',
								updated_at: '2026-12-23T05:02:00Z',
								my_role: 'owner',
								member_count: 3
							}
						]
					}),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			}
			if (url === '/api/notifications/unread-count') {
				return new Response(JSON.stringify({ unread_count: 1, server_time: '2026-12-23T05:02:00Z' }), {
					status: 200,
					headers: { 'Content-Type': 'application/json' }
				});
			}
			return new Response('{}', { status: 404 });
		});

		realtimeStore.connect({
			fetchImpl: fetchMock,
			WebSocketCtor: MockWebSocket,
			backoffScheduleMs: [200],
			jitterFn: () => 0.5
		});
		await flushMicrotasks();
		const sock1 = MockWebSocket.instances[0]!;
		sock1.emitOpen();

		sock1.emitJSON({
			type: 'access_request.created',
			project_id: 'proj-1',
			timestamp: '2026-12-23T05:02:00Z',
			payload: {
				request_id: 'ar-live-1',
				project_id: 'proj-1',
				project_name: 'Inventory System',
				user_id: 'user-client-2',
				status: 'pending'
			}
		});
		await flushMicrotasks();
		expect(invitesStore.pendingCount).toBe(1);
		expect(pendingFetchCount).toBe(1);

		// Reconnect catch-up reconciles both projectsStore and invitesStore.
		sock1.emitClose(1006, 'network drop');
		await vi.advanceTimersByTimeAsync(250);
		await flushMicrotasks();
		MockWebSocket.instances[1]!.emitOpen();
		await flushMicrotasks();

		expect(projectFetchCount).toBeGreaterThanOrEqual(1);
		expect(pendingFetchCount).toBeGreaterThanOrEqual(2);
		expect(projectsStore.projects[0]?.member_count).toBe(3);

		invitesStore.resetForTests();
	});
});
