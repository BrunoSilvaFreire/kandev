---
created: 2026-11-16
status: implemented
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-001
  - REQ-AUTH-DELEGATED-APPROVAL-002
  - REQ-AUTH-DELEGATED-APPROVAL-003
  - REQ-AUTH-DELEGATED-APPROVAL-004
  - REQ-AUTH-DELEGATED-APPROVAL-005
  - REQ-AUTH-DELEGATED-APPROVAL-006
  - REQ-TASKS-APPROVAL-REQUESTS-004
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
  - ../../specs/tasks/system-design/approval-requests.md
decision: ../../decisions/2026-11-16-delegated-approval-authority.md
---

# Implementation Plan: Delegated Approval Authority

This plan is the human review surface. The implementer's white-box contract is
[`docs/specs/auth/system-design/delegated-approval-authority.md`](../../specs/auth/system-design/delegated-approval-authority.md)
and its task-side amendment
[`docs/specs/tasks/system-design/approval-requests.md`](../../specs/tasks/system-design/approval-requests.md),
also published as the task document `technical-design`.

## 1. Reviewer's Brief

You are being asked to approve one thing: adding a **delegate** principal to
Kandev's approval pipeline, so an orchestration agent can answer plan approvals
and completion-criteria changes on your behalf under an explicit grant, while
you keep the ability to see and reverse every such decision.

What ships: a human-only grant/revoke/reverse surface, an append-only audit
ledger, a delegate-only answer tool, and a structural rule that an agent can
never approve its own artifact. It is off by default behind
`features.delegatedApprovals` and starts in a record-only `shadow` mode.

What changes for users: the owner stops being the only person who can unblock a
board, but only for subjects they named, for a profile they chose, until the
grant expires. Nothing a caller does is allowed to widen the existing
human-only completion-gate guard.

What is explicitly NOT done: no rendered UI, no auto-approve switch, no
delegated authority over documents, session resume, criterion verification,
task moves, money, credentials, or destructive operations.

Biggest thing that could go wrong: a producing agent approves its own plan
through a sibling session. Rollback: the self-approval rule compares profile
and session and task, and failing authorship refuses the answer; the whole
feature is reversible by disabling the flag and revoking grants, and every
decision is individually reversible.

## 2. Behavior Delta

| # | Caller | Before | After |
| --- | --- | --- | --- |
| 1 | Workspace owner | Must answer every plan/criteria approval personally | Can grant a time-boxed, subject-scoped, profile-bound delegation; can reverse any delegated decision |
| 2 | Orchestration agent | Cannot answer approval bundles at all | Can answer allowlisted approval bundles under an active grant via `answer_approval_as_delegate_kandev` |
| 3 | Automation agent calling `answer_question_kandev` | Can answer any approval bundle and writes an unattributed receipt | Refused for approval bundles; no receipt written |
| 4 | Owner auditing decisions | No record of who decided what | Immutable ledger plus `list_delegated_decisions_kandev` |
| 5 | Agent writing a plan | No recorded authorship | Plan revision records authoring session and profile |
| 6 | Delegate under a shadow grant | (not applicable) | Records the would-be decision, claims nothing, mutates nothing |
| 7 | Completion gate | Human-only confirmation for weakening changes | unchanged |

## 3. Acceptance Examples

