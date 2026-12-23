/**
 * Reactive Svelte 5 state machine orchestrating Reqora's client-only interactive
 * guided onboarding tour (FEAT-009).
 *
 * Responsibilities:
 * - Enforce strict `global_role === 'client'` targeting (never Owners or Developers).
 * - Auto-launch or resume mid-required steps upon entering an active (non-archived)
 *   approved project workspace (`/projects/[projectId]`), while deferring on archived
 *   projects.
 * - Persist step progress (`in_progress` + `current_step`) and required-phase
 *   completion (`completed`) via `PATCH /api/users/me/onboarding` so progress survives
 *   reloads, sign-outs, and device switches.
 * - Never allow skipping or closing during first-time required steps, while allowing
 *   individual step skipping in the optional phase and clean exit at any time during
 *   a non-destructive manual Replay.
 */
import {
	CURRENT_TOUR_VERSION,
	FIRST_OPTIONAL_STEP_INDEX,
	LAST_REQUIRED_STEP_INDEX,
	ONBOARDING_STEPS,
	OPTIONAL_ONBOARDING_STEPS,
	REQUIRED_ONBOARDING_STEPS,
	resolveResumeStepIndex,
	type OnboardingManagedDialog,
	type OnboardingStepDefinition
} from '$lib/onboarding/steps';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	AuthenticatedUser,
	UpdateOnboardingRequest,
	WorkspaceTabId
} from '$lib/types/domain';

/** Active execution mode of the onboarding controller. */
export type OnboardingRunMode = 'idle' | 'onboarding' | 'replay';

/** Callbacks registered by the active project route so the tour can open/close real UI. */
export interface ProjectTourBridge {
	projectId: string;
	archived: boolean;
	setActiveTab: (tab: WorkspaceTabId) => void;
	setRequestFormOpen: (open: boolean) => void;
}

/** Callbacks registered by WorkspaceChrome for shell-level dialogs (Settings). */
export interface ChromeTourBridge {
	setSettingsOpen: (open: boolean) => void;
}

/** Injectable persistence function for deterministic unit testing. */
export type OnboardingSyncFn = (payload: UpdateOnboardingRequest) => Promise<AuthenticatedUser>;

/**
 * Reports whether the given authenticated user is a client whose required
 * onboarding has not yet been completed for {@link CURRENT_TOUR_VERSION}.
 *
 * @param user - Authenticated user profile (or null).
 * @returns True only for `global_role === 'client'` with incomplete onboarding.
 */
export function isClientOnboardingIncomplete(user: AuthenticatedUser | null): boolean {
	if (!user || user.global_role !== 'client') {
		return false;
	}
	const ob = user.onboarding;
	if (!ob) {
		return false;
	}
	if (ob.status === 'completed' && ob.tour_version >= CURRENT_TOUR_VERSION) {
		return false;
	}
	return true;
}

/** Singleton reactive onboarding state machine. */
class OnboardingStore {
	/** Current tour run mode (`'idle'`, `'onboarding'`, or `'replay'`). */
	mode = $state<OnboardingRunMode>('idle');
	/** Zero-based index of the active step in {@link ONBOARDING_STEPS}. */
	currentStepIndex = $state<number>(0);
	/** Set when the client requests a Replay from `/` and is navigating into an active project. */
	pendingReplay = $state<boolean>(false);
	/** True while the final required-completion persistence request is in flight. */
	savingCompletion = $state<boolean>(false);
	/** Non-technical error message shown if persisting final required completion fails. */
	completionError = $state<string | null>(null);
	/** Project ID currently hosting the active tour run. */
	activeProjectId = $state<string | null>(null);
	/** True when the tour itself opened a dialog that should be closed on step change/exit. */
	private tourManagedDialog: OnboardingManagedDialog = null;

	private projectBridge: ProjectTourBridge | null = null;
	private chromeBridge: ChromeTourBridge | null = null;
	private syncFn: OnboardingSyncFn | null = null;
	private lastPersistedStepId: string | null = null;

	/** True whenever the spotlight tour overlay is active. */
	readonly active = $derived(this.mode !== 'idle');

	/** Active step definition when the tour is open, otherwise null. */
	readonly currentStep = $derived<OnboardingStepDefinition | null>(
		this.mode === 'idle' ? null : (ONBOARDING_STEPS[this.currentStepIndex] ?? null)
	);

