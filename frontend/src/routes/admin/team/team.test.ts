import { cleanup, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { PlatformUser } from '$lib/types/domain';

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

import TeamPage from './+page.svelte';

const USERS_FIXTURE: PlatformUser[] = [
	{
		id: 'u-owner',
		email: 'owner@reqora.test',
		full_name: 'Alex Owner',
		avatar_url: '',
		global_role: 'owner',
		assigned_project_count: 2,
		created_at: '2026-12-21T14:00:00Z'
	},
	{
		id: 'u-dev',
		email: 'maya@reqora.test',
		full_name: 'Maya Dev',
		avatar_url: '',
		global_role: 'developer',
		assigned_project_count: 1,
		created_at: '2026-12-21T14:05:00Z'
	},
	{
		id: 'u-client',
		email: 'sam@reqora.test',
		full_name: 'Sam Client',
		avatar_url: '',
		global_role: 'client',
		assigned_project_count: 0,
		created_at: '2026-12-21T14:10:00Z'
	}
];

describe('Team & Developers page (/admin/team)', () => {
	beforeEach(() => {
		authStore.resetForTests();
		projectsStore.resetForTests();
		invitesStore.resetForTests();
		projectsStore.loaded = true;
		invitesStore.pendingLoaded = true;
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('blocks non-owner users with an Owner access required state', async () => {
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-dev',
			email: 'maya@reqora.test',
			full_name: 'Maya Dev',
			avatar_url: '',
			global_role: 'developer',
			email_notifications_enabled: true,
			created_at: '2026-12-21T14:05:00Z'
		};
		const fetchSpy = vi.spyOn(projectsStore, 'fetchPlatformUsers');

		render(TeamPage);

		await vi.waitFor(() => {
			expect(screen.getByRole('heading', { name: 'Owner access required' })).toBeInTheDocument();
		});
		expect(fetchSpy).not.toHaveBeenCalled();
	});

	it('allows Owner to promote a Client to Developer and demote a Developer with AlertDialog confirmation', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-owner',
			email: 'owner@reqora.test',
			full_name: 'Alex Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-21T14:00:00Z'
		};

		vi.spyOn(projectsStore, 'fetchPlatformUsers').mockResolvedValue(USERS_FIXTURE);
		const updateRoleSpy = vi
			.spyOn(projectsStore, 'updateUserGlobalRole')
			.mockResolvedValueOnce({
				user: { ...USERS_FIXTURE[2], global_role: 'developer' },
				revoked_project_count: 0
			})
			.mockResolvedValueOnce({
				user: { ...USERS_FIXTURE[1], global_role: 'client', assigned_project_count: 0 },
				revoked_project_count: 1
			});

		render(TeamPage);

		await vi.waitFor(() => {
			expect(screen.getByText('Sam Client')).toBeInTheDocument();
		});

		// Promote Sam Client -> Developer.
		await user.click(screen.getByRole('button', { name: 'Promote to Developer' }));
		expect(updateRoleSpy).toHaveBeenCalledWith('u-client', 'developer');

		// Demote Maya Dev -> Client via AlertDialog.
		const demoteButtons = screen.getAllByRole('button', { name: 'Demote to Client' });
		await user.click(demoteButtons[0]);
		const dialog = screen.getByRole('alertdialog');
		expect(dialog).toBeInTheDocument();
		await user.click(within(dialog).getByRole('button', { name: 'Demote to Client' }));

		expect(updateRoleSpy).toHaveBeenCalledWith('u-dev', 'client');
	});

	it('debounces search input (300ms) and prevents redundant fetches without a separate Search button', async () => {
		vi.useFakeTimers();
		try {
			const user = userEvent.setup({
				pointerEventsCheck: 0,
				advanceTimers: vi.advanceTimersByTime
			});
			authStore.status = 'authenticated';
			authStore.user = {
				id: 'u-owner',
				email: 'owner@reqora.test',
				full_name: 'Alex Owner',
				avatar_url: '',
				global_role: 'owner',
				email_notifications_enabled: true,
				created_at: '2026-12-21T14:00:00Z'
			};

			const fetchSpy = vi
				.spyOn(projectsStore, 'fetchPlatformUsers')
				.mockResolvedValue(USERS_FIXTURE);

			render(TeamPage);

			await vi.waitFor(() => {
				expect(fetchSpy).toHaveBeenCalledTimes(1);
			});

			// No redundant Search button exists.
			expect(screen.queryByRole('button', { name: 'Search' })).toBeNull();

			// Clicking the already-active "All" role filter or pressing Enter on empty input must not re-fetch.
			await user.click(screen.getByRole('button', { name: 'All' }));
			const searchInput = screen.getByLabelText('Search platform users');
			await user.type(searchInput, '{Enter}');
			expect(fetchSpy).toHaveBeenCalledTimes(1);

			// Fast typing must NOT fire a request per keystroke; it debounces to 1 call after 300ms.
			await user.type(searchInput, 'maya');
			expect(fetchSpy).toHaveBeenCalledTimes(1);

			await vi.advanceTimersByTimeAsync(310);
			expect(fetchSpy).toHaveBeenCalledTimes(2);
			expect(fetchSpy).toHaveBeenLastCalledWith({ role: 'all', q: 'maya' });

			// Pressing Enter after the debounced query already settled must not trigger a duplicate fetch.
			await user.type(searchInput, '{Enter}');
			expect(fetchSpy).toHaveBeenCalledTimes(2);
		} finally {
			vi.useRealTimers();
		}
	});
});
