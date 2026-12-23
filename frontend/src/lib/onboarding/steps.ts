/**
 * Maintainable declarative registry for Reqora's interactive client guided
 * onboarding tour (FEAT-009).
 *
 * Adding a new guided step in a future release requires only appending a step
 * definition here and placing a matching `data-tour="<key>"` attribute on the
 * target UI element — no changes to the spotlight engine are required.
 *
 * Hard Domain Invariants:
 * - Zero priority or urgency controls or wording.
 * - Zero password or custom profile/avatar editing instructions.
 * - Plain, friendly English suitable for non-technical clients.
 */

/** Current tour schema version stored in `users.onboarding_tour_version`. */
export const CURRENT_TOUR_VERSION = 1;

/** Lifecycle phase of a guided onboarding step. */
export type OnboardingStepPhase = 'required' | 'optional';

/** Managed dialog surface that a step expects to be open or closed. */
export type OnboardingManagedDialog = 'request-form' | 'settings' | null;

/** Preferred desktop tooltip placement relative to the spotlight target. */
export type OnboardingTooltipPlacement = 'bottom' | 'top' | 'right' | 'left';

/** Declarative definition for a single interactive client onboarding step. */
export interface OnboardingStepDefinition {
	/** Stable snake_case identifier persisted in `users.onboarding_current_step`. */
	readonly id: string;
	/** Whether the step is mandatory (non-skippable) or optional (individually skippable). */
	readonly phase: OnboardingStepPhase;
	/** Short, natural-English heading displayed on the instruction card. */
	readonly title: string;
	/** Clear explanation of what the highlighted element is and what it is used for. */
	readonly summary: string;
	/** Optional mobile-specific explanation when the spotlight target differs on smaller screens. */
	readonly mobileSummary?: string;
	/** Concrete instruction telling the client what to do on this step. */
	readonly actionHint: string;
	/** Brief explanation of what happens after completing the action. */
	readonly outcome: string;
	/** Ordered desktop CSS selectors tried in priority order until a visible element matches. */
	readonly targetSelectors: readonly string[];
	/** Optional ordered mobile/tablet CSS selectors used when viewport width < 1024px. */
	readonly mobileTargetSelectors?: readonly string[];
	/** Preferred desktop card placement around the highlighted element. */
	readonly preferredPlacement: OnboardingTooltipPlacement;
	/** Workspace tab that should be active for this step. */
	readonly requiredTab?: 'board' | 'chat';
	/** Managed modal that should be open (or explicitly closed when null) for this step. */
	readonly requiredDialog?: OnboardingManagedDialog;
	/** Allows direct pointer/keyboard interaction with the spotlighted element itself. */
	readonly allowTargetInteraction?: boolean;
	/** Optional custom label for the primary Next / Advance button. */
	readonly nextLabel?: string;
}

/**
 * Ordered list of all guided onboarding steps (required core workflow first,
 * followed by individually skippable optional preference steps).
 */
