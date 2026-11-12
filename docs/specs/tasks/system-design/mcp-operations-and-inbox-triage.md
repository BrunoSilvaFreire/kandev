---
status: current
system: tasks
requirements:
  - REQ-TASKS-MCPOPS-001
  - REQ-TASKS-MCPOPS-002
  - REQ-TASKS-MCPOPS-003
  - REQ-TASKS-MCPOPS-004
  - REQ-TASKS-MCPOPS-005
  - REQ-TASKS-MCPOPS-006
  - REQ-TASKS-MCPOPS-007
created: 2026-10-13
owners:
  - kandev
---

# MCP Operations and Inbox Triage System Design

## Context and evidence

Requirements: [MCP operations and inbox triage](../requirements/mcp-operations-and-inbox-triage.md). Evidence comes from the spike report of task `ceee7262-b2bc-4e2c-91a9-775fa5a3ab34` (task document `spike`), re-checked against the working tree on 2026-10-13.

- MCP tools are registered per surface from one group table, `profileToolGroups` in [server.go](../../../../apps/backend/internal/mcp/server/server.go). `list_repositories_kandev` sits in the configuration-workflows group, so a task agent never receives it. `set_task_title_kandev` is deliberately limited to the task-title capability; a task agent already changes a title with `update_task_kandev`.
- The automation surface registers the task tools and then deletes the ones outside its authority; the resulting set is pinned by [server_test.go](../../../../apps/backend/internal/mcp/server/server_test.go).
- `move_task_kandev` is handled by `handleMoveTask` in [config_task_handlers.go](../../../../apps/backend/internal/mcp/handlers/config_task_handlers.go). It chooses immediate or deferred application from the source session state, returns a server-generated `move_id`, and builds a structured refusal (`blockers`, `unverified_criteria`, `available_transitions`, remediation) when the completion gate blocks.
- A completion override requires a human identity, a gate revision, and a reason (`MoveTaskWithOptions` in [service_workflow.go](../../../../apps/backend/internal/task/service/service_workflow.go)). In-session MCP calls run with the task owner's identity attached to the context ([principal.go](../../../../apps/backend/internal/mcp/scope/principal.go)), so the service check alone would not tell an agent from its owner.
- Resume with handoff exists as `ResumeWithHandoff` in [resume_handoff.go](../../../../apps/backend/internal/orchestrator/resume_handoff.go), reachable only through HTTP and the web UI. The prompt-cache status is a one-hour heuristic over the last usage event ([continuation_auto.go](../../../../apps/backend/internal/orchestrator/continuation_auto.go)), not a provider value.
- Remaining quota per profile is served by the batch utilization handler in [profile_utilization_handlers.go](../../../../apps/backend/internal/agent/settings/handlers/profile_utilization_handlers.go), bounded to 50 profiles.
- The inbox list endpoint returns at most 200 bundles in creation order and accepts no filter ([inbox_handlers.go](../../../../apps/backend/internal/clarification/inbox_handlers.go)). The web client asks for the default 50 and never pages. Dismiss and snooze write a per-user sidecar row; restore deletes it and is idempotent.
- The working tree holds uncommitted work from another task in several of these files, including a new `cancel_step_worker_kandev` tool. This design adds to those files and never rewrites their pending hunks.

## Requirement mapping

| Requirement | Contract |
| --- | --- |
| `REQ-TASKS-MCPOPS-001` | Tool reachability, list filters, generated catalog |
| `REQ-TASKS-MCPOPS-002` | `list_task_transitions_kandev`, `dry_run` on `move_task_kandev` |
| `REQ-TASKS-MCPOPS-003` | `bulk_task_operation_kandev` |
| `REQ-TASKS-MCPOPS-004` | `resume_session_with_handoff_kandev`, `get_task_health_kandev`, `get_agent_profile_utilization_kandev` |
| `REQ-TASKS-MCPOPS-005` | Read-only question listing for task agents, `manage_inbox_item_kandev` |
| `REQ-TASKS-MCPOPS-006` | Not built; stopped at the stop gate (no recorded human approver, and the override would use the MCP call-context identity). Human override stays in the UI and `MoveTask` HTTP path. |
| `REQ-TASKS-MCPOPS-007` | Client-side inbox view model, selection, undo, shortcuts |

## Tool surface

Every new tool is one registration in the existing group table plus one handler that calls an existing service. No new registry, profile, or capability is added.

