---
status: draft
system: tasks
requirements:
  - REQ-TASKS-BATCH-001
  - REQ-TASKS-BATCH-002
  - REQ-TASKS-BATCH-003
created: 2026-10-13
owners:
  - kandev
---

# Role Pipeline Batched Implementation System Design

## Context and evidence

The checked-in [Role Pipeline workflow](../../../examples/role-pipeline.workflow.yml) tells the Architect to order increments and the Implementer to work through the plan step by step. The [plan skill](../../../../.agents/skills/plan/SKILL.md) gives each work order exact verification commands. The [plan-increment requirements](../requirements/plan-increment-completion.md) explain the original safety problem: Review could previously send a task to Done after verifying an early increment while later increments remained pending. The task completion repository guard checks verified criteria at terminal transitions; it does not schedule increments or require a suite run after each one. The fork's [evaluation log](../../../fork-evaluation.md) records the Role Pipeline and later increment gate as fork work. The spike document for task `713249e4-96a6-4b2e-baa7-bfb94cf998cc` cites 2026-09-29 agent-history records for the first captured per-increment work-package gate convention; those historical conversation excerpts are secondary evidence, not an engine rule.

Kandev already starts additional task sessions through `spawn_session_kandev` ([MCP registration](../../../../apps/backend/internal/mcp/server/server.go), [handler](../../../../apps/backend/internal/mcp/handlers/spawn_session.go)). The new session receives only its initial prompt and shares the task workspace. `task_session_step_visits` associates multiple sessions with one step visit ([schema](../../../../apps/backend/internal/task/repository/sqlite/step_visits.go)). `message_task_kandev` addresses a sibling session, but its `interrupt` mode is restricted to a direct parent task, and `stop_task_kandev` cannot stop the caller's own task. `step_complete_kandev` currently accepts the first valid signal for the step from a bound session ([handler](../../../../apps/backend/internal/mcp/handlers/handlers.go)); a prompt telling workers to abstain is insufficient to enforce coordinator ownership.

