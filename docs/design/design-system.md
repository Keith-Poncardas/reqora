---
artifact: design-system
status: approved
version: 8
updated_at: '2026-12-23T14:24:02Z'
upstream_hashes:
  project_context: f33411d79f7f6354e36942368c1269c97007125d14b289a848145f65c3a144c8
---

# UI/UX Design System — Reqora

## 1. Visual Direction & Preferred Design Skill
- **Aesthetic Direction:** Minimalist, modern, calm, and high-craft productivity interface inspired by `shadcn/ui`. Built on a crisp neutral monochrome foundation (`zinc`) with 1px structural borders, generous whitespace, legible typography, and restrained semantic status accents. Designed to feel approachable for non-technical clients while remaining fast and information-dense enough for developers managing multiple projects.
- **Preferred Design Skill:** Built-in `/agentic-design` (`workflow.design.preferred_skill` not overridden in `.agentic/config.yaml`).
- **UI Framework / Component Library:** **SvelteKit** (pure SPA mode via Vite + `@sveltejs/adapter-static`, `ssr = false`), **Tailwind CSS v4**, **`shadcn-svelte`** (Bits UI accessible primitives), and **`lucide-svelte`** (consistent `1.75px` stroke icons).
- **Theme Support:**
  1. **Light Mode** (default)
  2. **Dark Mode**
  3. **System Default** (tracks `prefers-color-scheme`)
  - Persisted in `localStorage` (`reqora-theme`) and applied via a tiny pre-paint script on `<html>` (`class="dark"`) to eliminate theme flicker (FOUC).
- **Brand Identity & Logo Specification (`Reqora`):**
  - **Product Name:** `Reqora` (wordmark set in `Inter`, `600` weight, `-0.025em` tracking).
  - **Logo Mark:** Minimal geometric monogram built on a `24×24` pixel grid—a crisp rounded frame containing stacked request-queue bars converging into a forward-progress stem that forms a subtle, distinctive **"R"** silhouette. Renders cleanly in solid `foreground` monochrome at `24px`, `20px`, and `16px` favicon sizes (light/dark SVG favicon via `prefers-color-scheme`).
  - **Reference SVG Geometry (Design Spec):**
    ```svg
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" aria-label="Reqora">
      <rect x="2" y="2" width="20" height="20" rx="5" fill="currentColor" />
      <path d="M7.5 7.5H13.25C15.0449 7.5 16.5 8.95507 16.5 10.75C16.5 12.2756 15.449 13.5557 14.0312 13.9062L16.75 17H13.9L11.55 14.15H9.75V17H7.5V7.5ZM9.75 9.55V12.1H13.05C13.7956 12.1 14.4 11.4956 14.4 10.75C14.4 10.0044 13.7956 9.55 13.05 9.55H9.75Z" fill="var(--background, #FFFFFF)" />
    </svg>
    ```
  - Avoid generic clip-art, multi-color gradient swooshes, or overly intricate marks that blur at favicon scale.

## 2. Custom References Index
- `docs/design/references/` — No developer-supplied visual files or external Figma URLs added yet (`README.md` only).
- Machine-readable token companion: `docs/design/tokens.json`.

## 3. Color Palette & Semantic Tokens
All tokens are defined as CSS custom properties in `tokens.json` (and mapped to Tailwind v4 `@theme` tokens) so Light and Dark themes switch instantaneously without layout shift.

### 3.1 Core Surface, Text & Control Tokens (`shadcn-svelte` Zinc Base)

| Token | Light Mode (Default) | Dark Mode | Usage |
|---|---|---|---|
| `--background` | `#FFFFFF` | `#09090B` | Main application canvas |
| `--foreground` | `#09090B` | `#FAFAFA` | Primary text and headings |
| `--card` | `#FFFFFF` | `#0F0F12` | Kanban cards, panels, dialogs |
| `--card-foreground` | `#09090B` | `#FAFAFA` | Primary text inside cards |
| `--popover` | `#FFFFFF` | `#121216` | Popovers, dropdown menus, notification tray |
| `--popover-foreground` | `#09090B` | `#FAFAFA` | Text inside floating surfaces |
| `--muted` | `#F4F4F5` | `#18181B` | Kanban column track, subtle fills, sidebar active bg |
| `--muted-foreground` | `#52525B` | `#A1A1AA` | Timestamps, helper text, secondary metadata |
| `--primary` | `#18181B` | `#FAFAFA` | Primary CTAs (`New Request`, `Approve`, `Send`) |
| `--primary-foreground` | `#FAFAFA` | `#18181B` | Text/icon on primary buttons |
| `--secondary` | `#F4F4F5` | `#27272A` | Secondary buttons, role pills, tag chips |
| `--secondary-foreground` | `#18181B` | `#FAFAFA` | Text on secondary surfaces |
| `--accent` | `#F4F4F5` | `#27272A` | Hover highlight on menu rows & nav items |
| `--accent-foreground` | `#18181B` | `#FAFAFA` | Text on hovered items |
| `--destructive` | `#DC2626` | `#EF4444` | Decline action, remove member, destructive confirms |
| `--destructive-foreground` | `#FAFAFA` | `#FAFAFA` | Text on destructive buttons |
| `--border` | `#E4E4E7` | `#27272A` | Structural 1px hairlines, card outlines |
| `--input` | `#E4E4E7` | `#27272A` | Form input borders |
| `--ring` | `#18181B` | `#D4D4D8` | Keyboard `:focus-visible` outlines |

