---
id: dynamic-profile-selection-03
title: Expose strategy in settings
status: complete
wave: 2
depends_on:
  - dynamic-profile-selection-01
plan: plan.md
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
acceptance_criteria:
  - AC-AGENTS-DYNAMIC-SELECTION-001.6
  - AC-AGENTS-DYNAMIC-SELECTION-001.8
system_design:
  - ../../specs/agents/system-design/dynamic-profile-selection-strategies.md
---

# Expose strategy in settings

Extend the shared dynamic profile editor draft, strategy control, conditional candidate weight input, save/reload behavior, and all locale catalogs. Keep preference controls visible with an explanation when the selected strategy ignores them. Use the existing desktop and phone editor state; no unrelated settings changes.

Likely files: `apps/web/components/settings/dynamic-agent-profile-editor*`, `dynamic-agent-candidate-list.tsx`, `dynamic-agent-scheduling-preferences.tsx`, `apps/web/src/locales/*/agents.json`, and focused tests.

Acceptance: strategy precedes candidate cards; weighted mode exposes validated weight per candidate; desktop and phone preserve the same draft and saved values.

UI-01 excerpt (see [plan](plan.md#ascii-ui-preview)):

```text
Selection strategy [Weighted v]
Candidates
  Codex    Base weight [2]
  Claude   Base weight [1]
```

Phone stacks the full-width strategy picker above candidate cards; each card holds its own touch-sized weight input. Copy is localized.

Verification (repo root):

```bash
(cd apps/web && pnpm run typecheck && pnpm run i18n:check)
(cd apps/web && pnpm exec vitest run components/settings/dynamic-agent-profile-editor-state.test.ts components/settings/dynamic-agent-profile-editor-draft.test.ts)
git diff --check -- apps/web/components/settings apps/web/src/locales
```

Risk: the editor may normalize omitted strategy to a visible legacy value; saving must not accidentally opt an old profile into `ordered`.

Results:

- Strategy selector is above candidates, omitted strategy remains omitted on save while displaying legacy ranked, and weighted inputs retain per-candidate values across strategy changes.
- Added save validation for integer weights 1..100 and round-trip coverage through the shared AgentProfile normalizer.
- Added 13 localized strategy/weight keys across en, pt-pt, zh-cn, zh-hk, zh-tw, ja, ko, and generated pseudo catalogs. Repaired 211 missing Korean entries across existing namespaces and added the missing Korean usage catalog so the global catalog gate could pass; corrected the existing count-bearing Task History key to plural forms in every locale.
- `pnpm run typecheck`: PASS.
- `pnpm run i18n:check`: PASS (catalogs, Trans indices, plural forms, module-scope t, punctuation, non-JSX copy).
- Focused Vitest state/draft tests: PASS, 2 files / 9 tests. Including normalizer round-trip coverage: PASS, 3 files / 34 tests.
- Desktop E2E `pnpm e2e:run --host --project chromium tests/settings/dynamic-agent-profile-card.spec.ts`: PASS, 3 tests including weighted and round-robin save/reload.
- Phone E2E `pnpm e2e:run --host --project mobile-chrome tests/settings/mobile-dynamic-agent-profile-card.spec.ts`: PASS, 3 tests including weighted save/reload, 44px weight control, and no horizontal overflow.
- `git diff --check` for D3-owned settings/locales/normalizer paths: PASS.
