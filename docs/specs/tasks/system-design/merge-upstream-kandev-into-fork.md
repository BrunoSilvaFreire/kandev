---
status: current
system: tasks
requirements: []
---

# Technical design — Merge upstream `kdlbs/kandev` into the fork

## 1. Goal

Merge `upstream/main` (`kdlbs/kandev`) into this fork and leave the fork on a tree that builds and
tests cleanly, with every intentional fork divergence preserved or explicitly superseded, and a
written conflict inventory. This file is the white-box contract for the implementer; the ordered
delivery plan is a separate artifact (task plan).

## 2. Verified current state

All facts below were re-verified against the repository on 2026-11-16 (not taken on faith from the spike).

| fact | value |
|---|---|
| worktree branch | `feature/merge-upstream-kande-cb1` |
| fork HEAD | `a910a6ea42400784c164a6618b2708b4e704295f` |
| `upstream/main` | `0f072479006f13da112a8d5c7e75e696fc77ed2d` = `v0.101.0` (CHANGELOG `## 0.101.0 - 2026-11-11`) |
| merge base (previous sync) | `f18fe2d9e3bafb567aff643f25356ac3ed651120` |
| ahead / behind | 38 / 759 (`git rev-list --left-right --count upstream/main...HEAD`) |
| working tree | clean; no `MERGE_HEAD` |
| Go toolchain | `go1.26.0` only at `/usr/local/go/bin/go`; non-interactive shells must `export PATH=$PATH:/usr/local/go/bin` |
| `apps/node_modules` | absent in this worktree; `pnpm install --frozen-lockfile` from `apps/` required before any web check |
| root filesystem | 97% full, 7.2 GB free — `pnpm install` may not fit (a real risk, not a theoretical one) |
| backend module | `module github.com/kandev/kandev` (fork **and** upstream keep the same module path) |
| new pluginsdk module | `module github.com/kdlbs/kandev/pluginsdk` at root `pluginsdk/` (upstream); fork still has `apps/backend/pkg/pluginsdk` in-tree |
| fork gate symbols | `HasApprovedTaskPlanRevision` (`completion_gates.go:447`), blockers `plan_revision_stale` (`:729`), `unenrolled_plan` (`:743`, `:751`) |

The conflict counts (248 conflicted files, 606 hunks; 361 hunks / 186 files after locale resolution;
102 Go files with 209 hunks; 73 web TS/TSX files with 135 hunks) are spike-measured values from the
reproducible commands in the spike report's appendix. The merge was attempted and aborted cleanly;
those numbers are trusted inputs to this design, not re-derived here.

## 3. Resolved decisions (defaults the implementer must execute)

These are the decisions the spike flagged as owner-owned. The plan surfaces them to the human for
approval with reversal costs; the defaults below are what the implementer executes unless the human
overrides one in approval.

**D1 — Merge granularity: one merge commit.** `git -c merge.renameLimit=20000 merge --no-ff --no-commit upstream/main`,
resolved in ordered layers, committed once green. The `--no-commit` index state persists in the
worktree, so the merge is resumable across sessions. (Alternative, rejected as default: four
version-pinned merges `v0.98.0 → v0.99.1 → v0.100.0 → v0.101.0` + the 41-commit tail. Same total
resolution work, but the fork precedent is a single merge commit and the completion criteria are
simpler. The human may select the slice alternative instead; the layer order below is unchanged.)

**D2 — Fork handoff vs upstream durable sessions: keep both, fork handoff stays active.** Upstream's
durable-session / `agent_delivery*` / journal / durability-barrier plumbing is merged in and made to
compile, but is **not** wired as the entry/routing transport. The fork's consolidated session handoff
(`HandoffRequest`, `move.EntryOptions.handoff`, continuation recovery) remains the active user-facing
path. Superseding it is a deliberate later project, never a merge side effect.

**D3 — Completion gate: keep both, fork blockers appended inside upstream's read-only tx.** Fork's
`HasApprovedTaskPlanRevision` + `plan_revision_stale` / `unenrolled_plan` blockers **and** upstream's
`guardRequiredSubtaskAssignmentsTx` + `readRequiredSubtaskAssignmentsTx` + `beginTaskCompletionGateRead`
(`REPEATABLE READ, READ ONLY`) all survive. The gather function is rewritten (see §5.2), not unioned
naively, so a gate read can never observe a torn plan.

