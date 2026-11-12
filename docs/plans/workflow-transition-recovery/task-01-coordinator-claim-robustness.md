---
id: "01-coordinator-claim-robustness"
title: "Coordinator claim robustness"
status: done
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-BATCH-002
acceptance_criteria:
  - AC-TASKS-BATCH-002.6
  - AC-TASKS-BATCH-002.7
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
---

# Task 01: Coordinator claim robustness

## Summary

Make the workflow-step coordinator claim robust so a legitimate, non-spawned step
owner can always signal or exit a signal-gated step. Close the create/start path
that skips the claim, and add an atomic empty-claim self-claim in the authority
check so a pre-feature or otherwise unclaimed visit recovers instead of failing
closed.

## In scope

- Claim the coordinator on task create/start directly in a signal-gated step, for
  the non-spawned session that starts the step, before its first turn.
- Add a compare-and-set self-claim when `coordinator_session_id` is empty and the
  caller is the step owner (nil spawn origin), in the `step_complete_kandev` and
  named-`move_task_kandev` authority path.
- Reject spawned workers and unrelated sessions from the self-claim.

## Out of scope

- Coordinator transfer to a replacement session (Task 02).
- Human gate recovery (Tasks 03-05).

## Acceptance

- A task created or started directly in a signal-gated step has a non-empty
  coordinator claim for its starting session before any turn begins.
- A non-spawned step owner can self-claim an empty coordinator and signal or move;
  a spawned worker or unrelated session is still rejected.

## Verification

```bash
(cd apps/backend && go test ./internal/task/repository/sqlite -run 'StepVisit' -count=1)
(cd apps/backend && go test ./internal/mcp/handlers -run 'StepComplete|Coordinator' -count=1)
(cd apps/backend && go test ./internal/orchestrator -run 'Coordinator' -count=1)
```

## Files likely touched

- `apps/backend/internal/task/repository/sqlite/step_visits.go`
- `apps/backend/internal/orchestrator/task_operations.go`
- `apps/backend/internal/mcp/handlers/handlers.go`
- `apps/backend/internal/task/repository/sqlite/step_visits_test.go`
- `apps/backend/internal/mcp/handlers/step_complete_test.go`

## Dependencies

None.

## Risks

- A permissive spawn-origin gate could let a sibling seize authority; cover the
  worker-rejection and race cases in tests.

## Parallelism

`sequential`

## Inputs

- `docs/specs/tasks/system-design/role-pipeline-batched-implementation.md`
  ("Coordinator claim establishment, recovery, and transfer").
- `apps/backend/internal/mcp/handlers/handlers.go` (`authorizeWorkflowStepCoordinator`).

## Results

Pending.
