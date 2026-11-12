---
created: 2026-10-14
status: draft
requirements:
  - REQ-TASKS-BATCH-002
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
legacy_specs: []
---

# Implementation Plan: Role Pipeline Coordinator Handoff

## Overview

Repair the visit coordinator guard when workflow routing selects a replacement session during the same step. Transfer authority before sending the replacement its prompt, then retain the existing signal and move guards. One work order covers the repository, routing, and regression checks because they form one atomic behavior.

## Scope

### In scope

- Durable, conditional coordinator transfer for the current visit.
- Workflow routing and launch paths that choose a replacement step owner.
- Regression for an Architect replacement and rejection of worker and stale-session completion.

### Out of scope

- A general MCP tool for agents to claim coordinator authority.
- Live workflow database updates or changes to the user's other task.

## Technical approach

`task_step_visits.coordinator_session_id` currently accepts its first claim indefinitely. Add a visit- and previous-owner-conditional transfer in `internal/task/repository/sqlite/step_visits.go`. Call it only from the orchestrator's authoritative workflow routing path after selection of the successor session and before its step prompt. A spawned worker, arbitrary user-opened sibling session, or plain resume cannot trigger transfer. Preserve the existing `step_complete_kandev` and `move_task_kandev` comparison with the persisted coordinator. On failed transfer, stop prompt dispatch and surface a recoverable routing failure.

## Tests

- `AC-TASKS-BATCH-002.5`: SQLite tests for current-visit compare-and-swap transfer and stale-visit/owner rejection; orchestrator regression for replacement Architect prompt and completion; handler tests that old coordinator and worker remain forbidden after transfer.
- `AC-TASKS-BATCH-002.2` and `.3`: existing coordinator authority and worker cancellation tests remain passing.

## Work orders

- [ ] [Task 01: Transfer coordinator on workflow-routed replacement](task-01-transfer-coordinator.md)

## Verification results

Pending implementation. Diagnostic evidence: live task `68dcbe0d-e492-4373-96a6-93e54836ad20` recorded Architect visit `transition:656` with coordinator `95993a71-07e9-4425-8c8b-4029745355ac`; replacement sessions were associated with that visit, and completion from one was rejected. The task later moved to Review by a separate manual transition.

## Risks

- A broad transfer rule could let an increment worker seize step completion. Limit transfer to trusted workflow routing and check spawn origin, current visit, and expected prior owner.
- Concurrent routing attempts must not both believe they own the visit.
