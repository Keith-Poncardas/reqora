import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { invitesStore } from '$lib/stores/invites.svelte';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { Project } from '$lib/types/domain';
import ProjectSettingsPanel from './ProjectSettingsPanel.svelte';

const ACTIVE_PROJECT: Project = {
	id: '0194b1a2-0000-7000-8000-000000000401',
	name: 'Inventory System',
	description: 'Warehouse portal',
	created_by: 'u-owner',
	archived_at: null,
	created_at: '2026-12-21T15:00:00Z',
	updated_at: '2026-12-21T15:00:00Z',
	my_role: 'owner',
	member_count: 2
};

describe('ProjectSettingsPanel', () => {
	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('updates active project details and disables Delete Project until archived', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		vi.spyOn(invitesStore, 'fetchProjectInvite').mockResolvedValue(null);
		const updatedProject = { ...ACTIVE_PROJECT, name: 'Inventory V2' };
		const updateSpy = vi.spyOn(projectsStore, 'updateProject').mockResolvedValue(updatedProject);
		const onUpdated = vi.fn();

		render(ProjectSettingsPanel, {
			props: { project: ACTIVE_PROJECT, onUpdated }
		});

		// Active project cannot be deleted.
		expect(screen.getByRole('button', { name: 'Delete Project' })).toBeDisabled();

		const nameInput = screen.getByLabelText(/project name/i) as HTMLInputElement;
		await user.clear(nameInput);
		await user.type(nameInput, 'inVentory v2');
		expect(nameInput.value).toBe('Inventory V2');
		await user.click(screen.getByRole('button', { name: 'Save Changes' }));

		expect(updateSpy).toHaveBeenCalledWith(ACTIVE_PROJECT.id, {
			name: 'Inventory V2',
			description: 'Warehouse portal'
		});
		expect(onUpdated).toHaveBeenCalledWith(updatedProject);
	});

	it('disables editing on archived projects and enforces exact typed project name to delete', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		vi.spyOn(invitesStore, 'fetchProjectInvite').mockResolvedValue(null);
		const archivedProject: Project = {
			...ACTIVE_PROJECT,
			name: 'legacy lowerCase project',
			archived_at: '2026-12-21T16:00:00Z'
		};
		const deleteSpy = vi
			.spyOn(projectsStore, 'deleteArchivedProject')
			.mockResolvedValue(undefined);
		const onDeleted = vi.fn();

		render(ProjectSettingsPanel, {
			props: { project: archivedProject, onDeleted }
		});

		expect(screen.getByLabelText(/project name/i)).toBeDisabled();
		expect(screen.getByRole('button', { name: 'Save Changes' })).toBeDisabled();

		const deleteTrigger = screen.getByRole('button', { name: 'Delete Project' });
		expect(deleteTrigger).toBeEnabled();
		await user.click(deleteTrigger);

		const confirmBtn = screen.getByRole('button', { name: 'Delete Project Permanently' });
		expect(confirmBtn).toBeDisabled();

		const confirmInput = screen.getByLabelText(/confirm project name/i) as HTMLInputElement;
		await user.type(confirmInput, 'Legacy Lowercase Project');
		expect(confirmInput.value).toBe('Legacy Lowercase Project');
		expect(confirmBtn).toBeDisabled();

		await user.clear(confirmInput);
		await user.type(confirmInput, 'legacy lowerCase project');
		expect(confirmInput.value).toBe('legacy lowerCase project');
		expect(confirmBtn).toBeEnabled();

		await user.click(confirmBtn);
		expect(deleteSpy).toHaveBeenCalledWith(archivedProject.id, 'legacy lowerCase project');
		expect(onDeleted).toHaveBeenCalledWith(archivedProject.id);
	});
});
