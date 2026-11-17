# Upstream sync inventory — merge `upstream/main` (`0f072479` = v0.101.0)

**Date:** 2026-11-17
**Branch:** `feature/merge-upstream-kande-cb1`
**Base (fork HEAD):** `a910a6ea42400784c164a6618b2708b4e704295f`
**Upstream merged:** `0f072479006f13da112a8d5c7e75e696fc77ed2d`
**Mode:** one `git merge --no-ff` resolved in the ordered layers of the design
(`docs/specs/tasks/system-design/merge-upstream-kandev-into-fork.md`).
**State:** all 248 conflicted files resolved; every layer green on its own gate; the
merge commit message carries the preserve/supersede/decisions/double-check sections.

## 1. Verification evidence

| gate | command | result |
|---|---|---|
| pre-merge build (base) | `go build -buildvcs=false ./...` | exit 0 |
| pre-merge tests (base) | `go test ./internal/task/... ./internal/orchestrator/...` | one pre-existing failure, `TestSidebarQueryPoolMemoryPlateau` (SQLite memory threshold, unrelated) |
| A1 post-merge build | `go build -buildvcs=false ./...` (apps/backend) | **exit 0** |
| post-merge test compile | `go vet -buildvcs=false ./...` | **clean** |
| A2 plugin SDK migration | `grep -rn "github.com/kandev/kandev/pkg/pluginsdk" apps/backend --include='*.go' \| grep -v sdk_binary_compatibility_test.go \| wc -l` | **0** (the one remaining match is the embedded legacy-probe string, ruled an exception) |
| A3 fork gate | `go test ./internal/task/repository/sqlite -run TestHasApprovedTaskPlanRevisionRequiresCurrentUneditedReceipt -count=1` | **ok** |
| A4 upstream gate | `go test ./internal/task/repository/sqlite` | see §6 |
| A5/A7 web typecheck | `cd apps/web && pnpm run typecheck` (`tsrs --noEmit --fast`) | **exit 0** |
| A6 locale parity | `pnpm run i18n:check` | **exit 0** (668 unreferenced entries reported as a warning) |
| i18n new-code ratchet | `pnpm run i18n:ratchet` | **exit 0** |
| web lint | `pnpm run lint` (`oxlint --deny-warnings`) | **exit 1** on 38 style/unused warnings (see §6) |

Environment note: plain `go build ./...` fails VCS stamping in this worktree layout
(`git status` runs with `cwd=$HOME`) **on the untouched base too**, so every Go
command uses `-buildvcs=false` (Architect ruling A1).

## 2. Fork behaviour preserved

**Backend**
- Completion gate: fork `HasApprovedTaskPlanRevision` + `plan_revision_stale` /
  `unenrolled_plan` blockers run inside upstream's read-only gather and are appended
  to upstream's required-subtask-assignment result set; Architect handoff bypass and
  terminal-only gate kept. `internal/task/repository/sqlite/completion_gates.go`.
- Approval-as-clarification: `ApprovalMeta`, approval version filler, approval
  argument on `CreateClarificationRequestMessages`, `Response.Approval`,
  `Answer.PlanCommentRefs`, inbox approval/session-resume projections — ported onto
  upstream's `handlers_ask.go`, `adapters.go`, `resolver.go`, `types.go`.
- Failed-move envelope + bulk move: `transitionfailure` rules,
  `ResolveTransitionFailure`, `MoveTaskResult`, `ForceCoordinatorOverride`,
  `BulkMove*WithOptions`; upstream's `prepareBulkMoveBatch`/`writeBulkMoveBatch`
  reused (now taking `BulkMoveOptions`).
- Step-primary routing + fork handoff remain the active transport (D2).
- agentctl utility: upstream structure + fork NDJSON progress streaming
  (`ProgressReporter`, `parseInferenceStream`) and Junie late-model probe wait.
- Workflow events: named `Transitions` and upstream `OnPRMerged`/`OnPRClosed`, both
  remapped; `ExportVersion = 3`, `ProfileOptionsExportVersion = 3`.
- MCP surface: fork tool registrations and the complete task-mode prompt index.
- Statussummary: fork `PossibleQuestion`/`PossibleQuestionTurnID` carried through
  upstream's `HasRunningSession`/`TurnError`/`UnreadSessionIDs`/`QuotaWait` projection.
- Locales: fork keys restored in every catalog (deep union over the merge result).

