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

Status: pending human approval (revision 6).

> **Revision 6 note (2026-11-25, owner decision).** The pre-merge gate is **SQLite**, not PostgreSQL:
> Kandev runs on SQLite (upstream default `database.driver`). Design §10 (PG coverage guard) was removed
> and replaced with a plain note that PostgreSQL dialect parity is optional supplementary evidence only
> (never a pass/fail criterion, never blocks merge). §7 and §8 updated to match, and §8 adds the
> `task_github_issue_cancellation_test.go` setup-timeout fix so the SQLite gate can exit 0 under `-race`.
>
> **Revision note (2026-11-24, I5 escalation).** §3 A5 splits by process boundary: agentctl enforces at
> `Manager.handlePermissionRequest`; the backend owns `git_hook_bypass_waivers` and `AppendConductEvent`,
> with an additive `PermissionDenial` response field. A1–A4, A6 and absorbed tracks are unchanged.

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

Verified at `a910a6ea42` and merge branch `e704d7346e` (2026-11-17 Spike, re-confirmed 2026-11-19):

- **Plan writes** (`internal/task/service/plan_safe_edits.go`, `plan_service.go`): `PlanService.UpdatePlan`
  runs agent writes through `guardAgentPlanWrite` (`plan_safe_edits.go:85`), checking `AgentWrite`, head
  availability, `expected_version` (`requireCurrentVersion`), append rules (`guardAgentAppend`), and
  truncation/history. It never consults approval receipts; agents can still append to an approved plan
  and only trigger `plan_revision_stale` later (`sqlite/completion_gates.go:786-799`). (C4 gap)
- **Approval receipts** (`sqlite/completion_gates.go:801-824`): `unenrolled_plan` queries
  `task_plan_approval_receipts` for `decision='approve' AND subject_edited=0` under
  `planReceiptAuthorityPredicate`. This is the sole authority A1 consults.
- **Completion evidence** (`internal/task/models/completion_gates.go:8-52`): `TaskCompletionEvidence`
  carries `Subject{Kind,ID,Revision}`, `Summary`, `Reference`. `expected_revision` is enforced on MCP
  gate writes (`internal/mcp/server/completion_gate_tools.go:452-465`; `sqlite/completion_gates.go:98,330`).
  Subject kinds include `plan_increment`, `execution`, `artifact_revision`, `github_pr_head`,
  `human_attestation`. No command/artifact/observed-result fields or read-back exist. (C2/C3/C5 gap)
- **Review findings** (`internal/task/models/models.go:3505-3627`): `TaskReviewFinding` carries
  `Severity` (`blocker`/`major`/`minor`/`nit`) and `Status` (`open`/`resolved`/`dismissed`), written via
  `publish_review_findings_kandev` (`internal/mcp/handlers/review.go:76`) and updated via
  `task.review.finding.update`. Nothing gates `step_complete` or move-to-Done on it. (C6/C7 gap)
- **`step_complete`** (`internal/mcp/handlers/handlers.go:2545-2619`): validates payload, step target,
  `launchStepID == task.WorkflowStepID`, and coordinator auth, then claims the signal without checking
  review findings. Move-to-Done checks completion criteria only.
- **Task health** (`internal/mcp/handlers/task_health.go:330-441`): exposes `sessions`, `gate`,
  `pending_questions`, `transition_failure`; no `open_items` or `conduct_events`.
- **Delegated approvals** (`internal/delegation/`, `sqlite/delegation*.go`,
  `internal/mcp/server/delegation_tools.go`, `internal/clarification/{actor,resolver}.go`): grant/revoke/
  list/reverse/answer-as-delegate tools exist; human-only boundary at `delegation/service/service.go:120-140`;
  self-approval refused in claim tx. No `check_delegation_scope` query exists.
- **Agent shell/permission path** (`internal/agentctl/server/adapter/transport/acp/normalize.go:162`
  classifies `ToolKindShellExec`; `adapter_permissions.go` handles ACP `request_permission`):
  `Manager.handlePermissionRequest` (`internal/agentctl/server/process/manager.go:4543`) is the single
  synchronous entry for every agent permission request (registered at `manager.go:3216`, before all
  auto-approve branches). agentctl is a separate HTTP server (`apps/backend/internal/agentctl/AGENTS.md`)
  with no task-DB write path. Kandev's own `--no-verify` calls (`agentctl/server/process/git.go:718`,
  `task/service/local_repository_initialization.go:223`) are internal; no guard checks agent commands for
  `--no-verify`/`--no-gpg-sign`. (C1 gap)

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
denial carrying a stable code and the offending flag, not a silent rewrite. A bounded waiver path
exists: a recorded, task-scoped waiver permits exactly one command. The waiver is itself an
append-only record in the conduct ledger (A6), so a bypass is always auditable.

