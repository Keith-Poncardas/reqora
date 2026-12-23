/**
 * Shared frontend domain enumerations, App Shell view models, and canonical
 * API error contracts for Reqora.
 *
 * Hard Domain Invariants (docs/context/project-context.md & design-system.md):
 * - Zero priority or urgency fields exist anywhere in these types.
 * - Users authenticate exclusively with Google OAuth (no password fields).
 * - Google avatars are read-only (no avatar upload fields).
 */

/** Persisted user theme preference stored under localStorage key "reqora-theme". */
export type ThemeMode = 'light' | 'dark' | 'system';

/** Concrete active theme applied to documentElement after resolving "system". */
export type ResolvedTheme = 'light' | 'dark';

/** Global/project RBAC roles matching PostgreSQL schema enums. */
export type UserRole = 'owner' | 'developer' | 'client';

/** Finalized 6-column Kanban workflow statuses matching backend & DB enums. */
export type RequestStatus =
	| 'submitted'
	| 'under_review'
	| 'in_progress'
	| 'ready_for_testing'
	| 'completed'
	| 'declined';

/** Supported client request categories matching backend & DB enums. */
export type RequestType =
	| 'bug_report'
	| 'feature_request'
	| 'quick_fix'
	| 'improvement'
	| 'general_concern'
	| 'other';

/** Realtime WebSocket / Render backend availability state displayed by ConnectionBanner. */
export type ConnectionStatus = 'connected' | 'waking' | 'reconnecting' | 'offline';

/** Workspace navigation tabs rendered inside AppHeader when a project is active. */
export type WorkspaceTabId = 'board' | 'chat' | 'members' | 'settings';

/** Canonical JSON error envelope emitted by the Go backend (P1-S2 security.APIError). */
export interface ApiErrorEnvelope {
	error: {
		code: string;
		message: string;
	};
}

/** Lightweight project item rendered in the AppSidebar Project Switcher. */
export interface SidebarProjectItem {
	id: string;
	name: string;
	archived: boolean;
}

/** Read-only Google user summary rendered in the AppSidebar footer. */
export interface ShellUserSummary {
	name: string;
	email: string;
	avatarUrl?: string | null;
	role: UserRole;
}

/** Authentication hydration lifecycle state for the Reqora SPA. */
export type AuthStatus = 'loading' | 'authenticated' | 'unauthenticated' | 'error';

/** Persisted client guided onboarding lifecycle status matching PostgreSQL enums. */
export type OnboardingStatus = 'not_started' | 'in_progress' | 'completed';

/** Persisted client guided onboarding state returned inside AuthenticatedUser. */
export interface UserOnboarding {
	status: OnboardingStatus;
	current_step: string | null;
	tour_version: number;
	completed_at: string | null;
}

/**
 * Sanitized authenticated user profile returned by `GET /api/auth/me`,
 * `PATCH /api/users/me/settings`, and `PATCH /api/users/me/onboarding`.
 * Intentionally omits google_sub, password fields, and custom avatar upload metadata.
 */
export interface AuthenticatedUser {
	id: string;
	email: string;
	full_name: string;
	avatar_url: string;
	global_role: UserRole;
	email_notifications_enabled: boolean;
	onboarding?: UserOnboarding;
	last_login_at?: string | null;
	created_at: string;
}

/** Payload returned by `GET /api/auth/me` for active session hydration. */
export interface AuthMeResponse {
	user: AuthenticatedUser;
	csrf_token: string;
}

/** Strict payload accepted by `PATCH /api/users/me/settings`. */
export interface UpdateUserSettingsRequest {
	email_notifications_enabled: boolean;
}

/** Payload returned by `PATCH /api/users/me/settings`. */
export interface UpdateUserSettingsResponse {
	user: AuthenticatedUser;
}

/** Strict payload accepted by `PATCH /api/users/me/onboarding`. */
export interface UpdateOnboardingRequest {
	status: 'in_progress' | 'completed';
	current_step?: string | null;
	tour_version?: number;
}

