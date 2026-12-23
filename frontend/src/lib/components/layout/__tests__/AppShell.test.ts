import { tick } from 'svelte';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import AppShell from '../AppShell.svelte';
import ConnectionBanner from '../ConnectionBanner.svelte';
import ThemeSwitcher from '../ThemeSwitcher.svelte';
import { themeStore } from '$lib/stores/theme.svelte';

describe('AppShell, ConnectionBanner & ThemeSwitcher', () => {
	beforeEach(() => {
		window.localStorage.clear();
		document.documentElement.classList.remove('dark');
		themeStore.setTheme('light');
	});

	it('renders semantic landmarks and persists desktop sidebar collapse preference', async () => {
		const { container } = render(AppShell, {
			props: {
				title: 'Inventory System',
				projects: [
					{ id: 'p-1', name: 'Inventory System', archived: false },
					{ id: 'p-2', name: 'Legacy Billing', archived: true }
				],
				activeProjectId: 'p-1',
				unreadNotificationsCount: 12,
				onOpenNotifications: vi.fn()
			}
		});

		expect(screen.getByRole('heading', { level: 1, name: 'Inventory System' })).toBeInTheDocument();
		expect(screen.getByRole('main')).toHaveAttribute('id', 'main-content');
		expect(screen.getByText('Skip to main content')).toBeInTheDocument();
		expect(screen.getByText('9+')).toBeInTheDocument();

		const aside = container.querySelector('[data-slot="desktop-sidebar"]');
		expect(aside).toHaveAttribute('data-collapsed', 'false');

		const collapseButton = screen.getByRole('button', { name: 'Collapse sidebar' });
		await fireEvent.click(collapseButton);

		expect(aside).toHaveAttribute('data-collapsed', 'true');
		expect(window.localStorage.getItem('reqora-sidebar-collapsed')).toBe('true');
		expect(screen.getByRole('button', { name: 'Expand sidebar' })).toBeInTheDocument();
	});

	it('enforces RBAC visibility for Pending Access Requests and Owner-only Audit Logs', () => {
		const { unmount: unmountClient } = render(AppShell, {
			props: {
				title: 'Client Project',
				user: { name: 'Alex Client', email: 'alex@example.com', role: 'client' },
				pendingApprovalsCount: 3
			}
		});
		expect(screen.queryByText('Access Requests')).not.toBeInTheDocument();
		expect(screen.queryByText('Audit Logs')).not.toBeInTheDocument();
		unmountClient();

		const { unmount: unmountDev } = render(AppShell, {
			props: {
				title: 'Dev Project',
				user: { name: 'Maya Dev', email: 'maya@example.com', role: 'developer' },
				pendingApprovalsCount: 2
			}
		});
		expect(screen.getByText('Access Requests')).toBeInTheDocument();
		expect(screen.queryByText('Audit Logs')).not.toBeInTheDocument();
		unmountDev();

		render(AppShell, {
			props: {
				title: 'Owner Project',
				user: { name: 'Sam Owner', email: 'sam@example.com', role: 'owner' },
				pendingApprovalsCount: 4
			}
		});
		expect(screen.getByText('Access Requests')).toBeInTheDocument();
		expect(screen.getByText('Audit Logs')).toBeInTheDocument();
	});

	it('shows archived read-only state and disables primary CTA when project is archived', () => {
		const onPrimaryAction = vi.fn();
		render(AppShell, {
			props: {
				title: 'Archived Portal',
				archived: true,
				primaryActionLabel: 'New Request',
				onPrimaryAction
			}
		});

		expect(screen.getByText('Archived')).toBeInTheDocument();
		expect(screen.getByText('This project is archived and read-only.')).toBeInTheDocument();
		expect(screen.getByRole('button', { name: 'New Request' })).toBeDisabled();
	});

	it('renders ConnectionBanner only when disconnected and triggers Retry when offline', async () => {
		const { container: connectedContainer } = render(ConnectionBanner, {
			props: { status: 'connected' }
		});
		expect(connectedContainer.querySelector('[data-slot="connection-banner"]')).toBeNull();

		const { unmount: unmountWaking } = render(ConnectionBanner, {
			props: { status: 'waking' }
		});
		const wakingBanner = screen.getByRole('status');
		expect(wakingBanner).toHaveAttribute('aria-live', 'polite');
		expect(wakingBanner).toHaveTextContent('Waking server / Reconnecting...');
		unmountWaking();

		const onRetry = vi.fn();
		render(ConnectionBanner, {
			props: { status: 'offline', onRetry }
		});
		const retryButton = screen.getByRole('button', { name: 'Retry' });
		await fireEvent.click(retryButton);
		expect(onRetry).toHaveBeenCalledTimes(1);
	});

	it('opens ThemeSwitcher menu on click and switches Light/Dark/System without crashing', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		render(ThemeSwitcher);

		const trigger = screen.getByRole('button', { name: /Color theme: Light/i });
		await user.click(trigger);

		expect(screen.getByText('Appearance')).toBeInTheDocument();
		const darkOption = screen.getByText('Dark').closest('[role="menuitemradio"]');
		expect(darkOption).not.toBeNull();
		await user.click(darkOption as HTMLElement);
		await tick();

		expect(themeStore.mode).toBe('dark');
		expect(document.documentElement.classList.contains('dark')).toBe(true);
		expect(window.localStorage.getItem('reqora-theme')).toBe('dark');
		expect(screen.getByRole('button', { name: /Color theme: Dark/i })).toBeInTheDocument();

		await user.click(screen.getByRole('button', { name: /Color theme: Dark/i }));
		const systemOption = screen.getByText('System').closest('[role="menuitemradio"]');
		expect(systemOption).not.toBeNull();
		await user.click(systemOption as HTMLElement);
		await tick();
		expect(themeStore.mode).toBe('system');
		expect(window.localStorage.getItem('reqora-theme')).toBe('system');
	});

	it('consolidates Settings, Theme, and Sign out into a single reusable footer popover', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const onOpenSettings = vi.fn();
		const onSignOut = vi.fn();

		const { container } = render(AppShell, {
			props: {
				title: 'Workspace',
				user: {
					name: 'Keith Owner',
					email: 'owner@reqora.test',
					avatarUrl: 'https://lh3.googleusercontent.com/a/owner',
					role: 'owner'
				},
				onOpenSettings,
				onSignOut
			}
		});

		// Footer exposes a single compact popover trigger rather than 3 separate inline buttons.
		expect(container.querySelectorAll('[data-slot="sidebar-user-menu-trigger"]')).toHaveLength(1);
		expect(container.querySelector('[data-slot="theme-switcher-trigger"]')).toBeNull();
		expect(screen.queryByRole('button', { name: 'Open settings' })).not.toBeInTheDocument();
		expect(screen.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument();

		const menuTrigger = screen.getByRole('button', { name: 'Account menu for Keith Owner' });
		await user.click(menuTrigger);
		await tick();

		const popover = document.querySelector('[data-slot="popover-content"]') as HTMLElement | null;
		expect(popover).not.toBeNull();
		expect(popover).toHaveAttribute('data-side', 'right');
		expect(popover).toHaveAttribute('data-align', 'end');
		expect(popover).toHaveTextContent('owner@reqora.test');

		// Switch theme via inline Appearance radio controls without closing the popover.
		const darkRadio = within(popover!).getByText('Dark').closest('[role="radio"]') as HTMLElement | null;
		expect(darkRadio).not.toBeNull();
		await user.click(darkRadio!);
		await tick();
		expect(themeStore.mode).toBe('dark');
		expect(document.documentElement.classList.contains('dark')).toBe(true);
		expect(darkRadio).toHaveAttribute('aria-checked', 'true');
		expect(document.querySelector('[data-slot="popover-content"]')).not.toBeNull();

		const systemRadio = within(popover!).getByText('System').closest('[role="radio"]') as HTMLElement | null;
		expect(systemRadio).not.toBeNull();
		await user.click(systemRadio!);
		await tick();
		expect(themeStore.mode).toBe('system');
		expect(systemRadio).toHaveAttribute('aria-checked', 'true');

		// Trigger Settings and verify callback fires and popover closes.
		const settingsButton = within(popover!).getByText('Settings').closest('button') as HTMLElement | null;
		expect(settingsButton).not.toBeNull();
		await user.click(settingsButton!);
		await waitFor(() => {
			expect(document.querySelector('[data-slot="popover-content"]')).toBeNull();
		});
		expect(onOpenSettings).toHaveBeenCalledTimes(1);

		// Reopen popover and trigger Sign out.
		await user.click(menuTrigger);
		await tick();
		const reopenedPopover = document.querySelector(
			'[data-slot="popover-content"]'
		) as HTMLElement | null;
		expect(reopenedPopover).not.toBeNull();

		const signOutButton = within(reopenedPopover!).getByText('Sign out').closest('button') as HTMLElement | null;
		expect(signOutButton).not.toBeNull();
		await user.click(signOutButton!);
		await waitFor(() => {
			expect(document.querySelector('[data-slot="popover-content"]')).toBeNull();
		});
		expect(onSignOut).toHaveBeenCalledTimes(1);
	});

	it('renders a single avatar popover trigger when desktop sidebar is collapsed', async () => {
		const user = userEvent.setup({ pointerEventsCheck: 0 });
		const onOpenSettings = vi.fn();
		const onSignOut = vi.fn();

		const { container } = render(AppShell, {
			props: {
				title: 'Workspace',
				user: {
					name: 'Maya Dev',
					email: 'maya@reqora.test',
					role: 'developer'
				},
				onOpenSettings,
				onSignOut
			}
		});

		await user.click(screen.getByRole('button', { name: 'Collapse sidebar' }));
		await tick();

		const aside = container.querySelector('[data-slot="desktop-sidebar"]');
		expect(aside).toHaveAttribute('data-collapsed', 'true');
		expect(aside?.querySelectorAll('[data-slot="sidebar-user-menu-trigger"]')).toHaveLength(1);
		expect(aside?.querySelector('[data-slot="theme-switcher-trigger"]')).toBeNull();

		const collapsedTrigger = screen.getByRole('button', { name: 'Account menu for Maya Dev' });
		await user.click(collapsedTrigger);
		await tick();

		const popover = document.querySelector('[data-slot="popover-content"]') as HTMLElement | null;
		expect(popover).not.toBeNull();
		expect(popover).toHaveAttribute('data-side', 'right');
		expect(popover).toHaveAttribute('data-align', 'end');
		expect(popover).toHaveTextContent('Maya Dev');
		expect(popover).toHaveTextContent('maya@reqora.test');

		const settingsButton = within(popover!).getByText('Settings').closest('button') as HTMLElement | null;
		expect(settingsButton).not.toBeNull();
		await user.click(settingsButton!);
		await waitFor(() => {
			expect(document.querySelector('[data-slot="popover-content"]')).toBeNull();
		});
		expect(onOpenSettings).toHaveBeenCalledTimes(1);
	});

	it('highlights Access Requests as active across expanded and collapsed states without affecting sibling links', async () => {
		const ownerProps = {
			title: 'Access Requests',
			user: { name: 'Sam Owner', email: 'sam@example.com', role: 'owner' as const },
			projects: [{ id: 'p-1', name: 'Inventory System', archived: false }],
			pendingApprovalsCount: 3,
			onOpenPendingApprovals: vi.fn(),
			onOpenTeam: vi.fn(),
			onOpenAuditLogs: vi.fn()
		};

		const { container, unmount } = render(AppShell, {
			props: {
				...ownerProps,
				activeAdminNav: 'approvals'
			}
		});

		const desktopSidebar = container.querySelector('[data-slot="desktop-sidebar"]') as HTMLElement;
		expect(desktopSidebar).not.toBeNull();

		const approvalsBtn = within(desktopSidebar).getByRole('button', { name: /Access Requests/i });
		const teamBtn = within(desktopSidebar).getByRole('button', { name: 'Team & Developers' });
		const auditBtn = within(desktopSidebar).getByRole('button', { name: 'Audit Logs' });
		const projectBtn = within(desktopSidebar).getByRole('button', { name: 'Inventory System' });

		expect(approvalsBtn).toHaveAttribute('aria-current', 'page');
		expect(approvalsBtn).toHaveClass('bg-muted', 'font-medium', 'text-foreground');
		expect(approvalsBtn).not.toHaveClass('text-muted-foreground');

		const countBadge = within(approvalsBtn).getByText('3');
		expect(countBadge).toHaveClass('border', 'border-border', 'bg-background', 'text-foreground');
		expect(countBadge).not.toHaveClass('bg-secondary');

		expect(teamBtn).not.toHaveAttribute('aria-current');
		expect(teamBtn).toHaveClass('text-muted-foreground');
		expect(auditBtn).not.toHaveAttribute('aria-current');
		expect(auditBtn).toHaveClass('text-muted-foreground');
		expect(projectBtn).not.toHaveAttribute('aria-current');
		expect(projectBtn).toHaveClass('text-muted-foreground');

		// Collapse desktop sidebar and confirm active state persists on the icon rail button.
		await fireEvent.click(screen.getByRole('button', { name: 'Collapse sidebar' }));
		const collapsedApprovalsBtn = within(desktopSidebar).getByRole('button', {
			name: 'Pending Access Requests'
		});
		expect(collapsedApprovalsBtn).toHaveAttribute('aria-current', 'page');
		expect(collapsedApprovalsBtn).toHaveClass('bg-muted', 'font-medium', 'text-foreground');
		expect(collapsedApprovalsBtn).not.toHaveClass('text-muted-foreground');
		unmount();

		// Switching to another admin section or project leaves Access Requests inactive.
		window.localStorage.clear();
		const { container: teamContainer, unmount: unmountTeam } = render(AppShell, {
			props: {
				...ownerProps,
				title: 'Team & Developers',
				activeAdminNav: 'team'
			}
		});
		const teamSidebar = teamContainer.querySelector('[data-slot="desktop-sidebar"]') as HTMLElement;
		const inactiveApprovals = within(teamSidebar).getByRole('button', { name: /Access Requests/i });
		const activeTeam = within(teamSidebar).getByRole('button', { name: 'Team & Developers' });
		expect(inactiveApprovals).not.toHaveAttribute('aria-current');
		expect(inactiveApprovals).toHaveClass('text-muted-foreground');
		expect(inactiveApprovals).not.toHaveClass('bg-muted');
		expect(within(inactiveApprovals).getByText('3')).toHaveClass(
			'bg-secondary',
			'text-secondary-foreground'
		);
		expect(activeTeam).toHaveAttribute('aria-current', 'page');
		expect(activeTeam).toHaveClass('bg-muted', 'font-medium', 'text-foreground');
		unmountTeam();

		const { container: projectContainer } = render(AppShell, {
			props: {
				...ownerProps,
				title: 'Inventory System',
				activeProjectId: 'p-1',
				activeAdminNav: null
			}
		});
		const projectSidebar = projectContainer.querySelector(
			'[data-slot="desktop-sidebar"]'
		) as HTMLElement;
		expect(
			within(projectSidebar).getByRole('button', { name: /Access Requests/i })
		).not.toHaveAttribute('aria-current');
		expect(
			within(projectSidebar).getByRole('button', { name: 'Inventory System' })
		).toHaveAttribute('aria-current', 'page');
	});
});
