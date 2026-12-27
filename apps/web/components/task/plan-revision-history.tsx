"use client";

import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@kandev/ui/badge";
import { Button } from "@kandev/ui/button";
import { IconRestore } from "@tabler/icons-react";
import type { TFunction } from "i18next";
import type { TaskPlanRevision } from "@/lib/types/http";
import { formatPreciseTime } from "@/lib/utils";
import { formatNumber } from "@/lib/i18n/formats";
import { WorkflowStepMessageBadge } from "./chat/messages/workflow-step-message-badge";
import { TaskPlanRevisionRow } from "./task-plan-revision-row";
import { ArtifactBrowseControls } from "./artifact-browse-controls";
import {
  ArtifactAuthorBadge,
  ArtifactSourceAction,
  ArtifactStatusBadge,
  ArtifactTimestamps,
} from "./artifact-row-meta";
import { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";
import { PLAN_DOCUMENT_KEY } from "@/lib/types/task-document";
import {
  collectArtifactFacets,
  defaultArtifactFilter,
  filterArtifactRows,
  hasActiveArtifactFilters,
  normalizeArtifactTypeKey,
  type ArtifactFilter,
  type ArtifactListRow,
} from "@/lib/task-artifact-discovery";

function clearedArtifactFilter(filter: ArtifactFilter): ArtifactFilter {
  return {
    ...filter,
    query: "",
    typeKey: null,
    status: null,
    sourceSessionId: null,
    authorKey: null,
  };
}

function formatContentDelta(
  current: number | undefined,
  previous: number | undefined,
): string | null {
  if (current === undefined || previous === undefined) return null;
  const delta = current - previous;
  if (delta === 0) return null;
  const magnitude = formatNumber(Math.abs(delta));
  return delta > 0 ? `+${magnitude}` : `−${magnitude}`;
}

function buildPlanRevisionRows(
  taskId: string,
  revisions: readonly TaskPlanRevision[],
  provenance: ReturnType<typeof useArtifactProvenance>,
  t: TFunction,
): ArtifactListRow[] {
  const headRevisionNumber = Math.max(0, ...revisions.map((revision) => revision.revision_number));
  return revisions.map((revision) => {
    const source = provenance.resolvePlanRevisionSource(revision.author_session_id);
    const author = provenance.resolveAuthor(
      revision.author_kind,
      revision.author_name,
      source.session?.id,
    );
    const status = revision.revision_number === headRevisionNumber ? "current" : "superseded";
    const revisionLabel = t("task:revisionNumber", { number: revision.revision_number });
    const statusLabel =
      status === "current" ? t("task:artifactStatusCurrent") : t("task:artifactStatusSuperseded");
    const searchKey = [
      revision.title,
      revisionLabel,
      author.authorLabel,
      source.sourceLabel,
      statusLabel,
      revision.workflow_step_name,
    ]
      .filter(Boolean)
      .join(" ");
    return {
      id: revision.id,
      title: revision.title || t("task:plan"),
      searchKey,
      revisionNumber: revision.revision_number,
      typeKey: normalizeArtifactTypeKey("plan"),
      typeLabel: t("task:plan"),
      status,
      createdAt: revision.created_at,
      updatedAt: revision.updated_at,
      authorKey: author.authorKey,
      authorLabel: author.authorLabel,
      sourceTaskId: source.sourceTaskId,
      sourceSessionId: source.sourceSessionId,
      sourceLabel: source.sourceLabel,
      sourceHref: source.sourceHref,
      sourceDocumentKey: PLAN_DOCUMENT_KEY,
      sourceRevisionId: revision.id,
    };
  });
}

function PlanRevisionNoMatch({
  filter,
  onClearFilters,
}: {
  filter: ArtifactFilter;
  onClearFilters: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col items-start gap-2 px-3 py-4 text-xs text-muted-foreground">
      <span>{t("task:artifactNoMatchingRevisions")}</span>
      {hasActiveArtifactFilters(filter) && (
        <Button
          variant="outline"
          size="sm"
          className="min-h-11 cursor-pointer md:min-h-7"
          onClick={onClearFilters}
        >
          {t("task:artifactClearFilters")}
        </Button>
      )}
    </div>
  );
}

function PlanRevisionListRows({
  taskId,
  rows,
  revisionById,
  previousById,
  isSaving,
  rowConfirmTarget,
  isFinePointer,
  onRevertRequest,
  onRevertCancel,
  onRevert,
  onRowClick,
}: {
  taskId: string;
  rows: ArtifactListRow[];
  revisionById: Map<string, TaskPlanRevision>;
  previousById: Map<string, TaskPlanRevision | null>;
  isSaving: boolean;
  rowConfirmTarget: TaskPlanRevision | null;
  isFinePointer: boolean;
  onRevertRequest: (revision: TaskPlanRevision) => void;
  onRevertCancel: () => void;
  onRevert: (revision: TaskPlanRevision) => Promise<void>;
  onRowClick: (revision: TaskPlanRevision) => void;
}) {
  return (
    <ul className="divide-y">
      {rows.map((row) => {
        const rev = revisionById.get(row.id);
        if (!rev) return null;
        return (
          <TaskPlanRevisionRow
            key={rev.id}
            revision={rev}
            isCurrent={row.status === "current"}
            isSaving={isSaving}
            rowConfirmTarget={rowConfirmTarget}
            isFinePointer={isFinePointer}
            onRevertRequest={onRevertRequest}
            onRevertCancel={onRevertCancel}
            onRevert={onRevert}
          >
            <RevisionRowBody
              taskId={taskId}
              revision={rev}
              row={row}
              previousRevision={previousById.get(rev.id) ?? null}
              isCurrent={row.status === "current"}
              onRowClick={onRowClick}
            />
          </TaskPlanRevisionRow>
        );
      })}
    </ul>
  );
}

export function PlanRevisionHistoryList({
  taskId,
  revisions,
  isLoading,
  isSaving,
  rowConfirmTarget,
  isFinePointer,
  onRevertRequest,
  onRevertCancel,
  onRevert,
  onRowClick,
}: {
  taskId: string;
  revisions: TaskPlanRevision[];
  isLoading: boolean;
  isSaving: boolean;
  rowConfirmTarget: TaskPlanRevision | null;
  isFinePointer: boolean;
  onRevertRequest: (revision: TaskPlanRevision) => void;
  onRevertCancel: () => void;
  onRevert: (revision: TaskPlanRevision) => Promise<void>;
  onRowClick: (revision: TaskPlanRevision) => void;
}) {
  const { t } = useTranslation();
  const provenance = useArtifactProvenance(taskId);
  const [filter, setFilter] = useState<ArtifactFilter>(defaultArtifactFilter("revision-desc"));
  useEffect(() => {
    setFilter(defaultArtifactFilter("revision-desc"));
  }, [taskId]);

  const rows = useMemo(
    () => buildPlanRevisionRows(taskId, revisions, provenance, t),
    [taskId, revisions, provenance, t],
  );
  const facets = useMemo(() => collectArtifactFacets(rows), [rows]);
  const visibleRows = useMemo(
    () => filterArtifactRows(rows, filter, new Set(), provenance.locale),
    [rows, filter, provenance.locale],
  );
  const revisionById = useMemo(
    () => new Map(revisions.map((revision) => [revision.id, revision])),
    [revisions],
  );
  const previousById = useMemo(() => {
    const sorted = [...revisions].sort((a, b) => b.revision_number - a.revision_number);
    const map = new Map<string, TaskPlanRevision | null>();
    for (let i = 0; i < sorted.length; i++) {
      map.set(sorted[i].id, sorted[i + 1] ?? null);
    }
    return map;
  }, [revisions]);

  const clearFilters = () => setFilter(clearedArtifactFilter(filter));

  if (revisions.length === 0 && !isLoading) {
    return (
      <div className="px-3 py-6 text-center text-xs text-muted-foreground">
        {t("task:noRevisionsYetEditsWillAppear")}
      </div>
    );
  }

  return (
    <div data-testid="plan-revision-history">
      <ArtifactBrowseControls
        filter={filter}
        onChange={setFilter}
        facets={facets}
        showType={false}
        searchPlaceholder={t("task:artifactSearchRevisionsPlaceholder")}
        searchLabel={t("task:artifactSearchRevisionsLabel")}
        testIdPrefix="plan-history-"
      />
      {isLoading && (
        <div className="px-3 py-2 text-xs text-muted-foreground">{t("task:loading")}</div>
      )}
      {visibleRows.length === 0 && revisions.length > 0 && (
        <PlanRevisionNoMatch filter={filter} onClearFilters={clearFilters} />
      )}
      <PlanRevisionListRows
        taskId={taskId}
        rows={visibleRows}
        revisionById={revisionById}
        previousById={previousById}
        isSaving={isSaving}
        rowConfirmTarget={rowConfirmTarget}
        isFinePointer={isFinePointer}
        onRevertRequest={onRevertRequest}
        onRevertCancel={onRevertCancel}
        onRevert={onRevert}
        onRowClick={onRowClick}
      />
    </div>
  );
}

function RevisionRowBody({
  taskId,
  revision,
  row,
  previousRevision,
  isCurrent,
  onRowClick,
}: {
  taskId: string;
  revision: TaskPlanRevision;
  row: ArtifactListRow;
  previousRevision: TaskPlanRevision | null;
  isCurrent: boolean;
  onRowClick: (revision: TaskPlanRevision) => void;
}) {
  const { t } = useTranslation();
  const [, setTick] = useState(0);
  useEffect(() => {
    const id = setInterval(() => setTick((value) => value + 1), 30_000);
    return () => clearInterval(id);
  }, []);
  return (
    <>
      <button
        type="button"
        onClick={() => onRowClick(revision)}
        className="min-w-0 flex-1 cursor-pointer text-left"
        data-testid="plan-revision-row-body"
      >
        <RevisionRowHeader revision={revision} row={row} isCurrent={isCurrent} />
        <div className="mt-1 flex flex-wrap items-center gap-1.5">
          <ArtifactAuthorBadge label={row.authorLabel} testId="plan-revision-author" />
        </div>
        <RevisionTimeMeta revision={revision} row={row} previousRevision={previousRevision} />
        {revision.revert_of_revision_id && (
          <div
            className="mt-1 flex items-center gap-1 text-[11px] text-muted-foreground"
            data-testid="plan-revision-revert-marker"
          >
            <IconRestore className="h-3 w-3" />
            {t("task:restoredFromEarlierVersion")}
          </div>
        )}
      </button>
      <ArtifactSourceAction
        href={row.sourceHref}
        label={row.sourceLabel}
        testId="plan-revision-source-action"
        artifactTaskId={taskId}
        sourceTaskId={row.sourceTaskId}
        sourceSessionId={row.sourceSessionId}
        documentKey={row.sourceDocumentKey}
        revisionId={row.sourceRevisionId}
        revisionNumber={row.revisionNumber}
      />
    </>
  );
}

function RevisionRowHeader({
  revision,
  row,
  isCurrent,
}: {
  revision: TaskPlanRevision;
  row: ArtifactListRow;
  isCurrent: boolean;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-wrap items-center gap-2">
      <span className="min-w-0 truncate text-xs font-semibold">
        {t("task:artifactTitleWithRevision", {
          title: row.title,
          revision: t("task:revisionNumber", { number: revision.revision_number }),
        })}
      </span>
      {isCurrent && (
        <Badge
          variant="secondary"
          className="h-4 px-1.5 text-[10px]"
          data-testid="plan-revision-current-badge"
        >
          {t("task:current")}
        </Badge>
      )}
      {!isCurrent && <ArtifactStatusBadge status="superseded" />}
      {revision.workflow_step_id && (
        <WorkflowStepMessageBadge
          workflow={{
            stepId: revision.workflow_step_id,
            stepName: revision.workflow_step_name,
            stepColor: revision.workflow_step_color,
          }}
          size="xs"
          tooltipI18nKey="task:planRevisionWorkflowStepTooltip"
        />
      )}
    </div>
  );
}

function RevisionTimeMeta({
  revision,
  row,
  previousRevision,
}: {
  revision: TaskPlanRevision;
  row: ArtifactListRow;
  previousRevision: TaskPlanRevision | null;
}) {
  const { t } = useTranslation();
  const timestamp = formatPreciseTime(revision.updated_at);
  const delta = formatContentDelta(revision.content_length, previousRevision?.content_length);
  const wasCoalesced = revision.updated_at !== revision.created_at;
  return (
    <div
      className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground"
      data-testid="plan-revision-time"
    >
      <span>{timestamp}</span>
      <ArtifactTimestamps createdAt={row.createdAt} updatedAt={row.updatedAt} />
      {revision.content_length !== undefined && (
        <span data-testid="plan-revision-char-count">
          {t("task:planRevisionCharCount", {
            count: revision.content_length,
            formatted: formatNumber(revision.content_length),
          })}
        </span>
      )}
      {delta && (
        <span
          className={
            delta.startsWith("+") ? "text-emerald-600 dark:text-emerald-400" : "text-destructive"
          }
          data-testid="plan-revision-delta"
          title={t("task:planRevisionDeltaTooltip", { delta })}
        >
          {delta}
        </span>
      )}
      {wasCoalesced && (
        <span data-testid="plan-revision-coalesced-hint">{t("task:planRevisionEdited")}</span>
      )}
    </div>
  );
}
