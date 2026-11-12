---
created: 2026-10-20
status: in-progress
requirements:
  - REQ-TASKS-CROSS-TASK-RESUME-001
  - REQ-TASKS-CROSS-TASK-RESUME-002
system_design:
  - ../../specs/tasks/system-design/cross-task-session-resume-approval.md
legacy_specs: []
---

# Implementation Plan: Cross-task session resume approval

## Overview

Turn the absolute cross-task resume refusal into a human-approved recovery
path. The caller's own task and direct children keep the existing immediate
resume. Every other same-workspace session becomes a durable Needs-you Inbox
approval with a stable id, bounded expiry, status read, audit, and no agent
self-approval.

## Scope

### In scope

- MCP `approval_required` result and status-read tool.
- Deterministic approval ids and caller-task request records.
- System clarification bundle and resolver forwarding.
- Approval execution, rejection, expiry, ineligibility, and requester notice.
- Agent answer refusal, cross-workspace denial, redaction, tests, docs.
- Localized inbox card on desktop and mobile.

### Out of scope

- Automatic approval or automatic cross-task resume.
- Coordinator recovery gaps and completion-gate policy.
- Playwright/browser E2E; manual verification request only.
- Rebuilding or restarting the running service.

## Technical approach

### Backend

- Add `SessionResumeMeta`, question/decision constants, and validation helpers
  to `internal/clarification`.
- Add a `SessionResumeHandler` seam to `Resolver`, analogous to continuation
  recovery. The resolver detects expired bundles before claim, forwards
  approve/reject, and finalizes normally.
- Add `SessionResumeApprovalRecord` and the orchestrator request/status/resolve
  methods. Store records under `session_resume_approval:<id>` in caller task
  metadata; create the bundle on the target session with
  `CreateLifecycleSessionMessage`; dedupe by deterministic id under a per-id
  lock.
- Extend the MCP resume handler with the same-workspace approval path, caller
  session id, typed errors, and a status-read action/tool.
- Refuse `answer_question_kandev` on session-resume bundles.
- Redact the approval record prefix from public task metadata.

### Web

- Add `session_resume` to the clarification metadata type and inbox bundle
  summary.
- Render a localized `SessionResumeApprovalCard` with requester, target,
  instructions preview, expiry, and approve/reject actions, used by both the
  chat overlay and the Needs-you Inbox.
- Treat session-resume bundles as the approval triage kind and show the badge.
- Add catalog keys to every supported locale and pseudo.

## Tests

- `internal/mcp/handlers/task_health_test.go` and new approval tests.
- `internal/orchestrator` request/status/resolve tests with fake message
  creator and repository.
- `internal/clarification` resolver/handler tests for bundle recognition,
  expiry pre-claim, and agent answer refusal.
- `internal/task/repository/sqlite` metadata redaction test.
- Web Vitest for the card and triage kind; `i18n:check` key coverage.

## Manual UI verification

After the change is built by the normal release path (not in this task), open
Needs-you Inbox, find the cross-task resume approval, verify the target and
requester are shown, approve it, and confirm the target session resumes.
Repeat on a phone-width viewport; reject another request and confirm no resume
occurs.

## Work orders

- [~] [Task 01: Backend approval lifecycle](task-01-backend-approval-lifecycle.md)
- [~] [Task 02: Inbox card and status surface](task-02-inbox-card.md)

## Verification results

Pending.

## Risks

- Creating the bundle on the target session relies on the inbox's current-turn
  predicate; the lifecycle turn must remain current until the decision.
- A target that becomes active before approval naturally drops out of the
  pending list; its status read still reports the record.
- The full instructions record is server-owned metadata and must stay
  redacted from public projections.
