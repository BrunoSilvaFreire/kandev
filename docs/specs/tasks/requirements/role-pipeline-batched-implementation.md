---
status: draft
system: tasks
created: 2026-10-13
owners:
  - kandev
---

# Role Pipeline Batched Implementation Requirements

## Problem

Role Pipeline plans use increments to track delivery and prevent premature task completion. Its instructions currently lead one Implementer through increments in order and attach verification commands to each work order. Repeating a broad suite after each independent increment adds latency without testing their integrated result. The plan-increment completion gate must continue to protect the terminal transition.

## Requirements

### REQ-TASKS-BATCH-001: Dependency-aware plan

- **AC-TASKS-BATCH-001.1:** The Architect identifies each increment's result, prerequisites, likely owned files and shared contracts, acceptance criteria, focused checks, and integration work in a directed acyclic dependency graph.
- **AC-TASKS-BATCH-001.2:** The Architect names execution batches containing only ready, independent increments whose write ownership does not conflict. A foundational contract is established before dependent work. The plan explains when concurrency has no benefit.
- **AC-TASKS-BATCH-001.3:** The approved plan includes complete worker packets and an explicit combined validation command set, including the full required suite before Implement completion.

### REQ-TASKS-BATCH-002: Controlled implementation coordination

- **AC-TASKS-BATCH-002.1:** Parallel implementation requires explicit user authorization for delegation. The coordinator selects native workers only when the active provider and Kandev expose start, scoped context, observable terminal state, cancellation, and recovery; otherwise it selects Kandev worker sessions when their controls are available, or runs sequentially.
- **AC-TASKS-BATCH-002.2:** Every worker has one increment and bounded file ownership. The coordinator alone owns plan edits, integration, combined validation, and the Implement step completion signal.
- **AC-TASKS-BATCH-002.3:** Kandev prevents a sibling worker from completing or moving the Implement step and provides a task-scoped way to cancel a specific worker session without stopping the coordinator or other workers.
- **AC-TASKS-BATCH-002.4:** Worker identity, assignment, state, result, and failure remain recoverable after coordinator or backend restart. Unknown or unreported outcomes are never treated as success.
- **AC-TASKS-BATCH-002.5:** A workflow-routed replacement session can take over completion authority for the same step visit when the previous coordinator is no longer the active step owner. The transfer is durable and rejects spawned workers, stale turns, and unrelated sessions; the replacement can complete the step without a manual move.
- **AC-TASKS-BATCH-002.6:** When a signal-gated step's coordinator claim is unset, a non-spawned session that is the step's selected owner can atomically claim the coordinator and signal or exit the step; a spawned worker or unrelated session cannot. This recovers a task entered by a path that never established a claim without letting a worker seize completion authority.
- **AC-TASKS-BATCH-002.7:** Creating or starting a task directly in a signal-gated step establishes the coordinator claim for the non-spawned session that starts the step, before any turn begins, so the step owner can signal completion without a separate manual move.

### REQ-TASKS-BATCH-003: Batched validation and review

- **AC-TASKS-BATCH-003.1:** Workers run focused checks relevant to their increment. After every completed batch, the coordinator integrates its results and runs the planned combined checks; the full required suite runs on the final integrated result and again after any fixes that invalidate it.
- **AC-TASKS-BATCH-003.2:** The coordinator attributes validation failures to increments, shared contracts, or integration; independent fixes may form another authorized batch. Implementation, validation, and fixes remain in the same Implement step.
- **AC-TASKS-BATCH-003.3:** Review verifies each enrolled increment against the integrated diff and evidence. Existing plan-revision binding, partial Review passes, and terminal completion gating remain authoritative.