	/**
	 * True only during the mandatory required phase of a first-time onboarding run
	 * (disables Skip, Close `×`, backdrop dismissal, and `Escape` dismissal).
	 */
	readonly isMandatoryPhase = $derived(
		this.mode === 'onboarding' && this.currentStep?.phase === 'required'
	);

	/** True when currently viewing an optional step. */
	readonly isOptionalPhase = $derived(
		this.mode !== 'idle' && this.currentStep?.phase === 'optional'
	);

	/** True when running in non-destructive manual Replay mode. */
	readonly isReplay = $derived(this.mode === 'replay');

	/** 1-based step number within the current phase (required or optional). */
	readonly phaseStepNumber = $derived.by(() => {
		const step = this.currentStep;
		if (!step) return 0;
		if (step.phase === 'required') {
			return this.currentStepIndex + 1;
		}
		return this.currentStepIndex - FIRST_OPTIONAL_STEP_INDEX + 1;
	});

	/** Total number of steps in the current phase (required or optional). */
	readonly phaseTotalSteps = $derived.by(() => {
		const step = this.currentStep;
		if (!step) return 0;
		return step.phase === 'required'
			? REQUIRED_ONBOARDING_STEPS.length
			: OPTIONAL_ONBOARDING_STEPS.length;
	});

	/** True when the user can navigate backward to a previous step in the current phase. */
	readonly canGoBack = $derived.by(() => {
		if (this.mode === 'idle') return false;
		if (this.currentStepIndex <= 0) return false;
		// Do not step back into the required phase after it was already completed during first-time onboarding.
		if (this.mode === 'onboarding' && this.currentStepIndex === FIRST_OPTIONAL_STEP_INDEX) {
			return false;
		}
		return true;
	});

	/** Registers WorkspaceChrome dialog controls (Settings) for tour coordination. */
	registerChromeBridge(bridge: ChromeTourBridge): () => void {
		this.chromeBridge = bridge;
		return () => {
			if (this.chromeBridge === bridge) {
				this.chromeBridge = null;
			}
		};
	}

	/**
	 * Registers the active `/projects/[projectId]` workspace bridge so the tour
	 * can switch tabs and open/close the real `RequestFormDialog`.
	 */
	registerProjectBridge(bridge: ProjectTourBridge): () => void {
		this.projectBridge = bridge;
		return () => {
			if (this.projectBridge === bridge) {
				this.projectBridge = null;
				if (this.active && this.activeProjectId === bridge.projectId) {
					this.closeLocally();
				}
			}
		};
	}

	/** Overrides the persistence callback in isolated unit tests. */
	setSyncHandlerForTests(fn: OnboardingSyncFn | null): void {
		this.syncFn = fn;
	}

	/**
	 * Evaluates whether the tour should auto-launch, resume, or start a pending
	 * replay when a project workspace finishes loading.
	 *
	 * @param params - Active project metadata and authenticated user.
	 */
	evaluateProjectEntry(params: {
		projectId: string;
		archived: boolean;
		user: AuthenticatedUser | null;
	}): void {
		const { projectId, archived, user } = params;

		if (!user || user.global_role !== 'client') {
			this.pendingReplay = false;
			if (this.active) {
				this.closeLocally();
			}
			return;
		}

		// Never auto-launch or replay on archived read-only projects where + New Request is disabled.
		if (archived) {
			if (this.active && this.activeProjectId === projectId) {
				this.closeLocally();
			}
			return;
		}

		// Honor an explicit pending Replay request navigated from `/` or another view.
		if (this.pendingReplay) {
			this.pendingReplay = false;
			this.startReplay(projectId);
			return;
		}

		if (!isClientOnboardingIncomplete(user)) {
			return;
		}

		// Already running for this project — do not restart or overwrite local progress.
		if (this.mode === 'onboarding' && this.activeProjectId === projectId) {
			return;
		}

		const resumeIndex = resolveResumeStepIndex(user.onboarding?.current_step);
		this.mode = 'onboarding';
		this.activeProjectId = projectId;
		this.currentStepIndex = resumeIndex;
		this.completionError = null;
		this.savingCompletion = false;
		this.applyStepEnvironment(ONBOARDING_STEPS[resumeIndex]);
		void this.persistStepProgress(ONBOARDING_STEPS[resumeIndex]);
	}

