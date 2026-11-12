---
id: "03-e2e-recovery"
title: "Verify coordinator recovery end to end"
status: pending
wave: 3
depends_on:
  - 01-backend-contract
  - 02-web-recovery
plan: "plan.md"
requirements:
  - REQ-TASKS-MANUAL-COORDINATOR-001
  - REQ-TASKS-MANUAL-COORDINATOR-002
acceptance_criteria:
  - AC-TASKS-MANUAL-COORDINATOR-001.1
  - AC-TASKS-MANUAL-COORDINATOR-001.4
  - AC-TASKS-MANUAL-COORDINATOR-001.7
  - AC-TASKS-MANUAL-COORDINATOR-002.1
  - AC-TASKS-MANUAL-COORDINATOR-002.3
system_design:
  - ../../specs/tasks/system-design/manual-session-coordinator-recovery.md
---

# Task 03: Verify coordinator recovery end to end

## Summary

Exercise the confirmed human force move and explicit replacement-session flows
through the real browser and backend fixture. Assert the resulting workflow
visit and session ownership, plus failure behavior that must not create an
orphaned session.

## In scope

- Desktop Playwright forced-move scenario.
- Desktop and mobile replacement-session admission where fixture support allows.
- Assertions on persisted task step, coordinator ownership, and visible session
  list after rejected admission.

## Out of scope

- Container-backed executors or provider-specific behavior.
- Broad regression suites beyond focused workflow/session E2E.

## Acceptance

- A human can confirm a coordinator-conflict recovery action and reach the
  requested step with a coordinator established before the target is visible.
- An idle coordinator can be replaced by an explicit human start; an active
  coordinator rejection leaves no extra visible session.
- Desktop and phone controls remain reachable and translated.

## Verification

```bash
(cd apps/web && pnpm e2e:run --host --shards 1 --project chromium tests/workflow/manual-session-coordinator-recovery.spec.ts)
(cd apps/web && pnpm e2e:run --host --shards 1 --project mobile-chrome tests/workflow/mobile-manual-session-coordinator-recovery.spec.ts)
```

## Files likely touched

- `apps/web/e2e/tests/workflow/manual-session-coordinator-recovery.spec.ts`
- `apps/web/e2e/tests/workflow/mobile-manual-session-coordinator-recovery.spec.ts`
- `apps/web/e2e/fixtures` or workflow/session helpers only if required by an
  existing fixture boundary

## Dependencies

Tasks 01 and 02 must pass their focused checks.

## Risks

- The default test workflow may not expose a signal-gated step; use a focused
  fixture rather than changing broad shared E2E defaults.
- The E2E runner requires the backend binary and Vite assets to be current.

## Parallelism

`sequential`

## Inputs

- Requirement and system-design sections.
- Task 01 and Task 02 results.
- Existing workflow move and session-start Playwright fixtures.

## Results

Not started. The focused backend and web unit/integration checks pass; the
desktop and mobile Playwright flows still need fixtures with a signal-gated
step and a non-primary running session.