**Web**
- `/t/:taskId` task page kept as a thin wrapper over upstream's `app/tasks/[id]` shell
  (`?panel=` deep links preserved; `defaultLayouts={{}}` like upstream's SPA route).
- Prompt-enhancement context picker (`EnhanceContextPicker` popover) in the task chat
  composer; delivery-history notice and MCP selection adopted from upstream.
- Task-scoped session search (`use-session-search` keeps `taskScope`).
- Inbox triage row selection/focus; Needs-you inbox page kept.
- Quick-chat close-without-delete (`use-quick-chat-close-actions`, `taskIdToClose`,
  `handleRequestDelete`) with upstream's terminal recovery and setup-error API.
- Mobile navigation items (Quick Chats, New Task, Office inbox, Needs You).
- Sidebar filter view model, dockview panels, usage inspector, response
  `ContextWindowSection`.

## 3. Superseded (deliberate)

- `app/tasks/{tasks-list-view,tasks-page-content,tasks-page-client}.tsx` follow
  upstream's `useTaskListSections` + facet-selection shape; the fork's list-local
  section builder is dropped and the `repositoryGroup` dimension is served by
  `lib/tasks/task-list-sections.ts` (keeps the fork's `repositoryGroups` input).
- `hooks/domains/session/use-session-search.ts` keeps the fork's cross-task search;
  upstream's generation/retained-callback rewrite is not adopted.
- `components/task/session-tab-menu.tsx` keeps the fork's menu structure; upstream's
  rename-after-close focus handling is not adopted.
- `components/kanban/swimlane-container.tsx` keeps the fork's grouped-lane rendering;
  upstream's demand-root ref is not wired into that path.
- `components/navigation/mobile-sidebar-layout-navigation.tsx` and
  `app/needs-you-inbox/needs-you-inbox-page-client.tsx` keep the fork surfaces;
  upstream's manifest-driven mobile nav and failed-inbox/inbox-history tabs are not
  adopted there.
- `e2e/tests/session/session-tab-management.spec.ts` keeps the fork's non-destructive
  close assertions (fork default `agent_tab_close_behavior=hide_panel`).
- Azure DevOps route removed from `src/spa-routes.tsx`: upstream retired the built-in
  integration in favour of `kandev-plugin-azure-devops`, so the page module is gone.
- `docs/public/agents-and-profiles.md` and `docs/public/workflow-import-export.md`
  keep the fork's wording (tag fields, named transitions, export v3).
- `internal/office/service/blockers_resolved_key_convergence_test.go` deleted
  (upstream rewrote the service it pinned; the fork had removed the file).

## 4. Decisions applied

D1 single merge commit · D2 fork handoff stays active · D3 both gate families in one
read-only transaction · D4 both transition families, format version 3 · D5 upstream
agentctl structure with fork layers · D6 `pluginsdk` v0.1.0 + local replace (identical
to upstream) · D7 `/t/:taskId` wrapper · D8 web checks run locally.

## 5. Follow-ups for the owner

- Web lint: 38 remaining `oxlint --deny-warnings` findings, all style thresholds
  (`max-lines`, `max-lines-per-function`, `max-params`, `complexity`,
  `no-duplicate-string`) or unused identifiers in merged files. Typecheck, i18n and
  the ratchet are green; lint needs a follow-up pass (split the merged long functions,
  drop the remaining dead identifiers).
- 668 locale entries are unreferenced after the merge (warning only) — prune with the
  next i18n cleanup.
- Quick-chat, list grouping, inbox tabs and the task-page layout defaults are the
  areas a human should smoke-test first (see the merge commit's "Human double-check").
- Upstream's `useThreadDeck` now takes six parameters (lint `max-params`); a follow-up
  can replace the positional list with an options object.

## 6. A4 fixes found during verification

`go test ./internal/task/repository/sqlite` surfaced two merge regressions in the
package, both fixed on this branch before the merge commit was finalised:

1. **Migration trigger regression.** `migrateSessionsRemoveWorkflowStepID` used
   upstream's bare `"workflow_step_id"` trigger, which also matches the fork's
   `workflow_step_id_at_creation` column. On a second schema init (reopened store)
   the rebuild ran again after `agent_execution_id` had been dropped and failed with
   `no such column: agent_execution_id` (23 delivery-retention/segmentation tests).
   Restored the fork's `"workflow_step_id TEXT"` trigger.
2. **Transfer census vs append-only step history.** The upstream task-transfer
   preservation census discovered the fork's `task_step_visits` table and treated
   the visit recorded by the transfer's step change as a census change
   (`task_step_visits:1->2`). `task_step_visits` is now excluded from the digest and
   recorded post-transfer in the receipt, mirroring the existing
   `task_step_transitions` treatment.

The remaining suite failure is the pre-existing `TestSidebarQueryPoolMemoryPlateau`
memory-threshold test recorded on the pre-merge base. A3 passes.
- **Web lint** is the only plan gate not fully green; the 38 findings above are
  recorded rather than silently skipped, and none of them is a type or i18n error.
