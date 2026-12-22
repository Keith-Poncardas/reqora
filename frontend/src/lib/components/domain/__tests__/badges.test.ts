import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import StatusBadge from '../StatusBadge.svelte';
import RequestTypeBadge from '../RequestTypeBadge.svelte';
import { badgeVariants } from '$lib/components/ui/badge';
import { cn } from '$lib/utils';
import {
	REQUEST_STATUSES,
	REQUEST_STATUS_LABELS,
	REQUEST_TYPES,
	REQUEST_TYPE_LABELS
} from '$lib/types/domain';

describe('StatusBadge & RequestTypeBadge', () => {
	it('preserves Reqora typography scale utilities alongside text color classes in cn() and badges', () => {
		expect(cn('text-caption', 'text-muted-foreground')).toContain('text-caption');
		expect(cn('text-caption', 'text-[var(--status-submitted-text)]')).toContain('text-caption');
		expect(cn('text-body-sm', 'text-foreground')).toContain('text-body-sm');
		expect(badgeVariants({ variant: 'outline' })).toContain('text-caption');

		const { container: statusContainer } = render(StatusBadge, { props: { status: 'submitted' } });
		expect(statusContainer.querySelector('[data-slot="status-badge"]')).toHaveClass('text-caption');

		const { container: typeContainer } = render(RequestTypeBadge, {
			props: { type: 'bug_report' }
		});
		expect(typeContainer.querySelector('[data-slot="request-type-badge"]')).toHaveClass(
			'text-caption'
		);
	});

	it('renders all 6 finalized Kanban workflow statuses with human-readable labels', () => {
		expect(REQUEST_STATUSES).toHaveLength(6);

		for (const status of REQUEST_STATUSES) {
			const { unmount } = render(StatusBadge, { props: { status } });
			expect(screen.getByText(REQUEST_STATUS_LABELS[status])).toBeInTheDocument();
			unmount();
		}
	});

	it('renders all 6 canonical client request types with neutral bordered chips', () => {
		expect(REQUEST_TYPES).toHaveLength(6);

		for (const type of REQUEST_TYPES) {
			const { container, unmount } = render(RequestTypeBadge, { props: { type } });
			expect(screen.getByText(REQUEST_TYPE_LABELS[type])).toBeInTheDocument();
			expect(container.querySelector('svg')).not.toBeNull();
			unmount();
		}
	});

	it('contains zero priority or urgency labels anywhere in canonical domain metadata', () => {
		const allLabels = [
			...Object.values(REQUEST_STATUS_LABELS),
			...Object.values(REQUEST_TYPE_LABELS)
		].join(' ');
		expect(allLabels).not.toMatch(/priority|urgent|asap|severity/i);
	});
});
