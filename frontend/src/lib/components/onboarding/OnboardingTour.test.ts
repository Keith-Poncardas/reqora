import { fireEvent, render, screen } from '@testing-library/svelte';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import OnboardingTour from '$lib/components/onboarding/OnboardingTour.svelte';
import { LAST_REQUIRED_STEP_INDEX, ONBOARDING_STEPS } from '$lib/onboarding/steps';
import { onboardingStore } from '$lib/stores/onboarding.svelte';
import type { AuthenticatedUser } from '$lib/types/domain';

function makeClient(step: string | null = null): AuthenticatedUser {
	return {
		id: '01950000-0000-7000-8000-000000000010',
		email: 'client@reqora.test',
		full_name: 'Client User',
		avatar_url: '',
		global_role: 'client',
		email_notifications_enabled: true,
		onboarding: {
			status: step ? 'in_progress' : 'not_started',
			current_step: step,
			tour_version: 1,
			completed_at: null
		},
		created_at: '2026-12-23T00:00:00Z'
	};
}

describe('OnboardingTour', () => {
	beforeEach(() => {
		onboardingStore.resetForTests();
	});

	it('renders required step with plain-English guidance, zero Skip/Close buttons, and ignores Escape', async () => {
		const user = makeClient();
		onboardingStore.setSyncHandlerForTests(async () => user);
		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-1',
			archived: false,
			user
		});

		render(OnboardingTour);

		expect(screen.getByRole('dialog')).toBeInTheDocument();
		expect(screen.getByText('Required Guide')).toBeInTheDocument();
		expect(screen.getByText('Welcome to your project workspace')).toBeInTheDocument();
		expect(screen.getByText('What to do')).toBeInTheDocument();
		expect(screen.getByText('What happens next:')).toBeInTheDocument();

		// Strict mandatory invariant: NO Skip button and NO Close button during required steps.
		expect(screen.queryByRole('button', { name: /skip/i })).not.toBeInTheDocument();
		expect(screen.queryByRole('button', { name: /close guided tour/i })).not.toBeInTheDocument();

		// Escape must NOT dismiss the mandatory required step.
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(screen.getByRole('dialog')).toBeInTheDocument();
	});

	it('transitions from final required step into optional steps with Skip step, Done, and Escape support', async () => {
		const user = makeClient(ONBOARDING_STEPS[LAST_REQUIRED_STEP_INDEX].id);
		onboardingStore.setSyncHandlerForTests(async (payload) => ({
			...user,
			onboarding: {
				status: payload.status,
				current_step: payload.current_step ?? null,
				tour_version: 1,
				completed_at: payload.status === 'completed' ? '2026-12-23T05:00:00Z' : null
			}
		}));
		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-1',
			archived: false,
			user
		});

		render(OnboardingTour);

		const finishCoreBtn = screen.getByRole('button', { name: /finish core guide/i });
		await fireEvent.click(finishCoreBtn);

		await vi.waitFor(() => {
			expect(screen.getByText('Optional Tip')).toBeInTheDocument();
		});

		expect(screen.getByRole('button', { name: /skip step/i })).toBeInTheDocument();
		expect(screen.getByRole('button', { name: /close guided tour/i })).toBeInTheDocument();

		// Escape closes optional phase cleanly.
		await fireEvent.keyDown(window, { key: 'Escape' });
		expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
	});

	it('shows Tour Replay badge and allows closing anytime during Replay mode', async () => {
		onboardingStore.startReplay('proj-1');
		render(OnboardingTour);

		expect(screen.getByText('Tour Replay')).toBeInTheDocument();
		const closeBtn = screen.getByRole('button', { name: /close guided tour/i });
		await fireEvent.click(closeBtn);
		expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
	});
});
