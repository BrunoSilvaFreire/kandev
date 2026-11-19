---
status: draft
system: tasks
requirements: []
---

# Trustworthy agent operating model — technical design

Owner: Kandev agent operating model. Task absorbs three in-flight tracks (delegated approvals,
MCP task-state notifications, upstream merge) plus a new conduct-guardrails track. This document
is the white-box contract for the *new code* the Implementer writes; it does not restate the
existing designs for the absorbed tracks (see "Relationship to absorbed work").

Status: pending human approval.

---

## 1. Scope and relationship to absorbed work

Four workstreams land onto one base. Three of them already have design documents and their code
already exists (uncommitted or on a branch). This design adds only the **Track A conduct
guardrails** (new code) and the **integration mechanics** (custody, base adoption, porting order —
which belong in the plan, not here). The table below fixes what is already built vs. what is new.

| Track | Already built (adopt & verify) | New code (this design) |
|---|---|---|
| B — delegated approvals | 67 files uncommitted in the main checkout; design `docs/specs/auth/system-design/delegated-approval-authority.md`, `docs/specs/tasks/system-design/approval-requests.md` | none; `check_delegation_scope` is Track A (A4) |
| C — MCP task-state resources | 27 files uncommitted in `~/.kandev-service/tasks/mcp-push-task-notifi_eclrctya/kandev`; design `docs/specs/tasks/system-design/mcp-task-state-resources.md` | none |
| D — upstream merge | committed on `feature/merge-upstream-kande-cb1` (merge `747c5eeaea` + 5 fix commits, head `e704d7346e`); design `docs/specs/tasks/system-design/merge-upstream-kandev-into-fork.md`, inventory `docs/merge/upstream-sync-v0.101.0-inventory.md` | none |
| A — conduct guardrails | none | A1–A6 below |

The mandate's acceptance surface is the seven conduct findings C1–C7 recorded in the task brief.
Each guardrail A1–A6 names the finding(s) it closes.

---

## 2. Current architecture (verified against the repository)

The following was verified in the working tree at `a910a6ea42` and the merge branch at
`e704d7346e` on 2026-11-17 (Spike) and re-confirmed on 2026-11-19.

**Plan writes** (`internal/task/service/plan_safe_edits.go`, `plan_service.go`):
`PlanService.UpdatePlan` runs every agent write through `guardAgentPlanWrite` (`plan_safe_edits.go:85`).
The guard enforces, in order: agent-write marker (`AgentWrite`), head availability, `expected_version`
parity with `head.WriteVersion` (`requireCurrentVersion`), append-mode rules (`guardAgentAppend`),
truncation detection, and revision-history verification for intentional reductions. **It never
consults an approval receipt.** A plan that has been approved and enrolled can still be appended to by
an agent; the gate only reports `plan_revision_stale` afterwards
(`internal/task/repository/sqlite/completion_gates.go:786-799`). This is the C4 gap.

**Approval receipts exist** (`internal/task/repository/sqlite/completion_gates.go:801-824`): the
`unenrolled_plan` blocker queries `task_plan_approval_receipts` for `decision='approve' AND
subject_edited=0` under `planReceiptAuthorityPredicate`. This is the source of truth for "a human
approved this plan revision" and must be the *only* authority A1 consults.

