---
id: "01-transfer-coordinator"
title: "Transfer coordinator on workflow-routed replacement"
status: pending
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-BATCH-002
acceptance_criteria:
  - AC-TASKS-BATCH-002.2
  - AC-TASKS-BATCH-002.3
  - AC-TASKS-BATCH-002.5
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
---

# Task 01: Transfer coordinator on workflow-routed replacement

## Summary

Make a trusted replacement session the durable coordinator of the current step visit before its prompt runs. Preserve worker isolation and reject stale owners.

## In scope

- Add a current-visit, expected-owner conditional transfer in the step-visit repository.
- Wire transfer into the workflow-owned session replacement path.
- Add a regression that reproduces the Architect handoff rejection and verifies completion from the replacement.

## Out of scope

- Agent-callable ownership transfer or changes to unrelated task session behavior.

## Acceptance

1. A workflow-routed replacement can signal completion and the previous owner cannot.
2. Spawned workers, arbitrary sibling sessions, stale visits, and racing transfers cannot gain authority.
3. A failed transfer prevents dispatch of a step prompt that the recipient cannot complete.

## Verification

```bash
cd apps/backend && go test ./internal/task/repository/sqlite ./internal/orchestrator ./internal/mcp/handlers
```

## Files likely touched

- `apps/backend/internal/task/repository/sqlite/step_visits.go`
- `apps/backend/internal/task/repository/sqlite/step_visits_test.go`
- `apps/backend/internal/orchestrator/task_operations.go`
- `apps/backend/internal/orchestrator/workflow_callbacks.go`
- `apps/backend/internal/orchestrator/task_operations_test.go`
- `apps/backend/internal/mcp/handlers/step_complete_test.go`

## Dependencies

None.

## Risks

The repository is already dirty with the original guard implementation. Preserve those edits and add only the transfer behavior.

## Parallelism

`sequential`

## Inputs

- Requirement `REQ-TASKS-BATCH-002` and the coordinator authority section of the system design.
- Live visit/session evidence in `plan.md`.

## Results

Pending.