**D4 — Workflow transitions: keep both event kinds.** Fork `Transitions []StepTransition` (named
agent-invoked transitions) and upstream `OnPRMerged`/`OnPRClosed` + `remapGenericStepEvents` coexist.
The import/export format emits both keys and bumps its format version (see §5.4).

**D5 — agentctl utility runtime: adopt upstream structure, re-apply fork layers.** Adopt upstream's
`runtime_observation` + managed-runtime preparation; re-apply the fork's NDJSON progress streaming
(`progress.go`, `ProgressReporter`, `inferencePromptStream`) and the Junie late-model probe wait on top.
The fork's older executor is **not** kept — keeping it would silently drop upstream's managed-runtime repair.

**D6 — Plugin SDK: track the new root module.** Migrate every `github.com/kandev/kandev/pkg/pluginsdk`
import to `github.com/kdlbs/kandev/pluginsdk` and add a local `replace` + `require` in `apps/backend/go.mod`
(see §5.1). The fork's `karto` bundling and `internal/plugins/runtime` must be re-checked against the new
SDK identity; do not pin the old in-tree SDK.

**D7 — `/t/:taskId` route: re-establish as a thin wrapper.** Upstream deleted
`apps/web/app/t/[taskId]/page.tsx`; the fork's canonical task detail route lives there. Re-establish it as
a thin wrapper over upstream's `app/tasks/[id]` shell, preserving `?panel=` deep links. (Alternative,
rejected: migrate the fork to `app/tasks/[id]` and redirect — breaks fork bookmarks and deep links.)

**D8 — Verification bar:** Go build + touched packages (mandatory); web typecheck/lint/i18n only if
`pnpm install --frozen-lockfile` fits in the remaining 7.2 GB (otherwise recorded as *blocked by disk*,
not silently skipped); Playwright out of scope; pre-commit hooks attempted, not a hard gate if
`apps/node_modules` cannot install.

## 4. Resolution layers (responsibility boundaries)

The merge is one `git merge --no-commit` resolved in ordered layers. Each layer owns a disjoint set of
files and has its own green gate. Order matters: locales are self-contained, backend must be green before
web typecheck is meaningful, and the merge commit is created only after every layer is green.

- **L1 Preparation + baseline.** Establish the environment facts; record a pre-merge `go build ./...` and
  `go test ./internal/task/... ./internal/orchestrator/...` baseline so pre-existing failures can be named
  later; decide the `pnpm install` feasibility from `df -h`.
- **L2 Locale catalogs.** 62 files / 245 hunks under `apps/web/src/locales/`. Apply the validated recursive
  three-way JSON merge (§5.5). Decision-free.
- **L3 Backend additive unions.** `pkg/websocket/actions.go`, `workflow/models/models.go`,
  `task/statussummary/model.go`, `task/models`, `task/dto`, `user/dto`, `agent/settings/dto`. Pure union
  resolutions that shrink the error surface for later files.
- **L4 Backend decision hotspots** (H1–H8 from the spike, in dependency order):
  `internal/task/repository/sqlite/completion_gates.go` (H1) → `internal/task/service/service_workflow.go` (H2)
  → `internal/orchestrator/task_operations.go` + `session_ensure/session_launch/workflow_session_target` (H3)
  → `internal/mcp/server/{server,handlers,config_handlers}.go` (H4) → `internal/agentctl/server/utility/*` (H5)
  → `internal/workflow/*` (H6) → `internal/clarification/*` (H7) → `internal/agent/settings/*` (H8).
