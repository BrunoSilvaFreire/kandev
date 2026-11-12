---
status: draft
system: tasks
requirements:
  - REQ-TASKS-COMPLETION-002
  - REQ-TASKS-WORKFLOW-MOVE-PREVIEW-001
updated: 2026-10-22
---

# Explicit move adoption of a completion follow-up session

Status: draft

## Current contract and incident

The workflow step's `profile_session_start_policy=reuse` selects a nonterminal task session for the destination profile. Selection in `internal/orchestrator/workflow_move_preview.go` excludes every session whose metadata carries `completion_follow_up`. The marker protects conversational work on a completed or retired session from automatic workflow ownership. The same selector is used for move preview and live routing. `exactModelWorkflowStartPolicy` interprets no candidate as a new-session route.

In the reported Review/Done-to-Architect return, the earlier Architect session was waiting, had the destination profile and step origin, and retained its ACP session identity, but carried `completion_follow_up`. The route was recorded as `no_reusable_candidate` and a new Architect session was created. The spike's live database and log observations support this incident sequence; the source inspection confirms the selection cause. A second defect exists in `reuseSessionForStepWithEndPolicy`: with the source's `park` policy it returns after transfer without clearing the marker on the adopted recipient. The recipient would otherwise remain barred from workflow triggers.

## Responsibility and state boundaries

An explicit task move is a workflow ownership claim. For that move's entry only, a session with `completion_follow_up` may be considered by the destination's ordinary profile-reuse policy if it is nonterminal, profile compatible, and otherwise eligible. Existing ranking still prefers the destination step owner, then other established hints; a mere match on profile does not override exact-model constraints. A marked session named by the durable step-primary designation remains ineligible through that designation and must not re-enter through the ordinary selector's designation bypass. Automatic engine entries continue to exclude marked sessions. Terminal sessions remain ineligible for both routes. This tightens the follow-up ownership rule in `task-completion.md` without changing ordinary sends, page activation, or automatic reuse.

Represent explicit move origin as `ExplicitMove` on the existing transient `WorkflowStep.EntryRouting` object, populated by `workflow/move.OverlayStep` even when entry options are absent. `EntryRouting` remains absent from persisted and serialized workflow steps. All committed move entry paths, including immediate, queued/promotion, and deferred paths, must pass that copy; the preview must do the same. Carry the flag to the shared reuse hint so preview and live selection use the same eligibility rule. Do not infer explicitness from a non-nil options object, because the incident's move may have no options.

Selection decides eligibility; the reuse transition owns adoption. For every source end policy, clear `completion_follow_up` on an adopted recipient with a checked conditional metadata removal before returning it. On the parked path, keep the removal after the transfer so a failed transfer does not falsely adopt the session. On other end-policy paths, perform it after successful queue transfer and source settlement. Best-effort workflow-switch tagging is separate from the checked removal. This is a metadata update on the existing task session, not a new session or database migration. Session ID and ACP conversation identity stay unchanged. The existing transition ledger and route decision remain the audit trail.

The explicit `entry_options.session_id`, durable step-primary, and `SessionTarget` routes have their own resolution and validation paths. This change does not weaken them: a named marked recipient remains ineligible until that distinct contract is specified. Default profile reuse of an eligible destination-step session solves the reported case. A move forcing `new_session` still creates a fresh session.

## Failure, concurrency, and recovery

The move's task-state write and later route/session transfer are separate operations. Revalidate the candidate immediately before promotion as the existing route code does; if it became terminal or exhausted, follow the existing new-session fallback. The transient move flag is reconstructed from the move event rather than stored in a session metadata field, so retries and deferred entries must pass the same origin. Route identity includes the transition ID, preventing a previous route decision from being reused for a later move. A failed park/queue transfer must leave the follow-up marker in place. If tagging itself fails, the implementation must surface or compensate for the failure rather than return a session that still suppresses workflow triggers; inspect the tagging API's current error behavior before changing this path.

The move endpoint's authorization, step eligibility, and task update transaction remain unchanged. The source/recipient profiles and task membership remain checked by existing routing. No new client API field or schema migration is needed. The transient entry-routing object must stay absent from workflow JSON/YAML and database persistence.

## Verification contract

Regression coverage must show that an option-less explicit move back to a previously visited Architect step selects the prior waiting marked session, preserves its session ID, clears the marker, and does not create another session. Cover preview/live recipient parity, automatic-entry exclusion, terminal exclusion, forced-new policy, both parked and non-parked source end policies, and exclusion of a marked durable step-primary designation from ordinary fallback. An end-to-end run on disposable task data should compare session count and route ledger before and after the backward move, then confirm the same ACP conversation resumes. Cached-token usage is useful supporting evidence when available, but session/ACP identity and no new row are the deterministic acceptance evidence.

## Alternatives and open decisions

Removing the marker filter globally would let automatic entries reclaim conversational follow-ups, violating task-completion ownership. Always making a new session preserves safety but loses the warm conversation. Persisting a move flag on the step or session adds state without a durable need. An explicit recipient override is a separate feature and is not required for default return-to-step reuse.

The current `persistWorkflowSwitchTag` helper logs metadata-write failures and returns no error. The implementation therefore uses a checked conditional removal of the observed marker before reporting a marked recipient as adopted. A changed marker or failed metadata write stops entry and leaves a recoverable route, rather than reporting adoption with workflow triggers suppressed. No product decision is otherwise open.
