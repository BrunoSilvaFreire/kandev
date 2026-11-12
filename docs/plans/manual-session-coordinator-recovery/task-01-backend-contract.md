---
id: "01-backend-contract"
title: "Enforce human override and atomic coordinator admission"
status: completed
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-MANUAL-COORDINATOR-001
  - REQ-TASKS-MANUAL-COORDINATOR-002
acceptance_criteria:
  - AC-TASKS-MANUAL-COORDINATOR-001.1
  - AC-TASKS-MANUAL-COORDINATOR-001.3
  - AC-TASKS-MANUAL-COORDINATOR-001.4
  - AC-TASKS-MANUAL-COORDINATOR-001.5
  - AC-TASKS-MANUAL-COORDINATOR-001.6
  - AC-TASKS-MANUAL-COORDINATOR-001.8
  - AC-TASKS-MANUAL-COORDINATOR-002.1
  - AC-TASKS-MANUAL-COORDINATOR-002.2
  - AC-TASKS-MANUAL-COORDINATOR-002.3
  - AC-TASKS-MANUAL-COORDINATOR-002.4
  - AC-TASKS-MANUAL-COORDINATOR-002.5
system_design:
  - ../../specs/tasks/system-design/manual-session-coordinator-recovery.md
---

# Task 01: Enforce human override and atomic coordinator admission

## Summary

Add a human-only `override_coordinator` contract to single and bulk task moves,
and make replacement-session coordinator admission atomic with session
visibility. Preserve coordinator-only MCP behavior, completion gates, actor
attribution, and existing workflow transition effects.

## In scope

- HTTP request binding and trusted actor propagation for single and bulk moves.
- Service guards that force only coordinator/active-session recovery.
- Visit-scoped coordinator transfer and target visit claim ordering.
- Pre-publication replacement admission, typed conflict, and conditional
  failure compensation.
- Transition failure classification and focused tests.

## Out of scope

- Web UI rendering and Playwright flows.
- Any MCP force field or agent-authorized coordinator transfer.
- Completion-gate behavior changes.

## Acceptance

- Only authenticated human task handlers can set the trusted force option; the
  default and every agent/MCP caller preserve existing guards.
- Repository compare-and-set admits one eligible owner for the current visit,
  and target coordinator state is established before target-step visibility.
- Rejected replacement starts publish no new `CREATED` session and return a
  user-actionable conflict without an incident ID.

## Verification

```bash
(cd apps/backend && go test ./internal/task/repository/sqlite ./internal/task/service ./internal/task/handlers ./internal/task/transitionfailure ./internal/mcp/handlers ./internal/orchestrator)
```

## Files likely touched

- `apps/backend/internal/task/dto/requests.go`
- `apps/backend/internal/task/handlers/task_http_handlers.go`
- `apps/backend/internal/task/service/service_workflow.go`
- `apps/backend/internal/task/repository/interface.go`
- `apps/backend/internal/task/repository/sqlite/step_visits.go`
- `apps/backend/internal/orchestrator/session_launch.go`
- `apps/backend/internal/task/transitionfailure/failure.go`
- `apps/backend/internal/task/handlers/errors.go`
- Related backend tests in those packages and `apps/backend/internal/mcp/handlers`

## Dependencies

None.

## Risks

- Session visibility must follow coordinator admission while existing
  asynchronous launch cleanup remains intact.
- Bulk moves preserve existing per-task partial-success semantics.

## Parallelism

`sequential`

## Inputs

- Requirement and system-design sections.
- Existing visit repository, workflow move, completion-gate, and launch patterns.
- Existing MCP coordinator authorization tests.

## Results

Backend implementation landed in the main checkout:

- `MoveTaskOptions.ForceCoordinatorOverride` and `BulkMoveOptions` relax only
  the active-session move guard; completion gates and destination checks are
  unchanged.
- Human-gated `override_coordinator` binding on single/bulk HTTP and WS moves.
- Typed `task_move_coordinator_conflict` failure with `force_move` CTA and no
  incident ID; MCP coordinator-only authorization retained.
- Coordinator admission now runs before session publication, so a refused
  start leaves no visible `CREATED` session.
- Replacement admission: an explicit human start atomically takes over an idle
  coordinator; running coordinators and running spawned workers keep ownership;
  concurrent starts admit one winner; post-admission failure compensation is a
  compare-and-set that cannot overwrite a later transfer.

Open: nothing in this work order. The Playwright end-to-end flows in task 03
are not implemented; automated browser testing is replaced by manual
verification for now.
