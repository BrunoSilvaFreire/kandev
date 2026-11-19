---
id: "01-grant-ledger"
title: "Delegation grant ledger and lifecycle tools"
status: done
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-001
  - REQ-AUTH-DELEGATED-APPROVAL-006
acceptance_criteria:
  - AC-AUTH-DELEGATED-APPROVAL-001.1
  - AC-AUTH-DELEGATED-APPROVAL-001.2
  - AC-AUTH-DELEGATED-APPROVAL-001.3
  - AC-AUTH-DELEGATED-APPROVAL-001.4
  - AC-AUTH-DELEGATED-APPROVAL-001.5
  - AC-AUTH-DELEGATED-APPROVAL-001.6
  - AC-AUTH-DELEGATED-APPROVAL-006.3
acceptance_examples:
  - A1
  - A2
  - A3
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
---

# Task 01: Delegation Grant Ledger and Lifecycle Tools

## Summary

Create the delegation domain: immutable grants, append-only revocation, the
closed subject allowlist, policy normalization and version digest, and the
human-only MCP tools to grant, revoke, list, and read them. Ship the whole
group behind `features.delegatedApprovals`, default off.

## Scope

- `internal/delegation` models (`Grant`, `GrantStatus`, `Policy`, `Subject`,
  `Decision`), subject allowlist, policy normalization, and policy digest.
- `delegation_grants` and `delegation_decisions` tables plus
  `delegation_decision_reversals` created in `runMigrations()` with Postgres-safe
  DDL.
- Repository methods on the task SQLite repository: create, revoke, list, get,
  and one status resolver that computes active/expired/revoked at a supplied
  clock.
- `internal/delegation/service` validating: human caller, workspace exists and
  is authorized, profile exists and is global or scoped to the workspace,
  optional delegate task exists in the workspace, subjects non-empty and
  known, expiry future and within 30 days.
- MCP external tools `grant_delegation_kandev`, `revoke_delegation_kandev`,
  `list_delegations_kandev`, `get_delegation_kandev`, their WS actions,
  handlers, and the runtime flag registration.

## Exclusions

- No delegated answering, audit reversal, or shadow execution; later work
  orders own those.
- No UI.
- No new schema owner: the tables join the task repository so they can later
  share the bundle-claim transaction.
- No renaming or reshaping of the existing approval tables.

## Acceptance conditions

- A grant round-trips with every documented field, its status is computed from
  revocation and expiry, and revocation is append-only and idempotent.
- Grant creation from an agent principal, with a caller-supplied delegator, an
  unknown subject, an empty subject list, a past expiry, an expiry beyond 30
  days, an unknown profile, or a delegate task outside the workspace is refused
  with a typed reason and persists nothing.
- With the flag off, no delegation tool is registered and every internal
  delegation entry point returns a typed disabled refusal.

## Verification

```bash
cd apps/backend && go test ./internal/delegation/... ./internal/task/repository/sqlite ./internal/mcp/handlers ./internal/mcp/server -run 'Delegation|Grant' -count=1
cd apps/backend && go test -race ./internal/task/repository/sqlite -run 'Delegation' -count=1
cd apps/backend && go run ./cmd/sqlguard ./internal
cd apps/backend && go test ./internal/persistence/storeconformance -count=1
cd apps/backend && golangci-lint run ./internal/delegation/... ./internal/task/repository/sqlite ./internal/mcp/... --new-from-rev=origin/main --timeout=5m
```

PostgreSQL, for the new repository methods:

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'Delegation' -count=1
```

## Files likely touched

- `apps/backend/internal/delegation/{models,policy,subjects}.go` and tests
- `apps/backend/internal/delegation/service/{service,grants}.go` and tests
- `apps/backend/internal/task/repository/sqlite/base_migrations.go`
- `apps/backend/internal/task/repository/sqlite/delegation.go` and tests
- `apps/backend/internal/task/repository/interface.go`
- `apps/backend/internal/mcp/server/delegation_tools.go` and tests
- `apps/backend/internal/mcp/server/server.go`
- `apps/backend/internal/mcp/handlers/delegation_handlers.go` and tests
- `apps/backend/pkg/websocket/actions.go`
- `apps/backend/internal/runtimeflags/registry.go`
- `apps/backend/internal/common/config/config.go`
- `profiles.yaml`
- `apps/backend/internal/backendapp/*` wiring

## Dependencies and risks

- Flag wiring follows `/runtime-feature-flags`: registry entry, config field,
  profile default `false` in prod, dev, and e2e, completeness tests.
- The human-caller rule must not infer a human from a payload. The external
  surface has no task-bound MCP principal; an in-session call always does.
- Grant creation is not a prerequisite for later work orders' tests only if
  those tests insert rows directly; keep the service API stable anyway.

## Results

Implemented. `internal/delegation` owns the grant model, closed subject allowlist (re-exported from `clarification/protocol`), policy normalization/caps, 30-day expiry window, and a SHA-256 policy version. The task SQLite repository owns `delegation_grants`, `delegation_decisions`, and `delegation_decision_reversals` plus the provenance columns, created idempotently from `runMigrations`. `internal/delegation/service` enforces the human-only caller boundary (no task-bound MCP principal, trusted external transport, real or synthetic owner) and validates workspace/profile/task references. Six external tools are wired behind `features.delegatedApprovals` (default false in prod/dev/e2e). Tests cover allowed/denied creation, reference validation, revocation idempotency, synthetic-owner attribution, and flag-off refusal. `sqlguard` and store conformance pass. PostgreSQL gated tests were added but not executed in this environment (no `KANDEV_TEST_POSTGRES_DSN`).
