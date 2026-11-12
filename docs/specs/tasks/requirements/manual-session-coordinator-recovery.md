---
status: active
system: tasks
created: 2026-10-19
owners:
  - kandev
---

# Manual session coordinator recovery

## Overview

People need a recoverable way to move a task or start a replacement session when
the current workflow visit still names an unavailable coordinator. A human
override makes that intent authoritative while preserving coordinator-only
agent actions, completion gates, and visit-scoped ownership.

## Terminology

- **Current visit:** The latest persisted visit for the task's current workflow
  step.
- **Coordinator:** The session authorized to signal or exit a signal-gated
  workflow step for one visit.
- **Active turn:** A coordinator execution that is starting or running.
- **Human move:** A move submitted through an authenticated task HTTP action.

## Requirements

### REQ-TASKS-MANUAL-COORDINATOR-001: Human-forced workflow move

**Intent:** Let a person recover a task from a stale coordinator or a conflicting
active session without granting agents authority to override step ownership.

**User story:** As a user managing a workflow, I want to force a move after I
review a coordinator conflict, so that a stale visit owner cannot strand my
task.

#### Acceptance criteria

- **AC-TASKS-MANUAL-COORDINATOR-001.1:** When an authenticated human submits a
  task move with `override_coordinator` enabled, the system shall
  permit the requested target step despite a coordinator mismatch or a running
  non-primary session, subject to task authorization, valid destination,
  workflow rules, and completion-gate checks.
- **AC-TASKS-MANUAL-COORDINATOR-001.2:** When a human move omits
  `override_coordinator` or sets it to false, the system shall preserve ordinary
  conflict checks.
- **AC-TASKS-MANUAL-COORDINATOR-001.3:** When a forced move commits, the current
  visit's coordinator claim shall be superseded atomically with the move, and
  the move attribution shall identify a human actor.
- **AC-TASKS-MANUAL-COORDINATOR-001.4:** When the target step requires a
  coordinator, the system shall establish the target visit's coordinator
  before making the task visible in that step.
- **AC-TASKS-MANUAL-COORDINATOR-001.5:** Agent, MCP, workflow automation, and
  spawned-worker callers shall not set or exercise the human force override.
  Agent calls to `move_task_kandev` and `step_complete_kandev` shall remain
  coordinator-only.
- **AC-TASKS-MANUAL-COORDINATOR-001.6:** A forced move shall not bypass
  completion-gate checks or change configured `task-moved`, `on_exit`, or
  `on_enter` behavior.
- **AC-TASKS-MANUAL-COORDINATOR-001.7:** When an ordinary manual move is refused
  because of a coordinator or active-session conflict, desktop and mobile
  surfaces shall explain the conflict and offer a clearly labeled force action
  with confirmation before retrying the same destination.
- **AC-TASKS-MANUAL-COORDINATOR-001.8:** When a coordinator conflict is
  returned, the failure shall have a stable user-actionable classification and
  remediation to force the move or take over the current step, and shall not
  include a system incident identifier.

### REQ-TASKS-MANUAL-COORDINATOR-002: Explicit replacement coordinator admission

**Intent:** Allow a deliberate human replacement session to recover an idle
signal-gated visit without exposing a session that failed coordinator admission.

#### Acceptance criteria

- **AC-TASKS-MANUAL-COORDINATOR-002.1:** When a human explicitly starts a
  replacement session in the current signal-gated step and the previous
  coordinator has no active turn, the new session shall atomically become that
  visit's coordinator before its first turn.
- **AC-TASKS-MANUAL-COORDINATOR-002.2:** A running coordinator, spawned worker,
  stale visit, or unrelated session shall not transfer or acquire coordinator
  authority through replacement-session admission.
- **AC-TASKS-MANUAL-COORDINATOR-002.3:** When replacement admission fails, the
  system shall leave no newly created `CREATED` session visible as the
  destination and shall return an actionable coordinator conflict.
- **AC-TASKS-MANUAL-COORDINATOR-002.4:** Concurrent replacement starts shall
  admit at most one new coordinator for a visit; losing attempts shall leave no
  visible unstarted session and shall not overwrite the winning claim.
- **AC-TASKS-MANUAL-COORDINATOR-002.5:** If launch preparation fails after
  admission, recovery shall only compensate the failed attempt while its visit
  and coordinator claim still match; it shall not overwrite a later transfer.

## Implementation status

- `REQ-TASKS-MANUAL-COORDINATOR-001` is implemented for the authenticated HTTP
  and WebSocket move surfaces: `override_coordinator` is human-gated, relaxes
  the coordinator and non-primary active-session guards only, and records the
  move with human attribution. Coordinator refusals from agent/MCP calls now
  use the typed `task_move_coordinator_conflict` failure without an incident ID.
- `AC-TASKS-MANUAL-COORDINATOR-002.3` is implemented: a start that fails
  coordinator admission no longer publishes a `CREATED` session.
- `AC-TASKS-MANUAL-COORDINATOR-002.1` and `.2` are implemented: an explicit
  human new-session start (`activation_source=user_action`) may atomically
  transfer an idle coordinator to the replacement before its first turn. A
  running or starting coordinator, a running spawned worker, a stale visit, or
  a non-human/MCP/spawn launch is still rejected.
- `AC-TASKS-MANUAL-COORDINATOR-002.4` is enforced by the repository
  compare-and-set: concurrent transfers admit one winner and the losers fail
  closed. `TestClaimStepVisitCoordinatorForLaunchConcurrentTakeoversHaveOneWinner`
  covers the concurrent replacement start.
- `AC-TASKS-MANUAL-COORDINATOR-002.5` is implemented: compensation restores the
  previous coordinator only while the visit is still current and the visit's
  coordinator still equals the failed attempt's claim. A later transfer makes
  the restore a no-op. Covered by
  `TestLaunchFailureCompensationDoesNotOverwriteLaterTransfer`,
  `TestRestoreStepVisitCoordinatorCompareAndSet`, and
  `TestRestoreStepVisitCoordinatorDoesNotTouchRetiredVisit`.

## Out of scope

- Changing completion-gate policy or human attestation rules.
- Allowing agents, MCP tools, automation, or spawned workers to self-authorize
  coordinator transfer.
- Changing transition definitions or workflow action ordering.
- Reclaiming or repairing historical visits without a human action.
