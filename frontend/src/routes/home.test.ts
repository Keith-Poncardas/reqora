import { cleanup, render, screen, within } from '@testing-library/svelte';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { Project } from '$lib/types/domain';

vi.mock('$app/navigation', () => ({
	goto: vi.fn()
}));

import HomePage from './+page.svelte';

function makeProject(overrides: Partial<Project>): Project {
	return {
		id: 'proj-default',
		name: 'Inventory System',
		description: 'An invite-only workspace for tracking client requests.',
		created_by: 'u-owner',
		archived_at: null,
		created_at: '2026-12-23T00:00:00Z',
		updated_at: '2026-12-23T00:00:00Z',
		my_role: 'owner',
		member_count: 1,
		...overrides
	};
}

describe('Home Workspace project cards (/)', () => {
	beforeEach(() => {
		authStore.resetForTests();
		projectsStore.resetForTests();
		invitesStore.resetForTests();

		authStore.status = 'authenticated';
		authStore.user = {
			id: 'u-owner',
			email: 'owner@reqora.test',
			full_name: 'Workspace Owner',
			avatar_url: '',
			global_role: 'owner',
			email_notifications_enabled: true,
			created_at: '2026-12-22T00:00:00Z'
		};
		projectsStore.loaded = true;
		vi.spyOn(projectsStore, 'loadProjects').mockResolvedValue([]);
		vi.spyOn(invitesStore, 'loadPendingApprovals').mockResolvedValue([]);
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('renders responsive bold multi-line card titles without single-line truncate while preserving CardDescription and Archived badge', () => {
		const shortName = 'Inventory System';
		const mediumName = 'Unilevel Membership & Direct-Selling Portal';
		const longName =
			'Enterprise Regional Wholesale Distribution & Direct-Selling Partner Operations Portal';

		projectsStore.projects = [
			makeProject({ id: 'p-short', name: shortName }),
			makeProject({
				id: 'p-medium',
				name: mediumName,
				archived_at: '2026-12-23T01:00:00Z'
			}),
			makeProject({ id: 'p-long', name: longName })
		];

		render(HomePage);

		const shortTitle = screen.getByRole('heading', { name: shortName });
		expect(shortTitle).toHaveClass('text-base', 'font-bold', 'break-words', 'min-w-0');
		expect(shortTitle).not.toHaveClass('truncate');
		expect(shortTitle).not.toHaveClass('line-clamp-3');
		expect(shortTitle).toHaveAttribute('title', shortName);

		const mediumTitle = screen.getByRole('heading', { name: mediumName });
		expect(mediumTitle).toHaveClass('text-sm', 'font-bold', 'break-words', 'min-w-0');
		expect(mediumTitle).not.toHaveClass('truncate');
		expect(mediumTitle).not.toHaveClass('line-clamp-3');
		expect(mediumTitle).toHaveAttribute('title', mediumName);

		const longTitle = screen.getByRole('heading', { name: longName });
		expect(longTitle).toHaveClass(
			'text-[13px]',
			'font-bold',
			'break-words',
			'min-w-0',
			'line-clamp-3'
		);
		expect(longTitle).not.toHaveClass('truncate');
		expect(longTitle).toHaveAttribute('title', longName);

		// Preserved Archived badge (shrink-0 inside Workspace card) and CardDescription styling.
		const main = screen.getByRole('main');
		const archivedBadge = within(main).getByText('Archived');
		expect(archivedBadge).toBeInTheDocument();
		expect(archivedBadge).toHaveClass('shrink-0');
		const descriptions = main.querySelectorAll('[data-slot="card-description"]');
		expect(descriptions).toHaveLength(3);
		for (const desc of descriptions) {
			expect(desc).toHaveClass('line-clamp-2', 'min-h-[2.5rem]');
		}
	});
});