	/**
	 * Starts a non-destructive manual Replay from Step 1 on the active project.
	 * Never downgrades persisted `completed` status on the backend.
	 *
	 * @param projectId - Active non-archived project UUID.
	 */
	startReplay(projectId: string): void {
		this.pendingReplay = false;
		this.chromeBridge?.setSettingsOpen(false);
		this.mode = 'replay';
		this.activeProjectId = projectId;
		this.currentStepIndex = 0;
		this.completionError = null;
		this.savingCompletion = false;
		this.applyStepEnvironment(ONBOARDING_STEPS[0]);
	}

	/**
	 * Queues a Replay to start immediately once navigation reaches an active
	 * project workspace.
	 */
	queueReplay(): void {
		this.pendingReplay = true;
	}

	/**
	 * Advances to the next step. On the final required step during first-time
	 * onboarding, persists `status: 'completed'` before transitioning into the
	 * optional steps so completion is durably locked even if the browser closes.
	 */
	async next(): Promise<void> {
		if (this.mode === 'idle' || this.savingCompletion) {
			return;
		}

		const step = this.currentStep;
		if (!step) {
			this.finishTour();
			return;
		}

		// Completing the final required step locks onboarding completion in PostgreSQL.
		if (this.mode === 'onboarding' && this.currentStepIndex === LAST_REQUIRED_STEP_INDEX) {
			const saved = await this.persistRequiredCompletion();
			if (!saved) {
				return;
			}
			if (FIRST_OPTIONAL_STEP_INDEX >= 0) {
				this.goToStepIndex(FIRST_OPTIONAL_STEP_INDEX, false);
			} else {
				this.finishTour();
			}
			return;
		}

		const nextIndex = this.currentStepIndex + 1;
		if (nextIndex >= ONBOARDING_STEPS.length) {
			this.finishTour();
			return;
		}

		this.goToStepIndex(nextIndex, this.mode === 'onboarding');
	}

	/** Moves backward by one step when permitted in the current phase. */
	back(): void {
		if (!this.canGoBack || this.savingCompletion) {
			return;
		}
		this.completionError = null;
		this.goToStepIndex(this.currentStepIndex - 1, this.mode === 'onboarding');
	}

	/**
	 * Skips the current optional step (strictly no-op during mandatory required
	 * steps on first-time onboarding).
	 */
	skipOptionalStep(): void {
		if (this.mode === 'idle' || this.isMandatoryPhase || this.savingCompletion) {
			return;
		}
		const nextIndex = this.currentStepIndex + 1;
		if (nextIndex >= ONBOARDING_STEPS.length) {
			this.finishTour();
			return;
		}
		this.goToStepIndex(nextIndex, false);
	}

	/**
	 * Dismisses the tour cleanly when allowed (during optional steps or manual
	 * Replay). Strictly ignored during first-time mandatory required steps.
	 */
	dismiss(): void {
		if (this.mode === 'idle' || this.isMandatoryPhase || this.savingCompletion) {
			return;
		}
		this.finishTour();
	}

	/** Retries persisting final required-phase completion after a transient failure. */
	async retrySaveCompletion(): Promise<void> {
		if (this.mode !== 'onboarding' || this.currentStepIndex !== LAST_REQUIRED_STEP_INDEX) {
			return;
		}
		await this.next();
	}

	/**
	 * Called when the user clicks the real `+ New Request` button while spotlighted
	 * on `new_request_button` so the tour seamlessly advances into `request_type`.
	 */
	notifyRequestFormOpened(): void {
		if (this.active && this.currentStep?.id === 'new_request_button') {
			const nextIndex = this.currentStepIndex + 1;
			if (nextIndex < ONBOARDING_STEPS.length) {
				this.goToStepIndex(nextIndex, this.mode === 'onboarding');
			}
		}
	}

	/**
	 * Called when the user submits a genuine request from `RequestFormDialog`
	 * during the guided form steps so the tour advances automatically to the
	 * Kanban board step without double-opening the dialog.
	 */
	notifyRequestCreated(): void {
		if (!this.active || !this.currentStep) {
			return;
		}
		if (this.currentStep.requiredDialog === 'request-form') {
			const boardIndex = ONBOARDING_STEPS.findIndex((s) => s.id === 'kanban_board');
			if (boardIndex >= 0) {
				this.goToStepIndex(boardIndex, this.mode === 'onboarding');
			}
		}
	}

	/**
	 * Pauses the tour immediately when the hosting project becomes unavailable
	 * (e.g., live `project.access_revoked` WebSocket event) without altering
	 * backend onboarding status.
	 */
	pauseForContextExit(): void {
		this.closeLocally();
	}

