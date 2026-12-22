<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import AlertCircle from '@lucide/svelte/icons/alert-circle';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ChevronUp from '@lucide/svelte/icons/chevron-up';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import Lock from '@lucide/svelte/icons/lock';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import ShieldCheck from '@lucide/svelte/icons/shield-check';
	import WorkspaceChrome from '$lib/components/projects/WorkspaceChrome.svelte';
	import { Avatar, AvatarFallback, AvatarImage } from '$lib/components/ui/avatar';
	import { Button } from '$lib/components/ui/button';
	import { DatePicker } from '$lib/components/ui/date-picker';
	import {
		Select,
		SelectContent,
		SelectGroup,
		SelectGroupHeading,
		SelectItem,
		SelectTrigger
	} from '$lib/components/ui/select';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import { auditLogsStore } from '$lib/stores/audit-logs.svelte';
	import { authStore } from '$lib/stores/auth.svelte';
	import { projectsStore } from '$lib/stores/projects.svelte';
	import {
		AUDIT_EVENT_TYPE_GROUPS,
		type AuditLogEntry,
		type AuditLogsFilter,
		type PlatformUser
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/** Non-empty sentinel representing the unfiltered "All ..." option in Bits UI Select. */
	const ALL_OPTION = '__all__';

	/** All canonical event codes flattened for quick membership checks. */
	const KNOWN_EVENT_TYPES = new Set<string>(
		AUDIT_EVENT_TYPE_GROUPS.flatMap((group) => [...group.events])
	);

	let eventTypeValue = $state(ALL_OPTION);
	let projectIdValue = $state(ALL_OPTION);
	let actorIdValue = $state(ALL_OPTION);
	let fromDate = $state('');
	let toDate = $state('');
	let validationError = $state<string | null>(null);

	let actors = $state<PlatformUser[]>([]);
	let expandedIds = $state<Record<string, boolean>>({});
	let hydratedOwner = $state(false);
	let lastLoadedKey = $state<string | null>(null);

	const isOwner = $derived(authStore.user?.global_role === 'owner');
	const hasActiveFilters = $derived(
		eventTypeValue !== ALL_OPTION ||
			projectIdValue !== ALL_OPTION ||
			actorIdValue !== ALL_OPTION ||
			Boolean(fromDate.trim()) ||
			Boolean(toDate.trim())
	);
	const customEventTypeOption = $derived(
		eventTypeValue !== ALL_OPTION && !KNOWN_EVENT_TYPES.has(eventTypeValue)
			? eventTypeValue
			: null
	);

	/** Selected Event Type label displayed inside the shadcn Select trigger. */
	const selectedEventTypeLabel = $derived(
		eventTypeValue === ALL_OPTION ? 'All events' : eventTypeValue
	);

	/** Selected Project label displayed inside the shadcn Select trigger. */
	const selectedProjectLabel = $derived.by(() => {
		if (projectIdValue === ALL_OPTION) return 'All projects';
		const match = projectsStore.projects.find((p) => p.id === projectIdValue);
		if (!match) return 'Selected project';
		return match.archived_at ? `${match.name} (Archived)` : match.name;
	});

	/** Selected Actor label displayed inside the shadcn Select trigger. */
	const selectedActorLabel = $derived.by(() => {
		if (actorIdValue === ALL_OPTION) return 'All actors';
		const match = actors.find((a) => a.id === actorIdValue);
		return match ? match.full_name : 'Selected actor';
	});

	/**
	 * Converts an ISO-8601 UTC timestamp string into a local `YYYY-MM-DD`
	 * calendar key suitable for `DatePicker`.
	 *
	 * @param iso - RFC3339/ISO timestamp string.
	 * @returns Local `YYYY-MM-DD` string or empty string when invalid.
	 */
	function isoToLocalDateKey(iso: string | null): string {
		if (!iso) return '';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return '';
		const pad = (n: number) => String(n).padStart(2, '0');
		return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
	}

	/**
	 * Converts a local `YYYY-MM-DD` calendar key into an inclusive UTC RFC3339
	 * boundary (`start` = 00:00:00.000 local, `end` = 23:59:59.999 local).
	 *
	 * @param dateKey - Local `YYYY-MM-DD` string.
	 * @param bound - Whether to anchor at the start or end of the chosen day.
	 * @returns UTC ISO string, or undefined when empty.
	 */
	function dateKeyToUTCBoundary(dateKey: string, bound: 'start' | 'end'): string | undefined {
		const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateKey.trim());
		if (!m) return undefined;
		const year = Number(m[1]);
		const month = Number(m[2]) - 1;
		const day = Number(m[3]);
		const d =
			bound === 'start'
				? new Date(year, month, day, 0, 0, 0, 0)
				: new Date(year, month, day, 23, 59, 59, 999);
		if (Number.isNaN(d.getTime())) return undefined;
		return d.toISOString();
	}

	/**
	 * Formats a UTC ISO timestamp for human reading with `tabular-nums`.
	 *
	 * @param iso - UTC ISO-8601 timestamp string.
	 * @returns Compact localized timestamp string.
	 */
	function formatTimestamp(iso: string): string {
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return new Intl.DateTimeFormat(undefined, {
			month: 'short',
			day: '2-digit',
			hour: '2-digit',
			minute: '2-digit',
			second: '2-digit'
		}).format(d);
	}

	/**
	 * Derives 1–2 uppercase initials from a user's Google display name.
	 *
	 * @param name - Full display name.
	 * @returns Uppercase initials fallback.
	 */
	function getInitials(name: string): string {
		const parts = name.trim().split(/\s+/).filter(Boolean);
		if (parts.length === 0) return 'R';
		if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
		return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
	}

	/** Reports whether an audit event code represents a security/auth alert condition. */
	function isSecurityEvent(eventType: string): boolean {
		return eventType.startsWith('security.') || eventType === 'auth.login_failure';
	}

	/** Serializes sanitized JSONB metadata as readable indented JSON text (zero {@html}). */
	function formatMetadataJSON(metadata: Record<string, unknown>): string {
		try {
			const keys = Object.keys(metadata ?? {});
			if (keys.length === 0) return '{}';
			return JSON.stringify(metadata, null, 2);
		} catch {
			return '{}';
		}
	}

	/** Builds a validated filter payload from the current toolbar selections. */
	function buildFilterFromInputs(): { filter: AuditLogsFilter; key: string } | null {
		validationError = null;
		const fromISO = dateKeyToUTCBoundary(fromDate, 'start');
		const toISO = dateKeyToUTCBoundary(toDate, 'end');

		if (fromDate.trim() && !fromISO) {
			validationError = 'Select a valid start date.';
			return null;
		}
		if (toDate.trim() && !toISO) {
			validationError = 'Select a valid end date.';
			return null;
		}
		if (fromISO && toISO && Date.parse(fromISO) > Date.parse(toISO)) {
			validationError = 'From date must be earlier than or equal to To date.';
			return null;
		}

		const filter: AuditLogsFilter = {
			event_type: eventTypeValue !== ALL_OPTION ? eventTypeValue : undefined,
			project_id: projectIdValue !== ALL_OPTION ? projectIdValue : undefined,
			actor_id: actorIdValue !== ALL_OPTION ? actorIdValue : undefined,
			from: fromISO,
			to: toISO
		};
		return { filter, key: JSON.stringify(filter) };
	}

	/**
	 * Executes an Owner audit log query with duplicate-request deduplication
	 * unless `force` is true (e.g. Refresh or Retry).
	 */
	async function runQuery(force = false): Promise<void> {
		if (!isOwner) return;
		const built = buildFilterFromInputs();
		if (!built) return;
		if (!force && lastLoadedKey === built.key) return;

		lastLoadedKey = built.key;
		try {
			await auditLogsStore.fetchAuditLogs(built.filter);
		} catch {
			// Sanitized error state is captured in auditLogsStore.error.
		}
	}

	/**
	 * Hydrates URL query filters and loads initial audit logs + platform actors
	 * once when Owner authentication is ready. Uses untrack() so interactive
	 * toolbar changes never re-run hydration.
	 */
	$effect(() => {
		const authStatus = authStore.status;
		const ownerReady = isOwner;
		if (authStatus === 'authenticated') {
			untrack(() => {
				if (!ownerReady || hydratedOwner) {
					return;
				}
				hydratedOwner = true;

				const sp = page.url.searchParams;
				eventTypeValue = sp.get('event_type')?.trim() || ALL_OPTION;
				projectIdValue = sp.get('project_id')?.trim() || ALL_OPTION;
				actorIdValue = sp.get('actor_id')?.trim() || ALL_OPTION;
				fromDate = isoToLocalDateKey(sp.get('from'));
				toDate = isoToLocalDateKey(sp.get('to'));

				void runQuery(true);
				void projectsStore
					.fetchPlatformUsers({ role: 'all', q: '' })
					.then((fetched) => {
						actors = fetched;
					})
					.catch(() => {
						// Non-fatal: Actor dropdown remains usable with All actors.
					});
			});
		}
	});

	/** Applies event type selection immediately. */
	function handleEventTypeChange(next: string): void {
		eventTypeValue = next || ALL_OPTION;
		void runQuery();
	}

	/** Applies project selection immediately. */
	function handleProjectChange(next: string): void {
		projectIdValue = next || ALL_OPTION;
		void runQuery();
	}

	/** Applies actor selection immediately. */
	function handleActorChange(next: string): void {
		actorIdValue = next || ALL_OPTION;
		void runQuery();
	}

	/** Applies start-date selection immediately. */
	function handleFromDateChange(next: string): void {
		fromDate = next;
		void runQuery();
	}

	/** Applies end-date selection immediately. */
	function handleToDateChange(next: string): void {
		toDate = next;
		void runQuery();
	}

	/** Resets all active filters and reloads the newest audit events. */
	function handleClearFilters(): void {
		eventTypeValue = ALL_OPTION;
		projectIdValue = ALL_OPTION;
		actorIdValue = ALL_OPTION;
		fromDate = '';
		toDate = '';
		validationError = null;
		expandedIds = {};
		void runQuery(true);
	}

	/** Toggles the inline sanitized metadata & User-Agent detail panel for an entry. */
	function toggleExpanded(entryId: string): void {
		expandedIds = {
			...expandedIds,
			[entryId]: !expandedIds[entryId]
		};
	}

	/** Formats a concise target summary for an audit log row. */
	function formatTargetSummary(entry: AuditLogEntry): string {
		if (entry.project_name && entry.target_type && entry.target_type !== 'project') {
			return `${entry.project_name} · ${entry.target_type}`;
		}
		if (entry.project_name) {
			return entry.project_name;
		}
		if (entry.target_type && entry.target_id) {
			return `${entry.target_type} · ${entry.target_id.slice(0, 8)}`;
		}
		if (entry.target_type) {
			return entry.target_type;
		}
		return 'Platform';
	}
