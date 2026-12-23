import { describe, expect, it } from 'vitest';
import {
	CURRENT_TOUR_VERSION,
	FIRST_OPTIONAL_STEP_INDEX,
	LAST_REQUIRED_STEP_INDEX,
	ONBOARDING_STEPS,
	OPTIONAL_ONBOARDING_STEPS,
	REQUIRED_ONBOARDING_STEPS,
	resolveResumeStepIndex
} from './steps';

describe('client onboarding step registry', () => {
	it('defines valid, unique snake_case step IDs matching PostgreSQL constraints', () => {
		const seen = new Set<string>();
		expect(CURRENT_TOUR_VERSION).toBeGreaterThanOrEqual(1);
		expect(REQUIRED_ONBOARDING_STEPS.length).toBeGreaterThanOrEqual(10);
		expect(OPTIONAL_ONBOARDING_STEPS.length).toBeGreaterThanOrEqual(2);

		for (const step of ONBOARDING_STEPS) {
			expect(step.id).toMatch(/^[a-z0-9_]{1,64}$/);
			expect(seen.has(step.id)).toBe(false);
			seen.add(step.id);
			expect(step.title.trim().length).toBeGreaterThan(0);
			expect(step.summary.trim().length).toBeGreaterThan(0);
			expect(step.actionHint.trim().length).toBeGreaterThan(0);
			expect(step.outcome.trim().length).toBeGreaterThan(0);
			expect(step.targetSelectors.length).toBeGreaterThan(0);
		}
	});

	it('places all required steps contiguously before optional steps', () => {
		expect(LAST_REQUIRED_STEP_INDEX).toBe(REQUIRED_ONBOARDING_STEPS.length - 1);
		expect(FIRST_OPTIONAL_STEP_INDEX).toBe(REQUIRED_ONBOARDING_STEPS.length);

		for (let i = 0; i <= LAST_REQUIRED_STEP_INDEX; i++) {
			expect(ONBOARDING_STEPS[i].phase).toBe('required');
		}
		for (let i = FIRST_OPTIONAL_STEP_INDEX; i < ONBOARDING_STEPS.length; i++) {
			expect(ONBOARDING_STEPS[i].phase).toBe('optional');
		}
	});

	it('strictly preserves Reqora invariants (zero priority, urgency, password, or avatar upload copy)', () => {
		const forbidden = /\b(priority|urgency|urgent|password|upload.*avatar|edit.*profile)\b/i;
		for (const step of ONBOARDING_STEPS) {
			const combined = [
				step.title,
				step.summary,
				step.mobileSummary ?? '',
				step.actionHint,
				step.outcome
			].join(' ');
			expect(combined).not.toMatch(forbidden);
		}
	});

	it('resolves resume indices for persisted required steps and falls back safely for unknown or optional IDs', () => {
		expect(resolveResumeStepIndex(null)).toBe(0);
		expect(resolveResumeStepIndex(undefined)).toBe(0);
		expect(resolveResumeStepIndex('nonexistent_old_step')).toBe(0);
		expect(resolveResumeStepIndex('optional_appearance')).toBe(0);

		const titleIdx = ONBOARDING_STEPS.findIndex((s) => s.id === 'request_title');
		expect(resolveResumeStepIndex('request_title')).toBe(titleIdx);
	});
});
