---
status: current
system: auth
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-001
  - REQ-AUTH-DELEGATED-APPROVAL-002
  - REQ-AUTH-DELEGATED-APPROVAL-003
  - REQ-AUTH-DELEGATED-APPROVAL-004
  - REQ-AUTH-DELEGATED-APPROVAL-005
  - REQ-AUTH-DELEGATED-APPROVAL-006
---

# Delegated Approval Authority System Design

## Purpose and boundaries

This design adds a third, explicit principal to Kandev's approval pipeline: a
**delegate** — an agent session acting under a human owner's time-boxed grant
for one allowlisted subject. It exists because plan approval and completion
criteria changes are the throughput bottleneck of the Role Pipeline, and
because adding a general "auto-approve" switch would delete the check instead
of delegating it.

Adjacent contracts used but not owned here:

- The task system owns approval bundles, the pending claim, subject versions,
  plan approval receipts, and completion-gate enforcement
  (`docs/specs/tasks/system-design/approval-requests.md`).
- The clarification system owns bundle persistence, first-write-wins, and
  delivery to the waiting session (`internal/clarification`).
- The agent system owns agent profiles and sessions.
- The MCP profile contract owns which tools a surface receives
  (`internal/mcp/profile`).

The auth system owns grants, the delegated-decision audit ledger, the
self-approval rule, and the authorization decision that a delegate may answer a
specific bundle.

## Requirement mapping

