import { cleanup, render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import ServerWakeupScreen from './ServerWakeupScreen.svelte';

describe('ServerWakeupScreen', () => {
	afterEach(() => {
		cleanup();
	});

	it('renders monochrome PageLoader with calm jargon-free status copy during waking phase', () => {
		const { container } = render(ServerWakeupScreen, {
			props: {
				phase: 'waking',
				statusMessage: 'Preparing your workspace…'
			}
		});

		const loader = screen.getByRole('status', { name: 'Preparing your workspace…' });
		expect(loader).toHaveAttribute('aria-busy', 'true');
		expect(container.querySelector('[data-slot="reqora-logo"]')).not.toBeNull();
		expect(container.querySelector('.reqora-loader-bar')).not.toBeNull();
		expect(screen.getByText('Preparing your workspace…')).toBeInTheDocument();
		expect(screen.queryByRole('button', { name: /try again/i })).toBeNull();
	});

	it('renders calm connection-unavailable card with Try Again action in error phase', async () => {
		const user = userEvent.setup();
		const onRetry = vi.fn();

		render(ServerWakeupScreen, {
			props: {
				phase: 'error',
				errorMessage: "We couldn't connect right now. Please try again in a moment.",
				onRetry
			}
		});

		expect(screen.getByRole('heading', { name: 'Connection unavailable' })).toBeInTheDocument();
		expect(
			screen.getByText("We couldn't connect right now. Please try again in a moment.")
		).toBeInTheDocument();

		const retryBtn = screen.getByRole('button', { name: /try again/i });
		await user.click(retryBtn);
		expect(onRetry).toHaveBeenCalledTimes(1);
	});
});
