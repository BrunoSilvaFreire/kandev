---
status: draft
system: tasks
requirements:
  - REQ-TASKS-CROSS-TASK-RESUME-001
  - REQ-TASKS-CROSS-TASK-RESUME-002
created: 2026-10-20
owners:
  - kandev
---

# Cross-task session resume approval system design

## Purpose and boundaries

The MCP resume tool keeps its existing fast path. Outside the caller's task
tree, it creates a human approval request and returns immediately. The
clarification/Needs-you Inbox stack owns notification and resolution; the
orchestrator owns the durable request record and the actual
`ResumeWithHandoff` execution. MCP callers never gain a new resume capability.

## Requirement mapping

| Requirement | Design section |
| --- | --- |
| `REQ-TASKS-CROSS-TASK-RESUME-001` | Request creation; Approval; Rejection and expiry; Security |
| `REQ-TASKS-CROSS-TASK-RESUME-002` | Data contracts; Status; Audit |

## Data contracts

### Approval id and deduplication

The approval id is deterministic over the normalized tuple
`(caller_task_id, caller_session_id, target_session_id, instructions,
attached_session_ids, discovery)`. A SHA-256 digest is rendered as a stable
`resume-<hex>` id. Retries therefore address the same record.

### Bundle metadata (`session_resume`)

The durable clarification messages carry a system-authored `session_resume`
metadata object:

```json
{
  "approval_id": "resume-...",
  "caller_task_id": "...",
  "caller_session_id": "...",
  "caller_task_title": "...",
  "target_task_id": "...",
  "target_session_id": "...",
  "target_session_name": "...",
  "instructions_preview": "first 500 characters",
  "attached_session_ids": ["..."],
  "discovery": "none|task|related",
  "requested_at": "RFC3339",
  "expires_at": "RFC3339"
}
```

The fixed question id is `session_resume_approval`; its options are `approve`
and `reject`. The message is created on the target session as a completed
lifecycle turn, so the inbox's current-turn predicate keeps it visible while
the target remains idle. The bundle has no live agent waiter.

### Durable request record

The full request lives in the caller task's server-owned metadata under
`session_resume_approval:<approval_id>`. It is redacted from public task
metadata. Shape:

```json
{
  "approval_id": "...",
  "caller_task_id": "...",
  "caller_session_id": "...",
  "target_task_id": "...",
  "target_session_id": "...",
  "instructions": "full text",
  "attached_session_ids": ["..."],
  "discovery": "none|task|related",
  "status": "pending|approved|rejected|expired|executed|failed",
  "requested_at": "RFC3339",
  "expires_at": "RFC3339",
  "requester_user_id": "...",
  "approver_user_id": "...",
  "resolved_at": "RFC3339, optional",
  "outcome": "short safe text",
  "error": "short safe text, optional"
}
```

The status is `pending` until a decision or expiry. Approval records
`approved` before execution and `executed` or `failed` after it.

## Control flow

### Request creation

1. The MCP handler keeps the existing same-task/direct-child path. A session
   outside that reach is checked for same workspace; cross-workspace remains
   forbidden.
2. The handler validates the 32 KiB cap and hands the normalized request to
   the orchestrator approval service.
3. The service validates the target session, attached sessions, discovery, and
   same-workspace rule. It computes the approval id, serializes per id, and
   returns the existing record when one exists.
4. It writes the pending record, then creates the system clarification bundle
   on the target session. If bundle creation fails, it removes the record.
5. The MCP result is `approval_required` with the approval id, target ids,
   expiry, and a short status. The requester is not blocked.

### Approval

1. The human resolves the bundle through the existing clarification response
   path. The resolver authorizes the bundle's task (the target task) for read.
2. The resolver recognizes `session_resume` and forwards the decision to the
   orchestrator handler with a detached, bounded context.
3. The handler applies the human identity's target-session prompt/write check,
   loads the pending record, and rejects a stale/expired/ineligible request
   with a terminal record instead of resuming.
4. `ResumeWithHandoff` runs with the original payload. The handler records
   `executed` or `failed`, approver identity, resolution time, and a safe
   outcome.
5. The resolver finalizes the clarification bundle as answered/rejected and
   publishes the normal bundle updates.

### Rejection, expiry, and ineligibility

- Rejection records `rejected`, finalizes the bundle as rejected, and sends a
  non-fatal status message to the caller session.
- Expiry (24 hours) is detected before claim and on status read. The bundle is
  marked expired through the existing per-question update path, the record is
  terminal `expired`, and the caller is notified.
- A target that becomes ineligible before approval records `failed` with a
  safe reason, does not resume, and notifies the caller.

### Status read

A caller-scoped MCP tool reads the request by approval id. It verifies the
record belongs to the caller's task, lazily applies expiry, and returns the
full status/audit projection without reading the target transcript.

## Security

- The bundle is created on the target task so the approver needs access to
  that task. The resolver's read authorization is followed by the
  orchestrator's prompt/write check before execution.
- `answer_question_kandev` refuses `session_resume` bundles, so an agent or
  MCP caller cannot approve its own request.
- The requester cannot approve by creating a child task; reach is still
  evaluated against the original caller task.
- Instructions live only in the caller task's redacted metadata record. Logs
  and inbox payloads carry a bounded preview or safe reason.
- Coordinator-only move/step-complete rules and completion gates are not
  touched.

## Failure and recovery

- A duplicate retry returns the existing approval id and status.
- A failed bundle creation rolls back the pending record.
- A failed resume records `failed` and finalizes the bundle; it does not leave
  the inbox item pending.
- A transient handler failure restores the clarification claim through the
  existing resolver path so the human can retry.

## Verification

- MCP handler tests: fast path, approval-required path, cross-workspace denial,
  no extraction/reset before approval, duplicate id, expired status, status
  read authorization.
- Orchestrator tests: deterministic id, record lifecycle, approve executes
  once with the exact payload, reject/expiry/ineligible do not execute,
  requester notification, audit fields.
- Clarification tests: system bundle shape, resolver forwarding, agent answer
  refusal, finalization.
- Web tests: card renders target/requester/preview and submits approve/reject
  on desktop and mobile; localized keys present in every catalog.
