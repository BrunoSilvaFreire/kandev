---
id: dynamic-profile-selection-04
title: Integrate and verify routing
status: complete
wave: 3
depends_on:
  - dynamic-profile-selection-02
  - dynamic-profile-selection-03
plan: plan.md
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
acceptance_criteria:
  - AC-AGENTS-DYNAMIC-SELECTION-001.1
  - AC-AGENTS-DYNAMIC-SELECTION-001.5
  - AC-AGENTS-DYNAMIC-SELECTION-001.6
  - AC-AGENTS-DYNAMIC-SELECTION-001.7
system_design:
  - ../../specs/agents/system-design/dynamic-profile-selection-strategies.md
---

# Integrate and verify routing

Connect strategy decisions to route attempt/session diagnostics and structured logs. Verify fallback after a pre-commit rejection and policy-permitted post-commit failure, legacy behavior, weighted distribution, and phone/desktop profile editing. Update public dynamic-profile docs and `docs/fork-evaluation.md` for substantial fork divergence. Reconcile shared interfaces and record exact check results in this work order and the plan.

Likely files: route projection/logging paths under `apps/backend/internal/agent/runtime/` and `apps/backend/internal/task/`, settings E2E tests, `docs/public/`, `docs/fork-evaluation.md`.

Acceptance: route diagnostics expose actual strategy and selected ID; end-to-end editing round-trips; all three explicit strategies and legacy path pass targeted integration tests.

Verification (repo root):

```bash
(cd apps/backend && go test ./internal/agent/selection ./internal/agent/runtime/... ./internal/agent/settings/... ./internal/task/repository/sqlite/...)
(cd apps/web && pnpm run typecheck && pnpm run i18n:check)
(cd apps/web && pnpm e2e:run --project=chromium e2e/tests/settings/dynamic-agent-profile-card.spec.ts)
(cd apps/web && pnpm e2e:run --project=mobile-chrome e2e/tests/settings/mobile-dynamic-agent-profile-card.spec.ts)
python3 scripts/list-docs.py validate
python3 scripts/lint-spec-files.py --all
git diff --check
```

UI-01 is shown in the [plan](plan.md#ascii-ui-preview); verify both desktop and phone against that control order and conditional weight state.

Risk: E2E project names and commands must be confirmed against `apps/web/playwright.config.*` before execution; the current working tree has unrelated uncommitted changes, so attribute failures to changed files before expanding scope.

Results: Complete. Route decisions now persist selection strategy, source profile ID, and closed reason in both the immutable `dynamic_route_attempts` ledger and the active `dynamic_route_states` projection. Existing rows migrate with legacy-ranked defaults and their route reason backfilled. Structured logs carry logical/concrete/source profile IDs, strategy, reason, and candidate count, with no session, account, credential, prompt, or provider-error fields. Public agent/configuration docs and the fork evaluation log describe the strategy behavior and rollback boundary.

Verification:

- `cd apps/backend && go test ./internal/agent/selection ./internal/agent/runtime/... ./internal/agent/settings/... ./internal/task/repository/sqlite/...`: PASS.
- `cd apps/web && pnpm run lint`: PASS.
- `cd apps/web && pnpm run typecheck`: PASS.
- `cd apps/web && pnpm run i18n:check`: PASS (all seven real locales and pseudo catalog complete).
- Focused Vitest for Triage toolbar/panel, loaded-page and triage view, and Dynamic Profile editor state/draft: PASS, 6 files / 50 tests.
- Desktop E2E `pnpm e2e:run --host --shards 1 --project chromium tests/settings/dynamic-agent-profile-card.spec.ts tests/chat/inbox-triage-lane.spec.ts`: PASS, 4 tests including weighted strategy save/reload and Triage toolbar controls.
- Phone E2E `pnpm e2e:run --host --shards 1 --project mobile-chrome tests/settings/mobile-dynamic-agent-profile-card.spec.ts tests/chat/mobile-inbox-triage-lane.spec.ts`: PASS, 4 tests including weighted save/reload and reachable Triage toolbar controls.
- `git diff --check`: PASS.
- `python3 scripts/list-docs.py validate` and `python3 scripts/lint-spec-files.py --all`: both report the same unrelated pre-existing violation in `docs/specs/tasks/requirements/session-handoff.md:1` (`status: current`; allowed values are active/deprecated/draft). The enrolled plan already tracks this as a separate owner issue; no change was made to that spec.

User addendum: the separate Inbox Triage lane now uses the shared age, task, sort, and grouping toolbar over its loaded rows. Its default `Triage priority` sort preserves the existing priority-ranked lane order. Desktop and phone E2E coverage verifies control visibility and touch reachability.
