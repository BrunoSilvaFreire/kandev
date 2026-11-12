---
id: "02-inbox-card"
title: "Inbox card and status surface"
status: in_progress
wave: 2
depends_on:
  - "01-backend-approval-lifecycle"
plan: "plan.md"
requirements:
  - REQ-TASKS-CROSS-TASK-RESUME-001
  - REQ-TASKS-CROSS-TASK-RESUME-002
acceptance_criteria:
  - AC-TASKS-CROSS-TASK-RESUME-001.4
  - AC-TASKS-CROSS-TASK-RESUME-001.5
  - AC-TASKS-CROSS-TASK-RESUME-002.1
system_design:
  - ../../specs/tasks/system-design/cross-task-session-resume-approval.md
---

# Task 02: Inbox card and status surface

## Summary

Render a localized session-resume approval card in the shared clarification
panel so the Needs-you Inbox and chat overlay both show requester, target,
instructions preview, expiry, and approve/reject actions on desktop and phone.

## In scope

- Clarification metadata and inbox bundle types.
- `SessionResumeApprovalCard` and shared overlay selection.
- Approval triage kind/badge.
- Locale catalogs and focused Vitest.

## Out of scope

- Playwright/browser E2E.
- New inbox routes or a parallel notification surface.

## Verification

```bash
(cd apps/web && pnpm exec vitest run components/task/chat components/needs-you-inbox lib/needs-you-inbox)
(cd apps/web && pnpm exec tsc --noEmit)
(cd apps/web && pnpm run i18n:check)
```

## Results

Pending.
