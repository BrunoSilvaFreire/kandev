---
id: dynamic-profile-selection-01
title: Persist strategy configuration
status: complete
wave: 1
depends_on: []
plan: plan.md
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
acceptance_criteria:
  - AC-AGENTS-DYNAMIC-SELECTION-001.1
  - AC-AGENTS-DYNAMIC-SELECTION-001.4
  - AC-AGENTS-DYNAMIC-SELECTION-001.8
system_design:
  - ../../specs/agents/system-design/dynamic-profile-selection-strategies.md
---

# Persist strategy configuration

Add the strategy enum and candidate base weight to dynamic profile DTO/model/store, controller validation, portable configuration, and frontend wire types. NULL or missing strategy must round-trip as legacy ranking without rewriting old rows. Add replayable SQLite migrations for both columns; reject invalid values before mutation. Do not change selection or UI behavior here.

Likely files: `apps/backend/internal/agent/settings/{dto,models,store,controller}/`, dynamic profile portable-config code, `apps/web/lib/types/agent-profile.ts`. Own schema and migrations; later work orders must not edit them concurrently.

Acceptance: old rows and imports retain routing semantics; valid enum and 1..100 weight round-trip; invalid values produce field-addressable errors and no writes.

Verification (repo root):

```bash
(cd apps/backend && go test ./internal/agent/settings/...)
git diff --check -- apps/backend/internal/agent/settings apps/web/lib/types/agent-profile.ts
```

Risk: settings profile versioning replaces candidate rows, so preserve per-candidate weights on edits and default missing weights to 1.

Results: Complete. Added nullable selection_strategy and default-1 base_weight migrations with CRUD, controller validation, portable JSON/YAML round-trip, import/reconcile validation, and the optional web wire fields. Legacy rows retain NULL strategy and base weight 1. The insert placeholder alignment was corrected and regression-tested together with CLI flags and require_exact_mode.

Verification: `cd apps/backend && go test ./internal/agent/settings/...` passed; focused controller/store/portable/import tests passed; `git diff --check -- apps/backend/internal/agent/settings apps/web/lib/types/agent-profile.ts` passed.
