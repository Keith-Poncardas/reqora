import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import ReqoraLogo from '../ReqoraLogo.svelte';

describe('ReqoraLogo', () => {
	it('renders the custom 24x24 geometric R monogram with wordmark by default', () => {
		const { container } = render(ReqoraLogo);

		expect(screen.getByText('Reqora')).toBeInTheDocument();
		const svg = container.querySelector('svg');
		expect(svg).not.toBeNull();
		expect(svg).toHaveAttribute('viewBox', '0 0 24 24');
		expect(svg).toHaveAttribute('aria-hidden', 'true');

		const rect = svg?.querySelector('rect');
		expect(rect).toHaveAttribute('width', '20');
		expect(rect).toHaveAttribute('height', '20');
		expect(rect).toHaveAttribute('rx', '5');
		expect(svg?.querySelector('path')).not.toBeNull();
	});

	it('exposes accessible img semantics when rendered icon-only', () => {
		render(ReqoraLogo, { props: { size: 20, showWordmark: false } });

		expect(screen.queryByText('Reqora')).not.toBeInTheDocument();
		const icon = screen.getByRole('img', { name: 'Reqora' });
		expect(icon).toHaveAttribute('width', '20');
		expect(icon).toHaveAttribute('height', '20');
	});
});