### 3.2 Kanban Workflow Status Tokens (6 Finalized Statuses)
Each status uses a calm, WCAG AA-compliant pill surface + subtle border + `8px` dot indicator—never loud solid-color columns.

| Status | Light (Bg / Text / Dot) | Dark (Bg / Text / Dot) | Meaning |
|---|---|---|---|
| **Submitted** | `#F4F4F5` / `#3F3F46` / `#71717A` | `#27272A` / `#D4D4D8` / `#A1A1AA` | Newly submitted (editable by submitter) |
| **Under Review** | `#FEF3C7` / `#92400E` / `#D97706` | `#2E230C` / `#FCD34D` / `#F59E0B` | Developer triaging/evaluating |
| **In Progress** | `#DBEAFE` / `#1E40AF` / `#2563EB` | `#10223E` / `#93C5FD` / `#3B82F6` | Active implementation |
| **Ready for Testing** | `#EDE9FE` / `#5B21B6` / `#7C3AED` | `#23153C` / `#C4B5FD` / `#8B5CF6` | Ready for client verification |
| **Completed** | `#D1FAE5` / `#065F46` / `#059669` | `#0B2B22` / `#6EE7B7` / `#10B981` | Finished by developer |
| **Declined** | `#FEE2E2` / `#991B1B` / `#DC2626` | `#331215` / `#FCA5A5` / `#EF4444` | Not implemented (mandatory reason shown) |

### 3.3 Request Type & System Status Tokens
- **Request Type Badges:** Neutral bordered outline chips (`bg-background border-border text-muted-foreground`) paired with crisp 12px `lucide-svelte` icons (`Bug`, `Sparkles`, `Wrench`, `TrendingUp`, `MessageSquare`, `CircleDot`) so type metadata stays scannable without competing visually with workflow statuses.
- **Role Badges:**
  - `Owner`: Subtle inverted zinc pill (`bg-primary/10 text-foreground border-border`).
  - `Developer`: Subtle blue-tinted outline pill.
  - `Client`: Subtle muted outline pill.
- **Realtime Connection Banner:**
  - Reconnecting / Waking Render server: Soft amber strip (`--status-review-bg` / `--status-review-text`) with subtle spinner.
  - Offline / Error: Soft rose strip with manual `Retry` action.

## 4. Typography & Scale
- **Primary Sans-Serif:** Self-hosted `Inter` (`@fontsource-variable/inter`) with system fallback (`ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif`). Self-hosting avoids external font CDN requests under a strict Content Security Policy (CSP) and preserves user privacy.
- **Monospace:** `JetBrains Mono` / `ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace` — used strictly for inline code in Markdown descriptions, audit log IDs, invite tokens, and technical timestamps.

| Role | Size | Line Height | Weight | Tracking | Usage |
|---|---|---|---|---|---|
| `display` | `24px` (`1.5rem`) | `1.25` | `600` | `-0.025em` | Auth heading, top-level page titles |
| `heading-lg` | `18px` (`1.125rem`) | `1.35` | `600` | `-0.015em` | Project title, drawer/dialog titles |
| `heading-sm` | `14px` (`0.875rem`) | `1.4` | `600` | `-0.01em` | Kanban column headers, section headers |
| `body` | `14px` (`0.875rem`) | `1.5` | `400` | `0` | Request descriptions, chat messages, forms |
| `body-sm` | `13px` (`0.8125rem`) | `1.45` | `400` | `0` | Card previews, comment metadata, sidebar items |
| `caption` | `12px` (`0.75rem`) | `1.35` | `500` | `0.01em` | Badges, column counts, timestamps (`tabular-nums`) |
| `mono-sm` | `12px` (`0.75rem`) | `1.4` | `400` | `0` | Audit log entries, invite links, inline code |

