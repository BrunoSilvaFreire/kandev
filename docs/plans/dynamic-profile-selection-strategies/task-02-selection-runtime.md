---
id: dynamic-profile-selection-02
title: Implement durable selection strategies
status: complete
wave: 2
depends_on:
  - dynamic-profile-selection-01
plan: plan.md
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
acceptance_criteria:
  - AC-AGENTS-DYNAMIC-SELECTION-001.2
  - AC-AGENTS-DYNAMIC-SELECTION-001.3
  - AC-AGENTS-DYNAMIC-SELECTION-001.4
  - AC-AGENTS-DYNAMIC-SELECTION-001.5
system_design:
  - ../../specs/agents/system-design/dynamic-profile-selection-strategies.md
---

# Implement durable selection strategies

Add a strategy resolver under `apps/backend/internal/agent/selection` and durable state tied to route-generation commits. Preserve the current ranker as `legacy_ranked`; add configured-order, identity-based round-robin, and 24-hour usage-penalized weighted ordering. Test candidate edits, eligibility skips, concurrent claims, process restart, rejected claims, and failed-launch fallback. Do not alter provider error classification or settings UI.

Likely files: `apps/backend/internal/agent/selection/`, `apps/backend/internal/agent/runtime/dynamic/`, `apps/backend/internal/agent/runtime/dynamic_resolver.go`, route-state repository files under `apps/backend/internal/task/repository/sqlite/`. Reuse existing route-attempt identity or a transaction boundary; do not write an independent best-effort counter.

Acceptance: two concurrent new routes cannot consume the same rotation slot; failed claims do not charge; successful decisions persist across restart.

Verification (repo root):

```bash
(cd apps/backend && go test ./internal/agent/selection ./internal/agent/runtime/... ./internal/task/repository/sqlite/...)
git diff --check -- apps/backend/internal/agent/selection apps/backend/internal/agent/runtime apps/backend/internal/task/repository/sqlite
```

Risk: task route state and settings configuration have different repository owners; demonstrate an atomic or idempotently reconciled commit before claiming durable fairness.

Results: Complete. Added strategy-specific candidate ordering. Legacy profiles retain the existing quota/tag ranker; ordered ignores soft preference and quota rank; round-robin uses a durable candidate identity and saved position; weighted uses base_weight/(1 + successful selections in the last 24 hours). The SQLite route decision transaction now updates the per-profile selection revision and cursor/usage in the same transaction as generation claim and attempt insertion. Stale selection revisions roll back the route claim and are retried from the latest durable state. Circuit/quota skips do not update state; same-candidate retry retains its existing path.

Verification: `cd apps/backend && go test ./internal/agent/selection ./internal/agent/runtime/... ./internal/task/repository/sqlite/...` passed. New tests cover strategy ordering/decay/all-zero arithmetic fallback, ordered runtime behavior, restart/candidate removal, transaction rollback on stale cursor, concurrent engine claims, and weighted usage expiry. `git diff --check` passed for the D2 paths.

Retirement cleanup: the controller now clears the cursor and 24-hour usage only after the settings soft delete succeeds. A failed automation disable or a failed soft delete returns the error with the live profile's rotation history intact, so the next route cannot restart round-robin or ignore recent weighted selections. Cleanup after a successful retirement is best-effort and logged: the row is already gone, the profile ID is a server-generated UUID that is never reused, and selection reads state only for resolvable profiles, so a failed cleanup leaves inert rows instead of claiming a delete that did not happen. Controller tests cover the ordering at the delete boundary, automation-disable failure, soft-delete failure, post-retirement cleanup failure, and a missing cleaner failing before mutation.
