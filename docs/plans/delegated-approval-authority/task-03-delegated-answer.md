---
id: "03-delegated-answer"
title: "Delegated answer path and repository self-approval guard"
status: done
wave: 3
depends_on:
  - "02-producing-identity"
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-002
  - REQ-AUTH-DELEGATED-APPROVAL-004
  - REQ-AUTH-DELEGATED-APPROVAL-005
  - REQ-TASKS-APPROVAL-REQUESTS-004
acceptance_criteria:
  - AC-AUTH-DELEGATED-APPROVAL-002.1
  - AC-AUTH-DELEGATED-APPROVAL-002.2
  - AC-AUTH-DELEGATED-APPROVAL-002.3
  - AC-AUTH-DELEGATED-APPROVAL-002.4
  - AC-AUTH-DELEGATED-APPROVAL-002.5
  - AC-AUTH-DELEGATED-APPROVAL-002.6
  - AC-AUTH-DELEGATED-APPROVAL-002.7
  - AC-AUTH-DELEGATED-APPROVAL-004.1
  - AC-AUTH-DELEGATED-APPROVAL-004.2
  - AC-AUTH-DELEGATED-APPROVAL-004.3
  - AC-AUTH-DELEGATED-APPROVAL-004.4
  - AC-AUTH-DELEGATED-APPROVAL-004.5
  - AC-AUTH-DELEGATED-APPROVAL-005.1
  - AC-AUTH-DELEGATED-APPROVAL-005.2
  - AC-AUTH-DELEGATED-APPROVAL-005.3
  - AC-TASKS-APPROVAL-REQUESTS-004.3
  - AC-TASKS-APPROVAL-REQUESTS-004.4
acceptance_examples:
  - A4
  - A5
  - A6
  - A7
  - A8
  - A9
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
  - ../../specs/tasks/system-design/approval-requests.md
---

# Task 03: Delegated Answer Path and Repository Self-Approval Guard

## Summary

Add `answer_approval_as_delegate_kandev` and thread an explicit answer actor
through the clarification resolver into the bundle-claim transaction. The
repository re-derives the grant, session, task, profile, and subject authorship
and refuses self-approval, writing the decision row and its effect atomically.

## Scope

- `clarification.AnswerActor` (`human` | `delegate`) and
  `ResolveBundleWithActor`. The existing `ResolveBundle` is the human wrapper
  and keeps its signature.
- `delegation_decisions` insert inside `CompleteActiveClarificationBundle`,
  guarded by `authorizeDelegatedDecisionTx`, with the effect in the same
  transaction.
- MCP kanban and automation tools `answer_approval_as_delegate_kandev` and
  `list_my_delegations_kandev`; WS actions and handlers.
- Attribution block on the delivered outcome: delegate profile, delegation ID,
  delegator user ID.
- Delegated plan receipts carry `actor_kind=delegate` and the decision ID; a
  delegated criteria change applies the same setter as a human approval with
  `ActorKind=delegate` and the decision ID in history.
- Tests for every refusal in the design's failure table, each paired with the
  allowed path it protects.

## Exclusions

- No reversal, no audit listing beyond the active-grant read (Task 04).
- No shadow execution (Task 05).
- No new completion-gate parameter and no delegated direct criteria write.
- No delegated authority over documents, session resume, criterion
  verification, or ordinary questions.

## Acceptance conditions

- One delegated approve on an allowlisted, correctly authored plan writes the
  claim, the decision row, and the receipt in one commit, and the producing
  session receives the decision with attribution.
- Each of these is refused inside the transaction and leaves the bundle
  pending, the subject unchanged, and no decision row: missing grant, revoked
  grant, expired grant, disallowed subject, delegate is the requesting session,
  delegate is the subject task, delegate profile authored the revision,
  delegate task differs from a task-bound grant, missing authorship,
  non-approval bundle, policy refusal.
- A direct websocket call to the resolver with a forged actor cannot bypass the
  guard, and a delegate can still not supply human confirmation to a
  completion-criteria write.

## Verification

```bash
cd apps/backend && go test ./internal/clarification ./internal/delegation/... ./internal/task/repository/sqlite ./internal/mcp/handlers ./internal/mcp/server -run 'Delegate|Delegated|SelfApproval' -count=1
cd apps/backend && go test -race ./internal/task/repository/sqlite -run 'Delegated|Clarification' -count=1
cd apps/backend && golangci-lint run ./internal/clarification ./internal/delegation/... ./internal/task/... ./internal/mcp/... --new-from-rev=origin/main --timeout=5m
```

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'Delegated' -count=1
```

## Files likely touched

- `apps/backend/internal/clarification/{types,resolver,approval,outcome_validation}.go`
- `apps/backend/internal/delegation/{evaluate,decision}.go`
- `apps/backend/internal/delegation/service/{answer,queries}.go`
- `apps/backend/internal/task/repository/sqlite/message_clarification_response.go`
- `apps/backend/internal/task/repository/sqlite/delegation_decisions.go`
- `apps/backend/internal/task/repository/interface.go`
- `apps/backend/internal/mcp/server/delegation_tools.go`
- `apps/backend/internal/mcp/handlers/delegation_handlers.go`
- `apps/backend/pkg/websocket/actions.go`
- `apps/backend/internal/backendapp/*`
- new focused `*_test.go` files beside each

## Dependencies and risks

- The decision insert must be in the same transaction as the claim and the
  effect. Do not add a second transaction that can succeed independently.
- `persistPlanApprovalReceiptsInTx` currently derives everything from message
  metadata; it must take the actor and decision from the caller, not from
  agent-controlled content.
- Applying a delegated criteria change must reuse the existing
  transaction-aware setter, not re-open a transaction.
- The outcome attribution is agent-facing English text; keep it out of the
  localized web copy path.

## Results

Implemented. `clarification.ResolveBundleWithActor` threads an explicit answer actor into the bundle claim; the repository re-derives the grant, session, task, profile, subject authorship, expiry, revocation, allowlist, and policy inside the same transaction, writes the decision row, and cites it on the receipt/attestation/criteria change. `answer_approval_as_delegate_kandev` and `list_my_delegations_kandev` register on kanban/office/automation only. The live outcome carries delegate attribution and the fallback text names the delegate, delegator, grant, and decision. Tests cover the allowed path plus self-session, producer-task, producing-profile, missing-authorship, revoked, expired, task-binding, and policy refusals; each refusal leaves the bundle pending and writes no decision row.

Review reconciliation (2026-11-16): aligned to the design's preserved human guard. A delegate answer to a weakening `task_completion_criteria_change` is refused exactly like an agent with `task_completion_human_confirmation_required`; the claim rolls back and the bundle stays pending, and the delegated path never supplies the human-confirmation fields. A non-weakening delegated criteria change still applies through the bundle and cites its decision. Covered by `TestDelegatedCriteriaWeakeningIsRefusedLikeAnAgent` and `TestDelegatedCriteriaChangeThroughBundleAppliesNonWeakeningChange`.