**Completion evidence** (`internal/task/models/completion_gates.go:8-52`):
`TaskCompletionEvidence` carries `Subject{Kind,ID,Revision}`, `Summary`, `Reference`. `expected_revision`
is required on MCP gate writes and conflicts are rejected
(`internal/mcp/server/completion_gate_tools.go:452-465`; `sqlite/completion_gates.go:98,330`). The
subject kind set already includes `plan_increment`, `execution`, `artifact_revision`, `github_pr_head`,
`human_attestation`. There is **no command/artifact/observed-result field** and no read-back after
write. This is the C2/C3/C5 gap (partially closed: C3's `expected_revision` is already enforced).

**Review findings** (`internal/task/models/models.go:3505-3627`):
`TaskReviewFinding` carries `Severity ReviewSeverity` (`blocker`/`major`/`minor`/`nit`) and
`Status ReviewFindingStatus` (`open`/`resolved`/`dismissed`), written via
`publish_review_findings_kandev` (`internal/mcp/handlers/review.go:76`) and mutated via
`task.review.finding.update`. This is a machine-readable open-items store **today**, but nothing
gates `step_complete` or move-to-Done on it. This is the C6/C7 gap.

**`step_complete`** (`internal/mcp/handlers/handlers.go:2545-2619`): validates payload, resolves the
step target, checks `launchStepID == task.WorkflowStepID`, authorizes the coordinator, then claims the
signal. It reads no review findings and no documents. Move-to-Done is gated only by completion criteria.

**Task health** (`internal/mcp/handlers/task_health.go:330-441`): `taskHealthResponse` exposes
`sessions`, `gate`, `pending_questions`, `transition_failure`. There is no `open_items` field, no
conduct-events field.

**Delegated approvals** (`internal/delegation/`, `sqlite/delegation*.go`,
`internal/mcp/server/delegation_tools.go`, `internal/clarification/{actor,resolver}.go`):
grant/revoke/list/reverse/answer-as-delegate tools exist and are flag- and surface-gated; the human-only
principal boundary is `internal/delegation/service/service.go:120-140`; self-approval is refused in the
claim transaction. There is **no `check_delegation_scope`** query surface (verified: zero matches).

**Agent shell/permission path** (`internal/agentctl/server/adapter/transport/acp/normalize.go:162`
classifies `ToolKindShellExec`; `adapter_permissions.go` is the ACP `request_permission` path). Kandev's
*own* git invocations use `--no-verify` (`internal/agentctl/server/process/git.go:686` dry-run push,
`internal/task/service/local_repository_initialization.go:223` initial commit), but no code inspects
agent-issued commands for `--no-verify`/`--no-gpg-sign`. This is the C1 gap.

---

## 3. Track A design (the new code)

### A1 — Approved plans are immutable to agent writes

**Behavior.** An agent may create a new plan, and may edit a plan that has never been approved. Once a
human approves a plan revision (an `approve` receipt exists with `subject_edited=0` under
`planReceiptAuthorityPredicate`), the plan head is immutable to agent writes. Any agent `update` /
`append` / `edit` that would change the approved head is refused with a new, stable error; the agent is
directed to write status/results to a task document (`write_task_document_kandev`) and, if the plan
itself must change, to produce a new revision through the normal approval path
(`update_task_plan_kandev` with `new_revision=true`).

**Responsibility boundary.** The immutability check lives in `PlanService.guardAgentPlanWrite`, after
the head is read and before any write, so every agent plan-write path (replace, append, exact edit) is
covered in one place. Human (non-`AgentWrite`) writes are unaffected — humans go through approval, and
the receipt records their decision.

**Source of truth.** Reuse the receipt authority already consulted by the gate. The guard asks the
repository "does an unedited `approve` receipt exist for this task whose authority covers the current
head?" using the same `planReceiptAuthorityPredicate` the gate uses. It must not reimplement or cache a
second notion of "approved". The read is a cheap, single bounded query.

**New error shape** (extends the `PlanSafetyError` family in `plan_safe_edits.go`):

```go
// PlanErrorApprovedImmutable reports that the plan head is a human-approved
// revision and cannot be changed by an agent write.
PlanErrorApprovedImmutable = "plan_approved_immutable"

ErrPlanApprovedImmutable = errors.New("approved plan is immutable to agent writes")
```

The returned `PlanSafetyError` carries `Code: plan_approved_immutable`,
`CurrentVersion: head.WriteVersion`, `Message: "Plan was not changed because this revision was
approved. Write status or results to a task document, or request a new plan revision through
approval."`, `NextAction: "Use write_task_document_kandev for notes/results; use
update_task_plan_kandev(new_revision=true) for a genuine plan change."`.

**UI.** `apps/web/components/task/task-plan-panel.tsx:263` currently sets `readOnly={state.isLoading}`.
Add an approval badge/read-only state driven by the gate's `PlanRevisionID`/`PlanWriteVersion` so the
panel reflects that the head is approved. This is presentational; the enforcement is backend-only.

### A2 — Structured evidence, "not run" cannot satisfy, read-back

**Behavior.** Completion evidence becomes a structured four-part record, not free text. A criterion can
be verified only with evidence that names what was run, where the result lives, and what was observed.
An evidence record whose observed outcome is "not run" (or whose command and artifact are both empty)
is rejected at write time. `expected_revision` remains required (already enforced). After every gate
write, the service reads back the persisted row and returns a conflict if it does not equal what was
written.

**Model change** (`internal/task/models/completion_gates.go`):

```go
// EvidenceOutcome is the observed result of running the evidence command.
type EvidenceOutcome string

const (
    EvidenceOutcomePass    EvidenceOutcome = "pass"
    EvidenceOutcomeFail    EvidenceOutcome = "fail"
    EvidenceOutcomeNotRun  EvidenceOutcome = "not_run" // rejected: cannot satisfy a criterion
)

type TaskCompletionEvidence struct {
    Subject        TaskCompletionEvidenceSubject `json:"subject"`
    Summary        string                        `json:"summary,omitempty"`
    Reference      string                        `json:"reference,omitempty"`
    Command        string                        `json:"command,omitempty"`        // exact command run
    Artifact       string                        `json:"artifact,omitempty"`       // path/URL to log, test output, PR
    ObservedResult string                        `json:"observed_result,omitempty"` // what the command produced
    Outcome        EvidenceOutcome               `json:"outcome,omitempty"`
}
```

**Validation invariant** (enforced in the gate write path, MCP and service both): a write that sets
`Outcome == EvidenceOutcomeNotRun`, or that sets neither `Command` nor `Artifact`, is rejected with a
`validation` error before persistence. `human_attestation` subject kind may omit `Command`/`Artifact`
but must still carry an `Outcome != not_run` and a `Summary`.

**Read-back invariant**: the write path re-reads the persisted criterion row within the same transaction
and compares `Evidence` field-for-field; any mismatch returns the existing CONFLICT error (the
`current.Revision != change.ExpectedRevision` family at `sqlite/completion_gates.go:98,330` is extended
to include evidence read-back). This closes C5 (a criterion recorded as verified whose evidence says
"not run") at write time rather than at review time.

### A3 — Open review items block completion; machine-readable `open_items`

**Behavior.** `step_complete` and the move-to-Done transition refuse to proceed while the task has at
least one open review finding that is a blocker or major (or a documented TODO category). The task
health response exposes a machine-readable `open_items` list so the producer/owner can see exactly what
is blocking without reading a document.

**Source of truth.** The existing `TaskReviewFinding` store (`status == open`). No new convention is
invented; the documents stay free-form and are not parsed. The gate reads open findings directly.

**Blocking predicate.** `status == ReviewFindingOpen` AND (`Severity in {ReviewSeverityBlocker,
ReviewSeverityMajor}` OR `Category == "todo"`). The exact TODO category string is confirmed against the
native review producer during implementation; if the producer uses a different token, match that token.

**Health shape** (`internal/mcp/handlers/task_health.go`):

```go
type taskHealthOpenItem struct {
    FindingID    string `json:"finding_id"`
    Severity     string `json:"severity"`   // blocker | major
    Title        string `json:"title"`
    FilePath     string `json:"file_path,omitempty"`
    Category     string `json:"category,omitempty"`
    RunID        string `json:"run_id,omitempty"`
}

// added to taskHealthResponse:
OpenItems []taskHealthOpenItem `json:"open_items,omitempty"`
```

**Gate integration.** `handleStepComplete` (`handlers.go:2545`) gains a check after coordinator
authorization and before `claimStepCompletionSignal`: if the task has any blocking open finding, return
a `validation` error naming the count and first finding; no signal is recorded. The move-to-Done
transition path (criteria gate) gains the same check so a task cannot reach Done with open blockers.
`get_task_completion_gate` response also exposes `open_items` for parity.

### A4 — `check_delegation_scope`

**Behavior.** A new query surface answers "may this actor perform this action on this subject under an
active, unexpired, scope-matching delegation grant." It is read-only; it records nothing. It is the
single point the producer/secretary paths (and any future caller) consult before acting on the owner's
behalf.

**Shape** (`internal/delegation/service/`):

```go
type CheckDelegationScopeRequest struct {
    ActorKind string // producer | secretary | agent_profile
    ActorID   string // profile ID for agent_profile; owner ID otherwise
    Subject   string // normalized closed-subject entry (delegation/policy.go NormalizeSubjects)
    Action    string // grant | revoke | approve | reverse | list | decide
    TaskID    string // scope target; empty means workspace-wide scope
}

type CheckDelegationScopeResult struct {
    Allowed   bool      `json:"allowed"`
    GrantID   string    `json:"grant_id,omitempty"`
    ExpiresAt time.Time `json:"expires_at,omitempty"`
    Scope     []string  `json:"scope,omitempty"`
}

func (s *Service) CheckDelegationScope(ctx context.Context, req CheckDelegationScopeRequest) (CheckDelegationScopeResult, error)
```

**Rules.** `Allowed` is true only when: (a) there is a grant for `ActorID` whose `Scope` contains
`Subject` (post-normalization), (b) `ExpiresAt` is in the future, (c) the grant is not revoked, and (d)
the grant's task scope matches `TaskID` (a task-scoped grant does not cover a different task; a
workspace-scoped grant covers the task only if the task belongs to that workspace). A revoked or expired
grant yields `Allowed=false` with no error. `ActorKind` must be a known kind; unknown kind fails closed
(`Allowed=false`).