**Enforcement and recording boundary (resolved 2026-11-24).** agentctl is a separate process with no
task-database write path, so the guard splits by concern:

1. **Detection + refusal (agentctl — the single synchronous choke point).**
   `Manager.handlePermissionRequest` (`manager.go:4543`) is the one function every agent permission
   request passes through, before every auto-approve branch and before the pending permission is
   surfaced. The A5 check is inserted at the top of that function: classify the request as a shell
   command (`ToolKindShellExec`, `normalize.go:162`) whose command text is a git mutation carrying
   `--no-verify` or `--no-gpg-sign`. When the predicate fires, agentctl asks the backend for an active
   waiver; if none, return a refusal `PermissionResponse` with the `Denial` field set, and report the
   refusal to the backend for recording. The predicate is narrow (git mutation + bypass flag), so the
   backend round-trip fires only on the rare bypass, never per-command.
2. **Waiver store + recording (backend — the database owner).** The backend owns the waiver table and
   `AppendConductEvent` (`sqlite/conduct_events.go:40`). agentctl reaches it through the same
   permission channel it already uses to surface pending permissions; the waiver check and the refusal
   report are two narrow additions to that channel.
3. **Defense in depth (backend event subscriber).** The backend already observes every permission
   request via the `PermissionRequestReceived` event (`agent/runtime/lifecycle/events.go:746`). A
   subscriber records `git_hook_bypass_denied` for any bypass command it observes that was not already
   recorded (idempotent by `(session_id, tool_call_id)`), so a transport that skips agentctl's
   permission policy still produces a conduct record.

Kandev's own legitimate `--no-verify` uses (`agentctl/server/process/git.go:718` dry-run push,
`task/service/local_repository_initialization.go:223` initial commit) are internal, not agent-issued,
and are exempt by caller identity (not by flag) — they never reach `handlePermissionRequest`.

**Waiver table** (idempotent `CREATE TABLE` in `base_migrations.go`; SQLite and PostgreSQL compatible,
no `rowid`/JSON/date syntax):

```sql
CREATE TABLE IF NOT EXISTS git_hook_bypass_waivers (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    flag        TEXT NOT NULL,           -- --no-verify | --no-gpg-sign
    command     TEXT NOT NULL,           -- the exact command string waived
    reason      TEXT NOT NULL,
    approved_by TEXT NOT NULL,           -- owner actor id (human-only authoring)
    created_at  TIMESTAMP NOT NULL,
    consumed_at TIMESTAMP                -- NULL until the matching command runs
);
CREATE INDEX IF NOT EXISTS idx_git_hook_bypass_waivers_task
    ON git_hook_bypass_waivers(task_id, consumed_at);
```

**Waiver authoring and consumption.** A human-only MCP tool `write_git_hook_bypass_waiver` records the
waiver; a non-human author is refused at the same human-only principal boundary as grant/revoke
(`delegation/service/service.go:120-140`). The waiver is one-shot: the first matching command consumes
it (sets `consumed_at`) and is permitted; a consumed or non-matching waiver never permits again. Both
the authoring and the consumption append conduct events (`git_hook_bypass_waived`), so
`get_task_health`'s `conduct_events` shows the full bypass chain.

**Refusal shape** (`agentctl/types/types.go:158` `PermissionResponse`; additive, non-breaking):

```go
// PermissionDenial is set when a guardrail refuses the permission. Code is a
// stable machine-readable reason; Flag names the offending flag(s).
type PermissionDenial struct {
    Code string `json:"code"`
    Flag string `json:"flag"`
}

// added to PermissionResponse:
Denial *PermissionDenial `json:"denial,omitempty"`
```

The stable code is `git_hook_bypass_denied`; `Flag` is `--no-verify` or `--no-gpg-sign`. The backend
permission-resolution response carries the same `{code, flag}` shape so agentctl maps it onto the ACP
response unchanged.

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
| git hook-bypass refusal + waiver | `Manager.handlePermissionRequest` (agentctl) + backend permission channel + `PermissionRequestReceived` subscriber | `git_hook_bypass_waivers` table in `base_migrations.go` |
| `PermissionResponse` gains `Denial` | `agentctl/types/types.go` + backend resolution response | none |

---

## 5. Failure, recovery, security, concurrency

- **A1 false positive:** error directs the agent to the right action; no data loss; humans can always
  edit and the receipt records it.
- **A2 concurrency:** `expected_revision` and read-back run inside the gate's existing transaction
  (`_txlock=immediate` on SQLite; `pg_advisory_xact_lock` on Postgres). Any mismatch fails closed with CONFLICT.
- **A3 timing:** reads open findings before claiming the step signal; deterministic at the transition
  boundary; `open_items` reads the store directly.
