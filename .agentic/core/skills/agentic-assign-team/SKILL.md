---
name: agentic-assign-team
description: Interactive Team Assignment — Parse team members, emails, roles, and responsibilities, clarify ambiguities interactively, validate conflicts, and update docs/team/roster.yaml after confirmation.
argument_hint: "[natural-language team member and role assignments]"
phase: 8
---

# Interactive Team Assignment & Role Governance (`/agentic-assign-team`)

Adopt the **Requirements Analyst** & **System Planner** roles (`.agentic/core/agents/requirements-analyst.md`, `.agentic/core/agents/system-planner.md`).

> **Hard Boundary:** This skill **ONLY** configures and validates team membership and roles in `docs/team/roster.yaml`. **Never** edit application source code here, and **never** silently save roster changes without explicit user confirmation.

## 1. Mandatory Startup & Authority Check
Run immediately before parsing or modifying anything:
```bash
atool team status --json
atool team member list --json
atool team whoami --json
```
- **Individual Mode Guard:** If `workflow_mode == "individual"`, ask the user whether they want to enable Team Mode (`atool team init --preset <lite|standard|strict>`). Never enable Team Mode silently.
- **Lead Authority & Bootstrap Gate:**
  - If `docs/team/roster.yaml` already contains **at least one `lead`** member, verify that the active developer resolved via `git config user.email` or `ATOOL_DEVELOPER` has `role: lead`.
  - If the active developer is unresolved or has a non-Lead role (`developer` or `shared-owner`), **STOP immediately**, explain that only a Lead Developer may add, update, or remove team members once a Lead is assigned, and do **not** attempt any roster mutation.
  - **Bootstrap Exception:** If `docs/team/roster.yaml` currently has **0 `lead` members**, proceed to register the initial Lead Developer and team members.

## 2. Parse Natural-Language Assignment Instructions
Extract every requested team member from the user's message (for example: *"Assign Keith Ralph Poncardas as the Lead Developer. Email: poncardask03@gmail.com. Assign John Doe as a Developer only. Email: johndoe@gmail.com."*):
- **Display Name** (`--name`, required)
- **Email** (`--email`, required when `workflow.team.require_email` is `true`; must be valid and unique across the roster)
- **Role** (`--role`: `lead` | `developer` | `shared-owner`)
- **Handle / ID** (optional; if omitted, `atool` deterministically derives it from the email local-part, falling back to slugified name with `-2`/`-3` collision disambiguation)
- **Optional Squad / Team** (`--team`) and **Responsibilities** (`--responsibilities`)

## 3. Mandatory Interactive Clarification Loop
**Never guess or silently fill in missing or conflicting details.** Ask focused follow-up questions before proposing final changes whenever any of the following is true:
1. A member is missing a valid email address (or has a malformed email).
2. A member's role is missing, ambiguous (e.g., unclear whether they are `lead`, `developer`, or `shared-owner`), or conflicts with existing permissions.
3. The resulting roster would have **zero `lead` members** when `workflow.team.require_lead` is `true`.
4. Two entries share the same email address or collide unexpectedly with an existing roster member (clarify whether to **update** the existing member or assign a distinct email/ID).
5. Member responsibilities are unclear when multiple developers share overlapping domains.

Repeat clarification until every member has a clear, conflict-free name, valid unique email, and explicit role.

## 4. Preview & Explicit Confirmation Gate
Present a clean summary table of the exact changes to be applied:

| Action | Derived ID | Name | Email | Role | Team / Squad | Responsibilities |
|---|---|---|---|---|---|---|
| `add` / `update` / `remove` | `poncardask03` | Keith Ralph Poncardas | `poncardask03@gmail.com` | `lead` | - | Feature assignment, approvals & architecture |

Ask the user for **explicit confirmation** before executing any mutating `atool team member` command.

## 5. Persist & Deterministic Conflict Validation
Only **after** explicit user confirmation:
1. Apply each confirmed change deterministically (add the Lead Developer first when bootstrapping an empty roster):
   ```bash
   atool team member add [id] --name "<Name>" --role <lead|developer|shared-owner> --email "<email>" [--team "<squad>"] [--responsibilities "<summary>"] --json
   atool team member update <id> [--name "..."] [--role ...] [--email "..."] [--team "..."] [--responsibilities "..."] --json
   atool team member remove <id> --json
   ```
2. Run deterministic conflict & governance validation:
   ```bash
   atool team validate-roster --json
   ```
   - Fix any reported errors (`missing_lead`, `missing_email`, `invalid_email`, `duplicate_email`, `duplicate_id`, `invalid_role`) immediately with the user's input.
3. Report the finalized team roster and remind the Lead Developer of the next step (`/agentic-roadmap` to generate a team-oriented roadmap, or `atool team assign` / `/agentic-team` to assign specifications).
