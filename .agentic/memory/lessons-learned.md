# Lessons Learned

> Accumulated gotchas, debugging insights, and workflow notes across sessions.
> Add entries via `atool memory add lessons-learned --title "..." --body "..."`.

## Svelte 5 Effect Over-Tracking & Search Input Abuse Guard

- **Date:** 2026-12-21

In Svelte 5, calling an async helper from inside  synchronously tracks every  variable read before the first await. In /admin/team, calling loadUsers() inside an auth hydration  inadvertently subscribed to searchQuery, firing a backend GET on every single keystroke. Always isolate  dependencies explicitly using untrack() (or pass explicit arguments), debounce live search inputs (300ms) with a monotonic requestSeq guard against stale responses, deduplicate identical (filter, trimmedQuery) fetches, and disable manual Search buttons whenever the trimmed query matches the already-loaded state to prevent redundant request abuse.

## Avoid Ambiguous Multi-Occurrence Scan Edits in Go SQL Repositories

- **Date:** 2026-12-22

When adding a joined column to a Go pgx repository Scan block (such as status_updated_by_name), always include enough surrounding context so edit_file matches only the joined projection scanner and never modifies a separate FOR UPDATE row-lock Scan block with fewer columns. Pair repository Scan helpers with a unit test asserting exact column-count parity against the SQL query so mismatches fail immediately even when TEST_DATABASE_URL is unset.

## FIX-001: Sanitized PostgreSQL Connect Diagnostics & Loopback Dev Preflight

- **Date:** 2026-12-22
- **Tags:** bugfix, database, dev-tooling

Root cause: Local Windows PostgreSQL service (postgresql-x64-18) defaulted to Manual/Stopped (causing ECONNREFUSED on localhost:5432), while database.NewPool and newMigrationProvider discarded the ping error behind a static string and scripts/dev.mjs lacked loopback TCP preflight. Fix pattern: Classify PostgreSQL/network connect errors via a strict credential-free allowlist (timeout, canceled, DNS, Unix/Windows connection refused, TLS/x509, validated 5-char SQLSTATE) with env-scoped host:port strictly in development/test (omitted in production/unset), and add a loopback-only TCP preflight with 3-second auto-retry in scripts/dev.mjs. Prevention: Never return raw DB driver error strings (credential-leak risk) nor discard all failure classification; pair every sanitized error formatter with negative secret-leak unit tests.

## FIX-002: Theme-Aware Pre-Hydration Boot Loader & CSP-Safe Inline SVG

- **Date:** 2026-12-22
- **Tags:** bugfix, frontend, csp

Root cause: Referencing /favicon.svg inside app.html #reqora-boot-loader switched logo colors via OS prefers-color-scheme rather than Reqora html.dark class (causing contrast inversion on manual theme overrides), while synchronous bootLoader.remove() and AuthGuard skeleton swap created a two-stage jump on refresh. Fix pattern: Inline the 24x24 Reqora SVG monogram directly inside app.html (omitting xmlns=http://... in HTML5 so strict zero-URL security-config checks stay green) driven by html.dark CSS custom properties, fade #reqora-boot-loader out smoothly in +layout.svelte (with reduced-motion immediate removal and rAF/timer cleanup), and share pixel-identical PageLoader.svelte geometry with AuthGuard initial hydration.

## FIX-003: Sidebar Footer Popover Placement & Bits UI jsdom Testing

- **Date:** 2026-12-22
- **Tags:** bugfix, frontend, popover