/** Payload returned by `PATCH /api/users/me/onboarding`. */
export interface UpdateOnboardingResponse {
	user: AuthenticatedUser;
}

/**
 * Isolated Reqora project workspace returned by `/api/projects` endpoints.
 * Carries the caller's effective project role and active member count.
 */
export interface Project {
	id: string;
	name: string;
	description: string;
	created_by: string;
	archived_at: string | null;
	created_at: string;
	updated_at: string;
	my_role: UserRole;
	member_count: number;
}

/** Active project member record returned by `GET /api/projects/{id}/members`. */
export interface ProjectMember {
	id: string;
	project_id: string;
	user_id: string;
	email: string;
	full_name: string;
	avatar_url: string;
	role: UserRole;
	global_role: UserRole;
	added_by?: string | null;
	joined_at: string;
}

/** Registered Google OAuth user returned to the Owner by `GET /api/admin/users`. */
export interface PlatformUser {
	id: string;
	email: string;
	full_name: string;
	avatar_url: string;
	global_role: UserRole;
	assigned_project_count: number;
	last_login_at?: string | null;
	created_at: string;
}

/** Request payload accepted by `POST /api/projects`. */
export interface CreateProjectRequest {
	name: string;
	description?: string;
}

/** Request payload accepted by `PATCH /api/projects/{projectId}`. */
export interface UpdateProjectRequest {
	name?: string;
	description?: string;
}

/** Request payload accepted by `POST /api/projects/{projectId}/delete`. */
export interface DeleteProjectRequest {
	confirm_name: string;
}

/** Request payload accepted by `POST /api/projects/{projectId}/members/developers`. */
export interface AssignDeveloperRequest {
	user_id: string;
}

/** Request payload accepted by `PATCH /api/admin/users/{userId}/role`. */
export interface UpdateUserRoleRequest {
	global_role: Extract<UserRole, 'developer' | 'client'>;
}

/** Response payload returned by `PATCH /api/admin/users/{userId}/role`. */
export interface UpdateUserRoleResponse {
	user: PlatformUser;
	revoked_project_count: number;
}

/**
 * Converts a full {@link Project} DTO into the lightweight item rendered by
 * {@link AppSidebar}.
 *
 * @param project - Domain project record.
 * @returns Sidebar switcher item.
 */
export function toSidebarProjectItem(project: Project): SidebarProjectItem {
	return {
		id: project.id,
		name: project.name,
		archived: project.archived_at !== null
	};
}

/** Active shareable invite link returned to Owners by `/api/projects/{id}/invite`. */
export interface ProjectInvite {
	id: string;
	project_id: string;
	token: string;
	created_by: string;
	created_at: string;
}

/** Visitor state resolved by `GET /api/invites/{token}`. */
export type InviteViewerState =
	| 'unauthenticated'
	| 'eligible'
	| 'pending'
	| 'declined'
	| 'member'
	| 'project_archived';

/** Minimal public/authenticated preview payload returned by `GET /api/invites/{token}`. */
export interface InvitePreview {
	project_name: string;
	project_archived: boolean;
	turnstile_site_key: string;
	viewer_state: InviteViewerState;
	project_id: string | null;
}

/** Lifecycle status of a client's project access request. */
export type AccessRequestStatus = 'pending' | 'approved' | 'declined';

/** Client access request item returned by approval queues and submission endpoints. */
export interface AccessRequest {
	id: string;
	project_id: string;
	project_name: string;
	user_id: string;
	email: string;
	full_name: string;
	avatar_url: string;
	status: AccessRequestStatus;
	reviewed_by: string | null;
	reviewed_at: string | null;
	created_at: string;
}

/** Cross-project pending access requests response powering sidebar counts and `/admin/approvals`. */
export interface PendingAccessRequestsResponse {
	access_requests: AccessRequest[];
	total_count: number;
}

