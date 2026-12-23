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
