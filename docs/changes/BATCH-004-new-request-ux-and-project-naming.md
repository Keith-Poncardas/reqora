---
artifact: batch
status: approved
version: 2
updated_at: '2026-12-23T11:01:47Z'
upstream_hashes:
  project_context: 4f67de487e76345cb3affb7b854a8a3aaa74069ad9e595315e57d471212d5672
  database: 1e8ec21ca0ae5445b12940f4bf0fa83caa8a983886089a5a645655d5ef1592d8
  design: 32f7b8dc4adcd2da143a24b8f13a024e8a7214e9e6cca77c2ed47bc65706446f
---

# Batch Change Intake: BATCH-004 — Client-Friendly New Request UX, Title Case Project Naming & Workspace Card Readability

## 1. Verbatim Raw Request
> Please improve the **New Request** feature and address the following UI/UX concerns. The main goal is to make the experience simpler and more intuitive, especially for non-technical clients who may not be familiar with software development terminology.
>
> ### 1. Replace the Markdown Live Preview with a Simple Rich Text Editor
>
> In the **New Request** form, I want to improve the README description editor.
>
> Currently, clients need to understand Markdown formatting to properly write their requests. Not all clients know how to use `.md` syntax, so I want to make this experience more user-friendly.
>
> **What I want:**
> - Replace the current Markdown input and live preview with a simple Rich Text Editor.
> - Only include the essential formatting tools:
>   - Headings
>   - Normal text
>   - Bold text
>   - Bulleted lists
>   - Numbered lists
>   - Links
> - Remove the separate live preview because the editor should already display the formatted content directly.
> - Keep the editor clean, minimal, and easy to understand.
>
> The goal is to let clients write and format their requests naturally without having to learn Markdown syntax.
>
> ### 2. Add Helpful Tooltips for Request Type Categories
>
> For the **Request Type** section, not all clients understand technical terms such as Bugs, Features, Quick Fixes, and other available categories.
>
> I want to add a small question mark icon inside a circle, positioned inline beside the **Request Type** heading, above the available request type buttons.
>
> **Expected behavior:**
> - Use a circled question mark icon.
> - When the client hovers over or clicks the icon, display a helpful hint using the existing Popover wrapper.
> - Include the meaning and a simple explanation of every available Request Type category.
> - Use simple, everyday language that non-technical clients can easily understand.
> - Avoid complicated technical terminology.
>
> The explanations should help clients understand which category to select without needing assistance.
>
> ### 3. Automatically Format Project Names
>
> For the **Project Name** input, I want strict and consistent text capitalization.
>
> All project names entered by clients must automatically follow Title Case formatting.
>
> For example:
>
> - Input: `InVentory sYsTEM`
> - Expected output: `Inventory System`
>
> **Requirements:**
> - Apply the formatting in real time while the client is typing.
> - Implement server-side validation and normalization as well.
> - Do not rely exclusively on frontend formatting because requests can also be submitted through direct API calls.
> - Ensure that the saved project name follows the same capitalization rules.
> - Keep the formatting consistent across the application.
>
> This should be strictly enforced to maintain clean and consistent project naming.
>
> ### 4. Improve Project Name Display in Workspace Cards
>
> In the Home page, specifically within the Workspace project cards, please improve how project names are displayed.
>
> Currently, project names are truncated, making it difficult to identify projects, especially when their names are important.
>
> **What I want:**
> - Avoid truncating project names whenever possible.
> - Make the project name text dynamically adjust based on its length.
> - Slightly reduce the font size when the project name is too long.
> - Allow the text to wrap into multiple lines when necessary.
> - Keep the project name bold even when its font size adjusts.
> - Preserve the existing description styling. The description is already fine, so do not unnecessarily modify it.
>
> Only introduce truncation when the project name becomes excessively long and displaying the entire text is no longer practical.
>
> The priority is to make project names readable while keeping the Workspace cards clean and properly aligned.
>
> ### General Requirements
>
> - Inspect the existing implementation before making changes.
> - Reuse existing components and UI patterns, especially the existing Popover wrapper.
> - Keep the interface simple and intuitive for non-technical users.
> - Maintain consistency with the application's existing design system.
> - Avoid unnecessary dependencies and overengineering.
> - Ensure that frontend formatting and server-side validation remain consistent.
> - Preserve existing functionality and avoid introducing regressions.
>
> **Overall goal:** Make the New Request experience easier for clients to understand and use, minimize technical complexity in the interface, and improve the readability and consistency of project information throughout the application.
>
> *(Visual references supplied: screenshot of `RequestFormDialog` showing `Request type` heading above the 6 category radio buttons, and screenshot of `/` Home Workspace card showing single-line truncated title `Unilevel Membership & Direct-Selling ...` above 2-line description.)*