export const ONBOARDING_STEPS: readonly OnboardingStepDefinition[] = [
	{
		id: 'workspace_overview',
		phase: 'required',
		title: 'Welcome to your project workspace',
		summary:
			'This header shows the project you are currently viewing. Everything you need to send requests, follow progress, and message your team is right here.',
		actionHint: 'Take a quick look around, then click Next to start your walkthrough.',
		outcome: 'We will guide you through each core part of your workspace one step at a time.',
		targetSelectors: ['[data-tour="workspace-header"]'],
		preferredPlacement: 'bottom'
	},
	{
		id: 'navigation',
		phase: 'required',
		title: 'Move between projects and views',
		summary:
			'Use the Projects list on the left to switch between projects your team has shared with you, and use the Board and Chat tabs at the top to switch between requests and messages.',
		mobileSummary:
			'Tap the menu button in the top-left corner anytime to switch projects or open your account menu, and use the Board and Chat buttons below the header to switch views.',
		actionHint: 'Remember where your navigation controls are, then click Next.',
		outcome: 'Next, we will walk through creating a project request together.',
		targetSelectors: ['[data-tour="sidebar-projects"]', '[data-tour="workspace-tabs"]'],
		mobileTargetSelectors: ['[data-tour="mobile-nav-trigger"]', '[data-tour="mobile-workspace-tabs"]'],
		preferredPlacement: 'right'
	},
	{
		id: 'new_request_button',
		phase: 'required',
		title: 'Start a new request',
		summary:
			'The New Request button opens the form where you can report a problem, ask for a new feature, or share an improvement idea with your developer team.',
		actionHint: 'Click New Request now, or click Open Form & Continue below.',
		outcome: 'The request form will open so we can walk through each field step by step.',
		targetSelectors: ['[data-tour="new-request-button"]'],
		preferredPlacement: 'bottom',
		requiredTab: 'board',
		requiredDialog: null,
		allowTargetInteraction: true,
		nextLabel: 'Open Form & Continue'
	},
	{
		id: 'request_type',
		phase: 'required',
		title: 'Choose the type of request',
		summary:
			'These six options tell your team what kind of help you need — Bug Report, Feature Request, Quick Fix, Improvement, General Concern, or Other. Hover or click the ? icon beside Request type anytime for a simple explanation of each option.',
		actionHint: 'Pick the option that fits best (or keep the current selection), then click Next.',
		outcome: 'Your chosen type appears as a clear label on your request so your team knows how to help right away.',
		targetSelectors: ['[data-tour="request-form-type"]'],
		preferredPlacement: 'bottom',
		requiredTab: 'board',
		requiredDialog: 'request-form',
		allowTargetInteraction: true
	},
	{
		id: 'request_title',
		phase: 'required',
		title: 'Write a short, clear title',
		summary: 'The Title is the short headline that appears on your request card on the project board.',
		actionHint:
			'When sending a request, type a brief summary like "Checkout button not responding", or click Next to continue.',
		outcome: 'A clear title makes it easy for both you and your team to spot your request at a glance.',
		targetSelectors: ['[data-tour="request-form-title"]'],
		preferredPlacement: 'bottom',
		requiredTab: 'board',
		requiredDialog: 'request-form',
		allowTargetInteraction: true
	},
	{
		id: 'request_description',
		phase: 'required',
		title: 'Describe what you need',
		summary:
			'Use the Description editor to explain what happened or what you would like built. Use the simple formatting buttons at the top to add headings, bold text, lists, or links — your text updates visually as you write.',
		actionHint: 'Review the Description editor and formatting buttons, then click Next.',
		outcome: 'Clear details help your developer team understand your request faster with fewer follow-up questions.',
		targetSelectors: ['[data-tour="request-form-description"]'],
		preferredPlacement: 'top',
		requiredTab: 'board',
		requiredDialog: 'request-form',
		allowTargetInteraction: true
	},
	{
		id: 'request_reference_url',
		phase: 'required',
		title: 'Include a web link (optional)',
		summary:
			'If your request is about a specific web page, you can paste its web address here. This field is completely optional.',
		actionHint: 'Leave this blank unless you have a page link to share, then click Next.',
		outcome: 'Your team can open that link straight from your request to see the exact page you mean.',
		targetSelectors: ['[data-tour="request-form-reference-url"]'],
		preferredPlacement: 'top',
		requiredTab: 'board',
		requiredDialog: 'request-form',
		allowTargetInteraction: true
	},
	{
		id: 'request_submit',
		phase: 'required',
		title: 'Submit when you are ready',
		summary:
			'Clicking Submit Request sends your request straight to the project board and notifies your developer team.',
		actionHint:
			'If you entered a real request, click Submit Request now. Otherwise, click Got it, Next below to close the form without sending a test request.',
		outcome: 'Submitted requests immediately appear in the Submitted column so you can follow their progress.',
		targetSelectors: ['[data-tour="request-form-submit"]'],
		preferredPlacement: 'top',
		requiredTab: 'board',
		requiredDialog: 'request-form',
		allowTargetInteraction: true,
		nextLabel: 'Got it, Next'
	},
	{
		id: 'kanban_board',
		phase: 'required',
		title: 'Track progress on your project board',
		summary:
			'Your project board groups every request into six clear stages — Submitted, Under Review, In Progress, Ready for Testing, Completed, and Declined. Use the type buttons at the top to filter the board.',
		actionHint: 'Take a look at the board and filter buttons, then click Next.',
		outcome: 'As your developer team updates each request, cards move automatically in real time.',
		targetSelectors: ['[data-tour="kanban-board-area"]'],
		preferredPlacement: 'top',
		requiredTab: 'board',
		requiredDialog: null
	},
	{
		id: 'request_details_and_comments',
		phase: 'required',
		title: 'Check updates, edit, or leave comments',
		summary:
			'Click any request card to view its full details, read status notes (including why a request was declined), or leave comments to clarify details. While your own request is still Submitted, you can edit or withdraw it there.',
		actionHint: 'Remember that clicking any request card opens its details and comments, then click Next.',
		outcome: 'Every question, answer, and update stays neatly organized inside that specific request.',
		targetSelectors: [
			'[data-tour="kanban-card"]',
			'[data-tour="kanban-column-submitted"]',
			'[data-tour="requests-empty-state"]',
			'[data-tour="kanban-board-area"]'
		],
		preferredPlacement: 'right',
		requiredTab: 'board',
		requiredDialog: null
	},
	{
		id: 'project_chat',
		phase: 'required',
		title: 'Message your team in Project Chat',
		summary:
			'The Chat tab opens a shared conversation room for everyone in this project — ideal for quick check-ins and general discussions.',
		actionHint: 'Remember where the Chat tab is (a small dot appears when new messages arrive), then click Next.',
		outcome: 'Messages update live so you and your team stay aligned in one place.',
		targetSelectors: ['[data-tour="workspace-tab-chat"]', '[data-tour="mobile-workspace-tab-chat"]'],
		mobileTargetSelectors: [
			'[data-tour="mobile-workspace-tab-chat"]',
			'[data-tour="workspace-tab-chat"]'
		],
		preferredPlacement: 'bottom',
		requiredTab: 'board',
		requiredDialog: null
	},
	{
		id: 'notifications_bell',
		phase: 'required',
		title: 'Stay updated with Notifications',
		summary:
			'The Notifications bell collects alerts whenever a request changes status, someone leaves a comment, or a new team message arrives. Clicking any alert jumps straight to it.',
		actionHint: 'Click Finish Core Guide below to complete the required onboarding steps.',
		outcome:
			'Your required onboarding will be saved as complete, followed by two optional tips you can view or skip.',
		targetSelectors: ['[data-tour="notifications-bell"]'],
		preferredPlacement: 'bottom',
		requiredTab: 'board',
		requiredDialog: null,
		nextLabel: 'Finish Core Guide'
	},
	{
		id: 'optional_appearance',
		phase: 'optional',
		title: 'Switch Light, Dark, or System look',
		summary:
			'Open your account menu in the bottom-left corner anytime to switch between Light, Dark, or your device System appearance.',
		mobileSummary:
			'Tap the menu button in the top-left corner and open your account menu at the bottom to switch between Light, Dark, or System appearance anytime.',
		actionHint: 'Click Next to check notification settings, or click Skip step to move on.',
		outcome: 'Your chosen appearance is remembered automatically on future visits.',
		targetSelectors: ['[data-tour="sidebar-account-trigger"]'],
		mobileTargetSelectors: ['[data-tour="mobile-nav-trigger"]'],
		preferredPlacement: 'right',
		requiredTab: 'board',
		requiredDialog: null
	},
	{
		id: 'optional_settings',
		phase: 'optional',
		title: 'Notification settings & replaying this guide',
		summary:
			'Inside Settings you can turn email alerts or notification sounds on or off, view your connected Google account info, and click Replay Guided Tour anytime you want a refresher.',
		actionHint: 'Review your preferences, then click Finish Tour (or Skip step) to close Settings.',
		outcome: 'Settings will close cleanly and your workspace is ready to use.',
		targetSelectors: ['[data-tour="settings-notifications"]', '[data-tour="settings-dialog-content"]'],
		preferredPlacement: 'right',
		requiredTab: 'board',
		requiredDialog: 'settings',
		allowTargetInteraction: true,
		nextLabel: 'Finish Tour'
	}
] as const;