/**
 * Project-scoped client request returned by `/api/projects/{projectId}/requests`
 * endpoints. Intentionally omits any priority, urgency, or severity fields.
 */
export interface ProjectRequest {
	id: string;
	project_id: string;
	submitted_by: string;
	submitted_by_name: string;
	submitted_by_avatar_url: string;
	title: string;
	description: string;
	request_type: RequestType;
	reference_url: string | null;
	status: RequestStatus;
	decline_reason: string | null;
	status_updated_by: string | null;
	status_updated_by_name?: string | null;
	status_updated_at: string | null;
	withdrawn_at: string | null;
	comment_count: number;
	can_edit: boolean;
	can_withdraw: boolean;
	created_at: string;
	updated_at: string;
}

/** Strict payload accepted by `POST /api/projects/{projectId}/requests` (zero priority fields). */
export interface CreateRequestPayload {
	title: string;
	description: string;
	request_type: RequestType;
	reference_url?: string | null;
}

/** Strict partial payload accepted by `PATCH /api/projects/{projectId}/requests/{requestId}`. */
export interface UpdateRequestPayload {
	title?: string;
	description?: string;
	request_type?: RequestType;
	reference_url?: string | null;
}

/**
 * Strict payload accepted by `PATCH /api/projects/{projectId}/requests/{requestId}/status`.
 * Requires non-empty `decline_reason` when `status === 'declined'`.
 */
export interface TransitionRequestStatusPayload {
	status: RequestStatus;
	decline_reason?: string | null;
}

/** Response envelope returned by `GET /api/projects/{projectId}/requests` (including ?since= catch-up). */
export interface RequestListResponse {
	requests: ProjectRequest[];
	withdrawn_ids?: string[];
	server_time?: string;
}

/** Optional query filters supported by `GET /api/projects/{projectId}/requests`. */
export interface RequestListFilters {
	status?: RequestStatus | '';
	type?: RequestType | '';
	since?: string;
}

/**
 * Chronological per-request clarification comment returned by
 * `/api/projects/{projectId}/requests/{requestId}/comments`.
 */
export interface RequestComment {
	id: string;
	request_id: string;
	project_id: string;
	author_id: string;
	author_name: string;
	author_avatar_url: string;
	author_role: UserRole;
	body: string;
	can_delete: boolean;
	created_at: string;
	updated_at: string;
}

/** Strict payload accepted by `POST /api/projects/{projectId}/requests/{requestId}/comments`. */
export interface CreateRequestCommentPayload {
	body: string;
}

/** Response envelope returned by `GET /api/projects/{projectId}/requests/{requestId}/comments`. */
export interface RequestCommentListResponse {
	comments: RequestComment[];
}

/** Response envelope returned by `POST /api/projects/{projectId}/requests/{requestId}/comments`. */
export interface CreateRequestCommentResponse {
	comment: RequestComment;
	comment_count: number;
	request_updated_at: string;
}

/** Response envelope returned by `DELETE /api/projects/{projectId}/requests/{requestId}/comments/{commentId}`. */
export interface DeleteRequestCommentResponse {
	deleted_comment_id: string;
	comment_count: number;
	request_updated_at: string;
}

/** Workspace tab definition passed into AppHeader. */
export interface WorkspaceTab {
	id: WorkspaceTabId;
	label: string;
	href?: string;
	hasUnread?: boolean;
}

/** Ordered list of all 6 finalized Kanban workflow statuses. */
export const REQUEST_STATUSES: readonly RequestStatus[] = [
	'submitted',
	'under_review',
	'in_progress',
	'ready_for_testing',
	'completed',
	'declined'
] as const;

/** Human-readable client-friendly labels for each Kanban workflow status. */
export const REQUEST_STATUS_LABELS: Record<RequestStatus, string> = {
	submitted: 'Submitted',
	under_review: 'Under Review',
	in_progress: 'In Progress',
	ready_for_testing: 'Ready for Testing',
	completed: 'Completed',
	declined: 'Declined'
};