## 2. Context Impact Scan & Root-Cause Grouping

This batch covers **4 UI/UX and data-consistency concerns** that group cleanly into **3 focused fixes** (with zero new database tables or schema changes required, and full adherence to Reqora's hard invariants: zero priority/urgency fields, zero file uploads in v1, zero `{@html}` XSS exposure, strict CSP, and Zinc monochrome `shadcn-svelte` design system).

### Group A — Strict Title Case Project Name Formatting (Item #3)
- **Project Context Alignment:** `docs/context/project-context.md` Section 4.1 (Multi-Project Management — Owner creates/edits projects via `POST /api/projects` and `PATCH /api/projects/{projectId}`) and Section 7.1 (strict server-side input validation and normalization).
- **Verified Current Implementation & Root Causes (Exact File Paths & Symbols):**
  1. **Backend (`backend/internal/projects/models.go` `NormalizeProjectName` L265–276; called by `Service.CreateProject` and `Service.UpdateProject` in `backend/internal/projects/service.go`):**
     - `NormalizeProjectName` only runs `strings.TrimSpace(raw)` and enforces `1..120` Unicode runes. It performs zero capitalization normalization, so direct API callers (`POST /api/projects`, `PATCH /api/projects/{projectId}`) can persist arbitrary casing like `"InVentory sYsTEM"`.
  2. **Frontend Project Name Inputs (`frontend/src/lib/components/projects/CreateProjectDialog.svelte` L103–118; `frontend/src/lib/components/projects/ProjectSettingsPanel.svelte` L207–220):**
     - Both inputs bind directly to raw `name` without real-time Title Case formatting.
     - Note: `ProjectSettingsPanel.svelte` also has an archived-project typed-name delete confirmation (`confirmName === project.name`, `DeleteArchivedProject` in `backend/internal/projects/service.go`) which must remain an exact match against the stored `project.name` so deleting any legacy archived project is never broken.
  3. **Existing Tests Impacted:**
     - `frontend/src/lib/components/projects/ProjectSettingsPanel.test.ts` (uses `'Inventory v2'`) and `frontend/e2e/projects-invites-and-approvals.spec.ts` (uses `Inventory Portal ${uniqueSuffix('p')}`) will need updates or alignment once Title Case normalization rules are locked.
- **Locked Decisions (from Grill):**
  - **Strict Every-Word Title Case (Shared Go + TS Rules):** Capitalize the first letter of every word segment separated by whitespace or hyphens (e.g., `"InVentory sYsTEM"` → `"Inventory System"`, `"direct-selling"` → `"Direct-Selling"`), lowercasing all subsequent letters in each segment; preserve punctuation/symbols (`&`, `/`, numbers) cleanly.
  - **Real-Time Frontend + Server-Side Auto-Normalization:** Apply caret-preserving real-time formatting on input in both `CreateProjectDialog.svelte` and `ProjectSettingsPanel.svelte` (without stripping trailing spaces mid-typing; trimming/collapsing surrounding whitespace on submit), and auto-normalize incoming `name` inside Go `NormalizeProjectName` on both `POST /api/projects` and `PATCH /api/projects/{projectId}` (while enforcing non-empty and 1–120 rune bounds).
  - **Existing DB Rows:** Leave already-stored projects untouched in PostgreSQL until edited (no backfill migration); archived project typed-name deletion (`confirmName === project.name`) continues matching the stored `project.name` verbatim.
- **Database Impact:** None.
- **Design / UI Impact:** None — reuses existing `Input` component with caret-preserving real-time formatting.

### Group B — Client-Friendly New Request Form: Simple Rich Text Editor & Request Type Help Popover (Items #1 & #2)
- **Project Context Alignment:** `docs/context/project-context.md` Section 4.2 (Client Request Management — 6 request types, description, zero priority/urgency, zero file uploads in v1), Section 7.1 (XSS protection, strict CSP, server-side Markdown sanitization), and `docs/design/design-system.md` Sections 3.3, 6.1, 7 (accessibility & keyboard parity).
- **Verified Current Implementation & Root Causes (Exact File Paths & Symbols):**
  1. **Markdown Write/Preview Tabs (`frontend/src/lib/components/requests/RequestFormDialog.svelte` L249–313):**
     - Currently forces non-technical clients to write raw `.md` syntax (`**bold**`, `*italic*`, `- lists`, `` `code` ``, `[links](https://...)`) inside `<Textarea id="request-form-description">` and toggle a separate `Write` / `Preview` tablist (`descriptionTab`) backed by `<SafeMarkdown>`.
     - Backend (`backend/internal/requests/validation.go` `SanitizeMarkdownDescription`) sanitizes and stores **basic Markdown** (stripping raw HTML tags outside code spans, validating `http(s)` links, max `10000` runes), and `frontend/src/lib/components/requests/RequestDetailSheet.svelte` renders saved descriptions via zero-`{@html}` `<SafeMarkdown>` (`frontend/src/lib/utils/markdown.ts`).
     - Keeping Markdown as the wire/storage format behind a clean, lightweight WYSIWYG Rich Text Editor (converting Markdown ↔ rich editor DOM with strictly the 6 essential tools: Headings, Normal text, Bold, Bulleted lists, Numbered lists, and `http(s)`-validated Links) eliminates raw `.md` syntax for clients while preserving zero-`{@html}` read rendering, existing stored requests, backend sanitization, and zero bloated third-party editor dependencies.
  2. **Unexplained Request Type Categories (`frontend/src/lib/components/requests/RequestFormDialog.svelte` L190–229):**
     - `<legend class="text-body-sm font-medium text-foreground">Request type</legend>` sits above the 6 category radio buttons (`Bug Report`, `Feature Request`, `Quick Fix`, `Improvement`, `General Concern`, `Other`) with no inline explanation for non-technical clients.
     - Existing reusable `Popover` wrapper (`frontend/src/lib/components/ui/popover/{index.ts,popover-content.svelte}` built on `bits-ui`) and `@lucide/svelte/icons/circle-question-mark` are already installed in `frontend/package.json`. Note that `bits-ui` `Popover` toggles on click by default, so hover + click support should be wired via controlled `bind:open` with safe pointer enter/leave debounce, keyboard focus/click support, and Escape/outside-click dismissal.
  3. **Related Onboarding Tour Copy & Tests (`frontend/src/lib/onboarding/steps.ts` L134–145; `frontend/src/lib/components/requests/RequestFormDialog.test.ts`; `frontend/e2e/requests-kanban-and-comments.spec.ts`):**
     - `ONBOARDING_STEPS` (`request_description`) currently references *"Write / Preview buttons"* and *"click Preview to check how your text looks"*, which must be updated in lockstep once the Write/Preview tabs are replaced by the Rich Text Editor.
     - `RequestFormDialog.test.ts` asserts the old `Preview` tab behavior and must be updated alongside new Rich Text Editor + Request Type Popover tests.
- **Locked Decisions (from Grill):**
  - **Zero-Dependency Svelte 5 Rich Text Editor (`contenteditable` + Markdown Serialization):** Build a clean, minimal, zero-dependency Rich Text Editor component (`RichTextEditor.svelte`) with strictly the 6 essential controls—**Heading** (single `H2` / `##` toggle), **Normal text**, **Bold**, **Bulleted list**, **Numbered list**, and **Link**—eliminating the raw Markdown textarea and `Write`/`Preview` tabs in `RequestFormDialog.svelte`.
  - **Markdown Wire & Storage Compatibility:** Hydrate existing Markdown into safe editor DOM on Edit mode and serialize edited DOM back to clean canonical Markdown on submit, preserving 100% compatibility with existing requests, `backend/internal/requests/validation.go` (`SanitizeMarkdownDescription`), strict CSP, and zero-`{@html}` `<SafeMarkdown>` rendering in `RequestDetailSheet.svelte`.
  - **Inline Link Popover:** Clicking the Link toolbar button opens an inline `Popover` (reusing `frontend/src/lib/components/ui/popover`) with `http://`/`https://`-validated URL input, optional Link Text input, and an `Unlink` action when editing an existing link (never `window.prompt()`).
  - **Request Type Inline Help Popover:** Render a circled question mark icon (`@lucide/svelte/icons/circle-question-mark`) inline beside the `Request type` heading using the existing `Popover` wrapper (`Popover`, `PopoverTrigger`, `PopoverContent`), supporting hover (with gentle close delay so users can read/interact inside), click toggle, keyboard focus/Escape, and displaying all 6 categories in approved everyday language:
    - **Bug Report** — Something isn't working properly, looks broken, or shows an error.
    - **Feature Request** — A brand-new capability or page you'd like added to the project.
    - **Quick Fix** — A small, fast adjustment like fixing a typo, label, or minor detail.
    - **Improvement** — Making an existing feature easier, faster, or better to use.
    - **General Concern** — A question, worry, or feedback that isn't a specific bug or new feature.
    - **Other** — Anything else that doesn't neatly fit the categories above.
- **Database Impact:** None.
- **Design / UI Impact:** Surgical update to `docs/design/design-system.md` Section 6.1 documenting the minimal Rich Text Editor toolbar and inline Request Type help Popover pattern.

### Group C — Responsive Project Name Display in Home Workspace Cards (Item #4)
- **Project Context Alignment:** `docs/design/design-system.md` Sections 4 (Typography) and 5 (Layout & Card Surfaces).
- **Verified Current Implementation & Root Causes (Exact File Paths & Symbols):**
  1. **Single-Line Truncation on Workspace Cards (`frontend/src/routes/+page.svelte` L152–178):**
     - `<CardTitle class="truncate text-base">{proj.name}</CardTitle>` forces `white-space: nowrap; overflow: hidden; text-overflow: ellipsis;` (`truncate`) at a fixed `text-base` (`16px`), cutting off longer project titles (e.g., `"Unilevel Membership & Direct-Selling ..."`).
     - `CardTitle` (`frontend/src/lib/components/ui/card/card-title.svelte`) defaults to `text-heading-sm` (`font-weight: 600`), so dynamic length tiers should explicitly apply `font-bold`, step down font size gracefully for longer names, allow multi-line wrapping with `break-words`, preserve the `Archived` badge alignment (`min-w-0`), and only fall back to multi-line clamping (`line-clamp-*`) + native `title={proj.name}` when a name is excessively long.
     - `CardDescription` (`class="line-clamp-2 min-h-[2.5rem]"`) remains completely untouched.
- **Locked Decisions (from Grill):**
  - **Dynamic Bold Typography Tiers on Home (`/`) Workspace Cards:**
    - Short (`≤ 28` chars): `text-base font-bold leading-snug` (`16px`)
    - Medium (`29–55` chars): `text-sm font-bold leading-snug` (`14px`), wrapping naturally across multiple lines
    - Long (`> 55` chars): `text-[13px] font-bold leading-snug line-clamp-3` (truncating only beyond 3 lines, with full project name exposed via native `title={proj.name}` tooltip)
  - **Preserved Styling & Scope:** Keep `CardDescription` (`line-clamp-2 min-h-[2.5rem]`) completely unchanged; keep `Archived` badge alignment (`min-w-0` + `shrink-0`) and card footer alignment clean; keep `AppSidebar` and `AppHeader` compact single-line truncation untouched.
- **Database Impact:** None.
- **Design / UI Impact:** Minor polish to Workspace card title typography on `/` (`frontend/src/routes/+page.svelte`), preserving all existing card borders, spacing, footer alignment, and description styling.

## 3. Proposed Breakdown & Ordering
- **Target Phase:** `FIXES` (`Bug Fixes & Maintenance`)

| Order | Kind | Proposed Title | Depends On | Objective & Key Criteria |
|---:|---|---|---|---|
| 1 | `fix` | Enforce Real-Time & Server-Side Title Case Project Naming | None | Implement a shared, deterministic Title Case normalization algorithm in both Go (`backend/internal/projects/models.go` `NormalizeProjectName` covering `POST /api/projects` and `PATCH /api/projects/{projectId}`) and TypeScript (`frontend/src/lib/utils/`), wire real-time caret-preserving formatting into `CreateProjectDialog.svelte` and `ProjectSettingsPanel.svelte`, preserve exact-match archived delete confirmation, and add full Go + Vitest + E2E regression tests. |
| 2 | `fix` | Client-Friendly New Request Rich Text Editor & Request Type Help Popover | None | Replace the Markdown textarea + Write/Preview tabs in `RequestFormDialog.svelte` with a minimal, zero-dependency Rich Text Editor offering only Headings, Normal text, Bold, Bulleted lists, Numbered lists, and `http(s)`-validated Links (hydrating cleanly in Create & Edit modes and serializing safely to canonical Markdown); add an inline circled `?` (`CircleQuestionMark`) help trigger beside the `Request type` heading using the existing `Popover` wrapper (hover + click + keyboard accessible) explaining all 6 request types in plain everyday language; update `frontend/src/lib/onboarding/steps.ts` tour copy and unit/E2E tests. |
| 3 | `fix` | Responsive Multi-Line Project Name Sizing in Home Workspace Cards | None | Remove single-line `truncate` on Workspace project card titles in `frontend/src/routes/+page.svelte`; dynamically adjust bold font size by project name length with clean multi-line wrapping, safe fallback line-clamping only for excessively long names (with full-name `title` tooltip), aligned `Archived` badge and card footers, untouched `CardDescription` styling, and Vitest unit tests. |

## 4. Surgical Upstream Doc Deltas
After `BATCH-004` is grilled and approved (followed by `atool approve <artifact>` + `atool roadmap sync-hashes`):
- `docs/context/project-context.md`: Surgical clarification in Section 4.1 (project names are automatically normalized to Title Case across UI and API) and Section 4.2 (request descriptions are authored via a simple client-friendly Rich Text Editor stored as sanitized Markdown).
- `docs/design/design-system.md`: Surgical update to Section 6.1 documenting the minimal New Request Rich Text Editor toolbar, inline circled `?` Request Type help Popover pattern, and adaptive multi-line Workspace card title typography.

## 5. Open Questions & Ambiguities
None — all ambiguities resolved.
