import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import { realtimeStore, type WSEventListener } from '$lib/stores/realtime.svelte';
import type { PlatformUser, Project, ProjectMember } from '$lib/types/domain';
import ProjectMembersPanel from './ProjectMembersPanel.svelte';

const ACTIVE_PROJECT: Project = {
	id: '0194b1a2-0000-7000-8000-000000000301',
	name: 'Inventory System',
	description: 'Warehouse tracker',
	created_by: 'u-owner',
	archived_at: null,
	created_at: '2026-12-21T15:00:00Z',
	updated_at: '2026-12-21T15:00:00Z',
	my_role: 'owner',
	member_count: 2
};

const INITIAL_MEMBERS: ProjectMember[] = [
	{
		id: 'pm-owner',
		project_id: ACTIVE_PROJECT.id,
		user_id: 'u-owner',
		email: 'owner@reqora.test',
		full_name: 'Alex Owner',
		avatar_url: 'https://lh3.googleusercontent.com/owner',
		role: 'owner',
		global_role: 'owner',
		joined_at: '2026-12-21T15:00:00Z'
	},
	{
		id: 'pm-client',
		project_id: ACTIVE_PROJECT.id,
		user_id: 'u-client',
		email: 'sam@reqora.test',
		full_name: 'Sam Client',
		avatar_url: '',
		role: 'client',
		global_role: 'client',
		joined_at: '2026-12-21T15:05:00Z'
	}
];

const GLOBAL_DEVS: PlatformUser[] = [
	{
		id: 'u-dev',
		email: 'maya@reqora.test',
		full_name: 'Maya Dev',
		avatar_url: '',
		global_role: 'developer',
		assigned_project_count: 0,
		created_at: '2026-12-21T14:00:00Z'
	}
];

describe('ProjectMembersPanel', () => {
	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('allows Owner to assign a developer and remove a non-owner member after AlertDialog confirmation', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		vi.spyOn(invitesStore, 'fetchProjectAccessRequests').mockResolvedValue([]);
		vi.spyOn(projectsStore, 'fetchMembers').mockResolvedValue(INITIAL_MEMBERS);
		vi.spyOn(projectsStore, 'fetchPlatformUsers').mockResolvedValue(GLOBAL_DEVS);
		const assignSpy = vi.spyOn(projectsStore, 'assignDeveloper').mockResolvedValue({
			id: 'pm-dev',
			project_id: ACTIVE_PROJECT.id,
			user_id: 'u-dev',
			email: 'maya@reqora.test',
			full_name: 'Maya Dev',
			avatar_url: '',
			role: 'developer',
			global_role: 'developer',
			joined_at: '2026-12-21T15:10:00Z'
		});
		const removeSpy = vi.spyOn(projectsStore, 'removeMember').mockResolvedValue(undefined);

		render(ProjectMembersPanel, {
			props: { project: ACTIVE_PROJECT, isOwner: true }
		});

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});

		// Owner cannot be removed (no Remove button for Alex Owner).
		expect(screen.queryByRole('button', { name: 'Remove Alex Owner' })).toBeNull();

		// Assign Maya Dev.
		await user.selectOptions(screen.getByLabelText(/select developer/i), 'u-dev');
		await user.click(screen.getByRole('button', { name: /assign developer/i }));
		expect(assignSpy).toHaveBeenCalledWith(ACTIVE_PROJECT.id, 'u-dev');
		await vi.waitFor(() => {
			expect(screen.getByText('Maya Dev')).toBeInTheDocument();
		});

		// Remove Sam Client via AlertDialog confirmation.
		await user.click(screen.getByRole('button', { name: 'Remove Sam Client' }));
		expect(screen.getByRole('alertdialog')).toBeInTheDocument();
		await user.click(screen.getByRole('button', { name: 'Remove Member' }));
		expect(removeSpy).toHaveBeenCalledWith(ACTIVE_PROJECT.id, 'u-client');
		await vi.waitFor(() => {
			expect(screen.queryByText('Sam Client')).toBeNull();
		});
	});

	it('hides assignment and removal controls for assigned Developers and disables them when archived', async () => {
		vi.spyOn(invitesStore, 'fetchProjectAccessRequests').mockResolvedValue([]);
		vi.spyOn(projectsStore, 'fetchMembers').mockResolvedValue(INITIAL_MEMBERS);
		vi.spyOn(projectsStore, 'fetchPlatformUsers').mockResolvedValue(GLOBAL_DEVS);

		const { unmount } = render(ProjectMembersPanel, {
			props: { project: { ...ACTIVE_PROJECT, my_role: 'developer' }, isOwner: false }
		});
		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});
		expect(screen.queryByText('Assign Developer')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Remove Sam Client' })).toBeNull();
		unmount();

		render(ProjectMembersPanel, {
			props: {
				project: { ...ACTIVE_PROJECT, archived_at: '2026-12-21T16:00:00Z' },
				isOwner: true
			}
		});
		await vi.waitFor(() => {
			expect(screen.getByText(/unarchive this project to assign developers/i)).toBeInTheDocument();
			expect(screen.getByRole('button', { name: 'Remove Sam Client' })).toBeDisabled();
		});
	});

	it('refreshes the member roster live when another admin approves a client on this project', async () => {
		const listeners = new Map<string, Set<WSEventListener>>();
		vi.spyOn(realtimeStore, 'onEvent').mockImplementation((eventType, listener) => {
			let set = listeners.get(eventType);
			if (!set) {
				set = new Set();
				listeners.set(eventType, set);
			}
			set.add(listener);
			return () => {
				set?.delete(listener);
			};
		});

		const newlyApprovedMember: ProjectMember = {
			id: 'pm-client-2',
			project_id: ACTIVE_PROJECT.id,
			user_id: 'u-client-2',
			email: 'pat@reqora.test',
			full_name: 'Pat Approved',
			avatar_url: '',
			role: 'client',
			global_role: 'client',
			joined_at: '2026-12-23T05:10:00Z'
		};

		vi.spyOn(invitesStore, 'fetchProjectAccessRequests').mockResolvedValue([]);
		vi.spyOn(projectsStore, 'fetchMembers')
			.mockResolvedValueOnce(INITIAL_MEMBERS)
			.mockResolvedValueOnce([...INITIAL_MEMBERS, newlyApprovedMember]);
		vi.spyOn(projectsStore, 'fetchPlatformUsers').mockResolvedValue(GLOBAL_DEVS);
		const onMembershipChanged = vi.fn();

		render(ProjectMembersPanel, {
			props: { project: ACTIVE_PROJECT, isOwner: true, onMembershipChanged }
		});

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});

		for (const fn of listeners.get('access_request.updated') ?? []) {
			fn({
				type: 'access_request.updated',
				project_id: ACTIVE_PROJECT.id,
				timestamp: '2026-12-23T05:10:00Z',
				payload: {
					request_id: 'ar-2',
					project_id: ACTIVE_PROJECT.id,
					project_name: ACTIVE_PROJECT.name,
					user_id: 'u-client-2',
					status: 'approved',
					reviewed_by: 'u-dev'
				}
			});
		}

		await vi.waitFor(() => {
			expect(screen.getByText('Pat Approved')).toBeInTheDocument();
		});
		expect(onMembershipChanged).toHaveBeenCalledTimes(1);
	});
});
