---
status: draft
system: tasks
requirements:
  - REQ-TASKS-KANBAN-DOCUMENTS-002
  - REQ-TASKS-KANBAN-DOCUMENTS-004
  - REQ-TASKS-PLAN-SAFE-004
  - REQ-TASKS-ROLE-DESIGN-001
---

<!-- @doc-scout 2026-12-21 agent=codex/gpt-6 session=kandev:3e81623c-618f-45ac-a50a-78dc84e484d2 task=3dee7fa6-ee2d-4138-b268-7ceb88d0622f -->

# Task artifact discovery and revision comparison

The tasks system owns the Kanban Plan and Documents surfaces on desktop and mobile. This design adds read-side discovery to those surfaces and an authoring contract for links to technical documents. The existing Office document editor remains a separate consumer.

The second design revision adds live invalidation after saved artifact changes. The preceding design used explicit refresh and reconnect as its recovery path and remains available in task document history. The third revision moves plan revision comparison inline inside the Plan panel and specifies hunk-aligned split rows.

| Requirement | Design section |
| --- | --- |
| `REQ-TASKS-KANBAN-DOCUMENTS-002` | [Catalog projection](#catalog-projection), [Browsing state](#browsing-state) and [Live document refresh](#live-document-refresh) |
| `REQ-TASKS-KANBAN-DOCUMENTS-004` | [Section references](#section-references) and [Browsing state](#browsing-state) |
| `REQ-TASKS-PLAN-SAFE-004` | [Plan comparison](#plan-comparison) |
| `REQ-TASKS-ROLE-DESIGN-001` | [Authoring contract](#authoring-contract) |

## Existing boundaries

- [PlanService](../../../../apps/backend/internal/task/service/plan_service.go) owns transactional head and snapshot writes, coalescing, author capture and pushes. Plan revision models and SQLite already store `AuthorSessionID` and `AuthorProfileID`; the plan history DTO, synthesized events and document adapters omit producer session. A coalesced row retains its ID and creation time and may advance its update time and body.
- [DocumentService](../../../../apps/backend/internal/task/service/document_service.go) owns document heads, binary attachments and revisions. [SQLite](../../../../apps/backend/internal/task/repository/sqlite/document.go) writes a head/revision together, preserves recorded producer provenance and exposes current text on the task-scoped head list. MCP text writes use generic author name `Agent` and record trusted source task and session when available. Existing rows can lack revisions, source sessions or named authors.
- [DocumentCatalogService](../../../../apps/backend/internal/task/service/document_catalog_service.go) reads heads and latest revision metadata through task and plan services. The synthetic Plan owns reserved key `plan`. Catalog responses are metadata-only and group by recorded latest source session. Document revision history is paginated. Plan history uses its existing store and event path.
- [Document reference resolution](../../../../apps/backend/internal/task/handlers/task_document_handlers.go) requires task read scope and a persisted revision with the specified source session. Desktop opens the existing keyed review panel. Mobile has a native Documents list and review view and currently fails to open the synthetic Plan row. TipTap already delegates recognized Kandev references to the router.

## Catalog projection

Keep `task.documents.catalog` and add an optional `query`. Keep the grouped response and optionally add key-only content hits. Browser-side policy owns all metadata filtering, labels and sorting. Search remains task-scoped.

```go
// Handler request and response wire fields.
type taskDocumentCatalogRequest struct {
    TaskID string `json:"task_id"`
    Query  string `json:"query,omitempty"`
}
type taskDocumentCatalogResponse struct {
    Groups           []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
    ContentMatchKeys *[]string                         `json:"content_match_keys,omitempty"`
}
type DocumentCatalogOptions struct {
    Query string // trimmed and validated by the transport boundary
}
type DocumentCatalogResult struct {
    Groups           []DocumentCatalogGroup
    ContentMatchKeys []string
}
func (s *DocumentCatalogService) CatalogWithOptions(
    ctx context.Context, taskID string, opts DocumentCatalogOptions,
) (DocumentCatalogResult, error)
```

Retain `Catalog(ctx, taskID)` and `CatalogGrouped(ctx, taskID)` as existing-call wrappers around one collector and one grouping implementation. Add the following to `DocumentCatalogEntry`, `TaskDocumentSummaryDTO` and `TaskDocumentDetailDTO`. Carry `source_task_id` on `TaskDocumentRevisionDTO` alongside its existing source session. Plan detail and plan-derived revision DTOs use persisted `AuthorSessionID`. Native `TaskPlanRevisionDTO` and the plan revision event payload add `author_session_id,omitempty` from the same field. Leave author profile IDs internal. Mirror the fields on browser types and populate them in the event-to-store mapping, including coalesced updates.

```go
CreatedAt     time.Time `json:"created_at"`
AuthorKind    string    `json:"author_kind,omitempty"`
AuthorName    string    `json:"author_name,omitempty"`
SourceTaskID  *string   `json:"source_task_id,omitempty"`
```

Head timestamps come from the head; title and type describe the displayed artifact. General author and source come from the latest revision, falling back to head author when no revision exists. Plan author comes from its latest revision and stays empty when there is none. Choose the latest by highest revision number once and take all provenance from that one row. For a general document use persisted `SourceTaskID` only if the source pair resolves and the viewer can read it. For plan rows derive the producing task from the recorded session row, never from the viewed task or current session. In the handler project the additive `source_task_id` only when a real session row matches the recorded source and existing `AuthorizeTaskSessionAccess` permits it. Reuse `Service.GetTaskSession` for scoped reads and ownership. Memoize scoped session reads per request by session ID, then verify the recorded task/session association for each row. Native plan history resolves links from the authorized task session store. Its rows with a producing session outside the loaded task keep their readable author snapshot and show unavailable source. Missing or denied source removes the new link destination and leaves otherwise readable document data available. Keep existing legacy source-session fields and groups for compatibility. Support source labels from already loaded sessions, falling back to localized `Source session` for an authorized target outside that list, or `Unknown source` when no target can be linked.

Browser and API functions follow these shapes.

```ts
type CatalogSearchResult = {
  groups: TaskDocumentCatalogGroup[];
  content_match_keys?: string[];
};

function listTaskDocumentCatalog(taskId: string): Promise<TaskDocumentCatalogGroup[]>;
function searchTaskDocumentCatalog(taskId: string, query: string): Promise<CatalogSearchResult>;
```

Use one WS request helper internally for both calls. A missing `content_match_keys` in a successful response to a nonempty query means an older server. Show metadata results with `Content search is unavailable`. An empty array means a successful search with zero body hits. Old clients continue to read `groups`.

### Catalog search algorithm

1. Decode and validate the request. Require a nonempty `task_id`. Trim Unicode whitespace from `query` and reject more than 256 Unicode code points with `VALIDATION_ERROR`, message `query must be at most 256 characters`. Preserve the existing malformed JSON error form. Validate before invoking the catalog.
2. Require the existing task-scope authorization `AuthorizeTaskScope(ctx, taskID, authz.ScopeWorkspaceRead)` before any catalog read. Map missing or inaccessible task to identical `NOT_FOUND`, message `Task documents unavailable`. Keep normal installations with authentication disabled working through the existing scope helper. The WS upgrade retains its existing authentication behavior. Do not include bodies, snippets, attachment bytes or disk paths in the response or logs.
3. Reuse the saved head bodies already read by the collector. For a nonempty query fold with Go `strings.ToLower` and use literal substring matching on Plan head and general text heads; skip documents whose trimmed type folds to `attachment` and the shadowed general `plan` row. Evaluate each term as one whole substring. No per-keystroke history or attachment body reads. Return stable unique match keys in catalog iteration order with `[]` for zero hits. For an empty query skip content matching and omit `content_match_keys`. Use the existing context and error path when reads fail.
4. Obtain metadata and match from the same head object. A concurrent subsequent revision can advance displayed provenance through the existing separate latest-revision read. Source fields still come from a single stored revision. A nonempty query uses the response's own groups and keys together. [Live document refresh](#live-document-refresh), manual refresh and reconnect reload the current saved state. No new transaction or cross-request snapshot guarantee.

The catalog still performs its existing per-document latest-revision lookup. Search must add zero repository calls for content. Change the catalog plan reader from `ListRevisions(ctx, taskID)` to the existing `GetLatestRevision(ctx, taskID)` so a catalog request never loads all plan-history bodies. Switch the catalog fakes to the same single-row interface. Keep unrelated repository changes out.

## Browsing state

Use one pure view-model for metadata matching, facets and ordering in the Documents catalog, general document revision disclosure and plan history. Keep transport and control components separate.

```ts
type ArtifactStatus = "current" | "superseded" | "unversioned";
type ArtifactSort = "updated-desc" | "created-desc" | "title-asc" | "revision-desc";
type ArtifactFilter = {
  query: string;
  typeKey: string | null;
  status: ArtifactStatus | null;
  sourceSessionId: string | "unknown" | null;
  authorKey: string | null;
  sort: ArtifactSort;
};
type ArtifactListRow = {
  id: string;
  title: string;
  searchKey: string;
  revisionNumber: number;
  typeKey: string;
  status: ArtifactStatus;
  createdAt: string;
  updatedAt: string;
  authorKey: string;
  authorLabel: string;
  sourceSessionId: string | null;
  sourceLabel: string;
  sourceHref: string | null;
};
function filterArtifactRows(
  rows: readonly ArtifactListRow[],
  filters: ArtifactFilter,
  contentHits: ReadonlySet<string>,
  locale: string,
): ArtifactListRow[];
```

Catalog rows are current when a revision exists, unversioned otherwise. History uses the true unfiltered head revision number for current and marks other rows superseded, including when current is filtered out. Approval and task workflow states keep their own meaning and controls. Attachment downloads retain the existing route. Type keys fold case and trim; preserve custom type labels. Source facets use the session ID internally only when it can be linked. Use a dedicated localized unknown option for inaccessible or absent provenance. Within an author kind, filter by normalized display name. For generic agent attribution, use the authoritative loaded producing-session profile snapshot name, never an active session guess. If unavailable use localized `Agent`. Use localized `User` and `Unknown author` when needed. There is no author or status backfill. Author/status badges, timestamp pair and source action share the presentation across the three browse surfaces; keep source links and restore controls as siblings of row open actions.

Search on page includes title, key, type, display source and author, and the visible revision label. Metadata match OR body hit, then AND across active facets, then stable sort. Use trimmed case-insensitive literal matching. Sort timestamp options descending, title with a locale-aware collator, and use deterministic revision number then row ID ties. Default document catalog to last updated descending and histories to latest revision first (initial history ordering), then use explicit selected sort. Source options and other facets derive from the unfiltered metadata available in scope. General history filters operate on loaded pages and keep `Load more` reachable after zero matches; mark this scope next to the control while more pages exist. History search is metadata only. Body search is explicitly current saved content. Approval tools continue to use authoritative revisions independently.

Use 250 ms debounce for nonempty catalog queries, cancel timers and ignore responses with an older task/query/request identity. Provide separate empty catalog and no-match messages, clear filters action, refresh, loading and retry. For query failure retain controls and show error rather than a false stale result. Map `NOT_FOUND` to `Task documents unavailable` with no rows. Keep selections per mounted task surface; reset on task change. General revision paging failures preserve loaded rows and offer retry. On mobile keep filter controls in the sheet/compact controls, the document or Plan in the existing full-height panel, and a Back/return action for the list. Selecting Plan from Mobile Documents opens the existing mobile Plan panel through its panel navigation, with Documents still accessible. Apply 44px touch targets, one scroll owner and existing safe-area padding.

## Live document refresh

Use one task-scoped invalidation hint. The repository remains authoritative. A hint carries the data needed to select a read and does not mutate browser caches directly.

```go
// internal/events/types.go
const TaskDocumentChanged = "task_document.changed"

// pkg/websocket/actions.go
const ActionTaskDocumentChanged = "task.document.changed"

// DocumentService is wired before serving writes.
func (s *DocumentService) SetEventBus(eventBus bus.EventBus)
func (s *DocumentService) publishDocumentChanged(ctx context.Context, taskID, key string)
```

```ts
type TaskDocumentChangedPayload = { task_id: string; document_key: string };
type ArtifactInvalidationScope =
  | { taskId: string; kind: "catalog" }
  | { taskId: string; kind: "document"; key: string };
function useTaskArtifactInvalidation(
  scope: ArtifactInvalidationScope | null,
  invalidate: () => void,
): void;
```

1. `DocumentService` emits one event with `task_id` and `document_key` after each successful text upsert (including coalesced saves), revert, attachment publication or replacement, and delete. Emit only after the repository commit/success and, for attachment publication, after the existing file and pointer steps succeed. Emit before optional readback of committed HEAD. A rollback, validation failure or failed attachment publication emits nothing. Build a fresh `bus.NewEvent` with source `document-service` and a two-field map. Use bounded best-effort publication after commit, with a 2s context derived from `context.WithoutCancel(ctx)`. Bus failure logs the event kind and error and preserves the mutation result. There is no journal, replay, schema change or write retry.
2. Wire the event bus on `handoffDocSvc` in `registerRoutes` (MCP task writes and mounted Kanban document HTTP writes share it). Wire `services.OfficeSvcs.Documents` in `wireOfficeSvcsDependencies` for writes through the existing Office HTTP route. The task catalog's read-side service needs no publisher. Register the action in `RegisterTaskNotifications` and route through `Hub.BroadcastToTask` using the explicit task ID. Missing task ID or document key drops the event. This bypasses generic workspace/global fan-out and retains task subscriber authorization and revocation checks. Payload carries no body, title, actor, filesystem path or mutation verb.
3. Add the browser WS type and use the client's existing ref-counted `subscribe(taskId)` and typed `on(action, handler)` in `useTaskArtifactInvalidation`. Register listeners before acquiring the subscription and the first read; release listeners, timers and subscription on scope change or unmount. Existing connection readiness/reconnection behavior covers re-subscribing and taking a fresh snapshot after missed events. Catalog listens to same-task document hints and existing `task.plan.created`, `task.plan.updated`, `task.plan.deleted` and `task.plan.revision.created` signals for its synthetic Plan row. Ignore duplicate `task.plan.reverted`; Plan revision events cover it. Review listens only to the selected document key for that task. Keep Office's legacy edit UI and mutation semantics intact.
4. On a matching event, immediately invalidate both in-flight reads and lazy revision pagination for the affected scope. Start at most one refresh per 100 ms burst for each mounted read and queue another if a new hint arrives during that refresh. Use the same request identity as query, task, key and reconnect to reject stale success or failure. Keep the last same-scope catalog/preview interactive with a non-blocking refresh state until the scoped read returns. Preserve query, filters, sort, selection and scroll where the selection still exists; reload current search matches in the same request. Reset review revision pagination to the first page on document refresh so delete/recreate under the same key cannot combine two histories. No unrelated-task or other-key refresh of Review. Follow normal authorization for refresh reads; require `ScopeWorkspaceRead` on the catalog, detail and revision-list actions before data access. Use existing `WebSocketRequestError.code` to distinguish `NOT_FOUND`.
5. On delete, catalog refresh drops the row. If the document is open and authoritative detail returns `NOT_FOUND`, clear its body and history and show `Document unavailable` with the normal return-to-Documents affordance. Leave Review subscribed so an authorized recreate can appear. A transient refresh error shows the existing load error with Retry, and reconnect fetches current state. Never use a notification as proof that a key was deleted or is visible.

The existing bus and browser channel provide best-effort invalidation. Recovery is a fresh authorized read on reconnect, reopening or explicit retry. A direct database edit is outside the supported mutation paths. Older servers still serve browsing and reconnect refresh through the existing API.

The current gateway baseline registers 80 subscriptions while `TestTaskEventBroadcaster_NoDuplicateSubscriptions` expects 79. Audit the current registrations and update the exact count with the new action. Prove the new subject produces one notification for an eligible subscriber and none for a denied subscriber.

## Plan comparison

Keep one inline `PlanRevisionComparisonView` and one revision history owner. Render the labeled second trigger alongside existing header actions via the same revision owner. Activating it enters the comparison inside the same Plan panel body instead of mounting a dialog, overlay or drawer; the panel header and document context remain mounted, and closing or restoring returns to the same editable Plan. Preview commands seed the same inline view and share its selection state. Lift the comparison selection and restore-confirmation target into the Plan panel owner so the header triggers and inline body stay synchronized across task changes. Extract toolbar/list state if needed to respect the file size guard. A disabled compare action has accessible help for fewer than two revisions; a loading or failed history uses the existing history retry path. Add the action to the actual mobile Plan header as well as the narrow desktop bar.

```ts
type PlanComparisonSelection = { beforeId: string; afterId: string };
type ComparisonLoad =
  | { key: string; state: "loading" }
  | { key: string; state: "error" }
  | { key: string; state: "ready"; before: string; after: string };
type DiffInlinePart = { text: string; edited: boolean };
type DiffLine = {
  kind: "add" | "remove" | "context";
  text: string;
  replacement?: readonly DiffInlinePart[];
};
```

Top-bar entry selects newest persisted revision and its immediate predecessor. Preview commands still seed the exact historical pair and share the same dialog. Freeze selected IDs on open; label their revision numbers, roles, author/time and actual current status. The older selector lists eligible earlier revisions than the selected newer anchor. Both panes update on older selection; closing and opening from the toolbar picks the latest pair again. A newer revision appearing leaves selections intact and removes the current marker from the former head. If either selected ID disappears, display `Selected revision is unavailable` and never offer Restore for an unavailable pair.

Treat a pair's IDs and updated-at values plus retry counter as its load key. Never display content or errors whose key differs from the rendered selection. Read both snapshots in parallel and ignore stale completions. In `use-task-plan.ts`, guard revision cache commits by task/revision stamp so a fetch completing after a coalesced invalidation cannot repopulate stale content. Retry the same pair; preserve the existing older-side restore confirmation, history previews, downloads and Implement actions. Compare saved snapshots only.

Reuse installed `diff` line operations. Pair adjacent removed and added blocks by row ordinal for both views, keep original line kinds and counts, and use word-with-space parts to mark inline changes as text on paired rows. Bound inline work to 2,048 UTF-16 code units per line and 500 pairs per comparison; outside the bounds retain labeled added/removed styling and change-pair grouping. Unpaired lines keep existing semantics. Render escaped text with accessible `+`/`−` and a distinct changed indication, preserving split/unified layouts and empty diff feedback `No changes between these revisions`. No new package or persisted compare state.

Group the line diff into aligned context blocks and Git-ordered change hunks with old and new line numbers and `@@ -oldStart,oldCount +newStart,newCount @@` headers using Git's omitted `,1` range and `-U0` insertion/deletion anchors. Pair each hunk's changes row-for-row; pure removals or additions fill the shorter side with blank presentational spacer cells, and context rows pair one-to-one. Render each split row as one two-column grid row so both cells always share height and cannot drift when one revision is much longer than the other. Unified rows show both gutters, prefix and text; split cells show their side's gutter, prefix and text; hunk headers separate groups. Keep sign prefixes exposed to assistive technology, wrap long lines within each column for desktop and mobile, and keep large insertions or deletions linear in rendered rows without pairing across hunks.

## Section references

Accept one additive fragment form on the existing provenance-bearing document href. All current root reference forms stay valid. No backend protocol or access changes are needed for this extension.

```ts
type DocumentReference = {
  kind: "document";
  taskId: string;
  sessionId: string;
  documentId: string;
  headingSlug?: string;
};
type DocumentHeadingIntent = { headingSlug: string; requestId: number };

function normalizeDocumentHeading(text: string): string;
function parseDocumentHeadingFragment(hash: string): string | null;
```

A canonical slug is NFC and lowercased, strips punctuation except ASCII hyphens, replaces runs of whitespace/separators with one hyphen, trims edge hyphens and uses Unicode letters, marks and numbers. Parse by decoding once, validating canonical spelling and a 160-code-point limit, and rejecting malformed encodings, whitespace, slashes, queries and decorations. Assign duplicate rendered headings unique suffixes `-2`, `-3` in document order, skipping already reserved IDs. Recommend unique heading text because suffixes depend on document order. Use rendered heading text (including nested inline formatting) and an instance-local prefix for DOM IDs. Assign slugs deterministically in the Markdown AST before rendering, scoped to Task Document Review. Never enable raw HTML or interpolate targets into a selector.

1. Parse the optional fragment only after identifying the existing task/session/document UUID form. Non-document Kandev references still reject fragments. Forward the value via the task route query `documentHeading` using `URLSearchParams`; validate it again at intent ingestion. Keep ordinary web-link editing semantics in TipTap and reuse its Kandev activation path. Link activation must be keyboard accessible in read-only review and usable from the editable Plan.
2. The page intent handler waits for the desktop or mobile destination, goes through existing `task.document.reference`, and never opens a review on failure. Use a monotonically increasing request identity, cleanup and dependency guards to prevent a slow previous response from opening another task/key. A repeated activation can create a fresh intent for the same heading. The destination consumes a one-shot intent scoped to task and document. Desktop threads it through `openDocumentReview(documentKey, headingIntent?)` and dockview params; keep intent transient and strip it from layout persistence. Mobile routes it through existing panel state into the selected document with a Back action.
3. After content mounts, find the matching heading within that preview by exact slug. Scroll the preview and focus the heading with `tabIndex={-1}`. Missing heading opens the authorized document at the top with localized `Section unavailable`. Unavailable or unverified document uses existing `Document reference unavailable` behavior. Consuming the intent must not reset the review on later renders or change other markdown/file links.

## Authoring contract

Update [Role Pipeline workflow](../../../../docs/examples/role-pipeline.workflow.yml) and [guarded updater](../../../../scripts/update-live-role-pipeline.py) together. Preserve the exact current Architect prompt as an additional known prior baseline and leave customized workflows protected. Apply the same short policy in the shared task context and default plan/plan-mode prompts, and document the behavior in [Tasks and Workflows](../../../public/tasks-and-workflows.md) and [Automation and MCP](../../../public/automation-and-mcp.md). The example and Python updater must retain exact parity. Update the owning document/Role Pipeline requirement text to spell out the shipped section-level behavior.

Use meaningful link text and link claims to a specific section in the referenced artifact. Link the document root once for discovery. Authors use actual task, producing session and persisted document IDs from task tools. Keep the same meaningful heading as a section evolves and update links in the same change if the heading moves or is renamed. Avoid ordinal headings and duplicate headings for link targets. If producing provenance is unavailable, use a verified HTTPS repository permalink with a heading fragment when it exists. A root link is the fallback when no section URL is available. Keep design file and task document byte-identical.

Example text for a plan:

```markdown
Use the [technical design's Catalog projection](kandev://task/3dee7fa6-ee2d-4138-b268-7ceb88d0622f/session/3e81623c-618f-45ac-a50a-78dc84e484d2/document/8d57ae8e-c64c-44cf-990c-6697d30f6f1b#catalog-projection) to interpret the document list.
Failure handling is recorded under [Section references](kandev://task/3dee7fa6-ee2d-4138-b268-7ceb88d0622f/session/3e81623c-618f-45ac-a50a-78dc84e484d2/document/8d57ae8e-c64c-44cf-990c-6697d30f6f1b#section-references).
```

The example document ID above is fixture data, never a live reference. Templates must instruct authors to insert returned IDs and verify the target heading. Published plan evidence links use the actual published design ID and a repository path that the implementer can resolve.

## Change boundaries and alternatives

- Service and transport ownership includes `document_catalog_service.go`, `document_catalog.go`, `task_document_handlers.go`, native plan revision DTO/event projection and their focused tests. Live refresh also owns the post-commit calls in `document_service.go`, production wiring in `backendapp/helpers.go` and `backendapp/main.go`, and the event declaration and routing in `events/types.go`, `pkg/websocket/actions.go` and `gateway/websocket/task_notifications.go`. Use existing models, task access, attachments and revision write transactions. Do not change schema, coalescing policy, authorization roles, approval/enrollment or unrelated acknowledgment code.
- Web ownership includes Documents/Review, Plan header/history/diff and adjacent helpers, task document API/types, plan WS mapping/cache, mobile Plan/Documents panel routing and Kandev link/preview adapters. Keep legacy Office create/delete, desktop layout and non-task Markdown behavior in place. Use existing locale catalogs and no new dependencies.
- Reject a lifecycle schema for status because current revision state answers the browsing need with existing rows. Reject client body prefetch and full-text indexing because a task-scoped server read already has current bodies and preserves payload size. Reject timer polling and direct payload patching for live refresh. Event-triggered re-reads cover remote writes and apply authorization and search to the same current state. Reject repository-path anchors as the primary in-app link because local file navigation discards fragments and does not validate task document provenance. Reject broader link parser or arbitrary HTML support.
- Launch has no migration. Rolling back code leaves all documents and revisions readable; new fragment links in persisted plans lose section navigation on older builds. The root can be recovered by removing the fragment, and the design path remains available. Do not deploy the updated agent guidance until the fragment behavior is available. Approval resolves the proposed status interpretation, search scope and target grammar. Mobile link readiness and query latency on representative tasks remain implementation verification points.
