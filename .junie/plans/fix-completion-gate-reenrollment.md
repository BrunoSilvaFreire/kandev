---
sessionId: session-261103-165254-1cqd
---

# Requirements

### Goal
Restore re-enrollment through both advertised task MCP tools when a caller has an approved current plan revision, supplies the observed gate revision, and explicitly opts into replacing an existing criteria set.

### Observable behavior
- `set_task_completion_criteria_kandev` and `enroll_task_plan_increments_kandev` honor `replacement_intent: true`; a successful re-enrollment advances the gate revision and clears `plan_revision_stale` when the current approved plan is bound.
- Omitted or false intent, an incorrect expected revision, absent/currently invalid plan approval, and insufficient authorization continue to fail without changing the gate. Existing validation and error text remain unchanged.
- No automatic repair of the reported live task. No change to the separate status-summary repair warning, database schema, or generic manage tool.

### Reviewer decision
Approve this narrow adapter fix rather than relaxing the repository's replacement guard. Rollback is limited to the two handler edits and accompanying tests; existing criteria remain untouched.

# Technical Design

### Verified cause and boundaries
The schemas and tool registrations in `apps/backend/internal/mcp/server/completion_gate_tools.go` already advertise `replacement_intent`, but `setTaskCompletionCriteriaHandler` (lines 331–355) and `enrollTaskPlanIncrementsHandler` (lines 359–385) build allowlisted payloads without it. `manageTaskCompletionCriteriaHandler` already forwards the flag. In `apps/backend/internal/task/repository/sqlite/completion_gates.go`, `setTaskCompletionCriteriaTx` separately rejects a mismatched `ExpectedRevision` (lines 86–88) and replacement of a nonempty set without `ReplacementIntent` (lines 89–91); both map to the same conflict. An approved receipt matching the plan HEAD write version is also required (lines 123–157).

### Proposed change
In each typed handler, copy only the present optional `replacement_intent` boolean from tool arguments into the existing backend payload (preserve absent vs explicit false); retain server-injected `sender_session_id`, existing required-field validation, action names, and task-ID resolution. The typed backend handlers and task service already decode/pass this flag, so no service, repository, schema, persistence, or protocol changes are needed. Do not copy the full caller argument map or manufacture approval or human identity.

### Reference contract
`tools/call` with `name="set_task_completion_criteria_kandev"` or `name="enroll_task_plan_increments_kandev"`, `arguments` including `expected_revision: 1`, `plan_revision_id: "e4aad5bd-cd25-4dda-ac93-b1b9aeb2a19d"`, `replacement_intent: true`, and the corresponding full `criteria` or `increments` array forwards the boolean under the same key. With an unchanged approved criterion, the backend may advance the snapshot to revision 2 and clear `plan_stale`; without explicit intent, it must retain revision 1. See the existing repository design `docs/specs/tasks/system-design/completion-gate-reenrollment-forwarding.md` and task document `technical-design` for the detailed transaction and failure contract.

# Testing

### Agent-verifiable checks
- Add handler tests alongside MCP-server tests using the existing `newTaskModeServer`, `callTool`, and `testBackend` spy patterns in `apps/backend/internal/mcp/server/handlers_test.go`; verify the correct backend action, trusted session, `replacement_intent: true` and `false`, and absence when omitted for both typed tools.
- Assert required-field validation still short-circuits and does not forward an action. Cover revision/approval/authorization fail-closed behavior with existing backend/service/repository tests or isolated fixtures; do not mutate the reported live task.
- Run `mise exec -- sh -c 'cd apps/backend && go test ./internal/mcp/server ./internal/mcp/handlers ./internal/task/service ./internal/task/repository/sqlite -count=1'`. The previous focused MCP test passed; documentation lint is currently blocked by unrelated `docs/specs/tasks/requirements/session-handoff.md` status `current`.

# Delivery Steps

###   Step 1: Forward replacement intent in set criteria
The set-criteria tool passes caller-supplied replacement intent without changing existing admission rules.
- Update `setTaskCompletionCriteriaHandler` in `apps/backend/internal/mcp/server/completion_gate_tools.go` to forward only the optional `replacement_intent` boolean alongside its existing allowlisted fields.
- Add focused MCP-server tests in `completion_gate_tools_test.go` using the existing backend spy pattern to assert true, explicit false, omitted, and required-field validation; run the focused server package tests.

###   Step 2: Forward replacement intent in increment enrollment
The plan-increment enrollment tool can rebind approved criteria with explicit intent while denied calls remain denied.
- Update `enrollTaskPlanIncrementsHandler` in `apps/backend/internal/mcp/server/completion_gate_tools.go` to forward the optional boolean while preserving the trusted session and existing payload shape.
- Extend `completion_gate_tools_test.go` for the enrollment action and omitted/false intent; verify the true path reaches the backend and invalid requests do not.
- Run the MCP-server and backend handlers/service/repository Go package tests; verify revision and approval guards remain intact without touching live task state.