---
status: current
system: tasks
requirements:
  - REQ-TASKS-GATE-RECOVERY-001
  - REQ-TASKS-GATE-RECOVERY-002
  - REQ-TASKS-GATE-RECOVERY-003
created: 2026-10-16
owners:
  - kandev
---

# Completion Gate Human Recovery System Design

## Purpose and boundaries

This design restores a human-facing completion-gate recovery surface and adds an
agent-requested human criteria-approval path. It builds on the existing
completion-gate infrastructure: the repository guard, evidence evaluation,
criteria/evidence service methods, and the clarification approval pipeline.

The task system owns the criteria, evidence, guard, history, and the new
`human_attestation` evidence kind. The clarification system owns approval
bundles and the Needs-you Inbox; the task system's resolver branch consumes it.
The UI system renders the panel but owns no gate state.

## Requirement mapping

| Requirement | Design section |
| --- | --- |
| `REQ-TASKS-GATE-RECOVERY-001` | [Human recovery panel](#human-recovery-panel) |
| `REQ-TASKS-GATE-RECOVERY-002` | [Human attestation evidence subject](#human-attestation-evidence-subject) |
| `REQ-TASKS-GATE-RECOVERY-003` | [Agent-requested criteria approval](#agent-requested-criteria-approval) |

## Human attestation evidence subject

A new evidence subject kind is added alongside the existing kinds in
`apps/backend/internal/task/models/completion_gates.go`:

```go
const (
    // ...
    TaskCompletionEvidenceHumanAttestation = "human_attestation"
)
```

A `human_attestation` subject carries no revision: its `Revision` is empty, and
its `ID` is unused for currency. `validEvidenceSubject` accepts the kind, and
`evidenceSubjectCurrentTx` in
`apps/backend/internal/task/repository/sqlite/completion_gates.go` treats it as
always current — it performs no live-row lookup. Currency is therefore governed
solely by the criterion's own `CriterionRevision`; modifying the criterion bumps
that revision and invalidates the attestation, while unrelated task updates and
moves leave it valid.

The verification records `VerifierKind = completionGateActorHuman` and the
authenticated human identity as `VerifierID`, with the reason stored as the
evidence summary. The service entry point `VerifyTaskCompletionCriterion` in
`apps/backend/internal/task/service/completion_gates.go` derives the actor via
`taskCompletionActor`; a `human_attestation` submitted with any actor kind other
than human is rejected, so an agent or plugin cannot mark a criterion met this way.

## Human recovery panel

### Components

- **`TaskCompletionGatePanel`** (new React component) mounted from
  `apps/web/components/task/task-page-inner.tsx` on desktop and from the mobile
  task layout. It reads the gate through the existing client
  `apps/web/lib/api/domains/task-completion-gates-api.ts`
  (`getTaskCompletionGate`, `listTaskCompletionGateHistory`,
  `setTaskCompletionCriteria`, `verifyTaskCompletionCriterion`).
- It renders criteria with per-criterion status and each blocker, then exposes
  the three actions below.

### Actions

1. **Mark criterion met.** The panel submits the reason as a `human_attestation`
   evidence subject through `verifyTaskCompletionCriterion`. The authenticated
   human identity travels in the request context, so the service records a human
   verifier.
2. **Override a blocked move.** The panel collects a mandatory reason and drives
   the existing move path with `completion_override` (already plumbed in
   `apps/web/lib/api/domains/kanban-api.ts` and
   `apps/web/hooks/domains/kanban/use-workflow-step-move.ts`). The service builds
   `models.TaskCompletionMoveOverride` and wraps the move context with
   `WithTaskCompletionMoveOverride`; the repository guard records
   `completion_overridden` or `handoff_overridden` in the same transaction.
3. **Weaken or remove criteria.** The panel calls `setTaskCompletionCriteria`
   with a `HumanConfirmation{reason}`, matching the existing
   `ErrTaskCompletionHumanConfirmationRequired` guard for removing or weakening
   currently unmet criteria.

### Failure handling

All three actions reuse the existing error classification in
`apps/backend/internal/task/handlers/completion_gate_handlers.go`. A
version-conflict, evidence-changed, or confirmation-required response carries
the current gate snapshot so the panel can refresh and retry. The panel shows
the transition-failure reasons already localized in
`apps/web/lib/tasks/transition-failure.ts`.

## Agent-requested criteria approval

### Approval subject

A new subject is added to
`apps/backend/internal/clarification/protocol/approval.go`:

```go
const (
    // ...
    ApprovalSubjectTaskCompletionCriterion = "task_completion_criterion"
)
```

`ApprovalMeta` gains a `CriterionID` field. `request_approval_kandev` in
`apps/backend/internal/mcp/server/handlers.go` accepts the new subject, requires
`criterion_id`, and names the criterion in the approval title/summary so the
Needs-you Inbox renders a readable item. Validation in
`validateApprovalRequestArgs` is extended alongside `task_plan` and `document`.

### Auto-apply resolver

The clarification bundle claim transaction already resolves `task_plan`
approvals in `persistPlanApprovalReceiptsInTx`
(`apps/backend/internal/task/repository/sqlite/message_clarification_response.go`).
A sibling branch handles `task_completion_criterion`: when the winning answer is
`approve`, it marks the named criterion met as a `human_attestation` with the
answering human as verifier, using the human's feedback (or a default summary
naming the criterion) as the reason. `revise` and `reject` write no criteria
change. The branch runs in the same transaction as the bundle claim, preserving
first-write-wins idempotency (AC-003.5).

The `request_approval_kandev` tool result continues to be shaped by
`extractApprovalOutcome`, so the requesting agent reads the decision and feedback
(AC-003.4). Because the resolver attributes the verification to the human actor,
the requesting session can never self-verify (AC-003.6).

## Persistence

No new tables are required. `human_attestation` verification reuses
`task_completion_criteria` and `task_completion_gate_history`; the override and
weaken actions reuse the existing `completion_overridden`,
`handoff_overridden`, and criteria/evidence history entries. The approval request
reuses the clarification bundle and its durable metadata; no receipt table is
needed because the outcome is the verification itself, not a plan binding.

## Security

- The panel and its endpoints are scoped by the existing task authorization
  (`authorizeTaskScope` with `ScopeTaskWrite`/`ScopeWorkspaceRead`).
- A `human_attestation` can only be recorded by an authenticated human actor;
  agent and plugin verification of that kind is rejected at the service layer.
- Move override and criteria weakening keep their existing human-confirmation and
  reason requirements.

## Observability

A closed-label counter records human gate actions (`mark_met`, `override_move`,
`weaken_criteria`) and the agent-request approval outcomes (`approved`,
`revised`, `rejected`). No task, criterion, or user identifier is ever a label.
The history table remains the authoritative audit source.

## Verification and test boundaries

- Repository tests in `internal/task/repository/sqlite/completion_gates_test.go`:
  `human_attestation` validation, always-current currency, and human-actor
  enforcement.
- Service tests in `internal/task/service/completion_gates_test.go`: human
  attestation verification, human confirmation for weakening.
- Clarification resolver tests: `task_completion_criterion` approve auto-applies,
  revise/reject change nothing, idempotent first-write-wins.
- MCP tests in `internal/mcp/server/`: subject validation and tool-result shaping.
- Frontend Vitest for `TaskCompletionGatePanel` actions and error refresh, and
  desktop/mobile E2E for the panel surface.
