---
status: current
system: tasks
requirements:
  - REQ-TASKS-SESSION-HANDOFF-001
  - REQ-TASKS-SESSION-HANDOFF-002
  - REQ-TASKS-SESSION-HANDOFF-003
  - REQ-TASKS-SESSION-HANDOFF-004
  - REQ-TASKS-SESSION-HANDOFF-005
created: 2026-10-16
updated: 2026-10-17
owners:
  - kandev
---

# Session Handoff System Design

## Purpose and boundaries

The task system owns session handoff: extracting a facts-only summary from a
source session and delivering it to a fresh agent context. The orchestrator
owns extraction, reset, and step-entry dispatch. The workflow move package owns
the one-shot entry options contract. The web app owns the controls and panels,
which reuse existing components instead of adding parallel ones.

The design consolidates four existing paths behind one handoff request and one
extraction function. It does not change the automatic cold-cache handoff
(`features.coldCacheAutoHandoff`) except that it shares the extraction input
builder.

## Requirement mapping

| Requirement | Section |
| --- | --- |
| REQ-TASKS-SESSION-HANDOFF-001 | Web: toolbar control and availability |
| REQ-TASKS-SESSION-HANDOFF-002 | Handoff request; Extraction input and provenance; Web: shared options fields |
| REQ-TASKS-SESSION-HANDOFF-003 | Resume path |
| REQ-TASKS-SESSION-HANDOFF-004 | Draft path; Web: transfer dialogs |
| REQ-TASKS-SESSION-HANDOFF-005 | Move entry options; Step-entry behavior; Web: move options |

## Current architecture (verified)

- **Extraction.** `extractResumeHandoff` in
  `apps/backend/internal/orchestrator/resume_handoff.go` lists the session's
  messages, formats `User:`/`Agent:` lines (`formatHandoffTranscript`), and
  calls the sessionless utility runner with
  `builtin-extract-resume-handoff`. The transcript becomes the template
  variable `{{ConversationHistory}}` of
  `apps/backend/config/utilityagents/extract-resume-handoff.md`. The runner
  has no tools; the agent sees only that string.
- **Resume.** `ResumeWithHandoff(ctx, sessionID, instructions)` authorizes,
  checks eligibility (`WAITING_FOR_INPUT`, not passthrough, running executor
  row, quota available), extracts, calls `ResetAgentContext`, composes with
  `composeResumeHandoffPrompt`, records the user message, and prompts. A failed
  prompt returns `sent=false` with the composed text. Callers: HTTP
  `POST /api/v1/task-sessions/:id/resume-with-handoff`
  (`internal/task/handlers/message_handlers.go`, 32 KiB body cap, error codes
  `not_eligible`, `provider_unavailable`, `extraction_failed`) and MCP
  `resume_session_with_handoff_kandev` (`internal/mcp/handlers/task_health.go`).
- **Automatic step-entry handoff.** `launchAfterOnEnterDispatch`
  (`internal/orchestrator/event_handlers_workflow.go`) calls
  `shouldAutoResumeWithHandoff` (flag, idle session, no reset action, cold
  cache via `SessionCacheEstimate`) and `applyAutoResumeHandoff`, which pauses
  into `enterContinuationRecovery` on extraction or reset failure.
- **Cache estimate.** Go `SessionCacheEstimate`
  (`internal/orchestrator/continuation_auto.go`) and web `cacheStatus` /
  `estimatedExpiryAt` (`apps/web/lib/usage/efficiency.ts`) mirror a one-hour
  expiry from the newest usage event.
- **Move options.** `move.EntryOptions`
  (`internal/workflow/move/types.go`) carries `reset_context`,
  `instructions`, and `skip_step_prompt`; decoding is strict
  (`DisallowUnknownFields`), and `DecodeEntryOptionsJSON` lists every field for
  its null check. `MoveTask` in `internal/task/service/service_workflow.go`
  normalizes, validates, and persists the pending marker. All move transports
  (board, Move Here, MCP `move_task_kandev`, preview) share this type.
- **Recipient selection.** `prepareWorkflowStepSession` in
  `event_handlers_workflow.go` honors, in order: `step.SessionTarget`, the
  `step_primary_sessions` designation (`designatedWorkflowSessionForStep` /
  `enterDesignatedWorkflowStepSession`), then profile and start policy.