Root cause: Rendering three separate 36x36px bordered icon buttons (Settings, ThemeSwitcher, Sign out) inside AppSidebar footer consumed 116px of the 220px expanded sidebar inner width and stacked vertically in the 64px rail. Fix pattern: Consolidate footer controls into a single reusable Popover (ui/popover PopoverContent) triggered by the user row (expanded) or avatar (collapsed), opening outside the desktop sidebar on the right (side=right, align=end, w-[272px]) with inline Light/Dark/System theme radios wired to themeStore (avoiding nested portals) and side=top inside the mobile Sheet. Prevention: In Vitest/jsdom, Bits UI FloatingLayer marks 0x0 reference bounding rects as referenceHidden (visibility:hidden), which strips accessible names in Testing Library getByRole; scope assertions inside [data-slot=popover-content] using within(popover).getByText(...).closest(...) plus data-side/data-align checks.

## FIX-004: Forced Real-Time Store Refreshes, Monotonic Sequence Guards & Invite WS Bridge

- **Date:** 2026-12-23
- **Tags:** bugfix, realtime, frontend, backend

Root cause: WorkspaceChrome.svelte called projectsStore.loadProjects() and invitesStore.loadPendingApprovals() without { force: true } on live WebSocket access_approved/access_requested notifications, causing both stores to short-circuit and return stale cached arrays once loaded=true; additionally, neither store had monotonic loadSeq race guards, runReconnectCatchUp omitted project/pending-approval reconciliation, /invite/[token] did not connect realtimeStore while pending, and backend invites lacked dedicated WS sync events. Fix pattern: Add realtime.BindInviteHooks emitting project.access_granted (to approved clients) and access_request.created/access_request.updated (to Owners & assigned Developers + declined clients), centralize forced ({ force: true }) store refreshes with paired-event coalescing and parallel Promise.allSettled reconnect catch-up inside realtimeStore, protect async store loaders with monotonic loadSeq guards, and connect realtimeStore on /invite/[token] pending views. Prevention: Whenever a real-time WebSocket event invalidates a cached store list, always pass { force: true } (guarded by monotonic sequence counters) and include the store in runReconnectCatchUp.

## FIX-005: Render Free Tier blocks outbound SMTP ports; verify live delivery from production host

- **Date:** 2026-12-23
- **Tags:** bugfix, email, gmail-api, render, production-verification

Root cause: Render Free Web Services block outbound TCP ports 25, 465, and 587 unconditionally, causing all production Gmail STARTTLS deliveries to time out even though local Windows smoke tests passed. Fix: Implemented zero-dependency Go stdlib GmailAPITransport over HTTPS port 443 behind mailer.Transport (EMAIL_TRANSPORT=auto|gmail_api|smtp|noop) with bounded retry backoff, debounce rollback on rejected enqueue, secret-free delivery logs, and Owner-only POST /api/admin/email/test. Operational gotchas caught during cutover: (1) Google OAuth app must be published In production (with privacy policy link on Branding page) and OAuth Playground must check 'Use your own OAuth credentials' so refresh tokens match GOOGLE_CLIENT_ID and do not expire after 24h/7d; (2) Gmail API must be explicitly enabled in Google Cloud Console (otherwise returns HTTP 403 accessNotConfigured); (3) Always verify live email delivery from the actual production runtime host, not only locally.

## FIX-006: Mirror Text Normalization Across Caret-Safe UI Inputs & Go Domain Validators

- **Date:** 2026-12-23
- **Tags:** bugfix, projects, validation, frontend, backend

Root cause: NormalizeProjectName in Go only trimmed whitespace while CreateProjectDialog and ProjectSettingsPanel bound raw strings, letting arbitrary casing through both UI and direct API calls. Fix: Implemented identical rune/codepoint Title Case state machines in Go (projects.TitleCaseProjectName inside NormalizeProjectName) and TS (formatProjectNameInput/normalizeProjectName/applyTitleCaseToInput preserving selectionStart/selectionEnd and trailing spaces mid-typing), while intentionally leaving archived typed-name hard-delete confirmation unformatted so legacy non-Title-Case rows remain deletable verbatim. Prevention: Always enforce canonical text normalization in server-side domain validators first, mirror the exact Unicode boundary rules in a pure TS helper with caret preservation, and exempt exact-match destructive confirmation fields from live reformatting.

