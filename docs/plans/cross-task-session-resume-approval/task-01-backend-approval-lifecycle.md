---
id: "01-backend-approval-lifecycle"
title: "Backend approval lifecycle"
status: in_progress
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-CROSS-TASK-RESUME-001
  - REQ-TASKS-CROSS-TASK-RESUME-002
acceptance_criteria:
  - AC-TASKS-CROSS-TASK-RESUME-001.1
  - AC-TASKS-CROSS-TASK-RESUME-001.2
  - AC-TASKS-CROSS-TASK-RESUME-001.3
  - AC-TASKS-CROSS-TASK-RESUME-001.4
  - AC-TASKS-CROSS-TASK-RESUME-001.5
  - AC-TASKS-CROSS-TASK-RESUME-001.6
  - AC-TASKS-CROSS-TASK-RESUME-001.7
  - AC-TASKS-CROSS-TASK-RESUME-001.8
  - AC-TASKS-CROSS-TASK-RESUME-001.9
  - AC-TASKS-CROSS-TASK-RESUME-001.10
  - AC-TASKS-CROSS-TASK-RESUME-001.11
  - AC-TASKS-CROSS-TASK-RESUME-001.12
  - AC-TASKS-CROSS-TASK-RESUME-002.1
  - AC-TASKS-CROSS-TASK-RESUME-002.2
  - AC-TASKS-CROSS-TASK-RESUME-002.3
  - AC-TASKS-CROSS-TASK-RESUME-002.4
system_design:
  - ../../specs/tasks/system-design/cross-task-session-resume-approval.md
---

# Task 01: Backend approval lifecycle

## Summary

Implement the durable cross-task resume approval request, resolution, expiry,
status, audit, and MCP result/tool while preserving the same-task/child fast
path and all existing authority boundaries.

## In scope

- Clarification `session_resume` bundle type and resolver forwarding.
- Orchestrator request record, deterministic id, bundle creation, approve/
  reject/expire/fail execution, requester notice, status read.
- MCP handler approval-required result and status tool.
- Agent answer refusal and cross-workspace denial.
- Public metadata redaction and focused tests.

## Out of scope

- Web rendering and browser E2E.
- Coordinator behavior changes.
- Service rebuild/restart.

## Verification

```bash
(cd apps/backend && go test ./internal/clarification ./internal/mcp/handlers ./internal/orchestrator ./internal/task/repository/sqlite ./internal/mcp/server)
(cd apps/backend && go build ./...)
```

## Results

Pending.