[ACP v1](https://agentclientprotocol.com/protocol/v1/overview) defines sessions, prompts, updates, cancellation, and permission requests, but no portable subagent launch or join method. Kandev's [agentctl guide](../../../../apps/backend/internal/agentctl/AGENTS.md) documents provider-specific child telemetry: Claude exposes nested child calls, while Codex, Cursor, and OpenCode have incomplete or separate child streams. Presentation events do not prove accountable worker completion. This design therefore makes delegation selection depend on observed control capabilities, not the provider name.

## Requirement mapping

| Requirement | Contract |
| --- | --- |
| `REQ-TASKS-BATCH-001` | Plan dependency graph and worker packets |
| `REQ-TASKS-BATCH-002` | Coordinator authority, worker lifecycle, recovery |
| `REQ-TASKS-BATCH-003` | Integrated validation and existing Review gate |

## Plan contract

The Architect retains stable increment IDs enrolled against the approved plan revision. Each increment records its result, `depends_on` IDs and external prerequisites, expected file ownership, shared files or generated contracts, parallel safety, acceptance criteria, focused commands, and integration handoff. A batch is a topological frontier of ready increments with disjoint write ownership. Shared schema, migration, generated output, package manifests, lockfiles, locale catalogs, or the same source file make the affected increments sequential unless a foundation increment resolves the shared contract first. The Architect records the integration owner and combined checks separately from worker checks. Plan revisions must re-enroll criteria against their newly approved revision; batching never changes criterion identity or evidence currency.

The plan's execution section is structured Markdown with a batch table and one compact worker packet per parallel candidate; no new plan parser or database schema is required for scheduling. The coordinator verifies the current diff and dependencies before dispatch, because planned file ownership is a prediction. If a late conflict appears, it stops dispatching that pair and serializes the work. One coordinator updates the task plan and batch log; workers never rewrite either.

## Delegation and session authority

The Implementer begins with an explicit delegation-authorization check. Plan approval alone does not silently authorize worker creation: the user must authorize implementation delegation for the task. Without it, the same plan runs sequentially with batched integration checks. A native provider subagent is eligible only when the current adapter exposes a reliable way to start it with a scoped packet, observe terminal success or failure and requests for input, cancel it, and recover or safely reassign its work after a restart. No currently verified ACP integration meets this complete contract, so the initial parallel path uses Kandev sessions. If required Kandev controls are unavailable in the active mode, the coordinator falls back to sequential execution and records the reason.

The coordinator starts one named session per ready increment with `spawn_session_kandev`, using the approved worker packet as the full initial context. The response's session ID, task ID, step visit, increment ID, owned paths, and dispatch time form a dispatch record in a task document. A worker is limited to those paths, reports focused check results and changed paths in an `increment-<ID>` task document, and sends a queued completion message to the coordinator session. The coordinator reconciles messages with `list_task_sessions_kandev`, the worker document, and the worktree diff; a message alone never proves success. A worker must not commit, spawn another worker, edit the plan, move the task, or signal step completion.

Before parallel rollout, the backend must bind the Implement step completion signal and any Implement exit to the coordinator session selected by the step's auto-start for that visit. This is a visit-scoped identity, not necessarily the task's primary session: the workflow reuses profile sessions across steps. Reject a sibling's `step_complete_kandev` and named move with a clear authority error. This guard belongs in the task/step authority check used by MCP handlers and transition paths, not solely in prompt text. Preserve ordinary single-session steps. The coordinator may leave Implement only after every dispatched worker has settled, all results are integrated, and final validation has passed. Review continues to verify enrolled increments individually against the integrated result and may return partial changes to Implement.

A later workflow-routed session can replace the coordinator within the same visit, including during Architect or Review. The routing path must atomically transfer the durable visit claim before it dispatches the replacement's step prompt. It must establish that the new session is the selected step owner, is bound to the current visit, and was not spawned as an increment worker. Compare the expected previous coordinator and visit in the update; a stale routing attempt cannot overwrite a newer claim. Preserve worker records and require the successor to reconcile outstanding workers before leaving Implement. A user-opened sibling tab or ordinary resume does not by itself transfer authority. If routing cannot establish ownership, fail the replacement dispatch with a recoverable error rather than delivering a prompt that cannot complete the step. The signal and exit checks continue to compare against the durable claim.

Add a narrowly scoped cancel-worker operation for a session created by the current coordinator in the same task and Implement visit. It checks task, session, visit, spawn origin, and coordinator identity server-side; it cannot cancel the coordinator or unrelated sessions. Reuse the orchestrator's existing per-session stop path and return the observed terminal state. Do not rely on `message_task_kandev(interrupt)` or `stop_task_kandev` for this, because their current authorization contracts exclude same-task siblings. A user can still stop a session in the UI. A cancelled worker's increment remains incomplete until reassigned or performed by the coordinator.

## Coordinator claim establishment, recovery, and transfer

The durable claim in `task_step_visits.coordinator_session_id` is write-once
today (`ClaimCurrentStepVisitCoordinator` in
`apps/backend/internal/task/repository/sqlite/step_visits.go`) and is written
only on a subset of step-entry paths: `processOnEnter`, the `auto_start_agent`
callback, `StartSessionForWorkflowStep`, and the launch path in
`apps/backend/internal/orchestrator/task_operations.go`. Two gaps strand a
legitimate step owner:

1. **Unclaimed steps.** A task created or started directly in a signal-gated
   step through a path that skips the claim leaves `coordinator_session_id`
   empty, and `authorizeWorkflowStepCoordinator` then rejects the owner's
   `step_complete_kandev` or named move with `FORBIDDEN`. AC-TASKS-BATCH-002.7
   closes the creation/start path so a non-spawned session claims before its
   first turn.
2. **Empty-claim deadlock.** For a visit that is already unclaimed (a pre-feature
   task, a resumed visit, or any missed path), AC-TASKS-BATCH-002.6 lets the
   step's non-spawned owner atomically self-claim on demand instead of failing
   closed. The self-claim is a compare-and-set from empty to the caller's session,
   gated on a nil spawn origin, so a spawned worker or unrelated session can never
   seize authority.

The transfer required by AC-TASKS-BATCH-002.5 is a compare-and-set on the same
column scoped to the current visit and the expected previous coordinator. It is
added as `TransferStepVisitCoordinator` and is callable only from the
orchestrator's authoritative routing path after it selects a replacement step
owner and before it dispatches that session's step prompt. A spawned worker,
stale visit, or unrelated session cannot trigger a transfer. The signal and exit
checks continue to compare against the durable claim after any self-claim or
transfer.

## Batch lifecycle and recovery

For each ready batch, dispatch authorized workers up to a configured task-local cap recorded in the plan; serialized increments run in the coordinator. Workers can run focused checks during implementation. After all workers in the batch have terminal outcomes, the coordinator inspects every owned diff, resolves integration conflicts, and runs the batch's combined commands once on the integrated tree. It records command, exit code, elapsed time, and affected increment IDs. Final required suites run on the entire integrated result before `step_complete_kandev`; changed code after that run invalidates the result and requires the affected focused checks plus final suites again. A failure creates a mapped fix set: increment-local, shared interface, or integration. Independent fixes can form another authorized batch; overlapping fixes serialize.

Session messages wake or inform the coordinator but are not the only join condition. On restart or missed notification, the coordinator reads the dispatch document, enumerates same-visit sessions, and checks their durable states and worker reports. A running or unknown worker blocks integration until it settles or is cancelled; a failed, cancelled, or missing worker is reassigned with a new attempt record. If the coordinator cannot observe a worker, it pauses dispatch and surfaces the blocker. The task stays in Implement throughout the loop. The batch log gives Review reproducible validation evidence, while the existing completion gate remains the terminal authority.

## Alternatives and limits

Using provider-native subagents as the default would depend on nonportable ACP metadata and would leave some provider workers without accountable terminal state. Creating child tasks with separate worktrees changes task identity, completion behavior, and Review routing; it is outside this same-step design. Running full suites after each increment preserves the current cost and does not validate their combined result. A new Validation workflow step would break the requested same-step correction loop.

The shared working tree is the limiting concurrency boundary. File ownership checks and serialization protect correctness but may yield no parallel batch for some plans. The Architect plans every dependency-safe parallel batch without using provider quota as a planning constraint. At execution, each worker session uses Kandev's existing quota and rate-limit failure signals; a limit hit is handled for that session through the existing provider routing and recovery path, and the coordinator stops or reschedules affected work before integration. An unknown provider utilization reading does not block planning or rollout and does not imply measured headroom. The pilot records session dispatch and join latency, suite count, wall time, and Review findings from a disposable Review visit. Live workflow prompts must be updated through the guarded updater and never overwrite a user-edited prompt. A failed authority, cancellation, restart-recovery, Review, or final-suite check blocks live parallel rollout; keep the sequential path available.