</script>

<svelte:head>
	<title>Audit Logs — Reqora</title>
</svelte:head>

<WorkspaceChrome title="Audit Logs" activeAdminNav="audit-logs">
	<div class="mx-auto w-full max-w-6xl px-4 py-6 md:px-6">
		{#if authStore.status === 'authenticated' && !isOwner}
			<div class="mx-auto max-w-md py-16 text-center">
				<div
					class="mx-auto flex h-12 w-12 items-center justify-center rounded-lg border border-border bg-muted text-muted-foreground"
				>
					<Lock class="h-5 w-5" strokeWidth={1.75} aria-hidden="true" />
				</div>
				<h2 class="mt-4 text-heading-lg text-foreground">Owner access required</h2>
				<p class="mt-1.5 text-body-sm text-muted-foreground">
					Security and administrative audit logs are restricted to the platform Owner.
				</p>
				<div class="mt-5">
					<Button variant="outline" onclick={() => void goto('/')}>Back to Projects</Button>
				</div>
			</div>
		{:else}
			<!-- Header -->
			<div class="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
				<div>
					<h2 class="text-display text-foreground">Security Audit Logs</h2>
					<p class="mt-1 text-body-sm text-muted-foreground">
						Append-only record of authentication, access control, project lifecycle, and security
						enforcement events.
					</p>
				</div>

				<div class="flex items-center gap-3">
					{#if auditLogsStore.loaded}
						<span class="tabular-nums text-caption text-muted-foreground">
							{auditLogsStore.entries.length}
							{auditLogsStore.entries.length === 1 ? 'event' : 'events'}{auditLogsStore.hasMore
								? '+'
								: ''}
						</span>
					{/if}
					<Button
						type="button"
						variant="outline"
						size="sm"
						disabled={auditLogsStore.loading}
						onclick={() => void runQuery(true)}
					>
						<RefreshCw
							class={cn('h-3.5 w-3.5', auditLogsStore.loading && 'animate-spin')}
							strokeWidth={1.75}
							aria-hidden="true"
						/>
						<span>Refresh</span>
					</Button>
				</div>
			</div>

			<!-- Clean Horizontal Filter Toolbar (shadcn Select + Calendar DatePicker, no bulky card) -->
			<div role="search" aria-label="Filter audit logs" class="mt-5 space-y-2.5">
				<div class="flex flex-wrap items-center gap-2.5">
					<!-- Event Type Filter -->
					<div class="w-full sm:w-[224px]">
						<Select
							type="single"
							value={eventTypeValue}
							onValueChange={handleEventTypeChange}
						>
							<SelectTrigger
								aria-label="Filter by event type"
								class={cn(eventTypeValue === ALL_OPTION && 'text-muted-foreground')}
							>
								{selectedEventTypeLabel}
							</SelectTrigger>
							<SelectContent class="w-[260px]">
								<SelectItem value={ALL_OPTION} label="All events">All events</SelectItem>
								{#if customEventTypeOption}
									<SelectItem value={customEventTypeOption} label={customEventTypeOption}>
										<span class="font-mono text-mono-sm">{customEventTypeOption}</span>
									</SelectItem>
								{/if}
								{#each AUDIT_EVENT_TYPE_GROUPS as group (group.label)}
									<SelectGroup>
										<SelectGroupHeading>{group.label}</SelectGroupHeading>
										{#each group.events as code (code)}
											<SelectItem value={code} label={code}>
												<span class="font-mono text-mono-sm">{code}</span>
											</SelectItem>
										{/each}
									</SelectGroup>
								{/each}
							</SelectContent>
						</Select>
					</div>

					<!-- Project Filter -->
					<div class="w-full sm:w-[184px]">
						<Select
							type="single"
							value={projectIdValue}
							onValueChange={handleProjectChange}
						>
							<SelectTrigger
								aria-label="Filter by project"
								class={cn(projectIdValue === ALL_OPTION && 'text-muted-foreground')}
							>
								{selectedProjectLabel}
							</SelectTrigger>
							<SelectContent class="w-[220px]">
								<SelectGroup>
									<SelectGroupHeading>Projects</SelectGroupHeading>
									<SelectItem value={ALL_OPTION} label="All projects">All projects</SelectItem>
									{#each projectsStore.projects as project (project.id)}
										<SelectItem
											value={project.id}
											label={project.archived_at ? `${project.name} (Archived)` : project.name}
										>
											{project.archived_at ? `${project.name} (Archived)` : project.name}
										</SelectItem>
									{/each}
								</SelectGroup>
							</SelectContent>
						</Select>
					</div>

					<!-- Actor Filter -->
					<div class="w-full sm:w-[184px]">
						<Select type="single" value={actorIdValue} onValueChange={handleActorChange}>
							<SelectTrigger
								aria-label="Filter by actor"
								class={cn(actorIdValue === ALL_OPTION && 'text-muted-foreground')}
							>
								{selectedActorLabel}
							</SelectTrigger>
							<SelectContent class="w-[240px]">
								<SelectGroup>
									<SelectGroupHeading>Actors</SelectGroupHeading>
									<SelectItem value={ALL_OPTION} label="All actors">All actors</SelectItem>
									{#each actors as actor (actor.id)}
										<SelectItem value={actor.id} label={actor.full_name}>
											<span class="block truncate">{actor.full_name}</span>
										</SelectItem>
									{/each}
								</SelectGroup>
							</SelectContent>
						</Select>
					</div>

					<div class="hidden h-5 w-px bg-border xl:block" aria-hidden="true"></div>

					<!-- Date Range Pickers -->
					<div class="flex w-full items-center gap-2 sm:w-auto">
						<div class="flex-1 sm:w-[154px] sm:flex-none">
							<DatePicker
								value={fromDate}
								placeholder="From date"
								ariaLabel="From date"
								onChange={handleFromDateChange}
							/>
						</div>
						<span class="text-caption text-muted-foreground" aria-hidden="true">–</span>
						<div class="flex-1 sm:w-[154px] sm:flex-none">
							<DatePicker
								value={toDate}
								placeholder="To date"
								ariaLabel="To date"
								align="end"
								onChange={handleToDateChange}
							/>
						</div>
					</div>

					{#if hasActiveFilters}
						<Button
							type="button"
							variant="ghost"
							size="sm"
							class="text-muted-foreground hover:text-foreground"
							onclick={handleClearFilters}
						>
							<RotateCcw class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
							<span>Clear filters</span>
						</Button>
					{/if}
				</div>

				{#if validationError}
					<p role="alert" class="text-body-sm text-destructive">{validationError}</p>
				{/if}
			</div>

			<!-- Audit Table / States -->
			<div class="mt-5">
				{#if auditLogsStore.loading && auditLogsStore.entries.length === 0}
					<div
						class="overflow-hidden rounded-lg border border-border bg-card"
						aria-label="Loading audit logs"
					>
						<div class="divide-y divide-border">
							{#each [0, 1, 2, 3, 4] as idx (idx)}
								<div class="grid grid-cols-1 gap-3 px-4 py-3.5 md:grid-cols-12 md:items-center">
									<Skeleton class="h-4 w-28 md:col-span-2" />
									<div class="flex items-center gap-2 md:col-span-3">
										<Skeleton class="h-7 w-7 rounded-full" />
										<Skeleton class="h-4 w-32" />
									</div>
									<Skeleton class="h-5 w-40 md:col-span-3" />
									<Skeleton class="h-4 w-28 md:col-span-2" />
									<Skeleton class="h-4 w-24 md:col-span-2" />
								</div>
							{/each}
						</div>
					</div>
				{:else if auditLogsStore.error && auditLogsStore.entries.length === 0}
					<div role="alert" class="py-14 text-center">
						<AlertCircle
							class="mx-auto h-7 w-7 text-destructive"
							strokeWidth={1.75}
							aria-hidden="true"
						/>
						<p class="mt-3 text-body font-medium text-foreground">{auditLogsStore.error}</p>
						<div class="mt-4">
							<Button variant="outline" size="sm" onclick={() => void runQuery(true)}>
								Retry
							</Button>
						</div>
					</div>
				{:else if auditLogsStore.entries.length === 0}
					<div class="py-16 text-center">
						<ShieldCheck
							class="mx-auto h-8 w-8 text-muted-foreground"
							strokeWidth={1.5}
							aria-hidden="true"
						/>
						<h3 class="mt-3 text-heading-sm text-foreground">
							{hasActiveFilters
								? 'No audit events match the current filters'
								: 'No audit events recorded yet'}
						</h3>
						<p class="mt-1 text-body-sm text-muted-foreground">
							{hasActiveFilters
								? 'Try broadening your event type, project, actor, or date range filters.'
								: 'Security, authentication, and workspace administration activity will appear here.'}
						</p>
						{#if hasActiveFilters}
							<div class="mt-4">
								<Button variant="outline" size="sm" onclick={handleClearFilters}>
									Clear filters
								</Button>
							</div>
						{/if}
					</div>
				{:else}
					{#if auditLogsStore.error}
						<div
							role="alert"
							class="mb-4 flex items-center justify-between gap-3 rounded-md border border-destructive/40 bg-destructive/5 px-3.5 py-2.5 text-body-sm text-destructive"
						>
							<span>{auditLogsStore.error}</span>
							<Button variant="outline" size="sm" onclick={() => void runQuery(true)}>
								Retry
							</Button>
						</div>
					{/if}

					<div class="overflow-x-auto rounded-lg border border-border bg-card">
						<table class="w-full border-collapse text-left">
							<thead>
								<tr class="border-b border-border bg-muted/40 text-caption text-muted-foreground">
									<th scope="col" class="px-4 py-2.5 font-medium">Timestamp</th>
									<th scope="col" class="px-4 py-2.5 font-medium">Actor</th>
									<th scope="col" class="px-4 py-2.5 font-medium">Action</th>
									<th scope="col" class="px-4 py-2.5 font-medium">Target</th>
									<th scope="col" class="px-4 py-2.5 font-medium">IP / Metadata</th>
								</tr>
							</thead>
							<tbody class="divide-y divide-border">
								{#each auditLogsStore.entries as entry (entry.id)}
									<tr class="align-top transition-colors duration-100 hover:bg-accent/35">
										<td
											class="tabular-nums whitespace-nowrap px-4 py-3 text-caption text-muted-foreground"
											title={entry.created_at}
										>
											{formatTimestamp(entry.created_at)}
										</td>

										<td class="px-4 py-3">
											{#if entry.actor_name || entry.actor_email}
												<div class="flex items-center gap-2.5">
													<Avatar class="h-7 w-7 shrink-0">
														{#if entry.actor_avatar_url}
															<AvatarImage
																src={entry.actor_avatar_url}
																alt={entry.actor_name ?? entry.actor_email ?? 'Actor'}
															/>
														{/if}
														<AvatarFallback>
															{getInitials(entry.actor_name ?? entry.actor_email ?? 'U')}
														</AvatarFallback>
													</Avatar>
													<div class="min-w-0">
														<p class="truncate text-body-sm font-medium text-foreground">
															{entry.actor_name ?? entry.actor_email}
														</p>
														{#if entry.actor_email && entry.actor_name}
															<p class="truncate text-caption text-muted-foreground">
																{entry.actor_email}
															</p>
														{/if}
													</div>
												</div>
											{:else}
												<span class="text-body-sm text-muted-foreground">System / Anonymous</span>
											{/if}
										</td>

										<td class="px-4 py-3 whitespace-nowrap">
											<span
												class={cn(
													'inline-flex items-center gap-1.5 rounded-sm border px-2 py-0.5 font-mono text-mono-sm',
													isSecurityEvent(entry.event_type)
														? 'border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] text-[var(--status-declined-text)]'
														: 'border-border bg-muted/60 text-foreground'
												)}
											>
												{#if isSecurityEvent(entry.event_type)}
													<ShieldAlert
														class="h-3.5 w-3.5 shrink-0"
														strokeWidth={1.75}
														aria-hidden="true"
													/>
												{/if}
												<span>{entry.event_type}</span>
											</span>
										</td>

										<td class="px-4 py-3 text-body-sm text-foreground">
											{#if entry.project_id && entry.project_name}
												<a
													href={`/projects/${encodeURIComponent(entry.project_id)}`}
													class="font-medium text-foreground underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
												>
													{entry.project_name}
												</a>
												{#if entry.target_type && entry.target_type !== 'project'}
													<p class="text-caption text-muted-foreground">
														{entry.target_type}{entry.target_id
															? ` · ${entry.target_id.slice(0, 8)}`
															: ''}
													</p>
												{/if}
											{:else}
												<span class="text-muted-foreground">{formatTargetSummary(entry)}</span>
											{/if}
										</td>

										<td class="px-4 py-3">
											<div class="flex items-center justify-between gap-2">
												<span class="font-mono text-mono-sm text-muted-foreground">
													{entry.ip_address ?? '—'}
												</span>
												<button
													type="button"
													onclick={() => toggleExpanded(entry.id)}
													aria-expanded={Boolean(expandedIds[entry.id])}
													aria-controls={`audit-detail-${entry.id}`}
													class="inline-flex h-8 cursor-pointer items-center gap-1 rounded-md border border-border bg-background px-2 text-caption font-medium text-foreground transition-colors duration-100 hover:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
												>
													<span>{expandedIds[entry.id] ? 'Hide' : 'Metadata'}</span>
													{#if expandedIds[entry.id]}
														<ChevronUp class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
													{:else}
														<ChevronDown class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
													{/if}
												</button>
											</div>
										</td>
									</tr>

									{#if expandedIds[entry.id]}
										<tr id={`audit-detail-${entry.id}`} class="bg-muted/25">
											<td colspan="5" class="px-4 py-3.5">
												<div class="grid grid-cols-1 gap-3 md:grid-cols-3">
													<div class="space-y-1.5 text-caption">
														<div>
															<span class="font-medium text-foreground">Event ID:</span>
															<span class="ml-1 font-mono text-mono-sm text-muted-foreground">
																{entry.id}
															</span>
														</div>
														<div>
															<span class="font-medium text-foreground">UTC Timestamp:</span>
															<span
																class="tabular-nums ml-1 font-mono text-mono-sm text-muted-foreground"
															>
																{entry.created_at}
															</span>
														</div>
														{#if entry.target_type || entry.target_id}
															<div>
																<span class="font-medium text-foreground">Target:</span>
																<span class="ml-1 font-mono text-mono-sm text-muted-foreground">
																	{entry.target_type ?? 'resource'}{entry.target_id
																		? ` (${entry.target_id})`
																		: ''}
																</span>
															</div>
														{/if}
														{#if entry.user_agent}
															<div>
																<span class="font-medium text-foreground">User-Agent:</span>
																<p class="mt-0.5 break-all font-mono text-mono-sm text-muted-foreground">
																	{entry.user_agent}
																</p>
															</div>
														{/if}
													</div>

													<div class="md:col-span-2">
														<p class="mb-1 text-caption font-medium text-foreground">
															Sanitized Metadata
														</p>
														<pre
															class="max-h-56 overflow-auto rounded-md border border-border bg-background p-3 font-mono text-mono-sm text-foreground">{formatMetadataJSON(entry.metadata)}</pre>
													</div>
												</div>
											</td>
										</tr>
									{/if}
								{/each}
							</tbody>
						</table>
					</div>

					{#if auditLogsStore.hasMore && auditLogsStore.nextCursor}
						<div class="mt-4 flex justify-center">
							<Button
								type="button"
								variant="outline"
								disabled={auditLogsStore.loadingMore}
								onclick={() => void auditLogsStore.loadMore()}
							>
								{#if auditLogsStore.loadingMore}
									<LoaderCircle
										class="h-4 w-4 animate-spin"
										strokeWidth={1.75}
										aria-hidden="true"
									/>
									<span>Loading older events...</span>
								{:else}
									<span>Load older events</span>
								{/if}
							</Button>
						</div>
					{/if}
				{/if}
			</div>
		{/if}
	</div>
</WorkspaceChrome>
