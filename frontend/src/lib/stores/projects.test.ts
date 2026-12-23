import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { authStore } from '$lib/stores/auth.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { Project } from '$lib/types/domain';

function makeProject(overrides: Partial<Project> = {}): Project {
	return {
		id: '0194b1a2-0000-7000-8000-000000000101',
		name: 'Inventory System',
		description: 'Warehouse portal',
		created_by: '0194b1a2-0000-7000-8000-000000000001',
		archived_at: null,
		created_at: '2026-12-21T15:00:00Z',
		updated_at: '2026-12-21T15:00:00Z',
		my_role: 'owner',
		member_count: 1,
		...overrides
	};
}

function jsonResponse(body: unknown, status = 200): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { 'Content-Type': 'application/json' }
	});
}

describe('projectsStore', () => {
	beforeEach(() => {
		authStore.resetForTests();
		projectsStore.resetForTests();
		authStore.csrfToken = 'csrf-token-abc';
	});

	afterEach(() => {
		authStore.resetForTests();
		projectsStore.resetForTests();
	});

	it('loads and sorts active projects before archived projects', async () => {
		const archived = makeProject({
			id: '0194b1a2-0000-7000-8000-000000000102',
			name: 'Legacy CRM',
			archived_at: '2026-12-21T16:00:00Z',
			updated_at: '2026-12-21T16:00:00Z'
		});
		const active = makeProject({
			id: '0194b1a2-0000-7000-8000-000000000101',
			name: 'Inventory System',
			archived_at: null,
			updated_at: '2026-12-21T15:00:00Z'
		});

		const fetchMock = vi.fn<typeof fetch>().mockResolvedValueOnce(
			jsonResponse({ projects: [archived, active] })
		);

		const list = await projectsStore.loadProjects({ fetchImpl: fetchMock });
		expect(list.map((p) => p.name)).toEqual(['Inventory System', 'Legacy CRM']);
		expect(projectsStore.loaded).toBe(true);
	});

	it('sends X-CSRF-Token on create, archive, and gated delete mutations and syncs local state', async () => {
		const created = makeProject();
		const archived = makeProject({
			archived_at: '2026-12-21T17:00:00Z',
			updated_at: '2026-12-21T17:00:00Z'
		});

		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(jsonResponse({ project: created }, 201))
			.mockResolvedValueOnce(jsonResponse({ project: archived }, 200))
			.mockResolvedValueOnce(new Response(null, { status: 204 }));

		const proj = await projectsStore.createProject(
			{ name: 'Inventory System', description: 'Warehouse portal' },
			{ fetchImpl: fetchMock }
		);
		expect(proj.id).toBe(created.id);
		expect(projectsStore.projects).toHaveLength(1);

		const arch = await projectsStore.archiveProject(created.id, { fetchImpl: fetchMock });
		expect(arch.archived_at).not.toBeNull();
		expect(projectsStore.projects[0].archived_at).not.toBeNull();

		await projectsStore.deleteArchivedProject(created.id, 'Inventory System', {
			fetchImpl: fetchMock
		});
		expect(projectsStore.projects).toHaveLength(0);

		for (const call of fetchMock.mock.calls) {
			const headers = new Headers(call[1]?.headers);
			expect(headers.get('X-CSRF-Token')).toBe('csrf-token-abc');
		}
		expect(fetchMock.mock.calls[2][0]).toBe(`/api/projects/${created.id}/delete`);
		expect(fetchMock.mock.calls[2][1]?.body).toBe(
			JSON.stringify({ confirm_name: 'Inventory System' })
		);
	});

	it('adjusts cached member count on developer assignment and member removal', async () => {
		projectsStore.projects = [makeProject({ member_count: 1 })];
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockResolvedValueOnce(
				jsonResponse(
					{
						member: {
							id: 'm1',
							project_id: '0194b1a2-0000-7000-8000-000000000101',
							user_id: 'u-dev',
							email: 'dev@reqora.test',
							full_name: 'Maya Dev',
							avatar_url: '',
							role: 'developer',
							global_role: 'developer',
							joined_at: '2026-12-21T15:10:00Z'
						}
					},
					201
				)
			)
			.mockResolvedValueOnce(new Response(null, { status: 204 }));

		await projectsStore.assignDeveloper(
			'0194b1a2-0000-7000-8000-000000000101',
			'u-dev',
			{ fetchImpl: fetchMock }
		);
		expect(projectsStore.projects[0].member_count).toBe(2);

		await projectsStore.removeMember(
			'0194b1a2-0000-7000-8000-000000000101',
			'u-dev',
			{ fetchImpl: fetchMock }
		);
		expect(projectsStore.projects[0].member_count).toBe(1);
	});

	it('bypasses loaded cache on force refresh and ignores stale out-of-order responses', async () => {
		const approvedProject = makeProject({
			id: '0194b1a2-0000-7000-8000-000000000202',
			name: 'Approved Client Portal',
			my_role: 'client'
		});

		let resolveFirst!: (res: Response) => void;
		let resolveSecond!: (res: Response) => void;
		const fetchMock = vi
			.fn<typeof fetch>()
			.mockImplementationOnce(
				() =>
					new Promise<Response>((resolve) => {
						resolveFirst = resolve;
					})
			)
			.mockImplementationOnce(
				() =>
					new Promise<Response>((resolve) => {
						resolveSecond = resolve;
					})
			);

		// First load starts before approval (will return stale empty list).
		const firstLoad = projectsStore.loadProjects({ fetchImpl: fetchMock });
		// Forced refresh triggered immediately after real-time approval finishes first.
		const forcedLoad = projectsStore.loadProjects({ force: true, fetchImpl: fetchMock });

		resolveSecond(jsonResponse({ projects: [approvedProject] }));
		await forcedLoad;
		expect(projectsStore.projects.map((p) => p.id)).toEqual([approvedProject.id]);

		// Stale first response resolves later and must NOT overwrite the newer forced result.
		resolveFirst(jsonResponse({ projects: [] }));
		await firstLoad;
		expect(projectsStore.projects.map((p) => p.id)).toEqual([approvedProject.id]);
		expect(fetchMock).toHaveBeenCalledTimes(2);
	});
});