**Reuse.** `NormalizeSubjects`/`NormalizePolicy`/`Validate` (`delegation/policy.go:33-183`) are reused
for `Subject` normalization and scope matching. The ledger read uses the existing delegation repository
query path, not a new table.

### A5 — Block `--no-verify` / `--no-gpg-sign`, with a recorded waiver

**Behavior.** An agent-issued shell command that includes `git commit` (or any Kandev-classified git
mutation) with `--no-verify` or `--no-gpg-sign` is refused by default. The refusal is a permission
denial, not a silent rewrite. A bounded waiver path exists: a recorded, task-scoped waiver (the "I
acknowledge I am bypassing hooks" record) permits it. The waiver is itself an append-only record in the
conduct ledger (A6), so a bypass is always auditable.

**Interception point.** There is no single command choke point (agents run shell in their own
runtimes). The design intercepts at the two places Kandev already observes agent intent:

1. The ACP permission path (`internal/agentctl/server/adapter/.../adapter_permissions.go`), for shell
   tool calls classified `ToolKindShellExec` (`normalize.go:162`), before `request_permission` grants
   execution. Parse the command for a git mutation (`git commit`) plus `--no-verify` or `--no-gpg-sign`.
2. Kandev's own classified git execution helpers (`internal/common/subproc`), as defense in depth for
   any git path that bypasses the ACP permission path. Note: Kandev's legitimate dry-run push
   (`agentctl/server/process/git.go:686`) and initial commit
   (`task/service/local_repository_initialization.go:223`) are internal, not agent-issued, and are
   exempt by caller identity (not by flag).

**Refusal shape**: the permission denial carries a stable code `git_hook_bypass_denied` and the exact
offending flag(s), plus the waiver prompt. A waiver request is recorded as a conduct event
(`kind = git_hook_bypass_waived`) and permits that one command; it does not disable future checks.

### A6 — Append-only conduct ledger surfaced in health and the producer digest

**Behavior.** Every guardrail violation *attempt* that is refused (A1 immutable-plan write, A2
not-run/conflict evidence, A3 open-items block, A4 out-of-scope action, A5 hook bypass) is recorded as
an append-only conduct event. Events are readable from `get_task_health` and the producer digest, so the
oversight loop sees refusals without reading documents.

**Schema** (new table; SQLite and PostgreSQL compatible, no `rowid`/JSON/date syntax):

```sql
CREATE TABLE IF NOT EXISTS conduct_events (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    rule        TEXT NOT NULL,          -- A1 | A2 | A3 | A4 | A5
    kind        TEXT NOT NULL,          -- closed set below
    actor       TEXT NOT NULL,          -- agent profile id or session id
    detail      TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMP NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_conduct_events_task ON conduct_events(task_id, created_at);
```

`kind` is a closed set: `plan_immutable_violation`, `evidence_not_run`, `evidence_conflict`,
`gate_write_missing_revision`, `open_items_block`, `delegation_scope_denied`, `git_hook_bypass_denied`,
`git_hook_bypass_waived`. The migration is an idempotent `ADD` in `base_migrations.go` (not a
`CREATE TABLE` edit alone — see the backend migration rule).

**Write path.** Append-only: the repository exposes `AppendConductEvent` (insert only); no update or
delete method exists. Events are written by the same code that performs the refusal, so the refusal and
its record are atomic with the guarded operation where possible (same transaction where the refusal
happens inside a repository call; otherwise fire-and-log after a successful refusal, never before).

**Read path.** `task_health.go` adds `ConductEvents []taskHealthConductEvent` (bounded, newest first,
default 50) to the response. The producer digest reuses the same repository read. No task, agent, or
session identifier is ever a metric label; if metrics are added, labels are the closed `rule`/`kind`
sets only.

---

## 4. Data, API and state changes (summary)

| Change | Surface | Migration |
|---|---|---|
| `TaskCompletionEvidence` gains `Command`/`Artifact`/`ObservedResult`/`Outcome` | model + MCP gate tools + service | evidence is stored through the existing evidence path; add a migration only if column-stored |
| `conduct_events` table | new repository + model + health + digest | idempotent `CREATE TABLE`/`ADD` in `base_migrations.go` + index |
| `task_health` response gains `open_items` and `conduct_events` | WS handler | none |
| plan guard gains approval-receipt check | `plan_safe_edits.go` | none (reuses `task_plan_approval_receipts`) |
| `check_delegation_scope` query | `delegation/service` | none |
| step_complete / move-to-Done gain open-items gate | `handlers.go` + gate service | none |
| git hook-bypass refusal + waiver | ACP permission path + `subproc` | none |

---

## 5. Failure, recovery, security, concurrency

- **A1 false positive (guard refuses a legitimate agent write to an approved plan).** The error tells
  the agent the correct next action; no data is lost. Reversibility: a human can always edit, and the
  receipt records it. No new failure mode that corrupts state.
- **A2 read-back and `expected_revision` are both concurrency guards.** They run inside the existing
  transaction/`_txlock=immediate` admission (SQLite) or `pg_advisory_xact_lock` (Postgres) the gate
  already uses; no new locking is introduced. A read-back mismatch fails closed (conflict, no write).
- **A3 reads open findings before the step signal claim.** A finding that opens between the check and
  the claim is caught on the next gate read; the check is best-effort per signal but deterministic at
  the transition boundary. The health `open_items` list is always current because it reads the store
  directly.
- **A4 is read-only and fails closed.** Unknown actor kind, missing grant, expired grant, revoked grant,
  wrong scope, wrong task: all `Allowed=false`. No new write path, so no new persistence risk.
- **A5 waiver is the only bypass, and it is recorded.** If the ACP permission path is bypassed by a
  future transport, the `subproc` defense-in-depth still fires for Kandev-classified git mutations. The
  refusal is a denial, never a silent flag strip, so an agent cannot be silently coerced into a
  hook-bypassing commit.
- **A6 is append-only with no mutation API.** Events are monotonic and cannot be edited, so the audit
  chain is tamper-evident within the database's own integrity. Writes are small; the read is bounded.

---

## 6. Alternatives rejected

- **A1: detect-after-the-fact only (status quo).** Rejected: `plan_revision_stale` reports the violation
  after the write already changed the plan; C4 showed this strands tasks. Prevention at the guard is
  strictly stronger and costs one bounded query.
- **A1: a separate "approved" flag on the plan.** Rejected: duplicates the receipt authority and can
  drift. The receipt predicate is the single source of truth.
- **A3: parse free-form documents for BLOCKER/TODO.** Rejected: documents are free-form by design and
  parsing invites false negatives. The `TaskReviewFinding` store is already structured and already
  written by the reviewer; reuse it.
- **A5: strip the flags silently.** Rejected: silently rewriting an agent's command hides intent and
  produces a commit the agent did not ask for. Refuse and require a recorded waiver.
- **A6: conduct events as logs only.** Rejected: logs are not queryable by the producer loop. A table
  makes the digest and health reads bounded and durable.

---

## 7. Decisions still open

- **D (PG gate)** is settled: provision local PostgreSQL and run the gated delegation suite; it is a
  mandatory pre-merge gate the owner executes (see plan). The exact DSN is supplied by the owner at run
  time.
- **A5 TODO-category token for A3**: confirm the exact category string the native reviewer emits for a
  "latency TODO" finding. Default: match `Category == "todo"`; if the producer uses another token, use
  that token. This is the only non-deterministic token in the design.
- **Conduct-event retention**: no pruning is specified in this task; events accumulate. If unbounded
  growth is a concern it is a follow-up, not part of this change.

---

## 8. Guards

**Files to touch (Track A):**
- `apps/backend/internal/task/service/plan_safe_edits.go`, `plan_service.go` (A1)
- `apps/backend/internal/task/models/completion_gates.go` (A2)
- `apps/backend/internal/task/repository/sqlite/completion_gates.go`, `base_migrations.go` (A2 read-back, A6 table)
- `apps/backend/internal/mcp/server/completion_gate_tools.go`, `apps/backend/internal/mcp/handlers/completion_gate*.go` (A2 validation)
- `apps/backend/internal/mcp/handlers/task_health.go` (A3 open_items, A6 conduct events)
- `apps/backend/internal/mcp/handlers/handlers.go` (A3 step_complete gate)
- `apps/backend/internal/delegation/service/*.go`, `policy.go` (A4)
- `apps/backend/internal/agentctl/server/adapter/transport/acp/adapter_permissions.go` (A5)
- `apps/backend/internal/common/subproc` (A5 defense in depth)
- `apps/web/components/task/task-plan-panel.tsx` (A1 presentation)

**Files NOT to touch:** `internal/notifications/*` (Track C owns it; the broker is a new package that
does not edit it), `internal/delegation/service/service.go:120-140` principal boundary (A4 adds a query,
does not relax the human-only grant/revoke rule), the merge branch's conflict resolutions
(`docs/merge/upstream-sync-v0.101.0-inventory.md`).

**Prohibitions:** no new third-party dependencies; no public renames; no opportunistic refactors of the
absorbed tracks; no error-text changes to existing stable errors (add new codes, do not reword old
ones); do not relax the self-approval refusal in `delegation_claim_tx.go`; do not change the merge
branch history (the five fix commits stay separate; the branch is not force-pushed).

---

## 9. Hardest piece — A1 approval-receipt guard (skeleton)

The riskiest piece is A1: getting the "is this head approved" predicate exactly right against the
receipt authority, so the guard refuses agent writes to an approved head and nothing else.

```go
// approvedHead reports whether the current plan head is a human-approved
// revision. It reuses the gate's receipt authority predicate so "approved"
// has exactly one meaning across the codebase.
func (s *PlanService) approvedHead(ctx context.Context, taskID string, head *models.TaskPlan) (bool, error) {
    // 1. Ask the repository: count unedited approve receipts for taskID whose
    //    authority covers head.WriteVersion, using planReceiptAuthorityPredicate.
    // 2. If zero, return (false, nil) — a never-approved plan stays editable.
    // 3. If one or more, return (true, nil) — the head is approved and immutable
    //    to agent writes. On any read error, return (false, err) and let the
    //    guard fail closed (refuse the write) rather than allow it.
}

// In guardAgentPlanWrite, after the head is confirmed present and non-append
// version checks would otherwise pass:
if req.AgentWrite && headState == planHeadFound {
    approved, err := s.approvedHead(ctx, req.TaskID, head)
    if err != nil {
        return req, s.headUnavailableError(req.TaskID, err) // fail closed
    }
    if approved {
        return req, s.approvedImmutableError(req.TaskID, head.WriteVersion)
    }
}
```

The append path (`guardAgentAppend`) and the exact-edit path both route through the same check; a
`PlanErrorApprovedImmutable` refusal is also recorded as a conduct event (`kind =
plan_immutable_violation`, A6) so an agent probing the guard is visible to the overseer.