| Tool | Surfaces | Backing code |
| --- | --- | --- |
| `list_repositories_kandev` (existing) | adds kanban | Registration moves to its own group enabled for configuration, external, and kanban |
| `list_tasks_kandev` (existing) | unchanged | Optional `state` and `workflow_step_id`, filtered in the handler after the existing read |
| `list_task_transitions_kandev` | kanban, configuration, external, automation | Step lookup, the transition list already built for refusals, gate snapshot |
| `move_task_kandev` (existing) | unchanged | Optional `dry_run` |
| `bulk_task_operation_kandev` | kanban, configuration, external | Loops the single-task move and archive handlers |
| `resume_session_with_handoff_kandev` | kanban | `orchestrator.ResumeWithHandoff` |
| `get_task_health_kandev` | kanban, configuration, external, automation | Task, sessions, gate snapshot, pending-action enrichment, cache heuristic |
| `get_agent_profile_utilization_kandev` | kanban, configuration, external, automation | The utilization computation behind the HTTP handler |
| `list_pending_questions_kandev` (existing) | adds kanban, read-only | Existing handler |
| `manage_inbox_item_kandev` | external, automation | Sidecar store methods used by the HTTP handlers |
| `request_completion_override_kandev` (not built) | none | Stopped at the I6 stop gate: no stored human approver, and the override would take the MCP call-context identity |

`bulk_task_operation_kandev` is removed from the automation surface with the other mutations, and the pinned automation set in the test gains only the read tools.

### Catalog

A Go test builds a server for each surface, reads its registered tools, and compares a sorted JSON document of `{surface, name, description, input_schema}` with `docs/public/mcp-tool-catalog.json`. Running the test with `-update` rewrites the file. The public MCP page links the file and carries one worked example per new tool. This keeps the catalog generated from the registrations, so it cannot drift.

## Moves

`list_task_transitions_kandev` returns `current_step`, `transitions` (`name`, `direction`, `to_step_id`, `to_step_name`), and `gate` (`blocked`, `blockers`, `revision`). It reuses the helper that fills `available_transitions` in the refusal payload; that helper is extracted, not copied.

`dry_run` runs the same request validation, transition resolution, same-step detection, and source-session check as a real move, stops before `MoveTaskWithOptions` or `deferMoveTask`, and returns the same error envelope a real move returns when the request is rejected (unknown or foreign target step, archived or unwritable task, invalid entry options). When accepted, it returns `disposition` as `would_apply`, `would_defer`, `no_op`, or `would_block`. For `would_block` it returns the refusal payload a real move returns. The gate verdict must come from the same predicate the repository guard uses, exposed as a read-only call; the handler does not reimplement the rule. If that predicate cannot be reached without a write, the dry run omits `would_block`, reports the gate snapshot under `gate_advisory` instead, and says in the tool description that the gate verdict is advisory; the remaining dispositions are `would_apply`, `would_defer`, and `no_op`. A current-step request reports `no_op`.

Not added, with reasons:

- **Caller idempotency key.** A move converges on stored state: repeating a completed move is a same-step request and returns `applied` without effect. A dedupe store would add state for no new guarantee.
- **Caller-selected immediate or deferred application.** Deferral exists because moving a task under a running turn is unsafe. The dry run tells the caller which one will happen.

## Bulk operations

`bulk_task_operation_kandev` takes `operation` (`move` or `archive`), `task_ids` (1 to 50, duplicates rejected), the move target fields when moving, and `dry_run`. It processes tasks in order and returns `results` with one entry per task: `task_id`, `ok`, and either the single-call response or the single-call error envelope. It is not atomic, and says so in its description. Because it calls the single-task handlers, authorization, the completion gate, deferral, and step-telemetry attribution apply per task unchanged; the audit trail is the existing step transition ledger. Reordering is a move with `position` and needs no separate tool.

## Resume, health, and quota

