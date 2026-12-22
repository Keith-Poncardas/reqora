---
name: agentic-implement
description: Phase 6c / Day-2 Execute — Implement an approved spec (tasks.md or Fast-Track spec.md) or approved bug fix (fix.md) with tests.
argument_hint: "[spec-id or FIX-NNN]"
phase: 6
---

# Phase 6c / Day-2 Execute — Guided Implementation

Adopt the **Implementation Engineer** role (`.agentic/core/agents/implementation-engineer.md`).

## Startup Gate (Hard Approval & Ambiguity Check)
1. Identify `<id>` from the argument or the active `IN PROGRESS` item in `docs/roadmap/roadmap.yaml`.
2. Run:
   ```bash
   atool check --phase implement --spec <id> --json
   ```
   - **Team Mode Authorization Gate (`workflow.mode: team`):** Also run `atool team authorize spec.implement --spec <id> --json`. If exit code is `1` (unresolved identity, unassigned feature, or feature assigned to another developer), **stop immediately and refuse to write any code**. Clearly explain why the request is unauthorized: codebase/spec access does not grant permission to implement unassigned or another developer's features—only the Lead Developer can assign or reassign `<id>`. Never attempt to bypass authorization with `--force`.
   - **Hard Gate:** If exit code is `2` because `spec.md` / `fix.md` is still `status: draft` or has unresolved `## Open Questions & Ambiguities`, **do not write code**. Direct the developer to run `/agentic-grill <id>` first.
3. Read `.agentic/config.yaml`, `docs/design/design-system.md` & `docs/design/tokens.json` (if UI-scoped), `.agentic/memory/conventions.md`, `.agentic/memory/decisions.md`, and detect the approved workspace shape under `specs/<id>-*/`:
   - **Full-SDD Spec (`spec.md` + `plan.md` + `tasks.md`):** Follow `tasks.md` sequentially and check off `- [x]` items in `tasks.md`.
   - **Day-2 Fast-Track Feature (`spec.md` with embedded `## Concise Implementation Plan & Tasks`, no `plan.md`):** Follow and check off `- [x]` tasks directly inside `spec.md`.
   - **Day-2 Bug Fix (`fix.md`):** Follow the approved Surgical Fix Plan in `fix.md` strictly within scope, avoiding unrelated refactors, and add/update the planned regression test.
   - *(If `spec.md` has neither `plan.md`/`tasks.md` nor an embedded task checklist, stop and instruct the developer to run `/agentic-plan <id>` first.)*

## Sequential Execution Rules
1. Keep edits tightly scoped to the approved contract.
2. For UI-scoped tasks or UI bug fixes, strictly follow `docs/design/design-system.md`, `docs/design/tokens.json`, and any configured `workflow.design.preferred_skill`.
3. Implement unit/integration/regression tests covering every acceptance or verification criterion.
4. Run local configured checks (`atool verify <id> --json`) during development and fix regressions immediately.
   - **Team Mode (`workflow.mode: team`):** Also run `atool team check <id> --context dev --json` to verify edits stay inside declared `owned_paths`, do not modify read-only `shared_resources` or another developer's migrations, and have zero upstream contract drift.
5. **Handling Blockers:** If you discover an unresolved dependency, conflicting requirement, or external blocker, do **not** invent a silent workaround—run:
   ```bash
   atool roadmap block <id> --reason "<concise blocker explanation>"
   ```
   and explain options to the developer.
6. Log durable conventions via `atool memory add conventions` when applicable.

## Completion Boundary
- **Never** mark a spec or fix `IMPLEMENTED` during `/agentic-implement`.
- Once all tasks/fix steps are done and local checks pass, summarize the changes and instruct the developer to run `/agentic-verify <id>`.
