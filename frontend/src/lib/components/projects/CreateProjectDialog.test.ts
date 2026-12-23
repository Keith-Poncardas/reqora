import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { projectsStore } from '$lib/stores/projects.svelte';
import type { Project } from '$lib/types/domain';
import CreateProjectDialog from './CreateProjectDialog.svelte';

const CREATED_PROJECT: Project = {
	id: '0194b1a2-0000-7000-8000-000000000201',
	name: 'Inventory System',
	description: 'Warehouse request tracker',
	created_by: '0194b1a2-0000-7000-8000-000000000001',
	archived_at: null,
	created_at: '2026-12-21T15:00:00Z',
	updated_at: '2026-12-21T15:00:00Z',
	my_role: 'owner',
	member_count: 1
};

describe('CreateProjectDialog', () => {
	beforeEach(() => {
		projectsStore.resetForTests();
	});

	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('validates empty project name and contains zero priority or file upload fields', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const createSpy = vi.spyOn(projectsStore, 'createProject');

		render(CreateProjectDialog, { props: { open: true } });

		expect(screen.getByRole('dialog')).toBeInTheDocument();
		expect(document.querySelector('input[type="file"]')).toBeNull();
		expect(screen.queryByText(/priority|urgent|asap/i)).toBeNull();

		await user.click(screen.getByRole('button', { name: 'Create Project' }));
		expect(screen.getByRole('alert')).toHaveTextContent('Project name is required.');
		expect(createSpy).not.toHaveBeenCalled();
	});

	it('formats project name to Title Case in real time while preserving spaces and caret position', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const createSpy = vi.spyOn(projectsStore, 'createProject').mockResolvedValue(CREATED_PROJECT);
		const onCreated = vi.fn();

		render(CreateProjectDialog, { props: { open: true, onCreated } });

		const nameInput = screen.getByLabelText(/project name/i) as HTMLInputElement;
		await user.type(nameInput, 'InVentory sYsTEM ');
		expect(nameInput.value).toBe('Inventory System ');

		// Edit in the middle of the string and verify caret stays at the edited index.
		nameInput.setSelectionRange(9, 9);
		await user.keyboard('-dIrect');
		expect(nameInput.value).toBe('Inventory-Direct System ');
		expect(nameInput.selectionStart).toBe(16);

		await user.clear(nameInput);
		await user.type(nameInput, '  InVentory sYsTEM  ');
		expect(nameInput.value).toBe('  Inventory System  ');

		await user.type(screen.getByLabelText(/description/i), '  Warehouse request tracker  ');
		await user.click(screen.getByRole('button', { name: 'Create Project' }));

		expect(createSpy).toHaveBeenCalledWith({
			name: 'Inventory System',
			description: 'Warehouse request tracker'
		});
		expect(onCreated).toHaveBeenCalledWith(CREATED_PROJECT);
	});
});
