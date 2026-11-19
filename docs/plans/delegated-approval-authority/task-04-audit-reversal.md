---
id: "04-audit-reversal"
title: "Delegated decision audit read and reversal"
status: done
wave: 4
depends_on:
  - "03-delegated-answer"
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-003
acceptance_criteria:
  - AC-AUTH-DELEGATED-APPROVAL-003.1
  - AC-AUTH-DELEGATED-APPROVAL-003.2
  - AC-AUTH-DELEGATED-APPROVAL-003.3
  - AC-AUTH-DELEGATED-APPROVAL-003.4
  - AC-AUTH-DELEGATED-APPROVAL-003.5
  - AC-TASKS-APPROVAL-REQUESTS-004.5
acceptance_examples:
  - A10
  - A11
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
  - ../../specs/tasks/system-design/approval-requests.md
---

# Task 04: Delegated Decision Audit Read and Reversal

## Summary

Expose the immutable decision ledger and let the owner withdraw any delegated
decision. Reversal is append-only and its effect is read-side: reversed receipts
and attestations stop authorizing anything, and a reversed criteria-set change
becomes a visible gate blocker.

## Scope

- MCP external tools `list_delegated_decisions_kandev` and
  `reverse_delegated_decision_kandev`, with filters for grant, task, subject,
  decision, mode, outcome, reversal state, and a bounded page.
- Repository reads: list decisions, read one, insert reversal (idempotent by
  decision ID), and the receipt/evidence lookups that exclude reversed
  decisions.
- Gate projection: a `completion_gate.delegation_decision_reversed` blocker for
  a criteria set written under a reversed decision, surfaced by
  `get_task_completion_gate_kandev` and `get_task_health_kandev`.
- Metrics for applied/refused decisions and reversal.
- Tests proving a reversed plan receipt blocks enrollment and a reversed
  attestation un-verifies its criterion without mutating stored evidence.

## Exclusions

- No automatic rollback of a criteria set. The owner submits a compensating set
  through the human path.
- No deletion, editing, or re-use of a decision or reversal row.
- No UI.

## Acceptance conditions

- Listing returns every decision in the caller's workspace with grant, mode,
  outcome, reversal state, and the full audit field set; there is no delete
  operation anywhere in the surface.
- Reversal requires a human caller and a nonempty reason, is idempotent, and
  appends exactly one row for the first call and zero for repeats.
- After reversal, agent enrollment that needs the receipt fails with a visible
  reversed-authority reason, the plan approval no longer authorizes a minor
  baseline, delegated criterion evidence counts as unverified, and a reversed
  criteria-set change is reported as a gate blocker.

## Verification

```bash
cd apps/backend && go test ./internal/delegation/... ./internal/task/repository/sqlite ./internal/task/service ./internal/mcp/handlers ./internal/mcp/server -run 'Reversal|Reversed|DelegatedDecision' -count=1
cd apps/backend && go test -race ./internal/task/repository/sqlite -run 'Reversal|Receipt' -count=1
cd apps/backend && go run ./cmd/sqlguard ./internal
cd apps/backend && golangci-lint run ./internal/delegation/... ./internal/task/... ./internal/mcp/... --new-from-rev=origin/main --timeout=5m
```

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'Reversal|Receipt' -count=1
```

## Files likely touched

- `apps/backend/internal/delegation/service/{audit,reversal}.go`
- `apps/backend/internal/task/repository/sqlite/delegation_decisions.go`
- `apps/backend/internal/task/repository/sqlite/completion_gates.go`
- `apps/backend/internal/task/repository/sqlite/plan_minor_approval.go`
- `apps/backend/internal/task/service/completion_gates.go`
- `apps/backend/internal/mcp/server/delegation_tools.go`
- `apps/backend/internal/mcp/handlers/delegation_handlers.go`
- `apps/backend/internal/mcp/handlers/{completion_gate,task_health}.go`
- new focused `*_test.go` files

## Dependencies and risks

- Every existing receipt lookup must exclude reversed decisions: the
  completion-gate read, the blocker projection, agent enrollment, the
  minor-approval baseline, the criteria-change approval check, and the
  plan-revision authority lookup. If one is missed, the reversal is cosmetic.
- Keep the exclusion in SQL, not in a post-read filter, so a concurrent read
  never sees a reversed receipt as authoritative.
- Do not turn reversal into a write to `task_plan_approval_receipts`; the
  receipt remains immutable.

## Results

Implemented. `list_delegated_decisions_kandev` and `reverse_delegated_decision_kandev` are external-only; reversal is append-only, idempotent, owner-only, and requires a reason. Every plan-receipt authority lookup excludes a reversed decision through one shared SQL predicate. Delegated criterion evidence counts as unverified when its decision is reversed. A reversed criteria-set change surfaces `completion_gate.delegation_decision_reversed` as a gate blocker. Tests prove a reversed delegated receipt stops authorizing enrollment and that no decision row is rewritten or deleted.

Review reconciliation (2026-11-16): the final snapshot `Blocked` rule keeps its pre-existing "criteria and blockers" shape and is widened only for the set-level reversed-decision blocker, so a reversed delegated criteria set with no criteria rows is still blocked and reported. Covered by `TestReversedDelegatedCriteriaSetBlocksAZeroCriteriaGate`.
