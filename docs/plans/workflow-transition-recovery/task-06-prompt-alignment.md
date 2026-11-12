---
id: "06-prompt-alignment"
title: "Prompt alignment"
status: done
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-BATCH-002
acceptance_criteria:
  - AC-TASKS-BATCH-002.3
system_design:
  - ../../specs/tasks/system-design/role-pipeline-batched-implementation.md
---

# Task 06: Prompt alignment

## Summary

Align the Role Pipeline prompts with the coordinator authority contract so that
only the coordinator session is instructed to call `step_complete_kandev`, and
the `request_exploration` spike and spawned workers are given a correct return
path that does not ask a non-coordinator to signal.

## In scope

- Update `docs/examples/role-pipeline.workflow.yml` and
  `scripts/update-live-role-pipeline.py` (kept byte-parallel).
- Correct the `request_exploration` transition instructions and the worker
  packet instructions so non-coordinators report instead of signaling.
- Apply the same change to any live workflow prompt through the guarded updater.

## Out of scope

- Backend authority enforcement (Tasks 01-02).

## Acceptance

- No prompt instructs a spawned worker or the request-exploration spike to call
  `step_complete_kandev`; the coordinator-only signal instruction is preserved.

## Verification

```bash
python3 scripts/update-live-role-pipeline.py --check
(cd apps/backend && go test ./internal/workflow/... -count=1)
```

## Files likely touched

- `docs/examples/role-pipeline.workflow.yml`
- `scripts/update-live-role-pipeline.py`

## Dependencies

None.

## Risks

- Live workflow prompts must not overwrite a user-edited prompt; use the guarded
  updater.

## Parallelism

`sequential`

## Inputs

- `docs/examples/role-pipeline.workflow.yml` (Spike, Architect, Implement prompts
  and `request_exploration` transition instructions).

## Results

Pending.
