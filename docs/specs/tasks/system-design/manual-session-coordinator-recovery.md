---
status: current
system: tasks
requirements:
  - REQ-TASKS-MANUAL-COORDINATOR-001
  - REQ-TASKS-MANUAL-COORDINATOR-002
created: 2026-10-19
owners:
  - kandev
---

# Manual session coordinator recovery system design

## Purpose and boundaries

The task system owns workflow-step visits, human move authorization, and
session-to-visit coordinator claims. This design covers the authenticated task
HTTP API, task service and repository, session launch orchestration, transition
failure projection, and the web actions that expose human recovery. MCP
authorization remains a separate agent boundary and does not inherit HTTP
override authority.

## Requirement mapping

| Requirement | Design section |
| --- | --- |
| `REQ-TASKS-MANUAL-COORDINATOR-001` | Move contract; Forced move flow; Failure projection; UI |
| `REQ-TASKS-MANUAL-COORDINATOR-002` | Replacement admission; Persistence and concurrency |

## Components and responsibilities

- `internal/task/handlers` binds `override_coordinator` on the human move and
  bulk-move HTTP requests. The value is accepted only from authenticated human
  routes; MCP DTOs and agent transition tools do not expose it.
- `internal/task/service` performs ordinary move validation, including
  completion gates and workspace/destination checks. A human override relaxes
  only the coordinator and non-primary active-session guards. Bulk move applies
  the same per-task authorization and override semantics to each selected task.
- `internal/task/repository/sqlite` owns visit-scoped coordinator compare and
  set/transfer operations. A write must compare the current task step, visit
  identity, prior owner, and eligible new session in one atomic operation.
- `internal/orchestrator` sequences replacement admission and session creation
  so a rejected claim does not publish a newly created session. Spawned-session
  launches do not use the human replacement path.
- `internal/task/transitionfailure` classifies coordinator conflict with a
  stable user-actionable code, remediation, and no `incident_id`.
- Web task move controls submit the override only after user confirmation.
  Shared error handling presents the coordinator conflict and recovery action
  on desktop and mobile. All visible strings use the task translation catalog.

## Data and contracts

- Human move request bodies gain optional boolean `override_coordinator`,
  defaulting to false. The field is present on single-task and bulk HTTP moves.
- Internal move options carry an explicit trusted-human authorization marker;
  callers cannot derive that marker from an agent-supplied payload. Bulk moves
  retain the authenticated human identity for attribution.
- Coordinator transfer operates on an expected current visit and expected
  previous coordinator. A transfer fails on a changed visit, changed owner,
  missing task/session association, spawned worker, or terminal/unrelated
  session.
- Transition failure uses a distinct coordinator-conflict code, the current
  rule/reason shape, actionability `user`, and remediation that offers force
  move or current-step takeover. It does not allocate a system incident ID.
- Existing MCP calls continue to authorize the current visit coordinator before
  signaling, completing, or exiting a step. Completion-gate checks stay
  independent and mandatory.

## Control flow

### Forced human move

1. The authenticated handler parses `override_coordinator`; omitted means
   ordinary behavior. The handler supplies actor identity from auth context,
   never from the body.
2. The task service loads the current task and evaluates all ordinary move
   constraints. A coordinator or non-primary running-session conflict is
   overridable only for the authenticated human path. Completion gates,
   task access, valid target, workspace ownership, and workflow-change checks
   remain enforced.
3. The service prepares the target visit and its coordinator claim in the same
   serialized move boundary. The source claim is superseded with compare and
   set against the observed visit. If the target starts a session, that session
   owns the new visit before the task-moved event exposes the destination. If
   the target does not start a session, the selected current session is the
   target coordinator only when it belongs to the task and is eligible; an
   unavailable recipient returns a typed conflict before the move commits.
4. The task move persists with human attribution and preserves configured
   `task-moved`, `on_exit`, and `on_enter` behavior. Any failure before commit
   leaves the task at its source step and retains the prior visit claim.

### Explicit replacement session

1. The human start path identifies the current visit and existing coordinator
   before publishing a session row or `session.created` event.
2. It verifies that the existing coordinator has no active turn, that the
   request is an explicit human replacement (not a spawn), and that the visit
   is still current.
3. A visit-scoped atomic transfer admits one candidate session. Concurrent
   losers receive a typed conflict and create no visible `CREATED` session.
4. Launch preparation proceeds with the winning claim. If preparation fails,
   compensation is conditional on the visit and claim still naming that
   attempt, then existing launch-failure settlement restores task state.

