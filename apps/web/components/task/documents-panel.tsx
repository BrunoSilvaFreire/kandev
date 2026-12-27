"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { IconFileText, IconLoader2 } from "@tabler/icons-react";
import { useTaskDocumentsCatalog } from "@/hooks/domains/task/use-task-documents";
import { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";
import {
  ArtifactAuthorBadge,
  ArtifactSourceAction,
  ArtifactStatusBadge,
  ArtifactTimestamps,
  ArtifactTypeBadge,
} from "./artifact-row-meta";
import { ArtifactBrowseControls } from "./artifact-browse-controls";
import {
  artifactTypeDisplayLabel,
  collectArtifactFacets,
  defaultArtifactFilter,
  filterArtifactRows,
  hasActiveArtifactFilters,
  normalizeArtifactTypeKey,
  type ArtifactFacets,
  type ArtifactFilter,
  type ArtifactListRow,
} from "@/lib/task-artifact-discovery";
import type { TaskDocumentCatalogGroup, TaskDocumentSummary } from "@/lib/types/task-document";

type DocumentsPanelProps = {
  taskId: string | null;
  onOpenDocument: (key: string) => void;
};

const DEFAULT_FILTER = defaultArtifactFilter("updated-desc");

function catalogStatus(entry: TaskDocumentSummary): ArtifactListRow["status"] {
  if (entry.superseded_by) return "superseded";
  return entry.latest_revision_number > 0 ? "current" : "unversioned";
}

/** What "clear filters" resets. The sort order stays. */
const CLEARED_CRITERIA = {
  query: "",
  typeKey: null,
  status: null,
  sourceSessionId: null,
  authorKey: null,
};

/** Superseded handoffs stay out of the list until the user asks for them. */
function SupersededToggle({
  count,
  shown,
  onToggle,
}: {
  count: number;
  shown: boolean;
  onToggle: () => void;
}) {
  const { t } = useTranslation();
  if (count === 0) return null;
  return (
    <div className="border-b border-border/60 px-2 py-1">
      <Button
        variant="ghost"
        size="sm"
        className="min-h-11 cursor-pointer text-xs md:min-h-7"
        aria-pressed={shown}
        onClick={onToggle}
        data-testid="documents-toggle-superseded"
      >
        {shown ? t("task:documentsHideSuperseded") : t("task:documentsShowSuperseded", { count })}
      </Button>
    </div>
  );
}

function buildCatalogRows(
  groups: readonly TaskDocumentCatalogGroup[],
  provenance: ReturnType<typeof useArtifactProvenance>,
  revisionLabel: (entry: { latest_revision_number: number }) => string,
  translate: (key: string) => string,
): ArtifactListRow[] {
  const rows: ArtifactListRow[] = [];
  for (const group of groups) {
    for (const entry of group.entries) {
      const source = provenance.resolveGeneralSource(entry.source_task_id, entry.source_session_id);
      const author = provenance.resolveAuthor(
        entry.author_kind,
        entry.author_name,
        source.session?.id,
      );
      const status = catalogStatus(entry);
      const typeKey = normalizeArtifactTypeKey(entry.type);
      const typeLabel = artifactTypeDisplayLabel(entry.type, translate);
      const searchKey = [
        entry.title,
        entry.key,
        entry.type,
        typeLabel,
        source.sourceLabel,
        author.authorLabel,
        revisionLabel(entry),
      ]
        .filter(Boolean)
        .join(" ");
      rows.push({
        id: entry.key,
        title: entry.title || entry.key,
        searchKey,
        revisionNumber: entry.latest_revision_number,
        typeKey,
        typeLabel,
        status,
        createdAt: entry.created_at ?? entry.updated_at,
        updatedAt: entry.updated_at,
        authorKey: author.authorKey,
        authorLabel: author.authorLabel,
        sourceTaskId: source.sourceTaskId,
        sourceSessionId: source.sourceSessionId,
        sourceLabel: source.sourceLabel,
        sourceHref: source.sourceHref,
        sourceDocumentKey: entry.key,
      });
    }
  }
  return rows;
}

function DocumentsLoading() {
  const { t } = useTranslation();
  return (
    <div
      className="flex flex-1 items-center justify-center text-muted-foreground"
      data-testid="documents-loading"
    >
      <IconLoader2 className="mr-2 h-4 w-4 animate-spin" />
      <span className="text-sm">{t("task:loading")}</span>
    </div>
  );
}

function DocumentsError({ onRetry }: { onRetry: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-muted-foreground">
      <span className="text-sm">{t("task:artifactCouldNotLoadDocuments")}</span>
      <Button variant="outline" size="sm" className="cursor-pointer" onClick={onRetry}>
        {t("task:retry")}
      </Button>
    </div>
  );
}

function DocumentsNoMatch({
  filter,
  onClearFilters,
}: {
  filter: ArtifactFilter;
  onClearFilters: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-3 p-4 text-muted-foreground">
      <span className="text-sm">{t("task:artifactNoMatchingDocuments")}</span>
      {hasActiveArtifactFilters(filter) && (
        <Button
          variant="outline"
          size="sm"
          className="cursor-pointer"
          onClick={onClearFilters}
          data-testid="documents-empty-clear-filters"
        >
          {t("task:artifactClearFilters")}
        </Button>
      )}
    </div>
  );
}

function DocumentsList({
  taskId,
  rows,
  revisionLabel,
  onOpenDocument,
}: {
  taskId: string | null;
  rows: ArtifactListRow[];
  revisionLabel: (row: ArtifactListRow) => string;
  onOpenDocument: (key: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <ul className="min-h-0 flex-1 overflow-y-auto p-1" data-testid="documents-list">
      {rows.map((row) => (
        <li
          key={row.id}
          className="rounded-md px-1 py-1.5 hover:bg-accent/40"
          data-testid={`document-row-wrapper-${row.id}`}
        >
          <div className="flex min-w-0 items-start gap-2">
            <button
              type="button"
              className="flex min-h-11 min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-1 py-1 text-left text-sm"
              onClick={() => onOpenDocument(row.id)}
              data-testid={`document-row-${row.id}`}
            >
              <IconFileText className="h-4 w-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate" data-testid="document-row-title">
                {t("task:artifactTitleWithRevision", {
                  title: row.title,
                  revision: revisionLabel(row),
                })}
              </span>
            </button>
            <ArtifactSourceAction
              href={row.sourceHref}
              label={row.sourceLabel}
              testId={`document-source-${row.id}`}
              artifactTaskId={taskId}
              sourceTaskId={row.sourceTaskId}
              sourceSessionId={row.sourceSessionId}
              documentKey={row.sourceDocumentKey}
              revisionId={row.sourceRevisionId}
              revisionNumber={row.revisionNumber}
            />
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-1.5 pl-7">
            <ArtifactTypeBadge label={row.typeLabel ?? row.typeKey} />
            <ArtifactStatusBadge status={row.status} />
            <ArtifactAuthorBadge label={row.authorLabel} />
            <ArtifactTimestamps createdAt={row.createdAt} updatedAt={row.updatedAt} />
          </div>
        </li>
      ))}
    </ul>
  );
}

function DocumentsBody({
  taskId,
  catalog,
  rows,
  visibleRows,
  filter,
  revisionLabel,
  onOpenDocument,
  onClearFilters,
}: {
  taskId: string | null;
  catalog: ReturnType<typeof useTaskDocumentsCatalog>;
  rows: ArtifactListRow[];
  visibleRows: ArtifactListRow[];
  filter: ArtifactFilter;
  revisionLabel: (row: ArtifactListRow) => string;
  onOpenDocument: (key: string) => void;
  onClearFilters: () => void;
}) {
  const { t } = useTranslation();
  if (catalog.status === "loading") return <DocumentsLoading />;
  if (catalog.status === "error") return <DocumentsError onRetry={catalog.reload} />;
  if (rows.length === 0) {
    return (
      <div className="flex flex-1 items-center justify-center p-4 text-muted-foreground">
        <span className="text-sm">{t("task:noDocumentsYet")}</span>
      </div>
    );
  }
  if (visibleRows.length === 0) {
    return <DocumentsNoMatch filter={filter} onClearFilters={onClearFilters} />;
  }
  return (
    <DocumentsList
      taskId={taskId}
      rows={visibleRows}
      revisionLabel={revisionLabel}
      onOpenDocument={onOpenDocument}
    />
  );
}

/** Metadata-only task document catalog. Entries open the Review surface; the
 *  authoritative Plan is included by the server and opens the editable plan. */
export function DocumentsPanel({ taskId, onOpenDocument }: DocumentsPanelProps) {
  const { t } = useTranslation();
  const provenance = useArtifactProvenance(taskId);
  const [filter, setFilter] = useState<ArtifactFilter>(DEFAULT_FILTER);
  const [showSuperseded, setShowSuperseded] = useState(false);
  useEffect(() => {
    setFilter(DEFAULT_FILTER);
    setShowSuperseded(false);
  }, [taskId]);

  const catalog = useTaskDocumentsCatalog(taskId, { query: filter.query });
  const revisionLabel = useMemo(
    () => (row: { latest_revision_number: number }) =>
      row.latest_revision_number > 0
        ? t("task:revisionNumber", { number: row.latest_revision_number })
        : t("task:artifactStatusUnversioned"),
    [t],
  );
  const rows = useMemo(
    () => buildCatalogRows(catalog.groups, provenance, revisionLabel, t),
    [catalog.groups, provenance, revisionLabel, t],
  );
  const facets = useMemo(() => collectArtifactFacets(rows), [rows]);
  const retainedFacetsRef = useRef<{ taskId: string | null; facets: ArtifactFacets }>({
    taskId: null,
    facets: { types: [], sources: [], authors: [] },
  });
  if (rows.length > 0) {
    retainedFacetsRef.current = { taskId, facets };
  }
  const browseFacets =
    retainedFacetsRef.current.taskId === taskId ? retainedFacetsRef.current.facets : facets;
  const contentHits = useMemo(() => new Set(catalog.contentMatchKeys), [catalog.contentMatchKeys]);
  const supersededCount = rows.filter((row) => row.status === "superseded").length;
  const includeSuperseded = showSuperseded || filter.status === "superseded";
  const visibleRows = useMemo(
    () =>
      filterArtifactRows(rows, filter, contentHits, provenance.locale).filter(
        (row) => includeSuperseded || row.status !== "superseded",
      ),
    [rows, filter, contentHits, provenance.locale, includeSuperseded],
  );
  const clearFilters = () => setFilter({ ...filter, ...CLEARED_CRITERIA });
  const rowRevisionLabel = (row: ArtifactListRow) =>
    row.revisionNumber > 0
      ? t("task:revisionNumber", { number: row.revisionNumber })
      : t("task:artifactStatusUnversioned");

  if (!taskId) return null;
  if (catalog.status === "error" && catalog.errorKind === "unavailable") {
    return (
      <div
        className="flex h-full items-center justify-center p-4 text-center text-sm text-muted-foreground"
        data-testid="documents-panel"
      >
        {t("task:artifactTaskDocumentsUnavailable")}
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col" data-testid="documents-panel">
      <ArtifactBrowseControls
        filter={filter}
        onChange={setFilter}
        facets={browseFacets}
        onRefresh={catalog.reload}
        refreshDisabled={catalog.status === "loading"}
        scopeNote={filter.query.trim() ? t("task:artifactContentSearchScope") : null}
      />
      {catalog.searchUnavailable && filter.query.trim() && (
        <div
          className="border-b border-border/60 px-3 py-1.5 text-xs text-muted-foreground"
          data-testid="content-search-unavailable"
        >
          {t("task:artifactContentSearchUnavailable")}
        </div>
      )}
      <SupersededToggle
        count={supersededCount}
        shown={showSuperseded}
        onToggle={() => setShowSuperseded((value) => !value)}
      />
      <DocumentsBody
        taskId={taskId}
        catalog={catalog}
        rows={rows}
        visibleRows={visibleRows}
        filter={filter}
        revisionLabel={rowRevisionLabel}
        onOpenDocument={onOpenDocument}
        onClearFilters={clearFilters}
      />
    </div>
  );
}
