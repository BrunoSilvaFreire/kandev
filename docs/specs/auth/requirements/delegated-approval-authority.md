---
status: active
system: auth
created: 2026-11-16
owners:
  - kandev
---

# Delegated Approval Authority Requirements

## Overview

A workspace owner must be able to authorise one agent profile to decide the
approvals that today require their personal identity, without handing that
agent general permission to act as them. The immediate subjects are task plan
approvals and task completion-criteria changes, which otherwise stop a board
until the owner answers each Needs-you Inbox bundle.

The authorization system owns this contract because the durable question is
"which principal may make this decision", not "what does an approval bundle
look like". The task system already owns the approval subject, the pending
bundle, and the effect of a decision; this capability adds a second, explicitly
delegated principal to that existing pipeline and nothing else.

**Separation of duties is the primary constraint.** An agent that produced an
artifact must never be able to approve it, so a delegation is not "the agent
may approve"; it is "a different agent session, running a different profile,
may answer this one subject on the owner's behalf while an active grant names
it". When a rule cannot be established from stored authorship, the delegated
path fails closed and the owner answers personally.

## Terminology

- **Delegator:** The human workspace owner who creates a grant. Never an agent.
- **Delegate:** An agent session acting under a grant. It is not a second user
  account, and it carries no credential of its own.
- **Grant:** An immutable record naming one delegator, one workspace, one
  agent profile, an allowlisted set of approval subjects, one policy, one mode,
  and an expiry. Revocation is an append-only event, not a field rewrite.
- **Subject:** What an approval decides. Only the closed set `task_plan`,
  `task_completion_criteria_change`, and `task_completion_criterion` may be
  delegated.
- **Delegated decision:** One append-only audit row recording that a delegate
  answered one bundle for one subject revision under one grant.
- **Shadow mode:** A grant that records the decision a delegate would take
  without claiming the bundle or mutating any subject.
- **Producing identity:** The recorded agent profile and session that authored
  the plan revision or proposed the completion-criteria change.
- **Reversal:** A human decision that withdraws the authority of a delegated
  decision. It never edits or deletes the original decision row.

## Requirements

### REQ-AUTH-DELEGATED-APPROVAL-001: Grants are explicit, scoped, and revocable

**Intent:** Make delegated authority a deliberate, bounded act rather than an
ambient capability of an agent.

**User story:** As a workspace owner, I want to name one agent profile and one
set of approval subjects until a fixed time, so that an orchestration agent can
keep my board moving without gaining general authority.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-001.1:** When a human owner grants a delegation,
  the system shall persist one grant naming the delegator's user ID, the
  workspace, one existing agent profile, an optional delegate task that
  narrows the grant to that task's sessions, a non-empty allowlist drawn from
  the closed subject set, the policy values, `shadow` or `active` mode, and an
  expiry, and shall return the grant ID and its resolved policy version.
- **AC-AUTH-DELEGATED-APPROVAL-001.2:** When any delegated operation runs
  without a grant that is unrevoked, unexpired, mode-eligible, and allowlisted
  for that subject, the system shall refuse it with a stable typed reason and
  shall not claim the bundle or mutate the subject.
- **AC-AUTH-DELEGATED-APPROVAL-001.3:** When a grant request arrives from an
  agent surface, carries an agent actor, or names a delegator other than the
  authenticated caller, the system shall refuse it with
  `delegation_grant_requires_human`.
- **AC-AUTH-DELEGATED-APPROVAL-001.4:** When a grant request names an unknown
  subject, an empty subject list, a nonexistent or foreign agent profile, an
  expiry in the past, or an expiry beyond the configured maximum window, the
  system shall refuse it and persist nothing.
- **AC-AUTH-DELEGATED-APPROVAL-001.5:** When the delegator revokes a grant, the
  system shall record an append-only revocation and shall refuse every later
  delegated decision under that grant, including one already in flight.
