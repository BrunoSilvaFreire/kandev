---
id: "03-human-attestation-evidence"
title: "Human attestation evidence"
status: done
wave: 1
depends_on: []
plan: "plan.md"
requirements:
  - REQ-TASKS-GATE-RECOVERY-002
acceptance_criteria:
  - AC-TASKS-GATE-RECOVERY-002.1
  - AC-TASKS-GATE-RECOVERY-002.2
  - AC-TASKS-GATE-RECOVERY-002.3
  - AC-TASKS-GATE-RECOVERY-002.4
system_design:
  - ../../specs/tasks/system-design/completion-gate-human-recovery.md
---

# Task 03: Human attestation evidence

## Summary

Add a `human_attestation` evidence subject that lets an authenticated human mark
a criterion met with a reason, without a revisioned external source. The subject
is always current, and only a human actor can record it.

## In scope

- `TaskCompletionEvidenceHumanAttestation` constant and model acceptance.
- `validEvidenceSubject` and `evidenceSubjectCurrentTx` treat the kind as always
  current.
- `VerifyTaskCompletionCriterion` rejects a non-human actor for this kind and
  records the human identity plus reason as the evidence summary.

## Out of scope

- The panel UI (Task 04) and the MCP approval request (Task 05).

## Acceptance

- A human can verify a criterion with a `human_attestation` plus reason; the
  record survives task updates and moves.
- An agent or plugin cannot record a `human_attestation` verification.

## Verification

```bash
(cd apps/backend && go test ./internal/task/repository/sqlite -run 'Completion' -count=1)
(cd apps/backend && go test ./internal/task/service -run 'Completion' -count=1)
```

## Files likely touched

- `apps/backend/internal/task/models/completion_gates.go`
- `apps/backend/internal/task/repository/sqlite/completion_gates.go`
- `apps/backend/internal/task/service/completion_gates.go`
- `apps/backend/internal/task/repository/sqlite/completion_gates_test.go`
- `apps/backend/internal/task/service/completion_gates_test.go`

## Dependencies

None.

## Risks

- The actor-kind gate must be enforced at the service boundary, not only in the
  panel, so the resolver in Task 05 cannot be bypassed.

## Parallelism

`sequential`

## Inputs

- `docs/specs/tasks/system-design/completion-gate-human-recovery.md`
  ("Human attestation evidence subject").
- `apps/backend/internal/task/repository/sqlite/completion_gates.go`
  (`evidenceSubjectCurrentTx`, `validEvidenceSubject`).

## Results

Pending.