/** Ordered list of all 6 supported client request types. */
export const REQUEST_TYPES: readonly RequestType[] = [
	'bug_report',
	'feature_request',
	'quick_fix',
	'improvement',
	'general_concern',
	'other'
] as const;

/** Human-readable labels for each supported client request type. */
export const REQUEST_TYPE_LABELS: Record<RequestType, string> = {
	bug_report: 'Bug Report',
	feature_request: 'Feature Request',
	quick_fix: 'Quick Fix',
	improvement: 'Improvement',
	general_concern: 'General Concern',
	other: 'Other'
};

/** Human-readable labels for RBAC role badges. */
export const USER_ROLE_LABELS: Record<UserRole, string> = {
	owner: 'Owner',
	developer: 'Developer',
	client: 'Client'
};

/** Response payload returned by `POST /api/auth/ws-ticket`. */
export interface WSTicketResponse {
	ticket: string;
	expires_at: string;
	ws_path: string;
	ws_url?: string;
}

/** Outbound JSON command sent by the browser over the multiplexed WebSocket. */
export interface WSClientMessage {
	type: 'project.subscribe' | 'project.unsubscribe' | 'ping' | string;
	project_id?: string;
	payload?: unknown;
}

/** Canonical server-to-client WebSocket event envelope (P4-S1/P4-S2/P4-S3). */
export interface WSEventEnvelope<TPayload = unknown> {
	type: string;
	project_id?: string;
	timestamp: string;
	payload?: TPayload;
}

/** Viewer-neutral client request DTO broadcast over WebSocket (zero priority fields). */
export interface RequestBroadcastDTO {
	id: string;
	project_id: string;
	submitted_by: string;
	submitted_by_name: string;
	submitted_by_avatar_url: string;
	title: string;
	description: string;
	request_type: RequestType;
	reference_url: string | null;
	status: RequestStatus;
	decline_reason: string | null;
	status_updated_by: string | null;
	status_updated_by_name?: string | null;
	status_updated_at: string | null;
	comment_count: number;
	created_at: string;
	updated_at: string;
}

/** Viewer-neutral per-request comment DTO broadcast over WebSocket. */
export interface CommentBroadcastDTO {
	id: string;
	request_id: string;
	project_id: string;
	author_id: string;
	author_name: string;
	author_avatar_url: string;
	author_role: UserRole;
	body: string;
	created_at: string;
	updated_at: string;
}

/** Payload for `request.created` and `request.updated` WS events. */
export interface WSRequestEventPayload {
	request: RequestBroadcastDTO;
}

/** Payload for `request.withdrawn` WS events. */
export interface WSRequestWithdrawnPayload {
	request_id: string;
	actor_id: string;
}

/** Payload for `request.status_changed` WS events. */
export interface WSRequestStatusChangedPayload {
	request: RequestBroadcastDTO;
	previous_status: RequestStatus;
	actor_id: string;
}

/** Payload for `request.comment_created` WS events. */
export interface WSRequestCommentCreatedPayload {
	comment: CommentBroadcastDTO;
	comment_count: number;
	request_updated_at: string;
}

/** Payload for `request.comment_deleted` WS events. */
export interface WSRequestCommentDeletedPayload {
	request_id: string;
	comment_id: string;
	actor_id: string;
	comment_count: number;
	request_updated_at: string;
}

/** Payload for `project.subscribed`, `project.unsubscribed`, and `project.access_revoked`. */
export interface WSProjectRoomPayload {
	project_id: string;
}

/** Payload for server `error` WS frames. */
export interface WSErrorPayload {
	code: string;
	message: string;
}

/**
 * Project-scoped group chat message returned by REST endpoints (viewer-scoped).
 * Soft-deleted messages strictly carry `is_deleted: true` and `body: ""`.
 */
