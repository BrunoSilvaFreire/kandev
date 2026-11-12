---
id: "02-coordinator-transfer"
title: "Coordinator transfer"
status: done
wave: 2
depends_on:
  - "01-coordinator-claim-robustness"
plan: "plan.md"
requirements:
  - REQ-TASKS-BATCH-002
acceptance_criteria:
  - AC-TASKS-BATCH-002.5
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
---

# Task 02: Coordinator transfer

## Summary

Add a durable, compare-and-set coordinator transfer for a workflow-routed
replacement session that becomes the active step owner within the same visit. The
replacement can then signal or exit the step without a manual move, while spawned
workers, stale visits, and unrelated sessions remain rejected.

## In scope

- `TransferStepVisitCoordinator` on the task repository, scoped to the current
  visit and the expected previous coordinator.
- Wire the transfer from the orchestrator's authoritative routing path after a
  replacement step owner is selected and before its step prompt is dispatched.
- Fail the replacement dispatch with a recoverable error when ownership cannot be
  established.

## Out of scope

- A general MCP tool for agents to claim coordinator authority.
- Worker cancellation and the completion-gate recovery surface.

## Acceptance

- A replacement session selected by workflow routing becomes the coordinator and
  can complete the step.
- A spawned worker, a stale visit, or an unrelated session cannot trigger a
  transfer, and a stale routing attempt cannot overwrite a newer claim.

## Verification

```bash
(cd apps/backend && go test ./internal/task/repository/sqlite -run 'StepVisit' -count=1)
(cd apps/backend && go test ./internal/orchestrator -run 'Coordinator|Transfer' -count=1)
```

## Files likely touched

- `apps/backend/internal/task/repository/sqlite/step_visits.go`
- `apps/backend/internal/task/repository/sqlite/step_visits_test.go`
- `apps/backend/internal/orchestrator/event_handlers_workflow.go`
- `apps/backend/internal/orchestrator/workflow_callbacks.go`

## Dependencies

Task 01 (claim robustness) — both change the coordinator claim surface.

## Risks

- Concurrent routing attempts must not both believe they own the visit; the
  compare-and-set on the expected previous coordinator is the guard.

## Parallelism

`sequential`

## Inputs

- `docs/plans/role-pipeline-coordinator-handoff/task-01-transfer-coordinator.md`.
- `apps/backend/internal/task/repository/sqlite/step_visits.go`
  (`ClaimCurrentStepVisitCoordinator`).

## Results

Pending.
