---
name: agentic-team
description: Optional Team Mode — Partition architectural boundaries, manage roster and cross-feature contracts, assign specs conflict-free, guard boundaries, and verify integration via atool team.
argument_hint: "[setup|preset|authorize|architect|contract|assign|deps|check|board|my-work|integrate] [details]"
phase: 8
---

# Optional Multi-Developer & Team Development Mode (`/agentic-team`)

Adopt the **System Planner** & **Verification Reviewer** roles (`.agentic/core/agents/system-planner.md`, `.agentic/core/agents/verification-reviewer.md`).

Use this skill when `workflow.mode` is `"team"` (or when opting an existing project into Team Mode) to distribute work **at the architectural and specification level**—establishing disjoint feature ownership, shared primitives, DB schema boundaries, and versioned contracts *before* parallel implementation starts.

## 1. Mandatory Context & Status Load (Always Run First)
```bash
atool team status --json
atool brief --json
```
- If `workflow_mode == "individual"`, ask whether the developer wants to opt in via `atool team init` (or `atool team mode team`). Never enable Team Mode silently.
- Inspect active developer identity via `atool team whoami --json` (`--dev <id>` → `ATOOL_DEVELOPER` → `git config user.email`) and verify role/feature authorization via `atool team authorize <action> [--spec <id>] --json`.
- **Fail-Closed Authority & Feature Access ≠ Feature Authorization:** On all Team Mode mutations (`preset`, `mode`, `member add|update|remove`, `contract new`, `assign`, `unassign`, `roadmap add|start|block|supersede|complete`, `approve`, `integrate`), identity resolves strictly from `ATOOL_DEVELOPER` or `git config user.email` (`--dev` is read-only only). Non-Lead developers cannot bypass gates with `--force` and are strictly scoped to their explicitly assigned specs.

## 2. Architecture-First Team Operations

### A. Roster, Presets & Authorization Diagnostics
```bash
atool team init [--preset lite|standard|strict] --json
atool team preset <lite|standard|strict> --json
atool team member add [id] --name "<Name>" --role <lead|developer|shared-owner> --email "<email>" [--responsibilities "<scope>"] --json
atool team member list --json
atool team validate-roster --json
atool team authorize <action> [--spec <spec-id>] [--dev <id>] --json
```

### B. Architectural Partitioning (`docs/team/architecture-map.yaml`)
Before assigning tasks to developers, read `docs/context/project-context.md`, `docs/database/` (if enabled), `docs/design/` (if enabled), and `docs/roadmap/roadmap.yaml`:
1. Partition the system into cohesive, non-overlapping `modules` with explicit `owner`, `responsibilities`, disjoint POSIX `paths` globs, `db_schemas`, `migration_paths`, `provides_contracts`, and `consumes_contracts`.
2. Extract cross-cutting components, services, utilities, and shared schemas into `shared_resources` with an explicit `owner` (`lead` or `shared-owner`), `paths`, optional prerequisite `foundation_spec`, and optional `contract`.
3. Run deterministic validation:
   ```bash
   atool team validate --json
   ```
   Fix all overlap, DB schema, and ownership errors immediately.
4. Present the architectural map for explicit human confirmation, then lock it:
   ```bash
   atool approve architecture-map
   ```

### C. Cross-Feature Contracts (`docs/team/contracts/<id>.md`)
For every integration point between features or shared resources:
1. Create the contract file:
   ```bash
   atool team contract new <contract-id> --owner <member-id> --kind <api|service|data|event|ui|schema> --provider <module-id> --consumer <module-or-spec> --json
   ```
2. Draft exact interfaces, schemas, error payloads, compatibility rules, and integration expectations inside `docs/team/contracts/<contract-id>.md`.
3. Clear every `- [ ]` item under `## Open Questions & Ambiguities` (replacing with `None — all ambiguities resolved.`).
4. After explicit human confirmation, lock the contract:
   ```bash
   atool approve contract <contract-id>
   ```
   *(Approved contracts unlock contract-first parallel starts for dependent specs and enforce SHA-256 drift locks via `atool check`.)*

### D. Conflict-Free Task Assignment & Dependency Analysis
1. Assign each roadmap spec into its isolated per-spec file `docs/team/features/<spec-id>.yaml` (preventing Git merge conflicts across branches):
   ```bash
   atool team assign <spec-id> --owner <member-id> [--module <module-id>] [--path "<glob>"] [--shared "<res-id>"] [--provides "<cid>"] [--consumes "<cid>"] [--db-schema "<table>"] [--migration-path "<glob>"] [--integration-point "<note>"] --json
   ```
   - `atool team assign` blocks overlapping file paths, DB schema conflicts, migration collisions, and missing contracts before writing.
2. Check pre-start readiness & contract-first unlocking:
   ```bash
   atool team deps <spec-id> --json
   ```
3. Inspect centralized team coordination & personal developer queue:
   ```bash
   atool team board --json
   atool team my-work [--dev <id>] --json
   ```

### E. Ownership Boundary Guard Check
During implementation and before verification/integration, verify working-tree edits respect declared boundaries and contract hashes:
```bash
atool team check <spec-id> --context <dev|verify|integrate> --json
```
- Never silently edit another developer's owned files, another module's migrations, or a read-only `shared_resources` path.

### F. Cross-Feature Integration Verification (`PENDING INTEGRATION` → `INTEGRATION COMPLETED`)
When a feature with dependencies, contracts, or integration points passes `/agentic-verify`, `atool roadmap complete <spec-id>` automatically transitions it to `PENDING INTEGRATION`. To complete integration:
1. Confirm all upstream `depends_on` specs are `IMPLEMENTED` or `INTEGRATION COMPLETED`.
2. Run `atool team check <spec-id> --context integrate --json` and `atool verify <spec-id> --json`.
3. Using `.agentic/core/templates/integration.md`, write `specs/<spec-id>-<slug>/integration.md` recording concrete `- [x]` evidence for contract compatibility, cross-feature integration tests, boundary cleanliness, and automated check results.
4. Present the integration report for explicit human sign-off, then run:
   ```bash
   atool team integrate <spec-id>
   ```
   This stamps `INTEGRATION COMPLETED`, updates `docs/roadmap/ROADMAP.md`, and refreshes `docs/team/BOARD.md`.
