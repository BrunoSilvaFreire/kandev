---
status: active
system: tasks
created: 2026-10-13
owners:
  - kandev
---

# MCP Operations and Inbox Triage Requirements

## Problem

An agent doing board maintenance (reviewing unfinished tasks, moving finished ones, resuming stalled work) could not see which transitions a task offers, could not preview a move, had to move and archive tasks one call at a time, could not resume a cold session with a handoff, and could not see session or quota health before starting work. A repository listing was missing from its tool surface, and no machine-readable list of tools exists. A human triaging the Needs-you Inbox has one flat list with per-row dismiss and snooze only.

## Requirements

### REQ-TASKS-MCPOPS-001: Discoverable tool surface

- **AC-TASKS-MCPOPS-001.1:** A task agent can list the repositories of its workspace.
- **AC-TASKS-MCPOPS-001.2:** A task agent can narrow a task listing by state and by workflow step.
- **AC-TASKS-MCPOPS-001.3:** A checked-in machine-readable catalog lists every tool of every MCP surface with its description and input schema, and a test fails when the catalog and the registered tools differ.

### REQ-TASKS-MCPOPS-002: Move visibility and preview

- **AC-TASKS-MCPOPS-002.1:** An agent can read, for one task, its current step, each named transition with its direction and destination step, and the current completion-gate blockers.
- **AC-TASKS-MCPOPS-002.2:** An agent can request a move as a dry run. The response reports whether the move would apply now, be deferred to turn end, be a no-op, or be refused, with the same reasons and remediation a real refusal carries. A dry run changes no stored state and starts no agent.

### REQ-TASKS-MCPOPS-003: Bulk cleanup

- **AC-TASKS-MCPOPS-003.1:** An agent can move or archive up to 50 tasks in one call and receives one result per task. One task's failure does not stop the others.
- **AC-TASKS-MCPOPS-003.2:** Each task in a bulk call passes the same authorization, completion gate, and audit attribution as a single call.

### REQ-TASKS-MCPOPS-004: Resume and health

- **AC-TASKS-MCPOPS-004.1:** An agent can resume an eligible session of its own task or of a direct child task with an extracted handoff, with the same eligibility rules as the existing human action.
- **AC-TASKS-MCPOPS-004.2:** An agent can read one task health summary: state, current step, sessions with last activity and an estimated prompt-cache status, completion-gate blockers and unverified criteria, pending questions, and the last transition failure. The cache status is labelled as an estimate.
- **AC-TASKS-MCPOPS-004.3:** An agent can read remaining quota for a bounded set of agent profiles before starting work.

### REQ-TASKS-MCPOPS-005: Inbox access for agents

- **AC-TASKS-MCPOPS-005.1:** A task agent can list pending questions across the tasks it may see. It cannot answer, dismiss, or snooze them.
- **AC-TASKS-MCPOPS-005.2:** External and automation callers, which can already answer questions, can also dismiss, snooze, and restore an inbox item, with the same per-user scope and duration set as the web UI.

### REQ-TASKS-MCPOPS-006: Completion override stays human

**Disposition (2026-10-13): stopped at its implementation stop gate.** Agents
never override. `request_completion_override_kandev` is deliberately not built in
this revision: an approval answer cannot record the authenticated human who gave
it (`clarification.Outcome`, `Response`, and `ApprovalOutcome` carry no actor, and
the plan-approval receipt stores no user id), and the only override application
path, `MoveTaskWithOptions`, takes its actor from `authn.IdentityFromContext`,
which for an in-session MCP call is the task owner. A future revision may add
authenticated responder provenance and an approval channel an agent cannot
satisfy; that is a separate security and persistence design.

- **AC-TASKS-MCPOPS-006.1:** No MCP tool lets an agent override a completion gate on its own authority. (Satisfied: no such tool exists.)
- **AC-TASKS-MCPOPS-006.2 (not implemented):** An agent refused by the gate can ask a human to override. The request appears in the Needs-you Inbox with the blockers and the agent's reason. Only an explicit human approval applies the move, and the override record names the approving human. Human completion override remains available only through the existing UI and `MoveTask` HTTP path.

### REQ-TASKS-MCPOPS-007: Inbox triage

- **AC-TASKS-MCPOPS-007.1:** The Needs-you tab can be filtered by kind (question or approval), task, session state, and age, and searched by text.
- **AC-TASKS-MCPOPS-007.2:** Rows can be sorted newest first, oldest first, or by task, and grouped by task, kind, or day in collapsible groups with per-group counts.
- **AC-TASKS-MCPOPS-007.3:** The chosen filter, sort, and grouping survive a reload on the same browser.
- **AC-TASKS-MCPOPS-007.4:** The user can select several rows, or all rows matching the current filter, and dismiss or snooze them together. A single undo restores every row the action hid.
- **AC-TASKS-MCPOPS-007.5:** Keyboard shortcuts move the row focus, toggle selection, expand a row, dismiss, snooze, and focus search. They do not fire while the user types in a field.
- **AC-TASKS-MCPOPS-007.6:** Every control is reachable on a phone-sized viewport and by keyboard, with accessible names, in all shipped locales.

## Out of scope

Pinning and read/unread state, priority and deadline ordering, notification rules and quiet hours, bulk replies, named saved views, row deduplication, multi-target messaging, caller-supplied move idempotency keys, caller-selected immediate or deferred application, a session retire tool, and question timeouts or defaults. The system design records why each is left out.