- **AC-AUTH-DELEGATED-APPROVAL-001.6:** When no grant exists, the system shall
  expose no delegated decision authority, and the default state of a fresh
  install shall be zero grants.

### REQ-AUTH-DELEGATED-APPROVAL-002: A producer cannot approve its own artifact

**Intent:** Make self-approval structurally impossible rather than discouraged
in prompt text.

**User story:** As a workspace owner, I want delegation to be a real check, so
that delegating authority does not simply let the producing agent rubber-stamp
its own plan.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-002.1:** When a delegate answers an approval
  bundle, the system shall refuse the decision if the delegate's session is the
  bundle's requesting session.
- **AC-AUTH-DELEGATED-APPROVAL-002.2:** When a delegate answers an approval
  bundle, the system shall refuse the decision if the delegate's task is the
  bundle's subject task.
- **AC-AUTH-DELEGATED-APPROVAL-002.3:** When a delegate answers an approval
  bundle, the system shall refuse the decision if the delegate's agent profile
  equals the subject's recorded producing profile for the exact subject
  revision.
- **AC-AUTH-DELEGATED-APPROVAL-002.4:** When the subject carries no recorded
  producing identity for the revision being decided, the system shall refuse
  the delegated decision with `delegation_subject_authorship_unavailable` and
  leave the bundle pending for the owner.
- **AC-AUTH-DELEGATED-APPROVAL-002.5:** When a delegated answer is attempted
  through any backend path that reaches the approval resolver, including a
  direct websocket or REST call that bypasses the MCP tool, the system shall
  apply the same refusals in the repository transaction.
- **AC-AUTH-DELEGATED-APPROVAL-002.6:** When a delegate holds a grant, the
  system shall still refuse it authority to create, widen, or reactivate a
  grant, to answer a session-resume approval, or to supply a human confirmation
  to a completion-gate write.
- **AC-AUTH-DELEGATED-APPROVAL-002.7:** When a grant names a delegate task, the
  system shall refuse a delegated decision from any session whose task differs
  from the named task.

### REQ-AUTH-DELEGATED-APPROVAL-003: Every delegated decision is auditable and reversible

**Intent:** Let the owner review exactly what was decided in their name, and
take any decision back.

**User story:** As a workspace owner, I want an immutable list of delegated
decisions with their authority, reason, and effect, so that I can verify the
secretary behaved and reverse anything I disagree with.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-003.1:** When a delegated decision is committed,
  the system shall persist one append-only row carrying the grant ID, delegator
  user ID, delegate profile, delegate session, delegate task, subject kind,
  subject ID, subject revision, decision, reason, policy version, grant expiry
  snapshot, mode, outcome, pending bundle ID, and timestamp.
- **AC-AUTH-DELEGATED-APPROVAL-003.2:** When a delegated approval produces a
  plan approval receipt, the system shall link the receipt to the decision ID,
  and every later authority check that reads that receipt shall ignore a
  receipt whose decision has been reversed.
- **AC-AUTH-DELEGATED-APPROVAL-003.3:** When the owner reverses a delegated
  decision, the system shall append a reversal carrying the reversing user, the
  reason, and the timestamp, shall be idempotent for a repeated reversal, and
  shall not modify or delete the original decision.
- **AC-AUTH-DELEGATED-APPROVAL-003.4:** When the owner lists delegated
  decisions, the system shall return every decision in scope with its grant,
  mode, outcome, and reversal state, and shall offer no operation that deletes
  a decision or a reversal.
- **AC-AUTH-DELEGATED-APPROVAL-003.5:** When a delegated decision is reversed,
  the system shall report the withdrawal through the completion gate so a later
  enrollment that depended on it fails with a visible reason rather than
  silently succeeding.

### REQ-AUTH-DELEGATED-APPROVAL-004: A delegate can approve, revise, and reject

**Intent:** Delegation must cover the whole decision, not just consent, or it
cannot reproduce the owner's judgement.

