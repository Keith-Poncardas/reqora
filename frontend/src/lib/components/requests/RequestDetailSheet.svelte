<script lang="ts">
	import AlertCircle from '@lucide/svelte/icons/alert-circle';
	import Check from '@lucide/svelte/icons/check';
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import ExternalLink from '@lucide/svelte/icons/external-link';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import RequestTypeBadge from '$lib/components/domain/RequestTypeBadge.svelte';
	import StatusBadge from '$lib/components/domain/StatusBadge.svelte';
	import RequestCommentsSection from '$lib/components/requests/RequestCommentsSection.svelte';
	import SafeMarkdown from '$lib/components/requests/SafeMarkdown.svelte';
	import {
		formatRequestTimestamp,
		getInitials,
		STATUS_DOT_CLASSES
	} from '$lib/components/requests/status-styles';
	import { Button } from '$lib/components/ui/button';
	import {
		DropdownMenu,
		DropdownMenuContent,
		DropdownMenuItem,
		DropdownMenuLabel,
		DropdownMenuSeparator,
		DropdownMenuTrigger
	} from '$lib/components/ui/dropdown-menu';
	import { Separator } from '$lib/components/ui/separator';
	import {
		Sheet,
		SheetContent,
		SheetDescription,
		SheetHeader,
		SheetTitle
	} from '$lib/components/ui/sheet';
	import { requestsStore } from '$lib/stores/requests.svelte';
	import {
		REQUEST_STATUS_LABELS,
		REQUEST_STATUSES,
		type ProjectRequest,
		type RequestStatus
	} from '$lib/types/domain';
	import { cn } from '$lib/utils';

	/**
	 * 560px slide-over Request Detail drawer (full-width on mobile) matching
	 * docs/design/design-system.md Section 6.1.
	 *
	 * - Developers & Owner on active projects can transition status directly via
	 *   the header status dropdown (choosing Declined opens DeclineRequestDialog).
	 * - Clients and archived projects see a static WCAG AA StatusBadge.
	 * - Submitter-only Edit / Withdraw actions appear exclusively while status is
	 *   Submitted (`can_edit` / `can_withdraw`).
	 * - Renders safe Markdown via SafeMarkdown (zero {@html}), inert Reference URL
	 *   links, Declined explanation callout, and a Comments slot ready for P3-S3.
	 */
	interface Props {
		/** Controls Sheet visibility (bindable). */
		open?: boolean;
		/** Request currently inspected in the drawer, or null when closed. */
		request: ProjectRequest | null;
		/** True when caller is Owner or assigned Developer and project is active. */
		canManageStatus: boolean;
		/** True when the parent project is archived (read-only). */
		isArchived?: boolean;
		/** Opens RequestFormDialog in edit mode for a submitter-owned Submitted request. */
		onEditRequest: (request: ProjectRequest) => void;
		/** Opens WithdrawRequestDialog for a submitter-owned Submitted request. */
		onWithdrawRequest: (request: ProjectRequest) => void;
		/** Requests a status move (delegating Declined to DeclineRequestDialog). */
		onRequestStatusChange: (request: ProjectRequest, targetStatus: RequestStatus) => void;
	}

	let {
		open = $bindable(false),
		request,
		canManageStatus,
		isArchived = false,
		onEditRequest,
		onWithdrawRequest,
		onRequestStatusChange
	}: Props = $props();

	const isMoving = $derived(request ? Boolean(requestsStore.movingIds[request.id]) : false);
</script>

