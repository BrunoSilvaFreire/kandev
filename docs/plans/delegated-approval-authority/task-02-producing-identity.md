---
id: "02-producing-identity"
title: "Producing identity and decision provenance"
status: done
wave: 2
depends_on:
  - "01-grant-ledger"
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-002
  - REQ-TASKS-APPROVAL-REQUESTS-004
acceptance_criteria:
  - AC-TASKS-APPROVAL-REQUESTS-004.1
  - AC-TASKS-APPROVAL-REQUESTS-004.2
acceptance_examples:
  - A15
  - A16
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
  - ../../specs/tasks/system-design/approval-requests.md
---

# Task 02: Producing Identity and Decision Provenance

## Summary

Record who produced the subject and who answered it. Plan revisions gain
`author_session_id` and `author_profile_id`; completion-criteria change
requests gain `proposed_by_session_id` and `proposed_by_profile_id`; approval
receipts, criterion evidence, and gate history gain
`delegation_decision_id` and an answering actor kind. The generic
`answer_question_kandev` path stops accepting approval bundles from an agent
principal, which closes today's unattributed receipt hole.

## Scope

- New columns, models, and write paths for plan revision authorship. Agent
  writes resolve the profile from the sending session on the backend; browser
  writes stay `author_kind=user` with empty identity.
- Server-side stamping of the proposing session and profile on the
  `task_completion_criteria_change` approval metadata.
- `actor_kind` and `delegation_decision_id` on plan receipts, criterion
  evidence, and gate history; empty/`human` defaults for existing rows.
- `handleAnswerQuestion` refuses approval bundles when the caller principal is
  an automation or task agent. Human external answers keep working and now
  record `actor_kind=human`.
- An attribution block in the delivered approval outcome.

## Exclusions

- No delegated decision rows yet; `delegation_decision_id` stays empty for
  human answers.
- No reversal reads; Task 04 owns withdrawal.
- No change to how a human answers in the web UI.
- No backfill of historical plan revisions. Missing identity means "unknown",
  which Task 03 treats as fail-closed for delegates only.

## Acceptance conditions

- An agent-authored plan revision stores the authoring session and profile; a
  browser-authored revision stores neither and stays human-authored. The
  identity is resolved from the session row, never from a request field that
  overrides it.
- A criteria-change approval bundle carries the proposing session and profile
  stamped at request time, and a caller cannot supply either.
- An agent principal calling `answer_question_kandev` on an approval bundle is
  refused and no plan receipt is written; a human answer writes
  `actor_kind=human`.
- The delivered approval outcome names the deciding principal without changing
  the existing decision, feedback, version, or `subject_edited` fields.

## Verification

```bash
cd apps/backend && go test ./internal/task/service ./internal/task/repository/sqlite ./internal/mcp/handlers ./internal/clarification -run 'PlanAuthor|ProducingIdentity|Proposal|ApprovalActor|AnswerQuestion' -count=1
cd apps/backend && go test -race ./internal/task/repository/sqlite -run 'PlanRevision|Clarification' -count=1
cd apps/backend && go run ./cmd/sqlguard ./internal
cd apps/backend && golangci-lint run ./internal/task/... ./internal/mcp/... ./internal/clarification --new-from-rev=origin/main --timeout=5m
```

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'PlanRevision|Clarification' -count=1
```

## Files likely touched

- `apps/backend/internal/task/models/models.go`
- `apps/backend/internal/task/models/completion_gates.go`
- `apps/backend/internal/task/repository/sqlite/base_migrations.go`
- `apps/backend/internal/task/repository/sqlite/task_plan*.go`
- `apps/backend/internal/task/repository/sqlite/message_clarification_response.go`
- `apps/backend/internal/task/repository/sqlite/completion_gates.go`
- `apps/backend/internal/task/service/plan_service.go`
- `apps/backend/internal/clarification/protocol/approval.go`
- `apps/backend/internal/clarification/{approval,resolver}.go`
- `apps/backend/internal/mcp/server/handlers.go`
- `apps/backend/internal/mcp/handlers/{handlers,question_handlers}.go`
- `apps/backend/internal/task/repository/sqlite/*_test.go` (new file for new tests)

## Dependencies and risks

- `base_migrations.go` is shared with Task 01; run this after it.
- Plan coalescing rewrites the same revision row; preserve or re-stamp
  authorship consistently and test the coalesce path.
- The refusing rule must key on the trusted principal, not on the presence of a
  `session_id` argument, or an external human call with a stale session field
  breaks.

## Results

Implemented. `task_plan_revisions` gained `author_session_id`/`author_profile_id`; agent plan writes resolve them from the MCP principal's own session inside `PlanService`, and browser/legacy writes stay empty. `ApprovalMeta` gained `proposed_by_session_id`/`proposed_by_profile_id`, stamped from the bundle session at request time. Plan receipts, criterion evidence, completion sets, and gate history carry `delegation_decision_id`, and receipts/attestations carry an actor kind. `answer_question_kandev` now refuses an approval bundle from an agent principal before the claim, so it can no longer write an unattributed plan receipt; human answers record `actor_kind=human`. The approval outcome carries delegate attribution. Tests cover plan author stamping, coalescing preservation, receipt attribution, and the generic-path refusal.

Review reconciliation (2026-11-16): the producing identity is now part of the plan-revision coalesce key, not only a column stamp. A second agent session writing inside the coalesce window appends its own revision, so the recorded author always matches the writer and a delegate that edited the subject plan cannot approve content folded into another agent's revision (`delegation_self_approval_refused`). The agent-principal refusal on `answer_question_kandev` now fails closed when the bundle read errors instead of falling through to the default human actor. Covered by `TestPlanServiceDoesNotCoalesceAcrossAgentSessions`, `TestPlanServiceStillCoalescesOneAgentSessionInsideTheWindow`, `TestDelegateCannotApprovePlanRevisionItWroteWithinTheCoalesceWindow`, and `TestAgentPrincipalRefusedWhenBundleLookupFails`.
