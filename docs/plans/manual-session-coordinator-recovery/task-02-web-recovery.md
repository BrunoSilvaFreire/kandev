---
id: "02-web-recovery"
title: "Expose confirmed recovery on desktop and mobile"
status: in_progress
wave: 2
depends_on:
  - 01-backend-contract
plan: "plan.md"
requirements:
  - REQ-TASKS-MANUAL-COORDINATOR-001
acceptance_criteria:
  - AC-TASKS-MANUAL-COORDINATOR-001.2
  - AC-TASKS-MANUAL-COORDINATOR-001.7
  - AC-TASKS-MANUAL-COORDINATOR-001.8
system_design:
  - ../../specs/tasks/system-design/manual-session-coordinator-recovery.md
---

# Task 02: Expose confirmed recovery on desktop and mobile

## Summary

Recognize typed coordinator conflicts from manual task moves and offer a
localized, confirmed retry to the same destination with
`override_coordinator: true`. Keep the recovery action usable on desktop and
phone.

## In scope

- Single and bulk move API payload support.
- Typed conflict recognition and localized recovery confirmation.
- Desktop and mobile control parity and focused frontend tests.

## Out of scope

- Backend force authorization or repository ownership logic.
- A separate takeover surface unrelated to manual move recovery.

## Acceptance

- Ordinary requests omit the override; confirming the recovery action retries
  the exact destination with the override enabled.
- The action is visible and operable on desktop and mobile, uses translated
  copy, and cancellation sends no second request.
- Non-coordinator errors without the typed conflict do not show the force
  confirmation.

## ASCII UI preview

Preview [UI-01 in the plan](plan.md#ascii-ui-preview). The action follows the
typed conflict and confirms the exact destination before retry.

Desktop:

```text
+---------------------------------------------+
| Move to: Review                             |
| The current step has a different coordinator.|
| Taking over will move this task to Review.   |
| [Cancel]            [Take over and move]     |
+---------------------------------------------+
```

Phone:

```text
+------------------------------+
| Move to Review                |
| Another session owns the      |
| current step. This move will  |
| take over that step.          |
| [Cancel]                      |
| [Take over and move]          |
+------------------------------+
```

The layout is illustrative; the order, confirmation, localization, and phone
reachability are required (`AC-TASKS-MANUAL-COORDINATOR-001.7`).

## Verification

```bash
(cd apps/web && pnpm exec vitest run lib/api/domains/kanban-api.test.ts components/task/task-move-error-message.test.ts components/task/workflow-move-options-form.test.tsx components/task/mobile)
```

## Files likely touched

- `apps/web/lib/api/domains/kanban-api.ts`
- `apps/web/lib/api/domains/kanban-api.test.ts`
- `apps/web/components/task/task-move-error-message.ts`
- `apps/web/components/task/workflow-move-options.tsx`
- `apps/web/components/task/mobile/mobile-task-move-options.tsx`
- Applicable move action hooks, tests, and all seven `task.json` locale files

## Dependencies

Task 01 defines the typed conflict and HTTP field.

## Risks

- Several task move entry points share APIs; the force confirmation must not
  change unrelated task transition or completion-gate failures.
- All supported locale catalogs must remain key- and placeholder-complete.

## Parallelism

`sequential`

## Inputs

- Requirement and system-design sections.
- Task 01 backend response contract.
- Existing move error, confirmation dialog, and mobile action patterns.

## Results

The shared move-options form now exposes a translated coordinator-takeover
toggle (`workflow-move-force-coordinator`) on desktop and phone. The API client
hoists `override_coordinator` from entry options to the top-level move body,
and the typed coordinator-conflict code resolves to localized copy.

Open: the post-refusal confirmation dialog described in the design. The current
surface is a pre-move confirmation toggle, not a retry prompt.
