---
status: draft
system: tasks
created: 2026-10-20
owners:
  - kandev
---

# Cross-task session resume approval

## Overview

`resume_session_with_handoff_kandev` currently reaches only the caller's task
and its direct children. A coordinator or quick-chat task therefore cannot
recover an unrelated idle task without widening agent authority. Cross-task
resume stays possible, but only through an explicit, authenticated human
approval recorded in the Needs-you Inbox.

## Terminology

- **Caller:** the task and session that invoked the MCP tool.
- **Target:** the session (and its task) the caller wants to resume.
- **Approval request:** a system-authored clarification bundle plus a durable
  request record keyed by a stable approval id.
- **Terminal status:** `rejected`, `expired`, `executed`, or `failed`.

## Requirements

### REQ-TASKS-CROSS-TASK-RESUME-001: Human-approved cross-task resume

**Intent:** let a human authorize a recovery outside the caller's task tree
without granting agents cross-task resume authority.

#### Acceptance criteria

- **AC-TASKS-CROSS-TASK-RESUME-001.1:** A session belonging to the caller's task
  or a direct child task shall continue to resume immediately, with no approval
  request.
- **AC-TASKS-CROSS-TASK-RESUME-001.2:** Any other session in the same workspace
  shall be validated and then produce a durable approval request instead of a
  resume or a bare forbidden error.
- **AC-TASKS-CROSS-TASK-RESUME-001.3:** The MCP result shall be a structured
  `approval_required` response carrying the approval id, target task id, target
  session id, expiry, and a short status, without blocking the requesting agent.
- **AC-TASKS-CROSS-TASK-RESUME-001.4:** The request shall appear in the
  Needs-you Inbox with the requester, target, and a bounded instructions
  preview.
- **AC-TASKS-CROSS-TASK-RESUME-001.5:** Only an authenticated human with write
  access to the target task's workspace may approve or reject. Agent, MCP,
  task, and spawned-child approval paths shall be refused.
- **AC-TASKS-CROSS-TASK-RESUME-001.6:** On approval the system shall execute
  `ResumeWithHandoff` exactly once with the original instructions, attached
  session ids, and discovery scope.
- **AC-TASKS-CROSS-TASK-RESUME-001.7:** On rejection, expiry, or ineligibility
  before approval the system shall not resume, shall record the terminal
  status, and shall notify the requester's task/session with a concise,
  non-fatal message.
- **AC-TASKS-CROSS-TASK-RESUME-001.8:** Retries with the same caller task,
  caller session, target session, instructions, attached sessions, and
  discovery shall return the same approval id instead of creating a duplicate.
- **AC-TASKS-CROSS-TASK-RESUME-001.9:** A request shall expire after 24 hours;
  expiry is a typed terminal outcome, not an internal failure or incident.
- **AC-TASKS-CROSS-TASK-RESUME-001.10:** Cross-workspace targets shall remain
  denied. Creating a child task shall not increase the caller's reach.
- **AC-TASKS-CROSS-TASK-RESUME-001.11:** The original 32 KiB instructions cap
  and attached-session/discovery bounds shall remain enforced.
- **AC-TASKS-CROSS-TASK-RESUME-001.12:** Coordinator-only move and step-complete
  rules and completion gates shall remain unchanged.

### REQ-TASKS-CROSS-TASK-RESUME-002: Status and audit

**Intent:** let the caller correlate an approval without polling a target
transcript.

#### Acceptance criteria

- **AC-TASKS-CROSS-TASK-RESUME-002.1:** A caller may read a request by approval
  id and receive `pending`, `approved`, `rejected`, `expired`, `executed`, or
  `failed`.
- **AC-TASKS-CROSS-TASK-RESUME-002.2:** The durable record shall carry the
  requester task/session, target task/session, request time, expiry, approver
  identity, resolution time, and outcome.
- **AC-TASKS-CROSS-TASK-RESUME-002.3:** The full instructions shall be stored
  only in the server-owned request record, not in public task metadata, inbox
  payloads, or logs; the inbox carries a bounded preview.
- **AC-TASKS-CROSS-TASK-RESUME-002.4:** Expected approval-required and denial
  outcomes shall use typed user-actionable failures and allocate no system
  incident id.

## Out of scope

- Automatic cross-task resume without a human decision.
- Changes to the coordinator recovery gaps or completion-gate policy.
- A parallel notification system outside clarification/Needs-you Inbox.
