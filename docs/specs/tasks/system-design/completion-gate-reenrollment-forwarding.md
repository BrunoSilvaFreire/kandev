---
status: draft
system: tasks
requirements:
  - REQ-TASKS-PLAN-INCREMENT-001
  - REQ-TASKS-PLAN-INCREMENT-005
created: 2026-11-03
owners:
  - kandev
---

# Completion gate re-enrollment forwarding

## Purpose and verified architecture

This design repairs the task-owned completion-gate MCP adapter without changing the gate's admission policy. The existing [plan-increment requirements](../requirements/plan-increment-completion.md) require approved, current plan revisions and intentional replacement of an existing criterion set. The existing [plan-increment design](plan-increment-completion.md) defines versioned criteria and preservation of unchanged evidence.

`internal/mcp/server/completion_gate_tools.go` advertises `replacement_intent` on the set, enroll, and manage tools, but `setTaskCompletionCriteriaHandler` and `enrollTaskPlanIncrementsHandler` build whitelisted backend payloads without it. `manageTaskCompletionCriteriaHandler` forwards all non-`task_id` arguments, including that flag. `internal/mcp/handlers/completion_gate.go` decodes the flag for both typed actions and the manage action; `task/service/completion_gates.go` forwards it; `task/repository/sqlite/completion_gates.go` compares `current.Revision` with `ExpectedRevision` and independently rejects replacement of a nonempty criterion set unless `ReplacementIntent` is true (lines 86-90). Both failures use `ErrTaskCompletionCriteriaConflict`, rendered as `task completion criteria conflict: expected_revision is stale` by `handleCompletionGateOpError`. Thus the reported revision 1 is the correct expected value; trying 2 cannot cure the missing flag and actually conflicts with revision 1.

The repository adds a `plan_revision_stale` blocker when plan HEAD write version differs from the enrolled version (lines 718-731); the snapshot's gate revision does not change on a plan edit. An approved receipt for the exact current revision and write version is checked inside the criteria transaction (lines 123-157). No receipt, an edited plan since approval, or a stale approval still fails closed after the adapter repair.

## Responsibility and reference shapes

Only the two MCP-server adapter methods change. Preserve their current signatures:

```go
func (s *Server) setTaskCompletionCriteriaHandler() server.ToolHandlerFunc
func (s *Server) enrollTaskPlanIncrementsHandler() server.ToolHandlerFunc
```

Both accept the existing optional schema field `replacement_intent` (`boolean`) and forward its caller-supplied boolean unchanged under that exact JSON key to `ws.ActionMCPSetTaskCompletionCriteria` or `ws.ActionMCPEnrollTaskPlanIncrements`. Omitted stays omitted (decoded backend default false); explicit false stays false. The tool still injects its server-owned `sender_session_id` and resolves `task_id` as today. For a nonempty existing set, explicit true is necessary, not sufficient: the observed revision, authorization, valid approved plan receipt, and human-confirmation guard retain their independent authority. `manage_task_completion_criteria_kandev` remains behaviorally identical.

The critical flow is:

1. `get_task_completion_gate_kandev` returns the observed `revision` and stale binding; caller obtains human approval for the latest plan revision.
2. The caller sends one of the two typed tools with the observed `expected_revision`, the approved `plan_revision_id`, the complete criterion set, and `replacement_intent: true`.
3. The MCP adapter validates required fields, copies only the optional boolean from the tool arguments into its existing payload, and injects its trusted session ID. Do not copy all caller arguments: that would broaden the backend input surface.
4. The typed backend handler and task service pass the boolean to the repository; the repository atomically checks revision, explicit replacement, current approval receipt and any destructive change, then advances the set revision and binds the current plan write version. An unchanged criterion retains its evidence.
5. On rejection there is no criteria write; caller re-reads the gate, repairs the approval or gets human confirmation as appropriate, then retries once with the newly observed revision.

The backend payload shape for the two actions is, respectively:

```json
{"task_id":"0137609e-7848-46ac-b25c-b9d0d7c11f61","expected_revision":1,"plan_revision_id":"e4aad5bd-cd25-4dda-ac93-b1b9aeb2a19d","replacement_intent":true,"criteria":[{"id":"I1","description":"Verify billing display","evidence_subject":{"kind":"plan_increment","id":"I1"}}],"sender_session_id":"4b9d6304-8abd-4fd6-b8bd-3a013f80fdb6"}
{"task_id":"0137609e-7848-46ac-b25c-b9d0d7c11f61","expected_revision":1,"plan_revision_id":"e4aad5bd-cd25-4dda-ac93-b1b9aeb2a19d","replacement_intent":true,"increments":[{"id":"I1","description":"Verify billing display"}],"sender_session_id":"4b9d6304-8abd-4fd6-b8bd-3a013f80fdb6"}
```

## Failure, persistence and security boundaries

No DDL, data migration, API/tool schema addition, workflow transition change, new dependency or public rename is needed. A repaired binary does not automatically clear existing stale bindings: the owning Architect must re-read the gate, obtain an approval receipt for the current plan HEAD and re-enroll against that revision with explicit intent. Do not mutate the reported live task as part of implementation verification; use isolated fixture tasks. Rolling back the adapter restores the broken typed paths but leaves existing gate state and the working `manage` path intact; do not roll back plan revisions or weaken the completion guard. Concurrency remains governed by the repository's revision check and single transaction. An intentionally absent flag, wrong revision, missing receipt, or unauthorized actor must still fail; the adapter must not manufacture approval or a human identity.

The status-summary repair warning seen in the spike is a separate defect: `statussummary.CompletionGateSummaryFromSnapshot` counts the plan-level blocker among criterion blockers, while `validateCompletionGate` requires blocker and verified counts to sum to criteria (see `internal/task/statussummary/model.go:209-242`). It is not the reason enrollment fails and is excluded here; it merits independent scope and review, not a compensating change to the gate transaction.

## Alternatives and remaining decisions

Using the generic manage tool as the permanent fix would leave the advertised typed tools broken. Changing repository conflict handling or auto-setting replacement intent would weaken deliberate replacement protections. No unresolved technical decision blocks this adapter repair. The human reviewer decides whether the separate status-summary defect warrants later work; this package does not authorize it.