- Always apply `font-variant-numeric: tabular-nums` on Kanban column counts, unread notification counters, and chat/audit timestamps to prevent jitter during live updates.

## 5. Layout, Grid & Spacing
- **Spacing Scale:** Strict 4px base grid (`4px`, `8px`, `12px`, `16px`, `20px`, `24px`, `32px`, `48px`, `64px`).
- **App Shell Geometry:**
  - **Left Sidebar:** `240px` fixed width on desktop (`lg+`), collapsible to `64px` icon rail; converts to a slide-over `Sheet` drawer below `1024px`. Houses Reqora mark, Project Switcher (active & archived projects), Pending Access Requests badge (Owner/Developer), Owner-only Audit Logs link, and User Footer (read-only Google avatar, name, role badge, theme selector, sign out).
  - **Top Header Bar:** `56px` sticky header (`border-b border-border bg-background/95 backdrop-blur`). Left: mobile menu trigger + project name + `Archived` read-only badge (when applicable). Center/Left: workspace tabs (`Board`, `Chat` with unread dot, `Members` for Owner/Dev, `Settings` for Owner). Right: Notification Bell popover + primary `+ New Request` button (hidden/disabled if project is archived).
  - **Connection Status Strip:** Optional `32px` slim banner pinned below header only when WebSocket is waking/reconnecting to Render (`"Waking server / Reconnecting..."`) or offline.
  - **Kanban Board Workspace:** Full-width horizontal scroll region (`p-4 md:p-6`, `gap-4`) containing 6 equal columns (`304px` wide on desktop; on `< 768px`, switches to a status-filter tab bar + single full-width column stack for effortless mobile scanning).
  - **Group Chat Workspace:** Centered max-width container (`max-w-4xl mx-auto`) or full-pane flex column with sticky header, scrollable cursor-paginated history (`Load older messages`), ephemeral typing bar, read-receipt avatar strip, and sticky composer (`max-h-36` auto-growing textarea).
  - **Admin / Audit Views:** Constrained readable width (`max-w-6xl mx-auto px-4 md:px-6 py-6`).
- **Breakpoints:** `sm: 640px`, `md: 768px`, `lg: 1024px`, `xl: 1280px`, `2xl: 1536px`.
- **Border Radii:**
  - `sm`: `4px` (inline code, small pills)
  - `md`: `6px` (buttons, inputs, nav items)
  - `lg`: `8px` (`--radius`, cards, column tracks, dialogs)
  - `xl`: `12px` (auth card, elevated modals)
  - `full`: `9999px` (Google avatars, status dots, notification badges)
- **Elevation & Borders:** Flat, border-first design. Cards rely on `1px solid var(--border)` with subtle hover border tightening; soft shadows are reserved exclusively for floating `Popover`/`DropdownMenu`/`Dialog` layers and actively dragged Kanban cards.

## 6. Component Patterns & States
All primitives are sourced from `shadcn-svelte` (customized strictly via CSS variables—no bloated extra UI kits):

### 6.1 Core Screen & Component Patterns
1. **Google OAuth Sign-In (`/login`):**
   - Centered minimal card (`max-w-sm`, `rounded-xl`, `1px` `--border`, `--shadow-popover`), Reqora logo + `"Sign in to Reqora"` heading + crisp one-line subtitle, optional allowlisted OAuth error alert, and a single full-width `"Continue with Google"` button with Google icon, paired with a compact top-right theme switcher. No footer disclaimer copy, and zero email/password inputs or sign-up tabs.
2. **Project Invite & Access Request (`/invite/[token]`):**
   - Centered card showing the project title and clear onboarding state:
     - Unauthenticated → `"Continue with Google to request access"`.
     - Authenticated (not a member) → Project title heading (`break-words`) + invisible/managed **Cloudflare Turnstile** widget + static `"Request Access"` button (never interpolating arbitrary-length project names into CTAs; responsive wrapping `h-auto min-h-10 whitespace-normal py-2.5 text-center` on invite CTAs for narrow viewports).
     - Pending → Calm status card (`"Access Requested — Waiting for developer approval"`).
     - Declined → Respectful notice explaining access was not approved.
     - Already approved → Immediate redirect to the project board.
3. **Kanban Board & Request Cards:**
   - **Column Header:** Status dot + client-friendly status name + `tabular-nums` count badge.
   - **Request Card (`Card`):** Displays Request Type chip (icon + label), concise 2-line Title, submitter Google avatar + name, relative updated timestamp, and comment count badge (if > 0). **Never displays priority or urgency.**
   - **Developer Controls:** Subtle grip handle (`GripVertical`) on hover for drag-and-drop PLUS a `•••` / `"Move status"` keyboard-accessible dropdown on every card. Moving any card to `Declined` opens a mandatory **`Decline Request` Dialog** requiring a written explanation before submission.
   - **Client Controls:** Standard pointer cursor (no drag handle, no drop targets); clicking opens the Request Detail `Sheet`.
