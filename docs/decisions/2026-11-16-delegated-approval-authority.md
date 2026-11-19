# ADR-2026-11-16-delegated-approval-authority: Delegated approval authority

**Status:** accepted
**Date:** 2026-11-16
**Area:** backend

## Context

Plan approval and completion-criteria changes require a human identity. The
Role Pipeline stops at every plan until the owner answers a Needs-you Inbox
bundle, and approval latency, not agent capability, now limits board
throughput. The existing escape hatches are unacceptable: `answer_question_kandev`
is reachable from the automation surface, where an agent answer currently
produces a `task_plan_approval_receipts` row indistinguishable from a human
answer, and widening the completion-gate `human_confirmation` field would turn
a repository refusal into a payload check.

Any delegation must not become an agent approving itself. The check has to hold
for the agent that wrote the plan, for a sibling session of the same agent, and
for any caller that bypasses the MCP tool and reaches the resolver directly.

## Decision

Introduce a **delegation grant** owned by the authorization system and enforced
in the task repository's clarification-claim transaction.

1. A human on the external MCP surface creates a grant naming one workspace, one
   agent profile, optionally one delegate task that narrows the grant to that
   task's sessions, a non-empty subset of `task_plan`,
   `task_completion_criteria_change`, and `task_completion_criterion`, a bounded
   policy, `shadow` or `active` mode, and an expiry of at most 30 days. Grants
   are immutable; revocation and expiry are append-only facts, and promotion is
   revoke plus new grant.
2. A delegated answer is refused unless the answering session belongs to the
   grant's profile and, when set, its task, differs from the bundle's requesting
   session, differs from the subject task, and its profile and session differ
   from the recorded producing profile and session of the exact subject
   revision. Missing authorship fails closed.
3. Plan revisions record author session and profile; completion-criteria change
   requests record proposing session and profile. These additions are what make
   the profile-level self-approval rule enforceable.
4. One append-only `delegation_decisions` row is written in the same transaction
   as the bundle claim and the subject effect, and every effect cites that
   decision ID. Reversal is a human, append-only act whose effect is read-side:
   a reversed receipt or attestation counts as absent, and a reversed
   criteria-set change becomes a visible gate blocker rather than a rollback.
5. `shadow` mode records the decision the delegate would take without claiming
   the bundle or mutating the subject, so the owner can review judgement before
   granting authority.
6. The feature ships behind `features.delegatedApprovals`, default off in every
   profile, and registers its tools only when enabled.

The existing guard is untouched: `human_confirmation` remains human-only,
delegated criteria changes only happen by answering a validated
`task_completion_criteria_change` bundle, and the generic answer path refuses
approval bundles from an agent principal.

## Consequences

- An orchestration agent can keep a board moving, but only for subjects the
  owner named, only until the grant expires, and only where it is not the
  producer. The audit record answers "who decided, on whose authority, under
  which policy, and why" for every decision.
- Plan revisions, criteria-change metadata, approval receipts, criterion
  evidence, and gate history gain one provenance column each, and the task
  repository gains three tables. There is no new schema owner.
- The owner must have authentication enabled for delegation to be a real
  separation of duties. With `features.auth` off, the external surface's
  "human" is the synthetic single-user owner; grants record
  `delegator_kind=single_user_owner` and the tool returns it, so the weaker
  attribution is visible rather than implied.
- A delegated decision can be withdrawn; a withdrawn plan receipt blocks
  enrollment, and a withdrawn criteria set must be replaced by the owner.
- Rollout is shadow first, then an active grant per workspace, then a decision
  about default-on.

## Alternatives Considered

- **Grant by agent profile only, with no session/task/authorship comparison.**
  Rejected: it cannot distinguish the producer from a sibling session of the
  same agent, so the producing agent could approve its own plan through a second
  session.
- **Expose the owner's identity to the delegate.** Rejected: impersonation
  removes the distinction the audit trail and the self-approval rule depend on.
- **Let `human_confirmation` accept a delegate assertion.** Rejected: it moves
  the enforcement from a repository refusal to input validation, which is
  forgeable by any caller of the websocket action.
- **A global auto-approve toggle.** Rejected: it deletes the check instead of
  delegating it, and gives no subject, time, or reversal boundary.
- **Automatic rollback of a reversed criteria change.** Rejected: the previous
  set carries evidence that may no longer be valid, and rewriting it would race
  forward progress. A blocker plus an owner-authored compensating change is
  honest.
- **Recording refused attempts as decisions.** Rejected: the ledger would then
  contain decisions that never happened, which defeats its purpose.