- **A4 read-only:** unknown actor kind, missing/expired/revoked grant, or mismatched scope/task all
  return `Allowed=false`. No write path.
- **A5 fail-closed:** agentctl refuses before any auto-approve and never strips flags silently. The
  waiver round-trip fires only on the bypass predicate; a backend outage fails closed (refuse), and the
  `PermissionRequestReceived` subscriber records any bypass observed even if a transport skips agentctl.
- **A6 append-only:** insert-only repository API, monotonic records, bounded read (default 50).

---

## 6. Alternatives rejected

- **A1 detect-after-the-fact only:** `plan_revision_stale` fires after the plan is already mutated (C4).
- **A1 separate "approved" flag on the plan:** duplicates receipt authority and can drift.
- **A3 parse free-form review documents:** invites false negatives; reuse structured `TaskReviewFinding`.
- **A5 silently strip bypass flags:** hides agent intent; refuse and require a recorded waiver.
- **A5 enforce only in backend:** backend observes `PermissionRequestReceived` asynchronously and cannot
  block auto-approved commands before execution.
- **A5 agentctl→backend callback on every command:** unnecessary; ride the existing permission channel
  only when the bypass predicate matches.
- **A6 logs only:** not queryable by the producer oversight loop; a table provides bounded durable reads.

---

## 7. Decisions still open

- **D (SQLite gate, revision 6)** is settled: Kandev runs on SQLite (upstream's default database driver,
  `database.driver` `Default: "sqlite"`), so the pre-merge gate is the SQLite-backed repository suite —
  exact command exits 0, output recorded, red run blocks merge, zero external services (no server, no
  DSN, no container). PostgreSQL is an optional backend; if a DSN happens to be available its
  dialect-parity run may be recorded as supplementary evidence, but it is never a pass/fail criterion and
  never blocks merge.
- **A3 TODO-category token for A3**: confirm the exact category string the native reviewer emits for a
  "latency TODO" finding. Default: match `Category == "todo"`; if the producer uses another token, use
  that token. This is the only non-deterministic token in the design.
- **Conduct-event retention**: no pruning is specified in this task; events accumulate. If unbounded
  growth is a concern it is a follow-up, not part of this change.
- **A5 enforcement seam confirmation**: the design pins `handlePermissionRequest` as the choke point and
  the permission channel as the recording path (verified: the handler is the single registered
  permission handler and the only pre-auto-approve entry). The Implementer confirms the command string
  is visible on the request (`Title`/`ActionType`/`ActionDetails`) at that seam and records the exact
  field it parses in the I5 evidence; if it is not, fall back to the `subproc` git-execution helpers
  rather than weakening the guard.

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
- `apps/backend/internal/agentctl/server/process/manager.go`, `manager_permission_policy.go` (A5 choke point)
- `apps/backend/internal/agentctl/types/types.go` (A5 `PermissionDenial` field)
- `apps/backend/internal/agentctl/server/adapter/transport/acp/adapter_permissions.go` (A5 refusal mapping)
- `apps/backend/internal/task/repository/sqlite/conduct_events.go`, `base_migrations.go` (A5 waiver table)
- `apps/backend/internal/mcp/handlers/agent_permissions.go` (A5 backend waiver check + refusal recording)
- `apps/backend/internal/agent/runtime/lifecycle/events.go` or its subscriber (A5 defense-in-depth recording)
- `apps/backend/internal/mcp/server/*` (A5 `write_git_hook_bypass_waiver` human-only tool)
- `apps/web/components/task/task-plan-panel.tsx` (A1 presentation)
- `apps/backend/internal/task/repository/sqlite/task_github_issue_cancellation_test.go` (I7 SQLite gate: move the 15s context timeout past `NewWithDB`/setup to match sibling `TestTaskMetadataMergeSQLiteCancellation`)

**Files NOT to touch:** `internal/notifications/*` (Track C owns it; the broker is a new package that
does not edit it), `internal/delegation/service/service.go:120-140` principal boundary (A4/A5 add a
query and a waiver tool but do not relax the human-only grant/revoke rule), the merge branch's conflict
resolutions (`docs/merge/upstream-sync-v0.101.0-inventory.md`).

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

---

## 10. PostgreSQL dialect parity (optional, not gated)

Kandev's storage is SQLite (upstream's default database driver). PostgreSQL is an optional backend, not
the one this product uses, so there is no PostgreSQL gate in this task. If a PostgreSQL DSN happens to be
available, a dialect-parity run of `internal/task/repository/sqlite` may be recorded as supplementary
evidence, but it is never a pass/fail criterion and never blocks the merge. The uncommitted PG-dialect
fix in `sqlite/step_visits.go` (drains rows before writing) is still correct to keep: PostgreSQL remains
a supported backend even though it is not gated here.
