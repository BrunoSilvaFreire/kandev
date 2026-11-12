---
created: 2026-10-16
status: draft
requirements:
  - REQ-TASKS-BATCH-002
  - REQ-TASKS-GATE-RECOVERY-001
  - REQ-TASKS-GATE-RECOVERY-002
  - REQ-TASKS-GATE-RECOVERY-003
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
  - ../../specs/tasks/system-design/completion-gate-human-recovery.md
legacy_specs: []
---

# Implementation Plan: Workflow Transition Recovery

## Overview

Two defects from the parallel-implementation work strand tasks and block workflow
transitions. First, the write-once workflow-step coordinator claim
(`task_step_visits.coordinator_session_id`) gates `step_complete_kandev` and
named-transition `move_task_kandev`, but is only written on some step-entry
paths, has no transfer path, and fails closed when empty — so a legitimate step
owner can be `FORBIDDEN` with "coordinator has not been claimed". Second, the
completion gate fails closed (unenrolled plan, stale plan, unverified criteria)
with no human-facing recovery surface after the native controls were removed.

This package closes both gaps: it makes the coordinator claim robust (claim on
create/start, self-claim on empty, durable transfer for replacement sessions)
and restores a human recovery panel plus an agent-requested, inbox-surfaced
criteria-approval path. Pre-existing stuck tasks are recovered through these
surfaces, not a destructive backfill.

## Scope

### In scope

- Coordinator claim on task create/start at a signal-gated step, and empty-claim
  self-claim recovery for the step owner.
- Durable coordinator transfer for a workflow-routed replacement session.
- `human_attestation` evidence subject and human verification.
- A task-detail completion-gate panel with mark-met, move-override, and
  weaken/remove criteria actions on desktop and mobile.
- A `task_completion_criterion` approval subject for `request_approval_kandev`
  with auto-apply on approve and Needs-you Inbox surfacing.
- Role Pipeline prompt alignment so only the coordinator is told to signal.

### Out of scope

- Changing the completion-gate enforcement rules themselves.
- A general coordinator-authority or worker-management UI.
- Office or plugin approval surfaces.
- A destructive backfill that auto-overrides or auto-verifies existing tasks.

## Technical approach

### Coordinator authority (Stream A)

Amend `role-pipeline-batched-implementation`. The claim lives in
`apps/backend/internal/task/repository/sqlite/step_visits.go` and is enforced by
`authorizeWorkflowStepCoordinator` in `apps/backend/internal/mcp/handlers/handlers.go`.

- **Claim robustness (Task 01).** Close the create/start path in
  `apps/backend/internal/orchestrator/task_operations.go`
  (`StartSessionForWorkflowStep`, `LaunchPreparedSession`) so a non-spawned
  session claims a signal-gated step before its first turn. Add an atomic
  self-claim in `authorizeWorkflowStepCoordinator` for an empty claim, gated on a
  nil spawn origin so only the step owner can recover.
- **Transfer (Task 02).** Add `TransferStepVisitCoordinator`, a compare-and-set
  on `coordinator_session_id` scoped to the current visit and the expected
  previous coordinator, callable only from the routing path that selects a
  replacement step owner before its step prompt. Absorbs
  `docs/plans/role-pipeline-coordinator-handoff/task-01-transfer-coordinator.md`.

### Human gate recovery (Stream B)

Implement `completion-gate-human-recovery`.

- **Evidence (Task 03).** Add `TaskCompletionEvidenceHumanAttestation` and make
  `validEvidenceSubject`/`evidenceSubjectCurrentTx` treat it as always current;
  enforce human actor in `VerifyTaskCompletionCriterion`.
- **Panel (Task 04).** New `TaskCompletionGatePanel` in the task detail, reusing
  `apps/web/lib/api/domains/task-completion-gates-api.ts` and the existing
  `completion_override` move plumbing.
- **MCP approval (Task 05).** New `task_completion_criterion` subject and a
  resolver branch in `message_clarification_response.go` that auto-applies a
  human attestation on approve.

## ASCII UI preview

### UI-01: Completion gate panel, desktop task detail (expanded Kanban)

```text
+-----------------------------------------------------------+
| Completion requirements                                   |
| Plan: revision 3 · 2 of 4 verified · Blocked              |
|                                                           |
|   ✓ I1  Widget implementation             verified        |
|   ✓ I2  API contract                      verified        |
|   ○ I3  Migration and backfill            unverified  [Mark met] |
|   ○ I4  End-to-end coverage               unverified  [Mark met] |
|   ⚠ plan  stale: plan modified after enrollment           |
|                                                           |
|   [Override move]        [Edit criteria]                  |
|   History: 6 events                                        |
+-----------------------------------------------------------+
```

