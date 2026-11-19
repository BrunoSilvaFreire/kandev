---
id: "05-shadow-and-matrix"
title: "Shadow mode and end-to-end delegation matrix"
status: done
wave: 5
depends_on:
  - "04-audit-reversal"
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-004
  - REQ-AUTH-DELEGATED-APPROVAL-005
  - REQ-AUTH-DELEGATED-APPROVAL-006
acceptance_criteria:
  - AC-AUTH-DELEGATED-APPROVAL-004.4
  - AC-AUTH-DELEGATED-APPROVAL-005.4
  - AC-AUTH-DELEGATED-APPROVAL-006.1
  - AC-AUTH-DELEGATED-APPROVAL-006.2
  - AC-AUTH-DELEGATED-APPROVAL-006.3
acceptance_examples:
  - A12
  - A13
  - A14
  - A17
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
---

# Task 05: Shadow Mode and End-to-End Delegation Matrix

## Summary

Make `shadow` a real record-only mode and prove the whole capability at its
own boundary: grant, shadow, promote, approve, revise, reject, reverse, and the
flag-off state, including the denials that must survive every refactor.

## Scope

- Shadow evaluation: the delegated answer tool runs the full grant, subject,
  policy, and self-approval evaluation, then records one decision row with
  `outcome=shadow` and returns `would_decide` with the reason. It never claims
  the bundle, writes a receipt, or mutates criteria.
- Quota accounting ignores shadow decisions and counts applied decisions per
  grant and per rolling day.
- A backend integration test that drives the real services and repository:
  human grant → shadow decision recorded and bundle still pending → owner
  answers → revoke and create active grant → delegate approves → receipt and
  enrollment path gain the decision → owner reverses → enrollment is blocked.
- Flag-off coverage: no delegation tools registered, internal entry points
  refuse, and the existing human approval path is unaffected.
- Metric assertions for decision and refusal counters with closed label sets.

## Exclusions

- No new MCP tools; this work order completes the ones registered earlier.
- No UI.
- No change to grant immutability or the promote-by-replacement rule.

## Acceptance conditions

- A shadow answer records exactly one decision, leaves the bundle pending and
  answerable by the owner, and mutates no subject row.
- The end-to-end matrix passes on SQLite and on PostgreSQL when
  `KANDEV_TEST_POSTGRES_DSN` is set, and covers every denied case from the
  plan's matrix.
- With the flag off, the tool list contains no delegation tools and a direct
  internal attempt returns the typed disabled refusal.

## Verification

```bash
cd apps/backend && go test ./internal/delegation/... ./internal/clarification ./internal/task/repository/sqlite ./internal/mcp/handlers ./internal/mcp/server -run 'Shadow|DelegationMatrix|DelegationDisabled' -count=1
cd apps/backend && go test -race ./internal/delegation/... ./internal/task/repository/sqlite -run 'Delegation' -count=1
cd apps/backend && golangci-lint run ./internal/delegation/... ./internal/clarification ./internal/task/... ./internal/mcp/... --new-from-rev=origin/main --timeout=5m
```

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'Delegation' -count=1
```

## Files likely touched

- `apps/backend/internal/delegation/service/{shadow,quota}.go`
- `apps/backend/internal/delegation/*_test.go`
- `apps/backend/internal/task/repository/sqlite/delegation*_test.go`
- `apps/backend/internal/mcp/server/delegation_tools_test.go`
- `apps/backend/internal/mcp/handlers/delegation_handlers_test.go`
- `apps/backend/internal/backendapp/delegation_integration_test.go`
- metric registration beside the existing task metrics

## Dependencies and risks

- Shadow must not be implemented by claiming and rolling back; the bundle claim
  is observable and the owner would lose the item.
- The end-to-end test needs a real flag toggle; do not fake it by calling the
  service directly, or the registration coverage is lost.
- Quota windows must be computed from the database clock or a single supplied
  clock so SQLite and PostgreSQL agree in tests.

## Results

Implemented. Shadow grants record `outcome=shadow` through the same guard without claiming the bundle, writing a receipt, or mutating criteria; the owner can still answer the bundle. Applied-decision quotas are evaluated per grant and per rolling day and ignore shadow rows. The end-to-end repository matrix covers grant selection, delegated approve, self-approval/profile/task refusals, revocation/expiry, shadow non-mutation, reversal withdrawal, and the flag-off task-service refusal. SQLite and race tests pass. PostgreSQL-gated behavior tests (`delegation_postgres_test.go`) cover schema replay, the grant lifecycle, the applied-decision claim path, the refusal matrix, shadow, idempotent reversal, and a multi-connection quota-serialization race test; they require `KANDEV_TEST_POSTGRES_DSN` and were not executed here (no DSN).
