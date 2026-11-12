---
created: 2026-10-19
status: in-progress
requirements:
  - REQ-TASKS-MANUAL-COORDINATOR-001
  - REQ-TASKS-MANUAL-COORDINATOR-002
system_design:
  - ../../specs/tasks/system-design/manual-session-coordinator-recovery.md
legacy_specs: []
---

# Implementation Plan: Manual Session Coordinator Recovery

## Overview

Let authenticated humans recover a task from a stale step coordinator through
an explicit confirmed move override, and allow a replacement session to claim
an idle current visit before it becomes visible. Implement backend ownership
and admission guarantees first, then expose the typed recovery action in the
web UI, then verify the real user flows.

## Scope

### In scope

- Optional `override_coordinator` on single and bulk human HTTP moves.
- Atomic visit coordinator transfer and target coordinator establishment.
- Pre-publication replacement-session admission and actionable failures.
- Typed coordinator conflict classification without a system incident ID.
- Localized desktop and mobile conflict confirmation and retry.
- Regression coverage for MCP authority, completion gates, and workflow action
  ordering.

### Out of scope

- Agent or MCP force controls.
- Completion-gate overrides.
- Automatic repair of historical visits without human action.
- New coordinator UI independent of the task move and session-start flows.

## Technical approach

### Backend ownership and move contract

Extend `httpMoveTaskRequest` and `httpBulkMoveTasksRequest` in
`apps/backend/internal/task/handlers/task_http_handlers.go` with
`override_coordinator`, default false. Construct the trusted human override
from authenticated handler context and actor identity. Carry that intent in
`MoveTaskOptions`; apply it only to coordinator mismatch and a running
non-primary session. Preserve completion-gate, destination, workspace, and
workflow guards. Apply the same behavior per task in both bulk move service
paths.

Use the task repository's current-visit coordinator CAS/transfer boundary to
supersede the source claim and establish a target claim before the move event
can publish the target step. Reuse workflow step-arrival serialization and
configured `task-moved`, `on_exit`, and `on_enter` handling. Add replacement
admission in `apps/backend/internal/orchestrator/session_launch.go` before
session creation/publication; reject spawned sessions, active coordinators,
stale visits, and CAS losers without a visible `CREATED` session. Make
compensation conditional on the attempted visit and claim.

Add a coordinator-conflict rule/code in
`apps/backend/internal/task/transitionfailure/failure.go` and preserve it
through HTTP/WebSocket response projection. Keep
`apps/backend/internal/mcp/handlers` coordinator-only checks unchanged.

### Web recovery

Pass `override_coordinator` through `apps/web/lib/api/domains/kanban-api.ts`
for single and bulk actions. Recognize the typed coordinator conflict in the
existing task move error path. Show a localized confirmation before retrying
the same destination. Provide equivalent focusable, touch-safe actions on
desktop and phone layouts; do not alter MCP-facing controls.

## ASCII UI preview

### UI-01: Confirm coordinator takeover after a refused move

Entry point: manual workflow step move. The confirmation opens only after a
typed coordinator or non-primary active-session conflict. Structure is
required; exact wording is illustrative and localized.

Desktop:

```text
+---------------------------------------------+
| Move to: Review                             |
|                                             |
| The current step has a different coordinator.|
| Taking over will move this task to Review.   |
|                                             |
| [Cancel]            [Take over and move]     |
+---------------------------------------------+
```

Phone:

```text
+------------------------------+
| Move to Review                |
|                               |
| Another session owns the      |
| current step. This move will  |
| take over that step.          |
|                               |
| [Cancel]                      |
| [Take over and move]          |
+------------------------------+
```

The primary action remains visible without hover and has a confirmation step.
Both layouts retry the exact target with `override_coordinator: true`.

## Tests

- `apps/backend/internal/task/repository/sqlite/step_visits_test.go` and
  `step_visits_transfer_test.go`: visit CAS, stale owner, session association,
  and concurrency.
- `apps/backend/internal/task/service/service_workflow_test.go` and focused
  move tests: human force attribution, active-session override, bulk parity,
  target coordinator establishment, and completion-gate preservation.
- `apps/backend/internal/orchestrator/*test.go`: replacement admission success,
  rejection, concurrent starts, and no visible rejected session.
- `apps/backend/internal/task/transitionfailure/failure_test.go`: stable
  user-actionable code and absent incident ID.
- `apps/backend/internal/mcp/handlers/*test.go`: non-coordinator calls remain
  forbidden.
- Focused web tests for conflict classification, confirmed retry, localized
  copy, and mobile action availability.

## E2E tests

- Workflow browser test: refuse a standard move on coordinator conflict,
  confirm takeover, and assert the task reaches the requested target and its
  target visit has a coordinator (`AC-TASKS-MANUAL-COORDINATOR-001.1` through
  `.8`).
- Session browser test: start a replacement with an idle coordinator and assert
  it becomes the current visit coordinator before its first turn; assert an
  active coordinator rejection leaves no extra session (`AC-TASKS-MANUAL-COORDINATOR-002.1` through `.5`).

## Work orders

- [x] [Task 01: Enforce human override and atomic coordinator admission](task-01-backend-contract.md)
- [~] [Task 02: Expose confirmed recovery on desktop and mobile](task-02-web-recovery.md)
- [ ] [Task 03: Verify coordinator recovery end to end](task-03-e2e-recovery.md)

## Verification results

Backend:

```bash
(cd apps/backend && go test ./internal/task/transitionfailure ./internal/task/handlers ./internal/task/service ./internal/mcp/handlers ./internal/orchestrator -count=1)
(cd apps/backend && go build ./...)
```

Both pass. Focused tests cover a forced move past a running non-primary
session, the typed coordinator-conflict envelope without an incident ID, and the
authenticated-human gate.

Web:

```bash
(cd apps/web && pnpm exec vitest run lib/api/domains/kanban-api.test.ts components/task/workflow-move-options.test.ts components/task/task-move-error-message.test.ts)
(cd apps/web && pnpm exec tsc --noEmit)
(cd apps/web && pnpm exec eslint lib/api/domains/kanban-api.ts components/task/workflow-move-options.tsx components/task/workflow-move-options.test.ts lib/api/domains/kanban-api.test.ts components/task/task-move-error-message.test.ts lib/tasks/transition-failure.ts)
```

All pass. The repository-wide `pnpm run i18n:check` still fails on
pre-existing missing translations unrelated to this package; the four new task
catalog keys are present in all seven real locales and the pseudo locale.

Known gaps: the Playwright end-to-end flows are not implemented. Automated
browser testing is currently replaced by a manual verification request to the
user, so the recovery flows are verified by the focused backend and web tests
above until that policy changes.

AC-TASKS-MANUAL-COORDINATOR-002.1 through `.5` are implemented and covered by
focused tests: idle replacement transfer, running-coordinator and spawned-worker
rejection, concurrent single-winner admission, no visible refused session, and
post-admission compensation that cannot overwrite a later transfer.

## Risks

- Session creation currently has publication and launch-settlement side effects;
  admission must precede visibility without bypassing existing cleanup paths.
- Forced move and target visit creation must share the existing step-arrival
  serialization to avoid a visible step with no eligible coordinator.
- Bulk moves may partially succeed under current per-task semantics; the
  override must not imply batch atomicity.
