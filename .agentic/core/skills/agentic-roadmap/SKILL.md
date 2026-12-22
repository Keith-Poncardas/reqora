---
name: agentic-roadmap
description: Phase 5 — Analyze project context and database design to generate a dependency-ordered roadmap (roadmap.yaml + ROADMAP.md), including collaborative team ownership and conflict minimization in Team Mode.
argument_hint: "[optional re-plan note]"
phase: 5
---

# Phase 5 — Development Roadmap Generation & Progress Tracking

Adopt the **System Planner** role (`.agentic/core/agents/system-planner.md`).

## Startup Gate
1. Run `atool check --phase roadmap --json`.
   - **Team Mode Authorization Gate (`workflow.mode: team`):** Also run `atool team authorize approve.project --json`. If either `atool check` or `atool team authorize` exits with `1` (unresolved identity, missing Lead Developer, or non-Lead Developer role), **stop immediately**—do not author or edit `docs/roadmap/roadmap.yaml`. Clearly explain that having codebase/spec access does not grant roadmap governance authority; only a Lead Developer may create, reorganize, or assign features in the team roadmap.
2. If exit code is `2` (unapproved prerequisite or upstream drift), pause, report the exact findings, and obtain explicit developer confirmation before proceeding.
3. Automatically read:
   - `docs/context/project-context.md`
   - `docs/database/erd.md` and `docs/database/architecture.md` (unless `not-applicable`)
   - `docs/design/design-system.md` and `docs/design/tokens.json` (unless `not-applicable`)
   - `.agentic/memory/decisions.md` and `.agentic/config.yaml`
   - In **Team Mode (`workflow.mode: team`)**, also read:
     - `docs/team/roster.yaml` (Lead Developer(s), Developers, roles, and `responsibilities`)
     - `docs/team/guidelines.md` (if present)
     - `docs/team/architecture-map.yaml` and `docs/team/contracts/*.md` (if present)

## Dependency-Driven Sequencing
Do **not** blindly copy feature order from `project-context.md`. Sequence phases and specifications by:
- Core project foundations and shared infrastructure first.
- Database schema/data-layer dependencies before dependent business workflows.
- Business priority (`critical` -> `high` -> `medium` -> `low`) and incremental end-to-end vertical value slices.
- Technical complexity and early risk burn-down.

Keep every specification **small, cohesive, and independently verifiable**—never put an entire phase into one monolithic specification.

## Team Mode Collaborative Roadmap Planning (`workflow.mode: team`)
When `workflow.mode` is `team`, design the roadmap specifically for **collaborative multi-developer execution** rather than a single-developer queue:
1. **Verify Roster Readiness:** Confirm `docs/team/roster.yaml` has at least one Lead Developer (`atool team validate-roster --json`). If the team roster is not configured yet, direct the Lead to run `/agentic-assign-team` first.
2. **Partition Responsibilities & Feature Ownership:**
   - Assign **Lead Developer** responsibilities explicitly (foundations, shared infrastructure, cross-feature contracts, high-risk architecture, and governance tasks).
   - Distribute feature implementation specs cleanly across individual **Developers** according to their declared `responsibilities` in `docs/team/roster.yaml` so every Developer has a clear, authorized queue and never overlaps with another developer's modules.
   - Leave specs unassigned only when intentionally deferred to the **Unassigned Backlog (Lead Triage Required)**—Developers will be blocked from starting unassigned specs until the Lead assigns them.
3. **Populate Collaborative Planning Metadata on Every Spec:**
   - `owner`: lowercase member ID from `docs/team/roster.yaml` (or omit for unassigned backlog)
   - `priority`: `critical | high | medium | low`
   - `coordination`: `independent` (self-contained work safe to build in isolation) or `coordinated` (requires syncing with peers, upstream dependencies, contracts, or shared resources)
   - `parallelizable`: `true | false` (note: a `coordinated` spec can still be `parallelizable: true` when unlocked via an approved shared contract)
   - `coordination_notes`: concise explanation of who/what must be coordinated (e.g., contract ID, shared API, handoff sequence)
   - `conflict_risks`: list of concrete potential concurrent development hazards (overlapping routers/files, shared components, DB migrations) and how the decomposition minimizes them
4. **Minimize Conflicts & Duplication:**
   - Isolate file/directory boundaries per developer so two concurrent specs do not edit the same files or duplicate shared utilities.
   - Sequence shared foundations and cross-feature contracts before dependent consumer specs.
   - After validating and rendering `roadmap.yaml`, synchronize isolated per-spec boundary files via `atool team assign <SPEC-ID> --owner <MEMBER-ID> ...` (and refresh `docs/team/BOARD.md` via `atool team board`) whenever `standard`/`strict` presets or explicit path/contract boundaries are used.

## Generate `docs/roadmap/roadmap.yaml` & Render `ROADMAP.md`
1. Follow `.agentic/core/templates/roadmap.yaml`.
2. Give every phase an `id` (`PHASE-1`, `PHASE-2`, ...), `title`, `milestone`, and `specs` list.
3. Give every specification:
   - Unique `id` (e.g., `P1-S1`, `P1-S2`) and URL-safe `slug`
   - `title`, `objective`, `scope`, `deliverables`
   - `requirements` (traceability references back to `project-context.md`)
   - `depends_on` (exact spec IDs; must form an acyclic DAG)
   - In Team Mode: `owner`, `priority`, `coordination`, `parallelizable`, `coordination_notes`, and `conflict_risks`
   - `acceptance_criteria` (concrete, objectively verifiable statements)
   - `status: PLANNED` (if updating an existing roadmap, **preserve** all `IMPLEMENTED`, `IN PROGRESS`, `PENDING INTEGRATION`, `INTEGRATION COMPLETED`, `BLOCKED`, and `SUPERSEDED` statuses and history—never silently delete completed or invalidated specs; use `atool roadmap supersede` instead)
4. Run deterministic validation and rendering:
   ```bash
   atool roadmap validate
   atool roadmap render
   ```
   Fix any validation, unknown-owner, or dependency-cycle errors immediately.

## Explicit Approval Gate
- Present the generated roadmap phases, specification breakdown, dependency graph, and (in Team Mode) Lead vs. per-Developer ownership distribution, independent vs. coordinated tracks, and concurrent conflict risks for developer review.
- Only after explicit developer (Lead Developer in Team Mode) confirmation, run:
  ```bash
  atool approve roadmap
  atool roadmap render
  ```
- **Individual Mode:** Remind the developer to begin Phase 6 one specification at a time with `/agentic-spec`. Never start implementing automatically.
- **Team Mode:** Confirm each Developer can inspect strictly their own authorized actionable queue via `atool roadmap next` and `atool team my-work`, and direct the Lead to finalize any remaining `architecture-map.yaml` boundaries, contracts, or `atool team assign` rules via `/agentic-team` before parallel execution starts.