4. **New Request Modal & Request Detail Drawer (`Sheet`, `560px` desktop / full-width mobile):**
   - **New Request / Edit Request Modal (`RequestFormDialog`):** Includes an inline circled `?` (`CircleQuestionMark`) help trigger beside the `Request type` heading using the reusable `Popover` wrapper (hover, click, and keyboard accessible) explaining all 6 request types in plain everyday language, plus a minimal, zero-dependency Rich Text Editor (strictly Headings, Normal text, Bold, Bulleted lists, Numbered lists, and an inline `Popover` for `http(s)` Links) replacing raw Markdown input and separate preview tabs while serializing cleanly to sanitized Markdown.
   - **Home Workspace Project Cards (`/`):** Project card titles avoid single-line truncation via responsive bold length tiers (`16px` ≤ 28 chars, `14px` 29–55 chars wrapping across lines, `13px` > 55 chars with a 3-line fallback clamp and full-name `title` tooltip), preserving `CardDescription` styling and compact single-line sidebar/header titles.
   - Header: Status pill (interactive `Select` dropdown for Developers/Owner; static badge for Clients), Request Type chip, and `Edit` / `Withdraw` buttons (visible **only** to the submitting client while status is `Submitted`).
   - Body: Sanitized Markdown description (strict allowlist rendering), optional Reference URL card (external link with `rel="noopener noreferrer"`), and highlighted `Declined` explanation callout box when status is `Declined`.
   - Comments Section: Chronological per-request comment thread with Google avatars, timestamps, and lightweight composer (disabled if project is archived).
5. **Project Group Chat:**
   - Cursor-paginated chronological feed; consecutive messages by the same author within 5 minutes visually group under one avatar/name header.
   - Displays sender's Google avatar, display name, subtle role badge, timestamp, and `(edited)` tag when modified.
   - Soft-deleted messages render as muted italic `"This message was deleted"` preserving thread order.
   - Hover/focus toolbar on the user's own messages exposes `Edit` (inline textarea with `Save`/`Cancel`) and `Delete` (confirmation popover/dialog).
   - Footer displays ephemeral typing indicator (`"Maya is typing..."`) and subtle read-receipt watermark (`Seen by` overlapping 18px Google avatars with tooltip listing reader names).
6. **Notifications Popover & User Settings:**
   - Bell button in top bar with crisp numeric unread badge (`9+` cap).
   - Popover lists real-time notifications (icon, concise summary, relative timestamp, unread dot), `"Mark all as read"` action, and click-through deep-linking to the exact project/request/chat.
   - User Settings modal/page includes **Theme switcher** (Light / Dark / System), **Email notifications mute toggle**, client-side **Notification sounds toggle** (persisted in `localStorage`), and read-only Google profile summary (avatar + name + email, explicitly non-editable).
7. **Owner Management & Security Audit Log:**
   - **Members & Access Requests tab:** Pending client requests with one-click `Approve` / `Decline`, active member roster with role tags, Developer assignment controls, and `Remove Member` with `AlertDialog` confirmation.
   - **Project Settings tab (Owner):** Edit title/description, copy/rotate/revoke shareable invite link, `Archive` / `Unarchive` project toggle, and gated `Delete Archived Project` action (only enabled once archived, requiring typing the project name to confirm).
   - **Audit Logs page (Owner only):** Clean sortable/filterable data table (`Timestamp`, `Actor`, `Action`, `Target`, `IP / Metadata`) with monospace event codes and pagination.

### 6.2 Required Interaction States
- **Hover / Active:** Subtle surface tint (`--accent`) or border darkening; buttons darken/lighten cleanly with zero layout shift.
- **Focus Visible:** `2px` `--ring` outline with `2px` offset across every interactive element.
- **Loading:** Initial page boot (`#reqora-boot-loader` in `app.html`) and SPA session hydration (`AuthGuard`) share a unified minimal centered monochrome Reqora loader directly on `--background` (theme-aware `24px` Reqora monogram + wordmark above a slim `112px × 2px` indeterminate monochrome progress bar, zero visible text clutter, smooth `150ms` fade-out, reduced-motion safe). In-page workspace data fetching uses structural `Skeleton` placeholders mirroring actual Kanban cards, chat bubbles, and table rows.
- **Empty States:** Centered muted icon + one-sentence explanation + direct CTA (e.g., `"No requests yet — submit a bug report or feature idea to get started."`, `"No messages yet — start the conversation with your project team."`).
- **Error States:** Non-technical, sanitized user-facing alerts/toasts (`Sonner` via `shadcn-svelte`) with a `Retry` action—never showing raw server stack traces or database errors.
- **Archived / Read-Only State:** Persistent muted banner at the top of the project (`"This project is archived and read-only."`) with all creation/mutation composers cleanly disabled.

