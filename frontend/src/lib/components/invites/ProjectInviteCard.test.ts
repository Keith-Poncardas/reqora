import { cleanup, render, screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { invitesStore } from '$lib/stores/invites.svelte';
import type { Project, ProjectInvite } from '$lib/types/domain';
import ProjectInviteCard from './ProjectInviteCard.svelte';

const ACTIVE_PROJECT: Project = {
	id: 'proj-1',
	name: 'Inventory System',
	description: '',
	created_by: 'u-owner',
	archived_at: null,
	created_at: '2026-12-22T00:00:00Z',
	updated_at: '2026-12-22T00:00:00Z',
	my_role: 'owner',
	member_count: 1
};

const INVITE_1: ProjectInvite = {
	id: 'inv-1',
	project_id: 'proj-1',
	token: 'a'.repeat(43),
	created_by: 'u-owner',
	created_at: '2026-12-22T00:00:00Z'
};

const INVITE_2: ProjectInvite = {
	id: 'inv-2',
	project_id: 'proj-1',
	token: 'b'.repeat(43),
	created_by: 'u-owner',
	created_at: '2026-12-22T00:05:00Z'
};

describe('ProjectInviteCard', () => {
	afterEach(() => {
		cleanup();
		vi.restoreAllMocks();
	});

	it('generates, rotates, and revokes an invite link with AlertDialog confirmations', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		vi.spyOn(invitesStore, 'fetchProjectInvite').mockResolvedValue(null);
		const createSpy = vi.spyOn(invitesStore, 'createProjectInvite').mockResolvedValue(INVITE_1);
		const rotateSpy = vi.spyOn(invitesStore, 'rotateProjectInvite').mockResolvedValue(INVITE_2);
		const revokeSpy = vi.spyOn(invitesStore, 'revokeProjectInvite').mockResolvedValue(undefined);

		render(ProjectInviteCard, { props: { project: ACTIVE_PROJECT } });

		const genBtn = await screen.findByRole('button', { name: /generate invite link/i });
		await user.click(genBtn);
		expect(createSpy).toHaveBeenCalledWith('proj-1');

		const linkInput = await screen.findByLabelText('Shareable project invite link');
		expect((linkInput as HTMLInputElement).value).toContain(`/invite/${INVITE_1.token}`);

		// Rotate link via AlertDialog.
		await user.click(screen.getByRole('button', { name: 'Rotate Link' }));
		const rotateDialog = screen.getByRole('alertdialog');
		await user.click(within(rotateDialog).getByRole('button', { name: 'Rotate Invite Link' }));
		expect(rotateSpy).toHaveBeenCalledWith('proj-1');
		await vi.waitFor(() => {
			expect((linkInput as HTMLInputElement).value).toContain(`/invite/${INVITE_2.token}`);
		});

		// Revoke link via AlertDialog.
		await user.click(screen.getByRole('button', { name: 'Revoke Link' }));
		const revokeDialog = screen.getByRole('alertdialog');
		await user.click(within(revokeDialog).getByRole('button', { name: 'Revoke Link' }));
		expect(revokeSpy).toHaveBeenCalledWith('proj-1');
		await vi.waitFor(() => {
			expect(screen.getByRole('button', { name: /generate invite link/i })).toBeInTheDocument();
		});
	});

	it('disables rotate and revoke controls when project is archived', async () => {
		vi.spyOn(invitesStore, 'fetchProjectInvite').mockResolvedValue(INVITE_1);
		render(ProjectInviteCard, {
			props: { project: { ...ACTIVE_PROJECT, archived_at: '2026-12-22T01:00:00Z' } }
		});

		await vi.waitFor(() => {
			expect(screen.getByRole('button', { name: 'Rotate Link' })).toBeDisabled();
			expect(screen.getByRole('button', { name: 'Revoke Link' })).toBeDisabled();
		});
	});
});