| Requirement | Design section |
| --- | --- |
| `REQ-AUTH-DELEGATED-APPROVAL-001` | [Grant model](#grant-model), [Tools and surfaces](#tools-and-surfaces), [Failure and denied paths](#failure-and-denied-paths) |
| `REQ-AUTH-DELEGATED-APPROVAL-002` | [Separation of duties](#separation-of-duties), [Producing identity](#producing-identity) |
| `REQ-AUTH-DELEGATED-APPROVAL-003` | [Decision ledger and reversal](#decision-ledger-and-reversal) |
| `REQ-AUTH-DELEGATED-APPROVAL-004` | [Answering flow](#answering-flow), [Tools and surfaces](#tools-and-surfaces) |
| `REQ-AUTH-DELEGATED-APPROVAL-005` | [Preserved human guard](#preserved-human-guard) |
| `REQ-AUTH-DELEGATED-APPROVAL-006` | [Shadow mode](#shadow-mode) |

## Principals and trust boundary

| Principal | Derived from | May decide an approval? |
| --- | --- | --- |
| Human owner | Authenticated identity on the external MCP surface or the native UI | Yes, always (existing path) |
| Task agent | In-session MCP principal: execution → task → session → profile | Only under an active grant, never for its own artifact |
| Delegate | The same task-agent principal, but resolved through a grant | Yes, for allowlisted subjects only |
| Automation/Office agent | In-session MCP principal with `SurfaceAutomation` | Only through the delegate tool under a grant; never through `answer_question_kandev` for approval bundles |

A delegate is **not** a user account, token, or impersonation. It never carries
the owner's identity, and no delegated code path constructs an
`authn.Identity` for the delegator. The repository records two separate IDs:
the human who delegated and the agent session that decided.

The trust boundary for grant creation is the **external** surface: it is the
only surface whose caller is a human (personal access token, or the synthetic
single-user owner when authentication is disabled). In-session agent surfaces
never register grant, revoke, or reverse tools, and the service additionally
refuses any grant request whose context carries a task-bound MCP principal.

**Plain statement of the residual risk:** with `features.auth` disabled there
is no credential on the external endpoint, so "human" there is an attribution
of the single-user install, not an authenticated identity. Delegation is
therefore only a real separation of duties when authentication is enabled. The
audit row records `delegator_kind` (`user` or `single_user_owner`) so this is
visible rather than implied, and the grant tool returns that value.

**Residual collusion risk:** a grant names a profile and, optionally, a task;
it cannot constrain how that profile was prompted. A producer that can create
tasks and message agents could try to induce a granted profile to approve on
its behalf. The profile-difference rule blocks the same agent, the optional
`delegate_task_id` binding blocks a newly spawned session, and the required
reason plus the audit ledger make the attempt visible and reversible. An owner
who needs stronger isolation should bind the grant to one coordinator task and
choose a profile the producer cannot spawn.

## Grant model

A grant is created once and never edited. Revocation and expiry are separate
append-only facts. Promotion from `shadow` to `active` is revoke + new grant
(`AC-AUTH-DELEGATED-APPROVAL-006.3`), so a decision always cites the exact
authority that produced it.

Fields:

| Field | Rule |
| --- | --- |
| `id` | UUID |
| `delegator_user_id` | Authenticated human caller; never from the payload |
| `delegator_kind` | `user` or `single_user_owner` |
| `workspace_id` | Required; grants never cross workspaces |
| `delegate_profile_id` | Required; must exist and be global or scoped to the grant's workspace |
| `delegate_task_id` | Optional; when set, only sessions of that task may act. Narrows the profile grant and blocks a producer from spawning a fresh delegate session |
| `subjects` | Non-empty subset of `task_plan`, `task_completion_criteria_change`, `task_completion_criterion` |
| `mode` | `shadow` or `active` |
| `policy` | `require_reason_min_chars` (default 20), `max_applied_decisions` (default 50, cap 500), `max_applied_decisions_per_day` (default 20), `allowed_decisions` (default all three) |
| `policy_version` | SHA-256 over the normalized workspace, profile, subjects, mode, and policy |
| `expires_at` | Required; later than now and at most 30 days ahead |
| `created_at` | Server clock |
| `revoked_at`, `revoked_by` | Empty until revocation; written once |

The closed subject set is declared next to the existing approval subjects in
`internal/clarification/protocol` so the request side, the grant tool, and the
repository guard cannot drift.

## Producing identity

The self-approval rule needs durable authorship, and today the approval receipt
does not record one. Two narrow additions:

1. **Plan revisions** gain `author_session_id` and `author_profile_id`
   (`task_plan_revisions`). Agent plan writes already flow through the MCP
   server, which knows its session; the backend resolves the session's task and
   agent profile itself and stamps them. Browser writes keep `author_kind=user`
   and leave both columns empty, which is truthful: the owner authored it.
2. **Completion-criteria change requests** gain `proposed_by_session_id` and
   `proposed_by_profile_id` inside the existing immutable `ApprovalMeta` JSON.
   The request handler stamps them from the bundle's own session, never from a
   caller-supplied field explained by the agent.

`task_completion_criterion` attestation requests use the bundle's requesting
session as their producing identity; no extra storage is needed.

When a plan revision or change request carries no producing profile, the
delegated path refuses (`delegation_subject_authorship_unavailable`) and the
owner answers personally. That is the fail-closed answer for pre-existing
revisions.

## Separation of duties

A delegated answer is refused unless all of the following hold. Each is
re-derived from stored rows inside the decision transaction, not from the
handler's arguments:

1. The delegate session exists, is active, and belongs to the grant's
   workspace.
2. `session.agent_profile_id == grant.delegate_profile_id`.
3. The grant's `delegate_task_id`, when set, equals `session.task_id`.
4. `session.id != bundle.requesting_session_id`.
5. `session.task_id != subject_task_id`.
6. `producing_profile_id != delegate_profile_id`.
7. `producing_session_id != delegate_session_id`.
8. The grant is unrevoked, unexpired at commit time, mode-eligible, allowlisted
   for the subject, and within its decision quotas.
9. The subject version bound at request time still equals the current subject
   version (existing stale-answer rule).

Rules 4–7 are the structural prohibition on self-approval. Rule 6 is the one
that stops a single agent profile from both writing and blessing a plan by
opening a second session. Comparing only the session would satisfy the letter
of "a session cannot approve its own artifact" while leaving the agent in
control of both sides. Rule 3 is the stronger binding an owner can choose: a
grant pinned to one coordinator task cannot be used by a session the producer
spawns elsewhere.

The guard lives in
`internal/task/repository/sqlite/message_clarification_response.go` beside the
bundle claim, so a direct websocket or REST call receives identical refusals
(`AC-AUTH-DELEGATED-APPROVAL-002.5`). Handler-level checks are advisory input,
never the enforcement.

## Answering flow

```text
delegate session
  → answer_approval_as_delegate_kandev (kanban/automation surface)
  → WS action mcp.answer_approval_as_delegate
  → mcp/handlers: builds DelegatedAnswer{subject, decision, reason, feedback}
      from arguments; grant and identity are NOT read from arguments
  → delegation service: preliminary grant lookup for a fast typed refusal
  → clarification.Resolver.ResolveBundleWithActor(ctx, pendingID, outcome, actor)
  → repository transaction:
       claim bundle (first-write-wins)
       authorizeDelegatedDecisionTx  (rules above)
       insert delegation_decisions row
       insert plan approval receipt / apply criterion attestation /
       apply criteria change, each citing the decision ID
       commit
  → response delivered to the waiting producing session with attribution
```

`shadow` mode splits before the claim: the delegation service writes one
decision row with `outcome=shadow` and returns `would_decide` plus the reason,
leaving the bundle pending.

The decision row and its effect commit in one transaction. If the effect is
rejected (stale subject, reversed authority, gate conflict), the transaction
rolls back and **no** decision row exists. The ledger therefore never claims a
decision that did not happen; refusals are counters and logs, not audit rows.

## Decision ledger and reversal

Append-only tables, all owned by the existing task SQLite schema owner so they
share the bundle-claim transaction:

- `delegation_grants`
- `delegation_decisions` — one row per committed decision with the fields in
  `AC-AUTH-DELEGATED-APPROVAL-003.1`, plus `outcome` (`applied` or `shadow`).
- `delegation_decision_reversals` — `decision_id` primary key, reversing user,
  reason, timestamp. The primary key makes reversal idempotent.

Effects carry the decision ID:

- `task_plan_approval_receipts.delegation_decision_id` (empty for human
  receipts).
- `task_completion_criteria.delegation_decision_id` on delegated attestation
  evidence.
- `task_completion_sets.delegation_decision_id` on a delegated set change, plus
  a `task_completion_gate_history` row whose detail names the decision.

**Reversal is read-side withdrawal, never a data rewrite.** Reversing:

- removes a plan receipt from the set that authorizes enrollment and minor
  approvals (the receipt lookup adds `NOT EXISTS (reversal)`);
- makes delegated criterion evidence count as unverified in the gate snapshot,
  which blocks completion again;
- records `delegation_decision_reversed` on the gate for a criteria-set change
  and surfaces it as a blocker, because silently reinstating the previous
  criteria set would resurrect stale evidence and fight concurrent progress.
  The owner then submits a compensating criteria set through the human path.

No operation deletes a decision, a reversal, or a receipt.

## Preserved human guard

- `SetTaskCompletionCriteria` keeps its `human` actor check. The delegated path
  never sets `HumanConfirmationRevision` and never passes
  `ActorKind=human`; the new actor kind is `delegate`, which the guard rejects
  exactly like `agent` for a weakening change.
- The MCP criteria tools still expose no `human_confirmation` argument.
- A delegated criteria change only happens by answering a
  `task_completion_criteria_change` bundle, which the existing request path
  builds from the current gate and approved plan head.
- `answer_question_kandev` must refuse approval bundles when the caller is an
  agent principal. This closes today's unattributed path where an automation
  agent can answer another task's plan approval and the repository writes a
  `human` receipt with no actor identity. Human answers on the external surface
  keep working, and the receipt now records `actor_kind` and, when applicable,
  the decision ID.

## Shadow mode

`mode=shadow` records the decision the delegate would take, including the
decision value and reason, with `outcome=shadow`. It does not claim the bundle,
does not write a receipt, does not mutate a criteria set, and does not block the
owner from answering. Shadow decisions are listed through the same audit read
and are never counted against the applied-decision quotas.

## Tools and surfaces

| Tool | Surface | Caller | Purpose |
| --- | --- | --- | --- |
| `grant_delegation_kandev` | external | human | Create a shadow or active grant, optionally task-bound |
| `revoke_delegation_kandev` | external | human | Append a revocation |
| `list_delegations_kandev` | external | human | List grants in the caller's workspace with status |
| `get_delegation_kandev` | external | human | Read one grant and its decisions |
| `list_delegated_decisions_kandev` | external | human | Filterable audit read |
| `reverse_delegated_decision_kandev` | external | human | Append a reversal |
| `list_my_delegations_kandev` | kanban, automation | delegate | Active grants for the caller's profile |
| `answer_approval_as_delegate_kandev` | kanban, automation | delegate | Answer one allowlisted approval bundle |

The delegate tools take only `pending_id`, `decision`, `reason`, and optional
`feedback`. They take no grant ID, user ID, session ID, or profile ID: the
server derives all identity. Refusals use stable codes:
`delegation_missing`, `delegation_revoked`, `delegation_expired`,
`delegation_subject_not_allowed`, `delegation_policy_refused`,
`delegation_self_approval_refused`, `delegation_subject_authorship_unavailable`,
`delegation_delegate_task_mismatch`, `delegation_bundle_not_approval`,
`delegation_grant_requires_human`.

## Failure and denied paths

| Scenario | Result |
| --- | --- |
| No grant | `delegation_missing`; bundle stays pending |
| Grant expired between read and commit | transaction refuses; `delegation_expired` |
| Grant revoked while a delegate is answering | transaction refuses; `delegation_revoked` |
| Subject outside allowlist | `delegation_subject_not_allowed` |
| Delegate is the requesting session | `delegation_self_approval_refused` |
| Delegate task is the subject task | `delegation_self_approval_refused` |
| Delegate profile authored the plan revision | `delegation_self_approval_refused` |
| Grant binds a delegate task; session's task differs | `delegation_delegate_task_mismatch` |
| Legacy subject without authorship | `delegation_subject_authorship_unavailable` |
| Non-approval bundle | `delegation_bundle_not_approval` |
| `approve`/`reject` with a reason shorter than policy | `delegation_policy_refused` |
| Daily quota exhausted | `delegation_policy_refused` |
| Bundle already claimed by the owner | `claimed: false`, no decision row |
| Shadow decision | recorded, `would_decide`, bundle untouched |
| Decision effect fails (stale gate/plan) | whole transaction rolls back, no audit row |

## Persistence

All five storage additions live in the task SQLite repository, because the
decision row must commit with the bundle claim. That repository already runs
against PostgreSQL, so the new reads use no SQLite-only syntax and the
`ADD COLUMN`/`CREATE TABLE` steps go in `runMigrations()`
(`base_migrations.go`), never only in `CREATE TABLE`.

- `delegation_grants`, `delegation_decisions`,
  `delegation_decision_reversals`: new tables.
- `task_plan_revisions.author_session_id`, `.author_profile_id`.
- `task_plan_approval_receipts.delegation_decision_id`.
- `task_completion_sets.delegation_decision_id`,
  `task_completion_criteria.delegation_decision_id`,
  `task_completion_gate_history.delegation_decision_id`.

Because the tables join an existing required store, no new
`requiredstores` descriptor is added; `go run ./cmd/sqlguard ./internal` and the
store-conformance suite must still pass, and the upgrade fixture must move.

## Observability

- `delegation_decisions_total{subject,mode,outcome}` and
  `delegation_refusals_total{reason}` with closed label sets. No grant, task,
  session, profile, or user identifier is ever a label.
- Structured `delegation.decision` and `delegation.refused` zap events carry the
  identifiers for local debugging.
- `get_task_health_kandev` reports a reversed-authority blocker through the
  existing completion-gate projection, so a stalled board explains itself.

## Alternatives rejected

- **Agent profile as the only delegate identity, without session/task/profile
  authorship checks.** Rejected: it cannot distinguish the producer from a
  sibling session of the same agent, which is exactly the self-approval hole.
- **Widening `human_confirmation` to accept an agent-supplied delegate flag.**
  Rejected: it turns the gate's refusal into an input validation check and
  makes forgery a payload question.
- **A global auto-approve switch.** Rejected by the requirements; it deletes
  the check rather than delegating it.
- **Automatic rollback on reversal.** Rejected: a criteria set is a forward
  revision with evidence attached; rewriting it would resurrect stale approval
  and race concurrent progress.
- **A new schema owner for the ledger.** Rejected: the decision row must commit
  in the same transaction as the bundle claim, which the task repository
  already owns.
- **Recording refused attempts as decisions.** Rejected: an audit ledger must
  not contain decisions that had no effect.

## Related decisions

- [ADR-2026-11-16 delegated approval authority](../../../decisions/2026-11-16-delegated-approval-authority.md)
- [ADR-2026-10-09 audited minor plan revisions](../../../decisions/2026-10-09-role-pipeline-minor-plan-approval.md)