<Sheet bind:open>
	<SheetContent side="right" class="p-0" data-slot="request-detail-sheet">
		{#if request}
			<div class="flex h-full flex-col overflow-hidden">
				<!-- Sticky Drawer Header -->
				<SheetHeader class="shrink-0 space-y-3 border-b border-border px-5 pt-5 pb-4 pr-12">
					<div class="flex flex-wrap items-center gap-2">
						<RequestTypeBadge type={request.request_type} />

						{#if canManageStatus && !isArchived}
							<DropdownMenu>
								<DropdownMenuTrigger
									disabled={isMoving}
									aria-label="Change request status"
									data-slot="detail-status-trigger"
									class={cn(
										'inline-flex h-7 cursor-pointer items-center gap-1 rounded-sm border border-transparent pr-1.5 transition-colors duration-100 hover:border-border hover:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-60'
									)}
								>
									<StatusBadge status={request.status} />
									<ChevronDown
										class="h-3.5 w-3.5 text-muted-foreground"
										strokeWidth={1.75}
										aria-hidden="true"
									/>
								</DropdownMenuTrigger>
								<DropdownMenuContent align="start" class="w-52">
									<DropdownMenuLabel>Move status to</DropdownMenuLabel>
									<DropdownMenuSeparator />
									{#each REQUEST_STATUSES as statusOption (statusOption)}
										<DropdownMenuItem
											disabled={statusOption === request.status && statusOption !== 'declined'}
											onclick={() => onRequestStatusChange(request, statusOption)}
											class="flex items-center justify-between gap-2"
										>
											<span class="flex items-center gap-2">
												<span
													class={cn('h-2 w-2 shrink-0 rounded-full', STATUS_DOT_CLASSES[statusOption])}
													aria-hidden="true"
												></span>
												<span>{REQUEST_STATUS_LABELS[statusOption]}</span>
											</span>
											{#if statusOption === request.status}
												<Check class="h-3.5 w-3.5 text-muted-foreground" strokeWidth={2} aria-hidden="true" />
											{/if}
										</DropdownMenuItem>
									{/each}
								</DropdownMenuContent>
							</DropdownMenu>
						{:else}
							<StatusBadge status={request.status} />
						{/if}
					</div>

					<SheetTitle class="text-heading-lg text-foreground leading-snug">
						{request.title}
					</SheetTitle>

					<SheetDescription class="sr-only">
						Details, status, and discussion for {request.title}
					</SheetDescription>

					<!-- Submitter-only Edit / Withdraw controls (only while Submitted & active) -->
					{#if request.can_edit || request.can_withdraw}
						<div class="flex flex-wrap items-center gap-2 pt-0.5">
							{#if request.can_edit}
								<Button
									variant="outline"
									size="sm"
									disabled={isArchived}
									onclick={() => onEditRequest(request)}
									aria-label={`Edit request: ${request.title}`}
								>
									<Pencil class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
									<span>Edit</span>
								</Button>
							{/if}
							{#if request.can_withdraw}
								<Button
									variant="outline"
									size="sm"
									disabled={isArchived}
									onclick={() => onWithdrawRequest(request)}
									aria-label={`Withdraw request: ${request.title}`}
									class="text-destructive hover:bg-destructive/10 hover:text-destructive"
								>
									<Trash2 class="h-3.5 w-3.5" strokeWidth={1.75} aria-hidden="true" />
									<span>Withdraw</span>
								</Button>
							{/if}
						</div>
					{/if}
				</SheetHeader>

				<!-- Scrollable Drawer Body -->
				<div class="flex-1 space-y-5 overflow-y-auto px-5 py-5">
					<!-- Submitter & Status Metadata -->
					<div class="flex flex-wrap items-center justify-between gap-2 text-caption text-muted-foreground">
						<div class="flex items-center gap-2">
							{#if request.submitted_by_avatar_url}
								<img
									src={request.submitted_by_avatar_url}
									alt={request.submitted_by_name}
									referrerpolicy="no-referrer"
									class="h-6 w-6 rounded-full border border-border object-cover"
								/>
							{:else}
								<span
									class="inline-flex h-6 w-6 items-center justify-center rounded-full border border-border bg-muted text-[10px] font-semibold text-foreground"
									aria-hidden="true"
								>
									{getInitials(request.submitted_by_name)}
								</span>
							{/if}
							<div>
								<p class="font-medium text-foreground">{request.submitted_by_name}</p>
								<p class="tabular-nums text-muted-foreground">
									Submitted {formatRequestTimestamp(request.created_at)} · Updated
									{formatRequestTimestamp(request.updated_at)}
								</p>
							</div>
						</div>
					</div>

					{#if request.status_updated_at}
						<p class="tabular-nums text-caption text-muted-foreground">
							Status last updated
							{#if request.status_updated_by_name}
								by <span class="font-medium text-foreground">{request.status_updated_by_name}</span>
							{/if}
							on {formatRequestTimestamp(request.status_updated_at)}
						</p>
					{/if}

					<!-- Highlighted Declined Explanation Callout -->
					{#if request.status === 'declined' && request.decline_reason}
						<div
							role="region"
							aria-label="Declined explanation"
							data-slot="declined-explanation-callout"
							class="rounded-lg border border-[var(--status-declined-border)] bg-[var(--status-declined-bg)] p-3.5 text-[var(--status-declined-text)]"
						>
							<div class="flex items-start justify-between gap-2">
								<div class="flex items-center gap-2">
									<AlertCircle class="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
									<h3 class="text-heading-sm">Declined explanation</h3>
								</div>
								{#if canManageStatus && !isArchived}
									<button
										type="button"
										onclick={() => onRequestStatusChange(request, 'declined')}
										class="cursor-pointer rounded px-1.5 py-0.5 text-caption underline underline-offset-2 hover:opacity-80 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
									>
										Edit reason
									</button>
								{/if}
							</div>
							<p class="mt-1.5 whitespace-pre-wrap text-body-sm">{request.decline_reason}</p>
						</div>
					{/if}

					<!-- Description (Pure AST SafeMarkdown — zero {@html}) -->
					<div class="space-y-2">
						<h3 class="text-heading-sm text-foreground">Description</h3>
						<div class="rounded-lg border border-border bg-background p-3.5">
							<SafeMarkdown content={request.description} />
						</div>
					</div>

					<!-- Optional Inert Reference URL Card -->
					{#if request.reference_url}
						<div class="space-y-2">
							<h3 class="text-heading-sm text-foreground">Reference link</h3>
							<a
								href={request.reference_url}
								target="_blank"
								rel="noopener noreferrer nofollow"
								data-slot="detail-reference-url"
								class="flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2.5 font-mono text-mono-sm text-foreground transition-colors duration-100 hover:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
							>
								<ExternalLink
									class="h-4 w-4 shrink-0 text-muted-foreground"
									strokeWidth={1.75}
									aria-hidden="true"
								/>
								<span class="truncate">{request.reference_url}</span>
							</a>
						</div>
					{/if}

					<Separator />

					<!-- Per-Request Chronological Comments Thread & Composer -->
					<RequestCommentsSection
						projectId={request.project_id}
						requestId={request.id}
						commentCount={request.comment_count}
						{open}
						{isArchived}
					/>
				</div>
			</div>
		{/if}
	</SheetContent>
</Sheet>