export interface ChatMessage {
	id: string;
	project_id: string;
	sender_id: string;
	sender_name: string;
	sender_avatar_url: string;
	sender_role: UserRole;
	body: string;
	is_deleted: boolean;
	edited_at: string | null;
	deleted_at: string | null;
	can_edit: boolean;
	can_delete: boolean;
	created_at: string;
}

/** Viewer-neutral group chat message DTO broadcast over WebSocket. */
export interface ChatMessageBroadcastDTO {
	id: string;
	project_id: string;
	sender_id: string;
	sender_name: string;
	sender_avatar_url: string;
	sender_role: UserRole;
	body: string;
	is_deleted: boolean;
	edited_at: string | null;
	deleted_at: string | null;
	created_at: string;
}

/** Lightweight per-user, per-project read-receipt watermark (`O(members)`). */
export interface ChatReadReceipt {
	project_id: string;
	user_id: string;
	full_name: string;
	avatar_url: string;
	last_read_message_id: string | null;
	last_read_at: string;
}

/** Response envelope returned by `GET /api/projects/{projectId}/chat/messages`. */
export interface ChatListResponse {
	messages: ChatMessage[];
	read_receipts: ChatReadReceipt[];
	has_more: boolean;
	next_cursor: string | null;
	server_time: string;
}

/** Strict payload accepted by `POST /api/projects/{projectId}/chat/messages`. */
export interface CreateChatMessagePayload {
	body: string;
}

/** Strict payload accepted by `PATCH /api/projects/{projectId}/chat/messages/{messageId}`. */
export interface UpdateChatMessagePayload {
	body: string;
}

/** Strict payload accepted by `PUT /api/projects/{projectId}/chat/read-receipt`. */
export interface UpsertChatReadReceiptPayload {
	last_read_message_id: string;
}

/** Response envelope returned by `PUT /api/projects/{projectId}/chat/read-receipt`. */
export interface UpsertChatReadReceiptResponse {
	read_receipt: ChatReadReceipt;
	advanced: boolean;
}

/** Ephemeral active typer state tracked in memory on the frontend. */
export interface TypingUser {
	user_id: string;
	user_name: string;
	avatar_url: string;
}

/** Payload for `chat.message_created`, `chat.message_updated`, and `chat.message_deleted`. */
export interface WSChatMessagePayload {
	message: ChatMessageBroadcastDTO;
}

/** Payload for `chat.read_receipt` WS events. */
export interface WSChatReadReceiptPayload {
	read_receipt: ChatReadReceipt;
}

/** Payload for ephemeral `chat.typing` WS events. */
export interface WSChatTypingPayload {
	user_id: string;
	user_name: string;
	avatar_url: string;
	is_typing: boolean;
}

/** Canonical notification types matching chk_notifications_type in PostgreSQL. */
export type NotificationType =
	| 'request_created'
	| 'request_status_changed'
	| 'request_commented'
	| 'access_requested'
	| 'access_approved'
	| 'access_declined'
	| 'chat_message'
	| 'member_removed'
	| 'security_alert';

/** Canonical deep-link entity categories matching chk_notifications_entity_type. */
export type NotificationEntityType = 'request' | 'chat' | 'access_request' | 'project';

/** Notification tray filter tabs. */
export type NotificationFilter = 'all' | 'unread';

/** Persistent in-app notification DTO returned by REST and WS `notification.created`. */
export interface NotificationItem {
	id: string;
	project_id: string | null;
	project_name: string | null;
	actor_id: string | null;
	actor_name: string | null;
	actor_avatar_url: string | null;
	type: NotificationType;
	title: string;
	body: string;
	entity_type: NotificationEntityType | null;
	entity_id: string | null;
	read_at: string | null;
	created_at: string;
}

/** Response envelope returned by `GET /api/notifications`. */
export interface NotificationListResponse {
	notifications: NotificationItem[];
	unread_count: number;
	next_cursor: string | null;
	has_more: boolean;
	server_time: string;
}

