---
status: active
system: tasks
created: 2026-10-16
owners:
  - kandev
---

# Completion Gate Human Recovery Requirements

## Overview

The [plan-increment completion gate](plan-increment-completion.md) and the
scoped-workflow gate in the Role Pipeline intentionally fail closed: a terminal
transition or an Architect-to-Implement handoff is blocked while enrolled
criteria remain unverified, the plan is stale, or no criteria are enrolled.
When an agent cannot resolve those blockers on its own, the task strands with no
human-facing action other than the removed native controls. The prior
`remove-native-coordination-ui` package removed the built-in task-detail
recovery surface, leaving only API-level operations.

This specification restores a human-facing recovery surface in the task detail
(the expanded Kanban) and adds a structured, inbox-surfaced path for an agent to
request that a human mark a criterion met. It changes only how a human may act on
the gate; the gate's enforcement rules are unchanged.

The task system owns completion criteria, evidence, transition guards, and their
human recovery contracts. The UI system only renders these contracts; it does
not own them.

## Terminology

- **Completion gate:** The task-owned criteria set and its blockers, as defined
  by the [plan-increment completion gate](plan-increment-completion.md).
- **Criterion:** One required item (`TaskCompletionCriterion`) in a task's
  completion set, with a verified or unverified state.
- **Blocked move:** A workflow step transition or terminal completion that the
  completion guard refuses because criteria are unmet, the plan is stale, or no
  criteria are enrolled.
- **Human attestation:** A human-authored, reason-only evidence record that marks
  a criterion met without a revisioned external source.
- **Move override:** A one-move human authorization that lets a specific blocked
  transition proceed without changing the criteria.

## Requirements

### REQ-TASKS-GATE-RECOVERY-001: Human completion-gate recovery surface

**Intent:** Give an authenticated human a task-detail surface to view and act on
the completion gate, replacing the removed native controls.

#### Acceptance criteria

- **AC-TASKS-GATE-RECOVERY-001.1:** When a human opens a task's detail view, the
  system shall display the completion gate state: each criterion with its
  verified, unverified, or stale status, and every blocker (unenrolled plan,
  stale plan, unverified criterion, stale evidence).
- **AC-TASKS-GATE-RECOVERY-001.2:** The system shall let a human mark a criterion
  met by recording a `human_attestation` with a mandatory reason, without
  requiring a revisioned external evidence source.
- **AC-TASKS-GATE-RECOVERY-001.3:** The system shall let a human override a
  blocked move with a mandatory reason, recording an audited
  `completion_overridden` or `handoff_overridden` history entry without modifying
  any criterion.
- **AC-TASKS-GATE-RECOVERY-001.4:** The system shall let a human weaken or remove
  one or more unmet criteria with a mandatory reason, subject to the existing
  human-confirmation guard and recorded in history.
- **AC-TASKS-GATE-RECOVERY-001.5:** Each action shall require explicit
  confirmation and shall surface a version-conflict, evidence-changed, or
  confirmation-required failure with the current gate state for retry.
- **AC-TASKS-GATE-RECOVERY-001.6:** The recovery surface shall be available on
  both desktop and mobile task detail without re-introducing a fixed header strip
  or altering the existing chat, files, or composer layout.

### REQ-TASKS-GATE-RECOVERY-002: Human attestation evidence subject

**Intent:** Provide a first-class evidence subject for a human-marked criterion
that cannot be faked by an agent or derived from a live source.

#### Acceptance criteria

- **AC-TASKS-GATE-RECOVERY-002.1:** The system shall accept `human_attestation`
  as a `TaskCompletionEvidenceSubject` kind across models, repository validation,
  and service entry points.
- **AC-TASKS-GATE-RECOVERY-002.2:** A `human_attestation` verification shall
  require a non-empty summary reason and shall record the authenticated human as
  the verifier; it carries no live-row revision check and is always current.
- **AC-TASKS-GATE-RECOVERY-002.3:** Only an authenticated human (never an agent
  session or plugin) shall be able to record a `human_attestation` verification.
- **AC-TASKS-GATE-RECOVERY-002.4:** A `human_attestation` verification shall
  persist an immutable history entry, survive unrelated task updates and moves,
  and become stale only when the criterion's meaning changes (its
  `CriterionRevision` is bumped).

### REQ-TASKS-GATE-RECOVERY-003: Agent-requested human criteria approval

**Intent:** Let an agent ask a human to mark a criterion met through a structured
inbox barrier, with the approval auto-applied on the human's behalf.

#### Acceptance criteria

- **AC-TASKS-GATE-RECOVERY-003.1:** An agent shall be able to request human
  approval to mark one criterion met by name, via a structured approval request
  that identifies the criterion and its description.
- **AC-TASKS-GATE-RECOVERY-003.2:** The request shall surface in the Needs-you
  Inbox as an approval item with approve, revise, and reject decisions.
- **AC-TASKS-GATE-RECOVERY-003.3:** When the human approves, the system shall
  mark the criterion met as a `human_attestation` automatically, without
  requiring the agent to submit evidence.
- **AC-TASKS-GATE-RECOVERY-003.4:** When the human revises or rejects, the
  decision and any feedback shall be returned to the agent's tool result without
  changing any criterion.
- **AC-TASKS-GATE-RECOVERY-003.5:** The request shall be idempotent and
  first-write-wins; a duplicate request against an already-resolved bundle shall
  return the winning resolution instead of an error.
- **AC-TASKS-GATE-RECOVERY-003.6:** The verification shall be attributed to the
  answering human regardless of which agent session created the request; an agent
  shall never self-verify through this path.

## Out of scope

- Changing the completion gate's enforcement rules; the gate still blocks until
  criteria are met or a move is overridden.
- The workflow-step coordinator authority contract and its recovery, which are
  owned by [role-pipeline-batched-implementation](role-pipeline-batched-implementation.md).
- Office or plugin approval surfaces, which have their own contracts.