## 7. Accessibility & Responsiveness
- **Contrast Target:** Strict **WCAG 2.1 Level AA** (`≥ 4.5:1` normal text, `≥ 3:1` large text, icons, and form/card boundaries) verified across both Light and Dark themes.
- **Keyboard Navigation:**
  - Full `Tab` / `Shift+Tab` / `Enter` / `Escape` navigation across all menus, drawers, modals, and forms (backed by Bits UI accessibility primitives).
  - **Drag-and-Drop Parity:** Every draggable Kanban card MUST provide a keyboard-accessible `"Change status"` menu so Developers never depend exclusively on pointer drag-and-drop.
- **ARIA & Screen Readers:**
  - Semantic landmarks (`<nav>`, `<main>`, `<header>`, `<aside>`), single `<h1>` per view.
  - `aria-live="polite"` regions for real-time toasts, WebSocket connection status banner, unread notification updates, and typing indicators.
  - Explicit `aria-label` attributes on all icon-only controls (notification bell, sidebar collapse, card actions, message edit/delete).
- **Responsive Touch & Viewport Targets:**
  - Minimum `40px–44px` tap targets on mobile controls.
  - Mobile Kanban switches from 6-column horizontal sprawl to status pill tabs + vertical card list (`< 768px`), ensuring comfortable one-handed reading for clients on phones.

## 8. Motion & Micro-Interactions
- **Timing Tokens:**
  - `fast`: `100ms` (hover fills, button press, checkbox ticks)
  - `base`: `150ms` (popovers, dropdowns, tooltips, status pills)
  - `slow`: `200ms` (Request Detail `Sheet`, `Dialog` open/close, sidebar collapse)
- **Easing:** `cubic-bezier(0.16, 1, 0.3, 1)` (crisp ease-out for entering overlays) and `ease-in` (`120ms`) for exits.
- **Kanban Drag Feedback:** Active dragged cards use a pointer-driven floating overlay lifted above the board with subtle scale (`scale(1.02)`), classic Trello clockwise tilt (`rotate(2.5deg)`), and an elevated layered shadow (`--shadow-dragged-card`, tuned for Light and Dark modes) while leaving a recessed dashed placeholder in the origin slot. Hovered destination status columns highlight with a crisp `1px dashed` `--ring` border and display a top card-height landing placeholder; releasing the card smoothly animates (`180ms`, `cubic-bezier(0.16, 1, 0.3, 1)`) rotation back to `0deg`, scale to `1`, and elevation back to the flat resting border. Live remote status moves subtly pulse the moved card border once (`600ms`) so clients/developers immediately spot updates.
- **Reduced Motion:** Honor `@media (prefers-reduced-motion: reduce)` globally by clamping transitions to `0.01ms` and disabling slide, tilt, scale, and drop-flight transforms while preserving drag-and-drop and clear drop-target highlights.

## 9. Explicit Anti-Patterns
- **No Priority or Urgency UI:** Never render priority dropdowns, `Urgent`/`ASAP`/`High` badges, severity stars, or urgency sort controls anywhere in the UI (hard invariant from `docs/context/project-context.md`).
- **No Email/Password Auth UI:** Never render email inputs, password fields, forgot-password links, or manual registration forms (Google OAuth exclusively).
- **No Custom Avatar Upload UI:** Never expose profile picture uploaders, croppers, or avatar pickers (reuse Google profile avatars only).
- **No File/Image Upload Dropzones in v1:** Do not add attachment buttons or dropzones to requests or chat in v1 (reference URLs only).
- **No Visual Clutter or Generic AI Styling:** Avoid neon gradients, glassmorphism blur cards, heavy drop shadows, full-saturated colored Kanban columns, or overly dense Jira-style tables that intimidate non-technical clients.
- **No Mouse-Only Interactions:** Never require hover-only discovery for essential actions on touch devices or drag-only status transitions for keyboard users.
- **No Silent Cold-Start Freezes:** Never leave users staring at a dead screen when Render's free instance sleeps—always surface the subtle `"Waking server / Reconnecting..."` status indicator and sync missed updates automatically.