- **L5 Backend whole-tree green.** `go build ./...`; `go test` on every package whose files conflicted;
  `bash scripts/check-agentctl-deps.sh` (the fork's dependency-graph guard is load-bearing for desktop packaging).
- **L6 Web.** Store slices (`lib/state/slices/*`, `lib/types/http*.ts`), `src/spa-routes.tsx`, the task-page
  shell and `app/t/[taskId]/page.tsx` wrapper, then components/hooks. Gate: `pnpm run typecheck`, `pnpm run lint`,
  `pnpm run i18n:check`, `pnpm run i18n:ratchet`.
- **L7 Docs, harness, inventory, merge commit.** `AGENTS.md`, `apps/web/AGENTS.md`, the four `docs/public` pages
  (`agents-and-profiles`, `automation-and-mcp`, `configuration`, `workflow-import-export`), a
  `docs/fork-evaluation.md` divergence-log row, the written conflict inventory, and the final merge commit
  message (§5.6).

## 5. Reference shapes

### 5.1 Plugin SDK import migration (exact before/after)

Before (fork, HEAD) — breaks after the merge because `apps/backend/pkg/pluginsdk` no longer exists:

```go
import "github.com/kandev/kandev/pkg/pluginsdk"
```

After (in every fork file that still carries it, including `apps/backend/cmd/plugin-fixture/{automation,executor_provider,executor_provider_test}.go` and
`apps/backend/internal/plugins/runtime/sdk_binary_compatibility_test.go`):

```go
import "github.com/kdlbs/kandev/pluginsdk"
```

`apps/backend/go.mod` gains (local dev resolves through the `replace`):

```
require github.com/kdlbs/kandev/pluginsdk v0.1.0
replace github.com/kdlbs/kandev/pluginsdk => ../../pluginsdk
```

(Match `upstream/main`'s own `apps/backend/go.mod` exactly: it requires `v0.1.0` with the local
`replace => ../../pluginsdk`. The `v0.2.1` in an earlier draft of this section was a mis-estimate —
`v0.2.1` is the newest *tag* merged into `upstream/main`, but the *module requirement* upstream actually
ships is `v0.1.0`, and the local `replace` makes the nominal require version irrelevant at build time.
The merged tree already carries `v0.1.0`; do not bump it.)

The legacy-probe fixture at `apps/backend/internal/plugins/runtime/sdk_binary_compatibility_test.go`
retains the old `github.com/kandev/kandev/pkg/pluginsdk` string **only as embedded legacy-probe data** —
the `git archive` path list and the `source := ...` string literal it writes to `legacy_probe.go` and
compiles against the archived old SDK. The file's real import block already uses the new
`github.com/kdlbs/kandev/pluginsdk` path; the embedded old-path string is the one deliberate exception
to the migration and must stay verbatim.

### 5.2 Completion-gate gather union (skeleton — the riskiest single piece, H1)

The merged `internal/task/repository/sqlite/completion_gates.go` gather function must, in order:

1. Call upstream's `beginTaskCompletionGateRead(ctx)` to open the `REPEATABLE READ, READ ONLY` transaction.
2. Inside that tx, run upstream's `guardRequiredSubtaskAssignmentsTx` / `readRequiredSubtaskAssignmentsTx`
   and append their blockers to the result set.
3. Inside the same tx, run the fork's `HasApprovedTaskPlanRevision` and append the fork blockers to the
   **same** result set — do **not** return early when a fork blocker is present.
4. Return the union. The fork blocker reason strings are verbatim and must not be reworded:
   - `plan_revision_stale: task plan was modified after criteria enrollment`
   - `unenrolled_plan: task plan is approved but completion criteria have not been enrolled`
   - `unenrolled_plan: task plan is required for scoped workflow but completion criteria have not been enrolled`
5. A single tx reads both gate families, so a plan revision and its enrolled criteria can never be observed
   torn apart.

The existing fork test at `completion_gates_test.go:635` (`TestHasApprovedTaskPlanRevisionRequiresCurrentUneditedReceipt`)
and the `plan_revision_stale` assertion near `:704` must pass unchanged after the rewrite, alongside upstream's
subtask-assignment tests.

### 5.3 agentctl utility layering (H5)

Keep upstream's `types.go`/`handler.go`/`acp_executor.go` structure as the base; re-apply the fork's
`progress.go` (`ProgressReporter`, `inferencePromptStream`) and the Junie late-model probe wait as additive
files/fields on top. Do not resurrect the fork's pre-rewrite executor.

### 5.4 Workflow import/export format (H6)

`models/export.go` and `sync_apply.go` emit **both** `transitions` (fork) and `on_pr_merged`/`on_pr_closed`
(upstream) event keys. The exporter's format version increments, so an older importer rejects the new format
rather than silently dropping one event family. The merge commit message records the version bump.

### 5.5 Locale merge policy (already validated by the spike; re-apply as-is)

Recursive three-way merge over the git index stages (`git show :1:<path>`, `:2:`, `:3:`), per key:

- key in one side only → take it;
- `ours == base` → take theirs (including deletions, so upstream renames do not leave orphan keys);
- `theirs == base` → take ours;
- both changed, same value → take it;
- both changed, different → keep fork, log for review.

Serialise with `json.dumps(obj, indent=2, ensure_ascii=False) + "\n"` (byte-for-byte matches the committed
files). One known review item: the five keys in `apps/web/src/locales/ja/executors.json` where both sides
translated the same upstream-added key — take **upstream** (newer canonical Japanese).

### 5.6 Merge commit message (mandatory sections)

The final merge commit message must contain, in order:

1. `Merge upstream/main (<sha>) into fork` summary line.
2. A **Preserved (fork)** list: every fork-only behaviour kept and where.
3. A **Superseded (deliberate)** list: every fork-only behaviour dropped, with the reason and the upstream
   replacement. Empty is acceptable only if genuinely nothing was dropped.
4. A **Decisions applied** list: D2–D8 resolutions.
5. A **Human double-check** list: anything the owner should inspect before pushing.

## 6. Failure and recovery

- **Abort is always available until the commit.** `git merge --abort` restores the clean tree at
  `a910a6ea42` with no `MERGE_HEAD`. Use it the moment a layer cannot be resolved to a green gate.
- **Never leave a half-merged tree.** The task forbids it; the last act of any non-completing session is
  either `git merge --abort` (clean abort) or a completed, green tree (clean merge).
- **Escalation triggers** (stop and return to the Architect, do not guess): a decision hotspot reveals a
  semantic fork/upstream split that contradicts a D-item default; the `pnpm install` cannot fit in disk and
  the web layer is therefore unreachable; `scripts/check-agentctl-deps.sh` fails in a way that implies a fork
  import path must change. Each escalation cites file:line evidence.
- **Pre-existing failures** are named, not hidden: a test that fails on the pre-merge baseline and on the
  merged tree is recorded as pre-existing, never "fixed" opportunistically.
- **No push, no amend, no reset of published history.** The merge commit is created locally only.

## 7. Guards

**Touch (resolve/merge) only these areas:** the files enumerated in the layers above plus the auto-merged
fallout that surfaces as compiler errors (the spike's "second resolution wave").

**Do not touch:** `~/CityscapeProjects/app`; the fork's remotes or push configuration (upstream push URL stays
`DISABLED`); any fork-only file that auto-merged cleanly and whose behaviour is already correct (no
opportunistic reformatting or renaming).

**Prohibitions:** no new dependencies; no public renames; no error-text changes (fork blocker reason strings
and user-facing copy must survive verbatim unless the plan authorizes a change); no opportunistic refactors;
no reformatting of upstream files not otherwise being changed.

## 8. Alternatives rejected

- **Rebase/cherry-pick** — replays the 248-file conflict set ~3× with unbuildable intermediates; the fork's
  history is not feature-decomposable (three aggregate "checkpoint" commits carry 571 of 919 overlapping touches).
- **Naive `ours`/`theirs` per hunk** — in `task/`, `orchestrator/`, `backendapp/`, `agent/`, upstream changed
  3–5× more lines than the fork; taking "ours" would silently drop upstream behaviour (explicitly forbidden).
- **Pinning the old in-tree SDK** (D6 alternative) — keeps `github.com/kandev/kandev/pkg/pluginsdk` alive
  against upstream's declared breaking change; rejected because the fork policy prefers clean contracts and
  the in-tree package no longer exists upstream.

## 9. Decisions left to the human

D1 (one merge vs four slices) and D2 (handoff transport adoption) are genuine owner calls; the defaults are
set above but the owner may override them at approval. All other decisions carry a strong default and are
expected to be accepted as-is.
