---
created: 2026-10-22
status: approved
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
system_design:
  - ../../specs/agents/system-design/dynamic-profile-selection-strategies.md
legacy_specs: []
---

# Implementation Plan: Dynamic Profile Selection Strategies

## Overview

Add explicit ordered, round-robin, and weighted selection to Dynamic Profiles while leaving an omitted strategy on the current legacy ranking path. Establish the wire and durable state contract first, then integrate strategy selection with the generation-fenced route, then expose it in settings. One primary implementer owns integration and plan status. The waves are dependency order; they do not authorize delegation.

## Scope

In scope: dynamic profile schema and validation, durable rotation and usage, resolver/engine integration, settings editor and localization, diagnostics, and focused end-to-end proof. Out of scope: changes to provider error policy, agent execution, or healthy-route rebalancing.

## Technical approach

1. Add `selection_strategy` and `base_weight` to settings tables with replayable migrations. Preserve NULL as legacy ranking. Update CRUD, versioned DTO, portable config, frontend types, and controller validation.
2. Add durable per-profile cursor and 24-hour usage state. Reconcile selection-state claims with route-generation commits so concurrent routes cannot advance the cursor twice or charge failed claims.
3. Add a strategy resolver under `internal/agent/selection`. Wrap the existing ranker for `legacy_ranked`; implement ordered, round-robin, and weighted candidate order. Keep hard eligibility and circuit gates in their current owners.
4. Wire the resolver into `ProfileExecutionResolver`, route-attempt reasons, projections, and bounded structured logs. Preserve explicit retry and policy-driven fallback behavior.
5. Update the dynamic profile editor and seven locale catalogs, then run a desktop/phone E2E flow.

## Compatibility matrix

| Profile shape | Strategy | Initial decision | Stored state |
| --- | --- | --- | --- |
| Existing row / import without field | `legacy_ranked` | Current quota/tag ranker | No new cursor/usage charge |
| Explicit `ordered` | Configured position | First hard-eligible candidate | No cursor/usage charge |
| Explicit `round_robin` | Last committed ID plus position | Next eligible in circular list | Per-profile cursor |
| Explicit `weighted` | Base weight divided by 1 plus recent selections | Weighted eligible sample | Per-profile 24-hour usage |

## ASCII UI preview

UI-01: Dynamic profile editor, strategy settings. Structural requirements: strategy precedes candidates; weight appears only in weighted mode; preferences explain when they apply. Labels below are illustrative and must be localized.

```text
Desktop: Dynamic profile
Selection strategy  [Weighted v]
Recent selections reduce effective weight over 24 hours.
Preferences: used by Legacy ranking only
Candidates
  Codex       Enabled    Base weight [2]
  Claude      Enabled    Base weight [1]
```

```text
Phone: Dynamic profile
Selection strategy
[Weighted                         v]
Recent selections reduce effective weight.
Candidates
  Codex
  Enabled          Base weight [2]
  Claude
  Enabled          Base weight [1]
```

## Tests

- `AC-...001.1`, `.8`: settings store/controller round-trip, legacy-row migration, portable-config tests.
- `.2` through `.5`: selection strategy unit tests and runtime integration tests covering gates, concurrency, restart, edits, fallback, and failed claims.
- `.7`: route attempt/projection and log tests using bounded fields.
- `.6`: editor state/component tests, localization checks, and E2E.

## E2E tests

Extend `apps/web/e2e/tests/settings/dynamic-agent-profile-card.spec.ts` and its mobile counterpart to create/edit each strategy, verify weighted-only controls, reload, and confirm the saved selection. A backend integration test proves actual selection distribution; browser tests need not start three real providers.

## Work orders

- [x] [Task 01: Persist strategy configuration](task-01-profile-contract.md)
- [x] [Task 02: Implement durable selection strategies](task-02-selection-runtime.md)
- [x] [Task 03: Expose strategy in settings](task-03-settings-editor.md)
- [x] [Task 04: Integrate and verify routing](task-04-integration.md)

Tasks 02 and 03 depend on 01. Task 04 depends on both. Tasks 02 and 03 may proceed independently only if their actual write sets stay disjoint; the primary implementer owns shared schema and integration.

## Verification results

All four work orders are complete. The integrated D4 backend gate, web lint/typecheck/i18n checks, focused tests, and desktop/phone E2E passed. The docs validators still report the separately tracked `session-handoff.md` status violation; see Task 04 results for exact output.