	/** Closes the tour overlay and any dialog opened by the tour itself. */
	private finishTour(): void {
		this.closeLocally();
	}

	/** Tears down active UI overlays cleanly while leaving user data untouched. */
	private closeLocally(): void {
		if (this.tourManagedDialog === 'request-form') {
			this.projectBridge?.setRequestFormOpen(false);
		} else if (this.tourManagedDialog === 'settings') {
			this.chromeBridge?.setSettingsOpen(false);
		}
		this.tourManagedDialog = null;
		this.mode = 'idle';
		this.activeProjectId = null;
		this.completionError = null;
		this.savingCompletion = false;
	}

	/** Transitions to target step index, prepares real UI state, and syncs progress. */
	private goToStepIndex(index: number, persistProgress: boolean): void {
		const target = ONBOARDING_STEPS[index];
		if (!target) {
			this.finishTour();
			return;
		}
		this.currentStepIndex = index;
		this.completionError = null;
		this.applyStepEnvironment(target);
		if (persistProgress && target.phase === 'required') {
			void this.persistStepProgress(target);
		}
	}

	/** Switches workspace tabs and opens/closes guided dialogs to match step requirements. */
	private applyStepEnvironment(step: OnboardingStepDefinition): void {
		if (step.requiredTab) {
			this.projectBridge?.setActiveTab(step.requiredTab);
		}

		const desiredDialog = step.requiredDialog ?? null;
		if (desiredDialog === 'request-form') {
			if (this.tourManagedDialog === 'settings') {
				this.chromeBridge?.setSettingsOpen(false);
			}
			this.projectBridge?.setRequestFormOpen(true);
			this.tourManagedDialog = 'request-form';
		} else if (desiredDialog === 'settings') {
			if (this.tourManagedDialog === 'request-form') {
				this.projectBridge?.setRequestFormOpen(false);
			}
			this.chromeBridge?.setSettingsOpen(true);
			this.tourManagedDialog = 'settings';
		} else {
			if (this.tourManagedDialog === 'request-form') {
				this.projectBridge?.setRequestFormOpen(false);
			} else if (this.tourManagedDialog === 'settings') {
				this.chromeBridge?.setSettingsOpen(false);
			}
			this.tourManagedDialog = null;
		}
	}

	/** Best-effort background sync of required step progress to PostgreSQL. */
	private async persistStepProgress(step: OnboardingStepDefinition): Promise<void> {
		if (this.mode !== 'onboarding' || step.phase !== 'required') {
			return;
		}
		if (this.lastPersistedStepId === step.id && authStore.user?.onboarding?.status === 'in_progress') {
			return;
		}
		this.lastPersistedStepId = step.id;
		try {
			await this.runSync({
				status: 'in_progress',
				current_step: step.id,
				tour_version: CURRENT_TOUR_VERSION
			});
		} catch {
			// Non-blocking: local tour continues smoothly; next step or completion will retry.
			if (this.lastPersistedStepId === step.id) {
				this.lastPersistedStepId = null;
			}
		}
	}

	/** Durably persists completion of all required onboarding steps to PostgreSQL. */
	private async persistRequiredCompletion(): Promise<boolean> {
		this.savingCompletion = true;
		this.completionError = null;
		try {
			await this.runSync({
				status: 'completed',
				current_step: null,
				tour_version: CURRENT_TOUR_VERSION
			});
			this.lastPersistedStepId = null;
			return true;
		} catch {
			this.completionError =
				"We couldn't save your progress just now. Please check your connection and try again.";
			return false;
		} finally {
			this.savingCompletion = false;
		}
	}

	/** Invokes the configured persistence handler (defaulting to authStore.updateOnboarding). */
	private async runSync(payload: UpdateOnboardingRequest): Promise<AuthenticatedUser> {
		if (this.syncFn) {
			return this.syncFn(payload);
		}
		return authStore.updateOnboarding(payload);
	}

	/** Resets all state back to initial defaults on sign-out or between unit tests. */
	resetForTests(): void {
		this.mode = 'idle';
		this.currentStepIndex = 0;
		this.pendingReplay = false;
		this.savingCompletion = false;
		this.completionError = null;
		this.activeProjectId = null;
		this.tourManagedDialog = null;
		this.projectBridge = null;
		this.chromeBridge = null;
		this.syncFn = null;
		this.lastPersistedStepId = null;
	}
}

/** Singleton reactive client onboarding tour store for Reqora. */
export const onboardingStore = new OnboardingStore();
