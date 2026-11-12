---
id: "05-criteria-approval-mcp"
title: "Criteria approval MCP"
status: done
wave: 2
depends_on:
  - "03-human-attestation-evidence"
plan: "plan.md"
requirements:
  - REQ-TASKS-GATE-RECOVERY-003
acceptance_criteria:
  - AC-TASKS-GATE-RECOVERY-003.1
  - AC-TASKS-GATE-RECOVERY-003.2
  - AC-TASKS-GATE-RECOVERY-003.3
  - AC-TASKS-GATE-RECOVERY-003.4
  - AC-TASKS-GATE-RECOVERY-003.5
  - AC-TASKS-GATE-RECOVERY-003.6
system_design:
  - ../../specs/tasks/system-design/completion-gate-human-recovery.md
---

# Task 05: Criteria approval MCP

## Summary

Add a `task_completion_criterion` approval subject to `request_approval_kandev`
so an agent can ask a human to mark a criterion met. On approve, the resolver
auto-applies a human attestation; revise/reject change nothing and return the
decision to the agent. The request surfaces in the Needs-you Inbox.

## In scope

- New `ApprovalSubjectTaskCompletionCriterion` and a `CriterionID` field on
  `ApprovalMeta`.
- Extend `requestApprovalHandler` and `validateApprovalRequestArgs` to accept the
  subject and require `criterion_id`.
- Resolver branch in `message_clarification_response.go` that marks the criterion
  met as a human attestation on approve, in the same bundle-claim transaction.
- Inbox rendering of the approval item (approval bundles already render).

## Out of scope

- The panel UI (Task 04) and the evidence kind itself (Task 03).

## Acceptance

- An agent can request approval to mark one criterion met; approve auto-applies a
  human attestation; revise/reject return the decision without criteria change.
- The request is idempotent and attributed to the answering human, never the agent.

## Verification

```bash
(cd apps/backend && go test ./internal/clarification/... -count=1)
(cd apps/backend && go test ./internal/mcp/server -run 'RequestApproval' -count=1)
(cd apps/backend && go test ./internal/task/repository/sqlite -run 'ClarificationResponse|Completion' -count=1)
```

## Files likely touched

- `apps/backend/internal/clarification/protocol/approval.go`
- `apps/backend/internal/mcp/server/handlers.go`
- `apps/backend/internal/mcp/server/server.go`
- `apps/backend/internal/task/repository/sqlite/message_clarification_response.go`
- `apps/backend/internal/task/service/completion_gates.go`
- `apps/backend/internal/mcp/server/request_approval_test.go`
- `apps/backend/internal/clarification/approval_test.go`

## Dependencies

Task 03 (human attestation evidence) for the auto-apply verification.

## Risks

- The auto-apply must run in the bundle-claim transaction so a failed or
  un-claimed response never leaves a partial verification.

## Parallelism

`sequential`

## Inputs

- `docs/specs/tasks/system-design/completion-gate-human-recovery.md`
  ("Agent-requested criteria approval").
- `apps/backend/internal/mcp/server/handlers.go` (`requestApprovalHandler`).
- `apps/backend/internal/task/repository/sqlite/message_clarification_response.go`
  (`persistPlanApprovalReceiptsInTx`).

## Results

Pending.