- **Web.** `ResetContextButton` is a collapsible toolbar item
  (`chat-input-toolbar-desktop.tsx` `buildCollapsibleItems`), hidden when the
  toolbar collapses. `ResumeHandoffOffer` renders above the composer only when
  `useResumeWithHandoff` reports a cold candidate, and takes instructions from
  the composer draft. The New Session and New Subtask dialogs summarize a
  session client-side with `runTranscriptUtility` and
  `builtin-summarize-session`. `workflow-move-options.tsx` renders the shared
  one-shot options form; the move preview is read-only.

## Handoff request

One request shape, used by resume, draft, MCP, and moves:

```go
// package orchestrator (resume/draft); move.HandoffOptions mirrors the last two fields.
type HandoffRequest struct {
    Instructions       string   `json:"instructions,omitempty"`        // ≤ 32 KiB
    AttachedSessionIDs []string `json:"attached_session_ids,omitempty"` // ≤ 3, same task, ≠ source
    Discovery          string   `json:"discovery,omitempty"`            // "none" (default) | "task" | "related"
}
```

Validation is one function shared by every caller: unknown discovery values,
more than three attachments, duplicates, the source session itself, or a
session of another task are rejected with a validation error (`invalid_request`
over HTTP, validation error over MCP and moves). Attached sessions may be in any
state; only their stored messages are read.

## Extraction input and provenance