Refused operations return an MCP tool error whose structured error carries a
stable `code` field (see the design's refusal-code list). Allowed operations
return the result object shown. The eight tools are named in the design's
"Tools and surfaces" table; each example names the tool it exercises.

### A1 (allowed) Human grants active authority

`grant_delegation_kandev` on the external surface (PAT or synthetic owner):

```json
{
  "delegate_profile_id": "prof_a3b1c9d2-e4f5-4a6b-8c0d-1e2f3a4b5c6d",
  "delegate_task_id": "task_77d1e0a9-f8b2-4c3d-9e5a-6b7c8d9e0f1a",
  "subjects": ["task_plan", "task_completion_criteria_change"],
  "mode": "active",
  "expires_at": "2026-12-16T00:00:00Z"
}
```

```json
{
  "grant_id": "grant_1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",
  "delegator_kind": "user",
  "policy_version": "sha256:5c3d8f2a…",
  "mode": "active",
  "subjects": ["task_plan", "task_completion_criteria_change"],
  "expires_at": "2026-12-16T00:00:00Z",
  "status": "active"
}
```

### A2 (denied) Grant from an agent surface or with a supplied delegator

The same tool reached from the kanban/automation surface, or any call naming a
`delegator_user_id`, is refused and persists nothing:

```json
{ "error": { "code": "delegation_grant_requires_human",
             "message": "delegation grants may only be created by a human on the external surface" } }
```

### A3 (denied) Grant with invalid subject, expiry, or profile

Each of `subjects: []`, `subjects: ["task_move"]`, `expires_at` in the past,
`expires_at` more than 30 days ahead, or an unknown/foreign
`delegate_profile_id` is refused and persists nothing:

```json
{ "error": { "code": "delegation_invalid_grant",
             "message": "subjects must be a non-empty subset of task_plan, task_completion_criteria_change, task_completion_criterion" } }
```

### A4 (allowed) Delegate approves an allowlisted plan

`answer_approval_as_delegate_kandev` from a session whose profile matches the
grant, whose task matches the optional binding, and which did not author the
subject:

```json
{ "pending_id": "pend_9e0f1a2b-3c4d-4e5f-6a7b-8c9d0e1f2a3b",
  "decision": "approve",
  "reason": "Plan is sound and satisfies all six requirements." }
```

```json
{ "claimed": true,
  "decision": "approve",
  "attribution": { "actor_kind": "delegate",
                   "delegate_profile_id": "prof_a3b1c9d2-e4f5-4a6b-8c0d-1e2f3a4b5c6d",
                   "delegation_id": "grant_1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d",
                   "delegator_user_id": "usr_51ab7c0e-d2f3-4a5b-9c1d-8e6f0a2b4c6d",
                   "decision_id": "dec_6d5c4b3a-2f1e-4d0c-9b8a-7f6e5d4c3b2a" } }
```

The plan approval receipt is written with `actor_kind=delegate` and
`delegation_decision_id=dec_…`, and the producing session receives the decision.

### A5 (denied) Delegate self-approval

The same call is refused when the answering session is the bundle's requesting
session, its task is the subject task, or its profile equals the recorded
producing profile for that revision:

```json
{ "error": { "code": "delegation_self_approval_refused",
             "message": "the delegate may not decide an artifact it produced" } }
```

### A6 (denied) Task-bound grant used from another task

When the grant names `delegate_task_id` and the answering session's task
differs, the answer is refused:

```json
{ "error": { "code": "delegation_delegate_task_mismatch",
             "message": "the grant is bound to a different delegate task" } }
```

### A7 (denied) Missing authorship

When the subject revision carries no recorded producing profile or session, the
answer is refused and the bundle stays pending for the owner:

```json
{ "error": { "code": "delegation_subject_authorship_unavailable",
             "message": "the subject has no recorded producing identity" } }
```

### A8 (allowed) Delegate revises or rejects

`decision: "revise"` with `feedback` delivers the reason to the producing
session and mutates no subject row; `decision: "reject"` with a nonempty
`reason` stops the subject. Both require a reason of at least the policy
minimum length.

```json
{ "claimed": true, "decision": "revise",
  "attribution": { "actor_kind": "delegate", "decision_id": "dec_…", "delegator_user_id": "usr_…" } }
```

### A9 (denied) Delegate targets a non-delegable subject

A document approval, session-resume approval, criterion verification, ordinary
question, or a subject outside the grant's allowlist is refused:

```json
{ "error": { "code": "delegation_subject_not_allowed",
             "message": "the subject is not delegated by this grant" } }
```

### A10 (allowed) Owner reverses a delegated approval

`reverse_delegated_decision_kandev` on the external surface:

```json
{ "decision_id": "dec_6d5c4b3a-2f1e-4d0c-9b8a-7f6e5d4c3b2a",
  "reason": "The delegate approved without checking the reviewer's comment." }
```

```json
{ "decision_id": "dec_6d5c4b3a-2f1e-4d0c-9b8a-7f6e5d4c3b2a", "reversed": true }
```

Afterward the receipt no longer authorizes enrollment or a minor-approval
baseline, and delegated criterion evidence counts as unverified.

### A11 (denied) Reversal from an agent, without a reason, or repeated

An agent caller, or a human call with an empty `reason`, is refused; a second
reversal of the same decision is a no-op that appends no new row and does not
modify the original decision.

### A12 (allowed) Shadow decision recorded

A `shadow` grant's `answer_approval_as_delegate_kandev` records one decision row
with `outcome=shadow` and returns `would_decide` with the reason, claiming
nothing:

```json
{ "would_decide": "approve", "reason": "…", "outcome": "shadow" }
```

### A13 (denied) Shadow answer mutates nothing

After a shadow answer, the bundle is still pending and answerable by the owner;
no receipt is written and no criteria row changes. The owner can still answer
the same `pending_id`.

### A14 (denied) Grant revoked mid-answer

When a grant is revoked between the delegate's read and the commit, the in-flight
answer is refused in the transaction and writes no decision row and no effect:

```json
{ "error": { "code": "delegation_revoked", "message": "the grant was revoked" } }
```

### A15 (allowed) Human answers on the generic path

A human on the external surface answering an approval bundle through
`answer_question_kandev` still works and the receipt records `actor_kind=human`.

### A16 (denied) Agent principal answers on the generic path

An agent principal calling `answer_question_kandev` on an approval bundle is
refused and writes no plan receipt. The same refusal holds for a direct
websocket action that reaches the resolver.

### A17 (denied) Feature disabled

With `features.delegatedApprovals` off, no delegation tool is registered on any
surface, and any internal delegation entry point returns a typed disabled
refusal. The existing human approval path is unaffected.

## 4. Decisions and Assumptions Taken on the Human's Behalf

- **D1** A grant is immutable; promotion from `shadow` to `active` is revoke
  plus a new grant, never an edit. Chosen so every decision cites the exact
  authority that produced it. Cost of reversing: an owner who wants to promote
  must issue two operations, and the shadow history lives under the old grant
  ID.
- **D2** Self-approval is refused on profile equality, not just session
  equality. Chosen because a single agent can open a sibling session. Cost: a
  legitimate owner who runs the producer and the delegate as the same profile
  cannot use delegation and must use two profiles.
- **D3** Enforcement lives in the bundle-claim transaction, not in prompt text
  or handler checks. Chosen so a raw websocket/REST caller cannot bypass it.
  Cost: the repository gains three tables and the claim path gains coupling to
  the delegation domain.
- **D4** Missing authorship fails closed. Chosen because pre-existing plan
  revisions have no recorded producer. Cost: an owner cannot delegate approval
  of a legacy revision until it is rewritten with authorship.
- **D5** Reversal is read-side withdrawal, not a rewrite or automatic rollback
  of a criteria set. Chosen to avoid resurrecting stale evidence and racing
  forward progress; a reversed criteria-set change becomes a visible gate
  blocker the owner resolves with a compensating set. Cost: the owner must act
  again to repair a reversed criteria change.
- **D6** Delegation ships with `features.delegatedApprovals` default off and
  requires `features.auth` to be a real separation of duties. With auth off the
  grant records `delegator_kind=single_user_owner` and the tool reports it.
  Cost: this is attribution, not authentication, and the owner must know the
  difference.
- **D7** The closed subject set is exactly `task_plan`,
  `task_completion_criteria_change`, and `task_completion_criterion`; the
  human-only completion-gate guard is untouched. Cost: no delegated authority
  over documents, resume, verification, moves, or overrides, now or later
  without a new plan.

## 5. Out of Scope

- Rendered UI: grants and audit reads are MCP tools in this package; a settings
  page and an inbox badge are follow-up work.
- Any subject outside the closed allowlist, and any "auto-approve everything"
  grant, per-task wildcard, or cross-workspace authority.
- Money, production data, credentials, destructive operations, release sign-off,
  gate overrides, criterion verification, task moves, and session resume.
- Automatic approval of this plan; the owner approves it through the existing
  human path.

## 6. Increments and Dependency Order

Every increment is sequential. They share `base_migrations.go`,
`pkg/websocket/actions.go`, `internal/mcp/server/server.go`, the generated MCP
catalog, and the clarification transaction, so none is parallel-safe.

```text
I1 grant ledger + lifecycle tools
   └─ I2 producing identity + receipt/evidence provenance
        └─ I3 delegated answer path + generic-path refusal
             └─ I4 audit read + reversal
                  └─ I5 shadow mode + delegation matrix
                       └─ I6 documentation, catalog, rollout
```

| ID | Increment | Depends on | A-IDs demonstrated | Work order |
| --- | --- | --- | --- | --- |
| I1 | Delegation grant ledger and lifecycle tools | — | A1, A2, A3 | `task-01-grant-ledger.md` |
| I2 | Producing identity and decision provenance | I1 | A15, A16 | `task-02-producing-identity.md` |
| I3 | Delegated answer path and repository self-approval guard | I2 | A4, A5, A6, A7, A8, A9 | `task-03-delegated-answer.md` |
| I4 | Delegated decision audit read and reversal | I3 | A10, A11 | `task-04-audit-reversal.md` |
| I5 | Shadow mode and end-to-end delegation matrix | I4 | A12, A13, A14, A17 | `task-05-shadow-and-matrix.md` |
| I6 | MCP catalog, operator docs, rollout notes | I5 | — | `task-06-docs-rollout.md` |

Each work-order file records its owned paths, shared files, focused checks,
acceptance conditions, and risks. The implementer demonstrates every A-ID with
a passing check, not a claim; an A-ID with no demonstration is treated as a
blocker.

**Parallelism: sequential** — the six increments share the migration file, the
clarification claim transaction, and the MCP registration surface, so there is
no batch with disjoint write ownership.

## 7. Verification

Per work order, run its focused package tests. The full gate before handoff to
Review:

```bash
cd apps/backend && go test ./internal/delegation/... ./internal/clarification ./internal/task/... ./internal/mcp/... ./internal/sysprompt -count=1
cd apps/backend && go test -race ./internal/task/repository/sqlite -run Delegation -count=1
cd apps/backend && go run ./cmd/sqlguard ./internal
cd apps/backend && go test ./internal/persistence/storeconformance -count=1
cd apps/backend && go test ./internal/mcp/server -run TestMCPToolCatalog -count=1
python3 scripts/list-docs.py validate
python3 scripts/lint-spec-files.py --all
```

PostgreSQL is required for every changed repository method:

```bash
cd apps/backend && KANDEV_TEST_POSTGRES_DSN="$KANDEV_TEST_POSTGRES_DSN" \
  go test ./internal/task/repository/sqlite -run 'Delegation|Reversal' -count=1
```

## 8. Stop and Rollback Gates

- **Stop before I3** if the grant ledger (I1) or producing identity (I2) shows
  any Postgres replay failure or a store-conformance regression: the later
  increments assume those foundations and must not be built on a broken one.
- **Stop before any merge** if `go run ./cmd/sqlguard ./internal` reports an
  unguarded store access, or if a changed repository method lacks Postgres
  coverage.
- **Rollback** is flag-first: disable `features.delegatedApprovals` and no
  delegation tool registers and no delegated authority applies; the existing
  human path is byte-for-byte unchanged. Reversal of a specific decision is
  always available and never rewrites the decision row. The three new tables
  and five new columns are additive and do not require a destructive migration.

## 9. Completion Criteria

- **I1** Grant ledger and lifecycle tools: grants, revocation, allowlist, policy
  digest, expiry, and the human-only grant/revoke/list/get tools, behind the
  flag.
- **I2** Producing identity and provenance: plan-revision author session and
  profile, criteria-change proposer identity, and `actor_kind`/decision ID on
  receipts, evidence, and gate history; agent principals can no longer answer
  approval bundles through `answer_question_kandev`.
- **I3** Delegated answer path: `answer_approval_as_delegate_kandev`, the
  explicit answer actor, the repository self-approval guard, and atomic claim +
  decision + effect.
- **I4** Audit read and reversal: `list_delegated_decisions_kandev`,
  `reverse_delegated_decision_kandev`, read-side withdrawal, and the
  reversed-authority gate blocker.
- **I5** Shadow mode and the end-to-end matrix: record-only decisions, quota
  accounting, and the full allow/deny matrix on SQLite and PostgreSQL with
  flag-off coverage.
- **I6** Documentation, MCP catalog, operator guidance, fork divergence, and
  rollout notes.