## FIX-007: Zero-Dependency Rich Text Over Canonical Markdown & Hover/Click Bits UI Popovers

- **Date:** 2026-12-23
- **Tags:** bugfix, ux, frontend, rich-text, popover

Root cause: Exposing raw Markdown syntax with Write/Preview tabs and unexplained Request Type labels created unnecessary technical friction for non-technical clients. Fix: Built a zero-dependency Svelte 5 RichTextEditor using direct DOM Range commands (jsdom- and cross-browser-compatible without deprecated execCommand) backed by zero-innerHTML parseSafeMarkdown hydration and canonical Markdown serialization, plus a controlled hover-debounced + click-pinned Bits UI Popover beside Request type with everyday explanations and synced onboarding tour copy. Prevention: Keep Markdown as the sanitized wire/storage format behind visual editors for non-technical clients, never use innerHTML or execCommand in rich inputs, and always sync onboarding steps.ts copy whenever dialog controls change.

## FIX-008: Responsive Multi-Line Bold Card Titles Over Single-Line Truncate

- **Date:** 2026-12-23
- **Tags:** bugfix, ui, typography, frontend

Root cause: Hardcoding Tailwind truncate (white-space: nowrap) and fixed text-base on Home Workspace CardTitle clipped meaningful client project names on a single line. Fix: Added workspaceCardTitleClass(name) in projectName.ts with deterministic bold typography tiers (<=28 chars text-base, 29-55 chars text-sm wrapping freely, >55 chars text-[13px] line-clamp-3 + title tooltip) and min-w-0 break-words beside the shrink-0 Archived badge, while preserving CardDescription and compact sidebar/header truncation. Prevention: Reserve single-line truncate for dense chrome (sidebar/header), use length-adaptive bold multi-line wrapping with flex min-w-0 on primary identity cards, and always verify twMerge font-size override behavior with component tests.

## FIX-009: Keep Invite CTA Labels Static and Wrap Card Headings Safely

- **Date:** 2026-12-23
- **Tags:** bugfix, ui, invite, frontend

Root cause: Interpolating arbitrary-length preview.project_name into the fixed-height whitespace-nowrap shadcn-svelte Button on /invite/[token] caused long project titles to overflow horizontally outside both sides of the max-w-md button, even though the card heading already displayed the full title. Fix pattern: Keep CTA button labels static ('Request Access' / 'Submitting request…') while presenting the full project name in a break-words (max-w-full in flex columns) heading, and apply h-auto min-h-10 whitespace-normal py-2.5 text-center on full-width invite CTAs for narrow mobile screens. Prevention: Never interpolate unbounded user-authored names into fixed-height nowrap buttons; keep button copy concise and predictable, sync design-system.md alongside copy changes, and assert both static CTA text and tailwind-merge wrapping overrides in component tests.

## FIX-010: Wire Every Union Branch of activeAdminNav in AppSidebar & Preserve Active Badge Contrast

- **Date:** 2026-12-23
- **Tags:** bugfix, ui, sidebar, frontend

Root cause: /admin/approvals, WorkspaceChrome, and AppShell already passed activeAdminNav='approvals' into AppSidebar, and AppSidebar's Props union included 'approvals', but the Access Requests button omitted aria-current and conditional active classes (hardcoding inactive text-muted-foreground) unlike sibling Team & Developers and Audit Logs buttons. Fix pattern: Wire aria-current={activeAdminNav === 'approvals' ? 'page' : undefined} and the standard bg-muted font-medium text-foreground active toggle on Access Requests across expanded, collapsed rail, and mobile Sheet views, and switch the pending-count pill to border border-border bg-background text-foreground when active so it stays legible against Light Mode --muted (#f4f4f5 == --secondary). Prevention: Whenever a nav prop union includes a new section value, pair it with an AppShell test asserting aria-current='page' and mutual exclusivity for every union branch.