`buildHandoffExtractionInput(ctx, source, req)` replaces the direct
`formatHandoffTranscript` call inside `extractResumeHandoff` and is also used by
the automatic path (with an empty request, which reproduces today's input).
It produces one `{{ConversationHistory}}` string with fixed headings:

```text
## Source conversation
<formatted source transcript>

## Attached by user
### Session "<name or agent profile>" (<session id>)
<formatted transcript, tail-truncated>

## Discovery material
<present only when discovery != none>
```

- Attached transcripts keep their newest content: each is tail-truncated to
  24,000 characters with a leading truncation marker.
- Discovery `task` adds, for every other non-attached session of the task, its
  name, state, and the last agent message tail-truncated to 2,000 characters,
  plus the task's document keys and titles.
- Discovery `related` adds the `task` material plus, for each task returned by
  `HandoffService.ListRelatedForCaller` for the task, its title, state, and
  document keys and titles. Access uses the same checker the MCP related-task
  tools use.
- The discovery material is capped at 32,000 characters total; items are added
  in the order above until the cap. The whole input is never larger than source
  transcript + 3 × 24,000 + 32,000 characters.

The extraction prompt gains two rules and two output sections:
`Attached context:` (facts used from "Attached by user", or "none") and
`Discovered context:` (facts used from "Discovery material", or "none"), and a
rule that facts from those sections must appear only under them. The source
sections keep their current names. Provenance therefore has two layers: the
server returns the deterministic `attached` list, and the summary separates the
model's use of attachments from its use of discovery material.

`composeResumeHandoffPrompt(handoff, instructions)` is unchanged.

## Resume path

`ResumeWithHandoff(ctx, sessionID string, req HandoffRequest)` keeps its
current order and failure behavior. The HTTP body and the MCP tool gain
`attached_session_ids` and `discovery`; the 32 KiB body cap stays and is
enforced on `instructions`. The response gains
`attached: [{session_id, label}]`.

## Draft path

`DraftHandoff(ctx, sessionID string, req HandoffRequest)` authorizes the
session, validates the request, runs extraction, and returns
`{handoff, prompt, attached}` without reset, message creation, or prompting.
It requires only that the session belongs to an accessible task and has
messages; it does not require a live execution. HTTP:
`POST /api/v1/task-sessions/:id/handoff-draft`, same body cap and error codes
as resume (minus `not_eligible` and `provider_unavailable`, which do not
apply). It replaces the client-side `builtin-summarize-session` call in the New
Session and New Subtask dialogs. The `builtin-summarize-session` store entry is
left registered so existing user configuration does not break; it becomes
unused by first-party UI.

## Move entry options

`move.EntryOptions` gains the following fields. Because the struct is shared,
board moves, Move Here, MCP `move_task_kandev`, and the move preview all
accept them without separate transport changes:

```go
SessionID  string          `json:"session_id,omitempty"`  // recipient prior session, one entry only
NewSession bool            `json:"new_session,omitempty"` // force a fresh session with the step's profile
Handoff    *HandoffOptions `json:"handoff,omitempty"`     // presence enables a move handoff

type HandoffOptions struct {
    AttachedSessionIDs []string `json:"attached_session_ids,omitempty"`
    Discovery          string   `json:"discovery,omitempty"`
}
```

Instructions remain the existing `Instructions` field; a move handoff composes
them exactly as resume does. `EntryOptions` stops being comparable with `==`
once it holds a pointer and slice, so `normalizedCopy`, `NormalizeEntryOptions`
and `HasOverrides` switch to an explicit emptiness check; the
`DecodeEntryOptionsJSON` null-check list gains the three keys.

Validation, in `move.ValidateEntryOptions` (shape) and `MoveTask` (task
scope):

- `SessionID` and `NewSession` are mutually exclusive.
- `SessionID` must name a non-terminal session of the moved task that is not a
  completion follow-up session (same predicate as
  `designatedWorkflowSessionForStep`).
- `Handoff` with `SkipStepPrompt` and empty `Instructions` is rejected: nothing
  would be delivered (this is the "do not start the agent" combination).
- `Handoff` options pass the shared handoff validation.
- Office tasks reject `SessionID`, `NewSession`, and `Handoff`; Office runs own
  their session routing.
- The existing rule that optioned moves need a recipient is unchanged; a
  `NewSession` move satisfies it only when the target step auto-starts.

The UI's "Start agent automatically" toggle maps to existing semantics: off
sends `skip_step_prompt: true` with no instructions and no handoff, which
already lands the task idle. No new backend field is added for it.

## Step-entry behavior

Entry options reach step entry only through `move.OverlayStep`: the
orchestrator decodes the pending marker, overlays the options onto a copy of
the target step, clears the marker, and passes the copy down
(`event_handlers_workflow.go`, direct and queue-promotion paths). The new
options use the same channel:

- `NewSession` sets the copy's `ProfileSessionStartPolicy` to `new`, an
  existing step field the routing already honors.
- `SessionID` and `Handoff` are carried on a new transient field of
  `wfmodels.WorkflowStep`, `EntryRouting *StepEntryRouting` with
  `json:"-"`, so it is never persisted or serialized. It lives in
  `internal/workflow/models` because `move` already imports that package.

`prepareWorkflowStepSession` then applies, before the designation check:

1. `EntryRouting.SessionID`: route through `enterDesignatedWorkflowStepSession`
   with that session, recording a new route decision reason `entry_override`.
   The session is re-validated here (it may have ended since the move was
   accepted); if it is no longer eligible, the entry falls through to normal
   routing and logs the skip.
2. It records the incoming session (the session active before the move) on
   `EntryRouting.SourceSessionID` as the handoff source.

`step.SessionTarget` still wins over both overrides, because it is durable
workflow configuration that an entry option must not break; the preview shows
this.

In `launchAfterOnEnterDispatch`, when `EntryRouting.Handoff` is set and the
effective prompt is non-empty:

- Extraction reads stored messages of `SourceSessionID`, so it works whether or
  not an on-enter reset already ran.
- If the recipient is the source session and no reset ran for this entry,
  apply `applyAutoResumeHandoff` semantics (extract, reset, compose) with the
  request's options, skipping the cache and flag checks. If a reset already
  ran (step action or `reset_context`), extract and compose only.
- Otherwise, extract from the source and compose into the recipient's first
  prompt without resetting the recipient; `reset_context` still applies if the
  user set it.
- Failure enters `enterContinuationRecovery` with a new case
  `PendingContinuationCaseManual` and the existing reasons. Retry and continue
  keep their current meaning.

When `Handoff` is present, the automatic cold-cache check is skipped for that
entry so the session is never extracted twice.

## Web

### Toolbar control and availability

- `useHandoffAvailability(sessionId)` (in
  `hooks/domains/session/`) returns `{ eligible, reason, warning }` where
  `warning` is `none | near | cold`. It reuses the existing inputs of
  `useResumeWithHandoff` and `estimatedExpiryAt`; `near` starts at
  `HANDOFF_WARNING_LEAD_MS` (10 minutes, in `lib/usage/efficiency.ts`) before
  the estimated expiry. It re-evaluates on the existing `CACHE_RECHECK_MS`
  timer, not on message arrival.
- `ResumeHandoffControl` sits beside `ResetContextButton`. Both move out of
  `buildCollapsibleItems` into the always-rendered right section on desktop so
  collapse never hides them, and stay adjacent in the mobile toolbar. Compact
  form is an icon button with a tooltip; warning form is a highlighted labeled
  button. Disabled state shows the reason in its tooltip.
- Activating it opens `HandoffPanel` (popover on desktop, drawer on coarse
  pointers, matching `ResetContextButton`). The primary action calls resume.
  On `sent=false` the composed prompt goes to the composer, as today.
- `ResumeHandoffOffer`, its `showResumeHandoff` prop, and the
  `resumeHandoffIncludesDraft` copy are removed.

### Shared options fields

`HandoffOptionsFields` renders instructions (with `EnhancePromptButton` driven
by the sessionless `useUtilityAgentGenerator` enhance path and
`PromptResultRecovery`), an attached-sessions multi-select of the task's other
sessions (max three), and a discovery select. Instructions can be hidden by the
host when the host already owns an instructions field. It is used by
`HandoffPanel`, the transfer dialogs, and the move options form.

### Transfer dialogs

In `new-session-dialog.tsx` and `new-subtask-dialog.tsx` the
`summarize:<sessionId>` context option becomes "Handoff summary from
<session>". Selecting it shows `HandoffOptionsFields` without the instructions
field (the dialog prompt is the instructions and already has Enhance) and calls
the draft endpoint; the result fills the prompt. The blank default from the
handoff blank-context plan is kept. `useSummarizeSession` and the
summarize-specific copy are removed once no caller remains.

### Move options

`workflow-move-options.tsx` gains a recipient select (Workflow default / each
prior non-terminal session / New session), a "Start agent automatically"
toggle (off disables instructions and handoff), and a "Hand off context"
toggle that reveals `HandoffOptionsFields` without its own instructions field;
the existing instructions field gains Enhance. The payload builder emits the
new entry options. `use-workflow-move-preview.ts` already posts entry options;
the preview handler honors `session_id`/`new_session` so the rendered recipient
matches.

## Failure and recovery

| Path | Extraction failure | Reset failure | Send failure |
| --- | --- | --- | --- |
| Resume | context untouched, `extraction_failed` | error returned | `sent=false`, prompt to composer |
| Draft | `extraction_failed`, dialog keeps Blank context and shows error | n/a | n/a |
| Move handoff | continuation recovery (`manual`) | continuation recovery (`manual`) | existing entry failure handling |

The known stale-bundle gap in `continuation_recovery.go` (a new entry clears
the pending record but leaves its inbox bundle) applies to the new case too; it
is not widened by this design.

## Security and limits

- Every endpoint authorizes the source session; attached sessions must belong
  to the same task, so authorization of the source covers them.
- Related-task discovery uses `HandoffService` access checks; inaccessible
  tasks are skipped, not errors.
- Discovery is off by default and runs only on an explicit user or agent
  request, so no token spend happens without an action.

## Observability

Structured logs on resume, draft, and move handoff carry `discovery`,
`attached_count`, and input size in characters. No new metrics.

## Rejected alternatives

- **Tool-enabled extraction agent for discovery.** It would need a session,
  MCP tools, and authorization for a utility run, with unbounded cost. A
  bounded server-selected corpus meets the token goal and keeps the runner
  sessionless.
- **A new `auto_start` move field.** `skip_step_prompt` without instructions
  already lands idle; a second field would create conflicting combinations.
- **Preview-then-send for resume.** It doubles the interaction and adds state;
  the draft endpoint covers review for transfers, and the sent message shows
  provenance sections.
- **Keeping the composer-area offer alongside the toolbar control.** Two
  controls for one action is the duplication the request rules out.
- **A new runtime feature flag.** Every new path is an explicit user action;
  the existing automatic path keeps its own flag.

## Open decisions

- Whether `builtin-summarize-session` is deleted from the builtin store in a
  later change, once no external configuration references it.
- Whether the warning lead time should become a user setting.
