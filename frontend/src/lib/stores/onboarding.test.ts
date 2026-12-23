import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
	CURRENT_TOUR_VERSION,
	FIRST_OPTIONAL_STEP_INDEX,
	LAST_REQUIRED_STEP_INDEX,
	ONBOARDING_STEPS
} from '$lib/onboarding/steps';
import {
	isClientOnboardingIncomplete,
	onboardingStore
} from '$lib/stores/onboarding.svelte';
import type { AuthenticatedUser, UpdateOnboardingRequest } from '$lib/types/domain';

function makeUser(overrides?: Partial<AuthenticatedUser>): AuthenticatedUser {
	return {
		id: '01950000-0000-7000-8000-000000000001',
		email: 'client@reqora.test',
		full_name: 'New Client',
		avatar_url: '',
		global_role: 'client',
		email_notifications_enabled: true,
		onboarding: {
			status: 'not_started',
			current_step: null,
			tour_version: 1,
			completed_at: null
		},
		created_at: '2026-12-23T00:00:00Z',
		...overrides
	};
}

describe('onboardingStore', () => {
	beforeEach(() => {
		onboardingStore.resetForTests();
	});

	it('targets global_role=client exclusively and suppresses Owners, Developers, and completed clients', () => {
		expect(isClientOnboardingIncomplete(makeUser())).toBe(true);
		expect(isClientOnboardingIncomplete(makeUser({ global_role: 'owner' }))).toBe(false);
		expect(isClientOnboardingIncomplete(makeUser({ global_role: 'developer' }))).toBe(false);
		expect(
			isClientOnboardingIncomplete(
				makeUser({
					onboarding: {
						status: 'completed',
						current_step: null,
						tour_version: CURRENT_TOUR_VERSION,
						completed_at: '2026-12-23T01:00:00Z'
					}
				})
			)
		).toBe(false);
	});

	it('defers auto-launch on archived projects and auto-launches on first active project', () => {
		const syncCalls: UpdateOnboardingRequest[] = [];
		const user = makeUser();
		onboardingStore.setSyncHandlerForTests(async (payload) => {
			syncCalls.push(payload);
			return user;
		});

		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-archived',
			archived: true,
			user
		});
		expect(onboardingStore.active).toBe(false);
		expect(syncCalls).toHaveLength(0);

		const setActiveTab = vi.fn();
		const setRequestFormOpen = vi.fn();
		onboardingStore.registerProjectBridge({
			projectId: 'proj-active',
			archived: false,
			setActiveTab,
			setRequestFormOpen
		});

		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-active',
			archived: false,
			user
		});
		expect(onboardingStore.active).toBe(true);
		expect(onboardingStore.mode).toBe('onboarding');
		expect(onboardingStore.currentStep?.id).toBe('workspace_overview');
		expect(onboardingStore.isMandatoryPhase).toBe(true);
		expect(syncCalls).toEqual([
			{
				status: 'in_progress',
				current_step: 'workspace_overview',
				tour_version: CURRENT_TOUR_VERSION
			}
		]);
	});

	it('resumes directly at persisted unfinished required step and blocks skip/dismiss during required steps', () => {
		const user = makeUser({
			onboarding: {
				status: 'in_progress',
				current_step: 'request_description',
				tour_version: 1,
				completed_at: null
			}
		});
		const setRequestFormOpen = vi.fn();
		onboardingStore.setSyncHandlerForTests(async () => user);
		onboardingStore.registerProjectBridge({
			projectId: 'proj-1',
			archived: false,
			setActiveTab: vi.fn(),
			setRequestFormOpen
		});

		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-1',
			archived: false,
			user
		});

		expect(onboardingStore.currentStep?.id).toBe('request_description');
		expect(setRequestFormOpen).toHaveBeenCalledWith(true);

		// Required steps cannot be skipped or dismissed.
		onboardingStore.skipOptionalStep();
		onboardingStore.dismiss();
		expect(onboardingStore.active).toBe(true);
		expect(onboardingStore.currentStep?.id).toBe('request_description');
	});

	it('locks completion permanently after final required step, retries on failure, and allows optional skip', async () => {
		let failCompletion = true;
		const syncCalls: UpdateOnboardingRequest[] = [];
		const user = makeUser({
			onboarding: {
				status: 'in_progress',
				current_step: ONBOARDING_STEPS[LAST_REQUIRED_STEP_INDEX].id,
				tour_version: 1,
				completed_at: null
			}
		});
		onboardingStore.setSyncHandlerForTests(async (payload) => {
			syncCalls.push(payload);
			if (payload.status === 'completed' && failCompletion) {
				throw new Error('network down');
			}
			return makeUser({
				onboarding: {
					status: payload.status,
					current_step: payload.current_step ?? null,
					tour_version: payload.tour_version ?? 1,
					completed_at: payload.status === 'completed' ? '2026-12-23T05:00:00Z' : null
				}
			});
		});

		const setSettingsOpen = vi.fn();
		onboardingStore.registerChromeBridge({ setSettingsOpen });
		onboardingStore.registerProjectBridge({
			projectId: 'proj-1',
			archived: false,
			setActiveTab: vi.fn(),
			setRequestFormOpen: vi.fn()
		});

		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-1',
			archived: false,
			user
		});

		// First attempt fails cleanly with retryable error without leaving required phase.
		await onboardingStore.next();
		expect(onboardingStore.completionError).toBeTruthy();
		expect(onboardingStore.currentStepIndex).toBe(LAST_REQUIRED_STEP_INDEX);

		// Retry succeeds, locks completion, and transitions into optional phase.
		failCompletion = false;
		await onboardingStore.retrySaveCompletion();
		expect(onboardingStore.completionError).toBeNull();
		expect(onboardingStore.currentStepIndex).toBe(FIRST_OPTIONAL_STEP_INDEX);
		expect(onboardingStore.isOptionalPhase).toBe(true);
		expect(onboardingStore.isMandatoryPhase).toBe(false);
		expect(syncCalls.some((c) => c.status === 'completed')).toBe(true);

		// Optional steps can be individually skipped and settings opens/closes cleanly.
		onboardingStore.skipOptionalStep();
		expect(onboardingStore.currentStep?.id).toBe('optional_settings');
		expect(setSettingsOpen).toHaveBeenCalledWith(true);

		onboardingStore.skipOptionalStep();
		expect(onboardingStore.active).toBe(false);
		expect(setSettingsOpen).toHaveBeenLastCalledWith(false);
	});

	it('advances smoothly when client clicks + New Request or submits a genuine request', () => {
		const user = makeUser({
			onboarding: {
				status: 'in_progress',
				current_step: 'new_request_button',
				tour_version: 1,
				completed_at: null
			}
		});
		const setRequestFormOpen = vi.fn();
		onboardingStore.setSyncHandlerForTests(async () => user);
		onboardingStore.registerProjectBridge({
			projectId: 'proj-1',
			archived: false,
			setActiveTab: vi.fn(),
			setRequestFormOpen
		});

		onboardingStore.evaluateProjectEntry({
			projectId: 'proj-1',
			archived: false,
			user
		});

		onboardingStore.notifyRequestFormOpened();
		expect(onboardingStore.currentStep?.id).toBe('request_type');

		onboardingStore.notifyRequestCreated();
		expect(onboardingStore.currentStep?.id).toBe('kanban_board');
		expect(setRequestFormOpen).toHaveBeenLastCalledWith(false);
	});

	it('runs Replay mode non-destructively with zero backend writes and clean dismissal anytime', async () => {
		const syncSpy = vi.fn();
		onboardingStore.setSyncHandlerForTests(syncSpy);
		onboardingStore.registerProjectBridge({
			projectId: 'proj-1',
			archived: false,
			setActiveTab: vi.fn(),
			setRequestFormOpen: vi.fn()
		});

		onboardingStore.startReplay('proj-1');
		expect(onboardingStore.active).toBe(true);
		expect(onboardingStore.isReplay).toBe(true);
		expect(onboardingStore.isMandatoryPhase).toBe(false);

		await onboardingStore.next();
		expect(syncSpy).not.toHaveBeenCalled();

		onboardingStore.dismiss();
		expect(onboardingStore.active).toBe(false);
	});
});