`resume_session_with_handoff_kandev` takes `session_id` and optional `instructions` (capped at the HTTP route's 32 KiB). The handler requires the session to belong to the caller's task or a direct child task, then calls `ResumeWithHandoff`. Eligibility errors map to the same codes the HTTP handler uses.

Choosing a model or effort is choosing an agent profile, which `spawn_session_kandev` already accepts. Retiring a same-task worker session is covered by the pending `cancel_step_worker_kandev`; no second stop tool is added.

`get_task_health_kandev` returns, for one task: `state`, `current_step`, `sessions` (`session_id`, `state`, `is_primary`, `agent_profile_id`, `last_activity_at`, `cache` with `status` of `warm`, `cold`, or `unknown`, `estimated_expiry_at`, and `estimate: true`), `gate` (`blocked`, `blockers`, `unverified_criteria`), `pending_questions` (`pending_question_count` plus `pending_questions_truncated`), and `transition_failure`. The pending-question read puts the task predicate in the bundle query itself (never a post-query filter over a workspace page), so another task's bundles cannot crowd this task's own bundles out of the page; `pending_questions_truncated` signals a bounded page. The cache fields come from one exported function next to `sessionCacheCold`, so the heuristic has one Go definition. The web constant stays a mirror, as today.

`get_agent_profile_utilization_kandev` takes up to 50 profile ids. The computation is moved out of the HTTP handler into a function both callers use.

## Inbox access for agents

Task agents gain `list_pending_questions_kandev` only. Answering, dismissing, or snoozing from a task agent would let an agent clear its own question or hide another agent's from the human, so those stay off the kanban surface.

`manage_inbox_item_kandev` takes `pending_id`, `action` (`dismiss`, `snooze`, `restore`), and `snooze_duration` (`1h`, `4h`, `24h`). It calls the same store methods as the HTTP handlers with the user id from `clarification.InboxUserID`, after the same workspace authorization. The duration parsing is shared with the HTTP handler.

## Completion override

**Disposition (2026-10-13): not built, stopped at the stop gate.** Agents never
override. The approving user's id must come from the stored approval answer, not
from the MCP call context, and an answer submitted through `answer_question_kandev`
must not count as approval. Investigation of the live code showed neither is
possible on the current contract: `clarification.Outcome`, `Response`, and
`ApprovalOutcome` carry no responder identity, `httpRespond` attaches none, and
the plan-approval receipt stores no human user id, so an MCP answer is
indistinguishable from a human one; and `MoveTaskWithOptions` derives the
override actor from `authn.IdentityFromContext(ctx)`, which for an in-session MCP
call is the task owner. Building the tool would either require new
responder-identity persistence across the clarification store (a schema and
contract change outside this increment) or would record agent-originated action
as a human override. `request_completion_override_kandev` is therefore not
registered, and human completion override remains available only through the
task UI and the `MoveTask` HTTP path. A future revision may add authenticated
responder provenance and an approval channel an agent cannot satisfy.

## Inbox triage UI

All triage logic is client-side over the bundles already loaded. The client requests the endpoint's maximum of 200 instead of the default 50. When the server reports more than 200, the toolbar says the view is limited to the newest 200; server-side filtering is the upgrade path and is not built now.

- **View model.** Pure functions in `apps/web/lib/needs-you-inbox/triage-view.ts` take bundles and a view (`kinds`, `taskId`, `sessionStates`, `age`, `query`, `sort`, `groupBy`) and return ordered groups. Kind is `approval` when the bundle carries approval metadata, otherwise `question`. Search matches task title, context, and message text.
- **Persistence.** The view is stored per workspace in `localStorage`. An unreadable value falls back to the default view.
- **Selection and bulk actions.** Selection is component state keyed by `pending_id` and is pruned when rows leave the list. Bulk dismiss and snooze call the existing per-row endpoints with bounded concurrency. The toast's undo calls the existing idempotent restore for each row the action hid. Partial failure reports how many rows failed and leaves them selected.
- **Shortcuts.** `j` and `k` move focus, `x` toggles selection, `Enter` expands, `e` dismisses, `s` opens snooze, `/` focuses search. They are ignored while focus is in an editable element or an overlay is open.
- **Layout.** The toolbar collapses into a sheet on narrow viewports. Rows keep the existing minimum touch height. New copy goes through `t()` in all seven locales.

Not built, with reasons: pin and read or unread (no stored state exists and every row is already an open request); priority and deadline ordering (bundles carry neither); notification rules and quiet hours (owned by the notifications system); bulk replies (answers are per-question options, and bulk approval of plans is unsafe); named saved views (the persisted last view covers the need); row deduplication (bundles are already one row per request).

## Failure and recovery

- A bulk call that fails midway has already applied earlier items; the per-item results say which. Re-running the call is safe because completed moves are no-ops and archiving an archived task returns its existing error envelope.
- A catalog mismatch fails the test with the regenerate command in the message.
- Inbox bulk actions that partly fail leave the list consistent after the existing refresh, since each row's sidecar write is independent.

## Validation

Backend: handler and registration tests next to each tool, the surface set tests, and the catalog test. Web: unit tests for the view model, selection reducer, and shortcut guard; one Playwright spec for filter, bulk dismiss, and undo on desktop and mobile projects. `pnpm run i18n:check` covers the new copy.