/** All required (non-skippable) steps in display order. */
export const REQUIRED_ONBOARDING_STEPS: readonly OnboardingStepDefinition[] = ONBOARDING_STEPS.filter(
	(s) => s.phase === 'required'
);

/** All optional (individually skippable) steps in display order. */
export const OPTIONAL_ONBOARDING_STEPS: readonly OnboardingStepDefinition[] = ONBOARDING_STEPS.filter(
	(s) => s.phase === 'optional'
);

/** Index of the final required step inside {@link ONBOARDING_STEPS}. */
export const LAST_REQUIRED_STEP_INDEX = ONBOARDING_STEPS.reduce(
	(last, step, idx) => (step.phase === 'required' ? idx : last),
	-1
);

/** Index of the first optional step inside {@link ONBOARDING_STEPS} (or -1 if none). */
export const FIRST_OPTIONAL_STEP_INDEX = ONBOARDING_STEPS.findIndex(
	(step) => step.phase === 'optional'
);

/**
 * Resolves the index of a persisted required step ID for cross-session resume.
 * Falls back to `0` if the stored step ID is null, unknown, or belongs to an
 * optional step so future releases that rename steps never break resume.
 *
 * @param stepId - Persisted `onboarding.current_step` from backend, if any.
 * @returns Zero-based index inside {@link ONBOARDING_STEPS}.
 */
export function resolveResumeStepIndex(stepId: string | null | undefined): number {
	if (!stepId) {
		return 0;
	}
	const idx = ONBOARDING_STEPS.findIndex((s) => s.id === stepId && s.phase === 'required');
	return idx >= 0 ? idx : 0;
}
