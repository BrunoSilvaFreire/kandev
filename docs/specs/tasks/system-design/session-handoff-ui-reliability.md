---
status: draft
system: tasks
requirements:
  - REQ-TASKS-SESSION-HANDOFF-002
  - REQ-TASKS-SESSION-HANDOFF-004
created: 2026-10-19
updated: 2026-10-19
owners:
  - kandev
---

# Session handoff UI reliability

Status: proposed. Owning requirements: `docs/specs/tasks/requirements/session-handoff.md` (especially REQ-TASKS-SESSION-HANDOFF-002 and -004).

## Current architecture and defects

`HandoffOptionsFields` emits partial changes to a host-owned value. `useSessionHandoff` already merges those patches, but the New Session and New Subtask hosts pass both option keys on each change, including `undefined` for the key the user did not touch. Selecting discovery can therefore replace `attachedSessionIds` with `undefined`; the picker calls `.includes` on it during the next render. Other hosts merge partial patches correctly. The shared picker also assumes a valid array throughout its render, toggle, and candidate-pruning paths.

Both transfer dialogs build session choices from `useTaskSessions`. They sort by `started_at` and attach a 1-based index, but an unnamed session can appear as a generic agent label in the select or a raw ID in the attachment picker. The backend extraction input and response labels use `Name`, then `AgentProfileID`, then session ID. The latter two are opaque identifiers. `TaskSession.AgentProfileSnapshot` already contains a display `name`; `ListTaskSessions` provides all task sessions. Related-task discovery already includes each task title.

`AgentLogo` constructs a URL for every agent family and caches successful blobs only. The virtual `dynamic` family has no logo; the backend correctly responds with 404, and remounting the component repeats the request.

## Target contracts and responsibility

Each host passes the exact partial `HandoffOptionsFields` patch to its state owner. The shared field normalizes absent attachment IDs to `[]` and absent discovery to `none` for rendering and callbacks; its picker also tolerates an absent array. The host merge retains untouched fields. This defense handles transient stale or malformed UI state without changing the persisted request, attachment limit, or shared backend validation.

A shared frontend session presentation resolver gives every task session a stable 1-based ordinal ordered by `started_at` ascending, then ID ascending for equal timestamps. The select keeps its existing numeric badge and shows a user name or profile display name as the text; when neither exists it shows a localized `Session N` label. The attachment picker uses the same ordinal and shows the user name or localized `Session N · <profile display name>`, falling back to localized `Session N`. It never renders a raw ID or a generic `Agent` by itself. Frontend strings go through `t()` and all required locale catalogs. Session ID remains the React key and request value.

The backend uses the same ordering to derive per-task ordinals once for each extraction/response operation. Its label is trimmed `TaskSession.Name`, otherwise `Session N · <snapshot display name>`, otherwise `Session N`. Resolve snapshot keys in the existing `name`, `label`, `agent_display_name`, `agent_name` order, accepting only non-empty strings. Do not read `AgentProfileID` for display. The extraction input omits session IDs from attached headings and discovery lines; IDs remain in typed attachment fields, request values, and logs. Related-task entries retain their title and ID for task provenance. The formatter never substitutes an opaque ID when session listing fails: it uses a readable unnumbered `Session` fallback and preserves the successful handoff. The same label is used in `HandoffAttachment.Label`. Naming affects presentation only; no database migration or API shape change is needed.

`AgentLogo` skips URL construction/fetch for `DYNAMIC_AGENT_NAME` and empty names. A module-level `Map<string, string | null>` stores successful object URLs or a negative result for HTTP errors and rejected fetches, keyed by full URL including theme variant. A remount reads either result and does not refetch. The existing SVG fallback renders for virtual, unknown, and failed logos. The backend's 404 meaning stays unchanged. A transient logo failure persists until page reload; that is acceptable for decorative artwork.

## Failure, security, and concurrency

Session candidates and labels are derived only from same-task sessions already authorized by the existing request validation; no broader lookup is introduced. If a profile snapshot is missing or malformed, the ordinal label remains readable. Identical timestamps use ID only as a deterministic sort key. Negative logo caching prevents repeated failed requests, although simultaneous first mounts may each start one request; no new shared loading protocol is required. The extraction formatter keeps its existing transcript and discovery size bounds.

## Alternatives considered

Changing the handoff request shape or attachment cap would not address the partial-patch bug. Returning a neutral image from the backend would alter the current no-logo endpoint semantics; the UI can avoid requesting a known virtual logo. Keeping parenthesized UUIDs in extractor prose would satisfy readability but conflicts with treating IDs as non-rendered keys. A new persistent session number would require a schema change for presentation-only data.

## Open decisions

None. Runtime acceptance must still establish that the installed bundle, rather than only the source build, contains the fix.