**User story:** As an orchestration agent, I want to reject a bad plan or send
it back with feedback under my grant, so that I can keep the board honest
instead of approving everything.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-004.1:** When a delegate answers a pending
  approval bundle for an allowlisted subject under an `active` grant, the
  system shall accept `approve`, `revise`, or `reject`, and shall require a
  nonempty reason for `approve` and `reject`.
- **AC-AUTH-DELEGATED-APPROVAL-004.2:** When a delegated answer is accepted, the
  waiting session shall receive the same approval outcome fields a human answer
  produces, plus explicit attribution that a delegate decided it, which
  delegation authorised it, and on whose behalf.
- **AC-AUTH-DELEGATED-APPROVAL-004.3:** When a delegated answer loses the
  first-write-wins bundle claim, the system shall return `claimed: false` with
  the winning resolution and shall persist no delegated decision.
- **AC-AUTH-DELEGATED-APPROVAL-004.4:** When a delegate targets a
  non-approval clarification bundle, a subject outside the allowlist, a
  document approval, a session-resume approval, or a completion move override,
  the system shall refuse with a stable typed reason.
- **AC-AUTH-DELEGATED-APPROVAL-004.5:** When a delegate answers with `revise`,
  the system shall deliver the reason as feedback to the producing session and
  shall not mutate the subject.

### REQ-AUTH-DELEGATED-APPROVAL-005: The existing human-only guard is preserved

**Intent:** Delegation must add a narrow, audited path, never widen the guard
it sits beside.

**User story:** As a workspace owner, I want the completion gate to keep
refusing agents, so that delegation cannot be used as a general bypass of the
gate.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-005.1:** When any agent actor calls the
  completion-criteria write path without a delegated approval, the system shall
  continue to refuse it with `task_completion_human_confirmation_required`, and
  no new parameter shall let a caller assert human confirmation.
- **AC-AUTH-DELEGATED-APPROVAL-005.2:** When a delegate needs a completion
  criteria change, the system shall require it to answer a
  `task_completion_criteria_change` bundle that the existing request path built
  and validated, and shall not accept a direct criteria write as delegated
  authority.
- **AC-AUTH-DELEGATED-APPROVAL-005.3:** When a delegated decision is applied,
  the system shall not verify a criterion, move a task past its gate, change the
  meaning of a gate, or approve the plan that introduces delegation.
- **AC-AUTH-DELEGATED-APPROVAL-005.4:** When the delegation feature is
  disabled, the system shall register no delegation tools and shall refuse any
  delegated authority supplied over an internal path.

### REQ-AUTH-DELEGATED-APPROVAL-006: Shadow mode proves behaviour before authority

**Intent:** Let the owner observe would-be decisions before any real authority
exists.

**User story:** As a workspace owner, I want a record-only grant first, so that
I can compare the secretary's judgement with my own before I trust it.

#### Acceptance criteria

- **AC-AUTH-DELEGATED-APPROVAL-006.1:** When a shadow-mode delegate answers an
  approval bundle, the system shall record the decision it would have taken and
  shall not claim the bundle, write a receipt, or mutate the subject.
- **AC-AUTH-DELEGATED-APPROVAL-006.2:** When the owner lists delegated
  decisions, shadow decisions shall be distinguishable from applied decisions
  and shall carry the same authority and reason fields as an applied decision.
- **AC-AUTH-DELEGATED-APPROVAL-006.3:** When the owner promotes a grant from
  shadow to active, the system shall require revoking the shadow grant and
  creating a new active grant, so the audit trail never rewrites the authority
  that produced an existing decision.

## Out of scope

- Money movement, production data, credentials, destructive operations,
  release sign-off, and any subject outside the closed allowlist.
- An "auto-approve everything" grant, a per-task wildcard, or a grant that
  applies across workspaces.
- Letting an agent create, widen, extend, or reactivate a grant, or borrow the
  owner's credentials.
- Delegated authority over completion-gate overrides, criterion verification,
  task moves, or session resume.
- Changing what any gate means or lowering acceptance criteria.
- Automatic approval of the plan that specifies this capability.
