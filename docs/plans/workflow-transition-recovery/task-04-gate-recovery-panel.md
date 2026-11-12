---
id: "04-gate-recovery-panel"
title: "Completion-gate recovery panel"
status: done
wave: 2
depends_on:
  - "03-human-attestation-evidence"
plan: "plan.md"
requirements:
  - REQ-TASKS-GATE-RECOVERY-001
acceptance_criteria:
  - AC-TASKS-GATE-RECOVERY-001.1
  - AC-TASKS-GATE-RECOVERY-001.2
  - AC-TASKS-GATE-RECOVERY-001.3
  - AC-TASKS-GATE-RECOVERY-001.4
  - AC-TASKS-GATE-RECOVERY-001.5
  - AC-TASKS-GATE-RECOVERY-001.6
system_design:
  - ../../specs/tasks/system-design/completion-gate-human-recovery.md
---

# Task 04: Completion-gate recovery panel

## Summary

Add a task-detail completion-gate panel on desktop and mobile that lists criteria,
blockers, and history, and exposes three human actions: mark a criterion met,
override a blocked move, and weaken or remove unmet criteria.

## In scope

- `TaskCompletionGatePanel` mounted from `task-page-inner.tsx` and the mobile task
  layout, reading `apps/web/lib/api/domains/task-completion-gates-api.ts`.
- Mark-met action submitting a `human_attestation` via `verifyTaskCompletionCriterion`.
- Move-override action driving the existing `completion_override` move plumbing.
- Weaken/remove action via `setTaskCompletionCriteria` with a human confirmation.
- Localized copy and confirmation dialogs; update the two removal e2e specs.

## Out of scope

- Backend gate-enforcement changes and the MCP approval subject (Task 05).

## Acceptance

- The panel lists each criterion status and blocker, and each action requires
  explicit confirmation with a reason.
- Failure responses (version conflict, evidence changed, confirmation required)
  re-render the current gate state.
- Desktop and mobile render the panel without re-introducing a fixed header strip.

## ASCII UI preview

`UI-01` (desktop) and `UI-02` (phone) from
[plan.md](plan.md#ascii-ui-preview): criteria rows with per-criterion
mark-met, and `Override move` / `Edit criteria` actions with history.

## Verification

```bash
(cd apps/web && pnpm run typecheck)
(cd apps && pnpm --filter @kandev/web lint)
(cd apps && pnpm --filter @kandev/web test -- task-completion-gate)
(cd apps/web && pnpm e2e:run task-completion-gate)
```

## Files likely touched

- `apps/web/components/task/task-completion-gate-panel.tsx` (new)
- `apps/web/components/task/task-page-inner.tsx`
- `apps/web/components/task/mobile/` (mobile task layout)
- `apps/web/lib/api/domains/task-completion-gates-api.ts`
- `apps/web/hooks/domains/kanban/use-workflow-step-move.ts`
- `apps/web/e2e/tests/task/task-coordination-ui-removal.spec.ts`
- `apps/web/e2e/tests/task/mobile-task-coordination-ui-removal.spec.ts`
- `apps/web/src/locales/` (7 locales)

## Dependencies

Task 03 (human attestation evidence) for the mark-met action.

## Risks

- The removal e2e specs assert the opposite behavior and must be updated in the
  same change.
- Mobile composition must preserve composer/safe-area clearance; follow
  `/mobile-parity`.

## Parallelism

`sequential`

## Inputs

- `docs/specs/tasks/system-design/completion-gate-human-recovery.md`
  ("Human recovery panel").
- `apps/web/lib/api/domains/task-completion-gates-api.ts`.

## Results

Pending.
