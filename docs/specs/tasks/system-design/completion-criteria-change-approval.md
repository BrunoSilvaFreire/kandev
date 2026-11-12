---
status: draft
system: tasks
requirements:
  - REQ-TASKS-GATE-RECOVERY-001
created: 2026-10-23
owners:
  - kandev
---

# Completion criteria change approval

## Purpose and current contract

An approved plan can replace an unmet increment while the enrolled completion set still names the old increment. The completion gate correctly rejects an agent's replacement, but the agent has no structured way to present the exact change to a human. This extends the task-owned human recovery contract in `completion-gate-human-recovery.md`; approving a change never verifies the replacement criterion.

`setTaskCompletionCriteria` in `internal/task/repository/sqlite/completion_gates.go` checks the expected gate revision and replacement intent, requires a human actor, matching confirmation revision, and nonempty reason for changing or removing a blocked criterion, then rewrites the set. It retains evidence for equivalent criteria and clears evidence when meaning changes. Agent enrollment additionally checks that the named plan revision has an approval receipt matching the current plan write version. `CompleteActiveClarificationBundle` in `message_clarification_response.go` claims the answer and applies plan and single-criterion approvals in one transaction. The criteria setter currently opens its own transaction and therefore cannot be invoked inside this resolver as written.

## Request and responsibility boundaries

Add the approval subject `task_completion_criteria_change` to the existing clarification protocol. The agent submits the full proposed criterion set, current gate revision, approved plan revision ID, and rationale through `request_approval_kandev`. This is the single agent submission path; the ordinary `set`/`enroll` tools retain their fail-closed conflict and should point to the new request subject when confirmation is required. The server reads the current gate and plan and validates the proposed set before creating a bundle. It captures the old set and the proposed set in immutable approval metadata, including criterion IDs, descriptions, and evidence subjects, plus the gate revision and plan write version. Bound metadata is limited to the existing criterion count limit and request size limits. The old set is presentation evidence; the target set is the authoritative proposed mutation.

The request must identify the same task as the active session and carry an approved, unedited plan receipt for the current plan head. The server rejects malformed, duplicate, or mismatched criterion IDs and evidence subjects using the existing completion-gate validation. It accepts an empty target set only for an explicit full removal, displayed prominently to the human. Approval metadata must not contain client-supplied actor identity or a preapproved reason.

The clarification system owns the pending bundle, inbox visibility, decision, and first-write-wins claim. The task repository owns criteria mutation and history. The web card renders the captured old and new sets, grouped as unchanged, modified, removed, and added, with the agent's rationale and the effect on evidence. It requires a nonblank human reason for approval and rejection; revise remains feedback to the agent without a gate mutation. All copy uses existing translation conventions and the card works in task chat and the Needs-you Inbox.

## Atomic decision and recovery

Extract a transaction-aware criteria setter from `setTaskCompletionCriteria` so the clarification resolver can use the same validation, revision checks, evidence preservation, and history logic without opening a nested transaction. On approval, the resolver reads the winning decision and authenticated human from request context, rechecks the task, current gate revision, approved plan receipt, plan head write version, and exact proposed set, then invokes that setter in the bundle-claim transaction with `ReplacementIntent=true`, the captured gate revision, the human's nonblank reason, and the approved plan revision ID. The setter binds the matching plan write version even for this human-approved agent proposal; it must not use its current permissive human branch that merely copies any plan head. The transaction writes a `criteria_set` history entry with human actor, reason, plan revision, and old/new scope. Equivalent criteria keep their proof; modified criteria receive a new criterion revision and no verification evidence.

Reject and revise leave the gate unchanged. Rejection records an audited decision with the human actor, reason, affected gate and plan revisions, and proposed scope; approval history records the same context. A stale gate, edited plan, missing receipt, or changed task scope must leave the criteria untouched and produce a visible conflict result with the current gate state. A conflict must not consume the pending bundle as an approval or silently resume the agent with success; the human can reject or the agent can submit a fresh request after reading current state. The bundle claim remains first-write-wins, so duplicate answers return the winning result without replaying the mutation. If delivery fails after commit, the existing clarification recovery path must not undo a committed criteria mutation; make the outcome and resumed result derive from the committed bundle state.

The human identity must come from authenticated request context. A missing identity fails closed for this subject; the existing synthetic `human` fallback is insufficient for an auditable criteria replacement. Task and workspace authorization remains enforced at request and answer time. Neither the agent nor a plugin can provide `ActorKind=human` through a tool parameter.

## Human panel and compatibility

The task completion panel's direct human Remove action continues to use the existing authenticated HTTP path. Its request must include `replacement_intent: true` and the current `plan_revision_id` so the operation reaches the confirmation guard and preserves plan binding. Direct removal still requires a reason and is distinct from approving a proposed replacement. Existing plan, document, and single-criterion approvals keep their wire shape; add optional metadata fields and one subject discriminator. No schema migration is needed because clarification metadata and gate history already store JSON and the gate tables already store plan revision and criterion evidence.

## Alternatives and open decisions

Marking the old criterion met would falsely attest unfinished work. A move override would bypass the gate without enrolling the revised requirement. A separate approval table or a browser-console operation would duplicate existing inbox and claim machinery. The exact UI wording and whether a stale approval remains actionable for rejection can follow existing clarification behavior, provided approval never applies to stale state and the conflict is visible.