Actions confirm in a dialog requiring a reason; failures re-render the current
gate state. `[Edit criteria]` opens the weaken/remove flow. Fixed header strip is
not reintroduced; the panel renders inline under the existing task controls.

### UI-02: Completion gate panel, phone task detail

```text
+------------------------+
| Completion requirements|
| 2 of 4 verified        |
| ○ I3   unverified  ✓   |
| ○ I4   unverified  ✓   |
| [Override move]        |
| [Edit criteria]        |
+------------------------+
```

The phone panel stacks criteria as rows with a tap-to-mark action and collapses
history behind a disclosure. Composer, safe-area, and bottom-navigation clearance
are preserved.

## Tests

| Acceptance criterion | Evidence |
| --- | --- |
| `AC-TASKS-BATCH-002.6` | `step_visits_test.go`: self-claim CAS; `step_complete_test.go`: owner recovers, worker rejected |
| `AC-TASKS-BATCH-002.7` | orchestrator launch tests: create-at-step claim before first turn |
| `AC-TASKS-BATCH-002.5` | `step_visits_test.go`: transfer CAS (stale/worker/wrong-session rejected); orchestrator replacement regression |
| `AC-TASKS-GATE-RECOVERY-002.x` | `completion_gates_test.go` + `completion_gates_test.go` (service): human attestation validation, currency, human-actor enforcement |
| `AC-TASKS-GATE-RECOVERY-003.x` | clarification resolver test: approve auto-applies, revise/reject no-op, idempotent; MCP `request_approval_test.go` |
| `AC-TASKS-GATE-RECOVERY-001.x` | `TaskCompletionGatePanel` Vitest + `task-completion-gate-panel` E2E |

## E2E tests

Desktop `chromium` and mobile `mobile-chrome`:

- Open a task with unverified criteria, verify the panel lists blockers
  (`AC-TASKS-GATE-RECOVERY-001.1`), mark a criterion met
  (`AC-TASKS-GATE-RECOVERY-001.2`), override a blocked move
  (`AC-TASKS-GATE-RECOVERY-001.3`), and weaken an unmet criterion
  (`AC-TASKS-GATE-RECOVERY-001.4`).
- Update `task-coordination-ui-removal.spec.ts` and
  `mobile-task-coordination-ui-removal.spec.ts`, whose "no gate row / no
  completion-gate request" assertions now invert.

## Work orders

- [x] [Task 01: Coordinator claim robustness](task-01-coordinator-claim-robustness.md)
- [x] [Task 02: Coordinator transfer](task-02-coordinator-transfer.md)
- [x] [Task 03: Human attestation evidence](task-03-human-attestation-evidence.md)
- [x] [Task 04: Completion-gate recovery panel](task-04-gate-recovery-panel.md)
- [x] [Task 05: Criteria approval MCP](task-05-criteria-approval-mcp.md)
- [x] [Task 06: Prompt alignment](task-06-prompt-alignment.md)

## Verification results

Backend targeted tests pass across `internal/task/repository/sqlite`,
`internal/clarification`, `internal/mcp/server`, `internal/mcp/handlers`, and
`internal/orchestrator`. Frontend `typecheck` and `eslint` pass on the panel,
hook, and API client. Specification catalog (`list-docs.py validate`, 361
decisions / 1388 specs) and `lint-spec-files.py --all` pass; the Role Pipeline
example/updater parity test passes.

Known gaps: the panel has no dedicated Vitest and the desktop/mobile E2E specs
were inverted but not executed; `pnpm run i18n:check` fails on pre-existing
missing `approval*` translations in non-English catalogs unrelated to this
package.

## Risks

- The self-claim recovery could let a sibling seize authority if the spawn-origin
  gate is too permissive; the gate must reject spawned sessions and unrelated
  sessions and be covered by a race regression.
- The auto-apply resolver runs inside the clarification bundle transaction;
  verification must reuse the repository path so it cannot partially apply.
- Pre-existing stuck tasks remain blocked until a human acts through the panel;
  this is intentional and avoids auto-overriding a human gate.
- The prior `remove-native-coordination-ui` e2e specs encode the opposite
  behavior; they must be updated in the same package or CI will fail.

## Open questions

None.