## Failure and recovery

- A stale visit, active coordinator, spawned worker, unrelated session, or CAS
  loss fails closed with a user-actionable coordinator conflict and no
  coordinator mutation.
- A failed replacement admission creates no destination session visible to
  clients. The response identifies that the current coordinator must finish or
  a human can take over the step.
- A failed forced move does not partially move the task. A retry carries the
  same target and sets `override_coordinator` only after the user confirms.
- Unknown failures retain the existing internal transition classification.
- Completion-gate failures remain their existing typed failures and cannot be
  overridden by coordinator force.

## Persistence and concurrency

Coordinator ownership is scoped to a persisted step visit. Repository transfer
uses a compare-and-set on task, current step, visit ID, and expected prior
coordinator. The target visit claim and task step visibility must be committed
under the same transaction/step-arrival serialization used by workflow moves.
Session creation and start admission must not emit a visible session-created
event before admission succeeds. Database migrations preserve existing visit
rows and coordinator ownership. A retry after concurrent success observes the
winner and cannot replace it implicitly.

## Security

Only authenticated human task HTTP handlers may authorize `override_coordinator`.
The body flag alone grants no authority: service options must be constructed
from the authenticated route, and agent/MCP paths must use the default
coordinator checks. Bulk moves use the same actor authorization for every
selected task. Spawned workers and arbitrary task sessions cannot claim or
transfer a visit. Existing task access, completion gates, workflow rules, and
ADR 0015 actor attribution remain enforced.

## UI

The standard move continues to show the existing conflict error. For a typed
coordinator or active-session conflict, desktop and mobile expose a localized
recovery action. Selecting it opens a confirmation naming the target step and
explaining that the move will take over the current visit; confirming retries
the same move with `override_coordinator: true`. A separate current-step
takeover action is exposed only if it can use the same authenticated human
transfer contract without moving the task. No agent-facing MCP control is
added.

## Implementation notes

- The human override is carried by `override_coordinator` on
  `POST /api/v1/tasks/:id/move`, the bulk-move HTTP route, and the WebSocket
  move action. The handlers reject it without an authenticated user identity.
- `MoveTaskOptions.ForceCoordinatorOverride` relaxes only
  `validateMoveSessions`; completion gates, target/workflow validation, and
  workflow effects are unchanged. Bulk moves apply it per task.
- The web move-options form exposes a translated takeover toggle. The API
  client hoists the flag out of `entry_options` to the top-level request.
- `internal/task/transitionfailure` classifies coordinator refusals as
  `task_move_coordinator_conflict` / `move.coordinator_conflict` with a
  `force_move` CTA and no incident ID. MCP `move_task_kandev` and
  `step_complete_kandev` keep coordinator-only authorization.
- A signal-gated new-session start now preflights the current visit's
  coordinator before creating the session row, and session publication also
  waits for coordinator admission and workflow source binding. A refused start
  therefore leaves no visible `CREATED` destination session.
- Replacement admission for an idle previous coordinator (AC-002.1) is
  implemented for explicit human starts. `session.launch` now carries
  `activation_source`; the web New Session dialog sends `user_action`. The
  orchestrator preflight accepts an idle coordinator and the post-create claim
  atomically transfers ownership with the repository compare-and-set. Running
  or starting coordinators and running spawned workers keep ownership. MCP
  spawns and other agent-initiated starts remain subject to the coordinator-only
  check.
- Compensation after a post-admission launch failure (AC-002.5) remains open;
  the forced move is still the fallback human recovery path.

## Verification

- Repository tests cover visit compare-and-set, successful transfer, stale
  visit, changed owner, unrelated session, and concurrent contenders.
- Service/handler tests cover false-by-default behavior, human authorization,
  forced move attribution, active-session override, completion-gate preservation,
  bulk move parity, and failure classification without incident IDs.
- MCP tests prove non-coordinator `move_task_kandev` and
  `step_complete_kandev` remain rejected.
- Launch tests cover idle replacement success, active coordinator rejection,
  non-human rejection, spawned-worker rejection, stale visit, compare-and-set
  loser behavior, and failure before session publication.
- Frontend unit tests cover conflict recognition, localized confirmation,
  exact destination retry, and desktop/mobile parity.
- Playwright covers a human forced move and replacement-session start when the
  corresponding workflow fixture supports a signal-gated step.

## Related decisions

- [ADR 0015: Workflow step completion signals](../../../decisions/0015-workflow-step-completion-signals.md)