/** Response envelope returned by `GET /api/notifications/unread-count`. */
export interface NotificationUnreadCountResponse {
	unread_count: number;
	server_time: string;
}

/** Response envelope returned by `PATCH /api/notifications/{notificationId}/read`. */
export interface MarkNotificationReadResponse {
	notification: NotificationItem;
	unread_count: number;
}

/** Response envelope returned by `POST /api/notifications/read-all`. */
export interface MarkAllNotificationsReadResponse {
	marked_count: number;
	unread_count: number;
}

/** Payload for `notification.created` WS events pushed via `Hub.SendToUser`. */
export interface WSNotificationCreatedPayload {
	notification: NotificationItem;
	unread_count: number;
}

/** Payload for `notification.read` multi-tab sync WS events. */
export interface WSNotificationReadPayload {
	notification_id: string;
	read_at: string;
	unread_count: number;
}

/** Payload for `notification.read_all` multi-tab sync WS events. */
export interface WSNotificationReadAllPayload {
	read_at: string;
	unread_count: number;
}

/** Payload for `project.access_granted` WS events pushed to a newly approved client. */
export interface WSProjectAccessGrantedPayload {
	project_id: string;
	project_name: string;
	request_id: string;
}

/** Payload for `access_request.created` and `access_request.updated` WS sync events. */
export interface WSAccessRequestSyncPayload {
	request_id: string;
	project_id: string;
	project_name: string;
	user_id: string;
	status: AccessRequestStatus;
	reviewed_by?: string | null;
}

/** Single immutable audit_logs entry returned by Owner-only `GET /api/admin/audit-logs`. */
export interface AuditLogEntry {
	id: string;
	event_type: string;
	actor_id: string | null;
	actor_name: string | null;
	actor_email: string | null;
	actor_avatar_url: string | null;
	actor_role: UserRole | null;
	project_id: string | null;
	project_name: string | null;
	target_type: string | null;
	target_id: string | null;
	ip_address: string | null;
	user_agent: string | null;
	metadata: Record<string, unknown>;
	created_at: string;
}

/** Filter parameters accepted by Owner-only `GET /api/admin/audit-logs`. */
export interface AuditLogsFilter {
	event_type?: string;
	project_id?: string;
	actor_id?: string;
	from?: string;
	to?: string;
	limit?: number;
}

/** Keyset-paginated JSON envelope returned by `GET /api/admin/audit-logs`. */
export interface AuditLogsResponse {
	audit_logs: AuditLogEntry[];
	next_cursor: string | null;
	has_more: boolean;
	server_time: string;
}

/** Grouped canonical dot-code event types surfaced in the Owner Audit Logs filter dropdown. */
export interface AuditEventTypeGroup {
	label: string;
	events: readonly string[];
}

export const AUDIT_EVENT_TYPE_GROUPS: readonly AuditEventTypeGroup[] = [
	{
		label: 'Security',
		events: [
			'security.alert_sent',
			'security.rate_limit_exceeded',
			'security.turnstile_failed',
			'security.csrf_failed',
			'security.invalid_origin',
			'security.ws_ticket_invalid'
		]
	},
	{
		label: 'Authentication',
		events: ['auth.login_success', 'auth.login_failure', 'auth.logout']
	},
	{
		label: 'Projects & Roles',
		events: [
			'role.changed',
			'project.created',
			'project.updated',
			'project.archived',
			'project.unarchived',
			'project.deleted'
		]
	},
	{
		label: 'Invites & Membership',
		events: [
			'invite.created',
			'invite.rotated',
			'invite.revoked',
			'access.requested',
			'access.approved',
			'access.declined',
			'member.added',
			'member.removed'
		]
	},
	{
		label: 'Requests & Comments',
		events: [
			'request.created',
			'request.updated',
			'request.withdrawn',
			'request.status_changed',
			'request.comment_created',
			'request.comment_deleted'
		]
	}
] as const;
