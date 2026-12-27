"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { IconChevronDown, IconChevronRight, IconClock, IconLoader2 } from "@tabler/icons-react";
import { useAppStore } from "@/components/state-provider";
import { PanelBody, PanelRoot } from "./panel-primitives";
import { MarkdownPreviewRenderer } from "./markdown-preview-content";
import { DocumentSelectionComment } from "./document-selection-comment";
import { TaskContractConstraints } from "./task-contract-constraints";
import { useTaskDocumentReview } from "@/hooks/domains/task/use-task-documents";
import { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";
import {
  useDocumentHeadingSlugPrefix,
  useDocumentSectionHeadingFocus,
} from "@/hooks/domains/task/use-document-section-heading";
import { setPanelTitle } from "@/lib/layout/panel-portal-manager";
import {
  ArtifactAuthorBadge,
  ArtifactSourceAction,
  ArtifactStatusBadge,
  ArtifactTimestamps,
  ArtifactTypeBadge,
} from "./artifact-row-meta";
import { ArtifactBrowseControls } from "./artifact-browse-controls";
import { buildDocumentRevisionRows } from "./task-document-review-rows";
import {
  artifactTypeDisplayLabel,
  collectArtifactFacets,
  defaultArtifactFilter,
  filterArtifactRows,
  hasActiveArtifactFilters,
  type ArtifactFilter,
  type ArtifactListRow,
} from "@/lib/task-artifact-discovery";
import {
  TASK_CONTRACT_DOCUMENT_KEY,
  type TaskDocumentDetail,
  type TaskDocumentRevision,
} from "@/lib/types/task-document";
import {
  validateDocumentHeadingQuery,
  type DocumentHeadingIntent,
} from "@/lib/kandev-links/heading-slug";

const RETRY_KEY = "task:retry";

type Props = {
  panelId: string;
  taskId: string | null;
  documentKey: string;
  headingIntent?: DocumentHeadingIntent | null;
  onReturnToDocuments?: () => void;
};

function ReviewLoadingState() {
  const { t } = useTranslation();
  return (
    <div className="flex h-full items-center justify-center text-muted-foreground">
      <IconLoader2 className="mr-2 h-5 w-5 animate-spin" />
      <span className="text-sm">{t("task:loading")}</span>
    </div>
  );
}

function ReviewErrorState({
  unavailable,
  onReturnToDocuments,
  onRetry,
}: {
  unavailable: boolean;
  onReturnToDocuments?: () => void;
  onRetry: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-muted-foreground">
      <span className="text-sm">
        {unavailable ? t("task:documentUnavailable") : t("task:documentReviewLoadFailed")}
      </span>
      <div className="flex items-center gap-2">
        {unavailable && onReturnToDocuments && (
          <Button
            variant="outline"
            size="sm"
            className="cursor-pointer"
            onClick={onReturnToDocuments}
            data-testid="document-return-to-documents"
          >
            {t("task:backToDocuments")}
          </Button>
        )}
        <Button variant="outline" size="sm" className="cursor-pointer" onClick={onRetry}>
          {t(RETRY_KEY)}
        </Button>
      </div>
    </div>
  );
}

function ReviewEmptyState() {
  const { t } = useTranslation();
  return (
    <div className="flex h-full items-center justify-center text-muted-foreground">
      <span className="text-sm">{t("task:documentReviewEmpty")}</span>
    </div>
  );
}

function ReviewHeader({
  taskId,
  detail,
  provenance,
}: {
  taskId: string | null;
  detail: TaskDocumentDetail;
  provenance: ReturnType<typeof useArtifactProvenance>;
}) {
  const { t } = useTranslation();
  const source = provenance.resolveGeneralSource(detail.source_task_id, detail.source_session_id);
  const author = provenance.resolveAuthor(
    detail.author_kind,
    detail.author_name,
    source.session?.id,
  );
  const status = detail.latest_revision_number > 0 ? "current" : "unversioned";
  const revisionLabel =
    detail.latest_revision_number > 0
      ? t("task:revisionNumber", { number: detail.latest_revision_number })
      : t("task:artifactStatusUnversioned");
  return (
    <div className="flex flex-col gap-1 border-b border-border/80 px-3 py-2">
      <div className="flex min-w-0 items-center gap-2">
        <h2 className="min-w-0 truncate text-sm font-medium">{detail.title}</h2>
        <span className="shrink-0 text-xs text-muted-foreground">{revisionLabel}</span>
        <ArtifactSourceAction
          href={source.sourceHref}
          label={source.sourceLabel}
          testId="document-source-label"
          artifactTaskId={taskId}
          sourceTaskId={source.sourceTaskId}
          sourceSessionId={source.sourceSessionId}
          documentKey={detail.key}
          revisionNumber={detail.latest_revision_number}
        />
      </div>
      <div className="flex flex-wrap items-center gap-1.5">
        <ArtifactTypeBadge label={artifactTypeDisplayLabel(detail.type, t)} />
        <ArtifactStatusBadge status={status} />
        <ArtifactAuthorBadge label={author.authorLabel} />
        <ArtifactTimestamps
          createdAt={detail.created_at ?? detail.updated_at}
          updatedAt={detail.updated_at}
        />
      </div>
    </div>
  );
}

function ReviewNotices({
  refreshFailed,
  sectionUnavailable,
  onRetry,
}: {
  refreshFailed: boolean;
  sectionUnavailable: boolean;
  onRetry: () => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      {refreshFailed && (
        <div
          role="alert"
          className="flex items-center justify-between gap-2 border-b border-destructive/30 bg-destructive/10 px-3 py-1.5 text-xs text-destructive"
          data-testid="document-refresh-error"
        >
          <span>{t("task:documentReviewLoadFailed")}</span>
          <Button
            variant="outline"
            size="sm"
            className="min-h-11 cursor-pointer md:min-h-7"
            onClick={onRetry}
          >
            {t(RETRY_KEY)}
          </Button>
        </div>
      )}
      {sectionUnavailable && (
        <div
          role="status"
          className="border-b border-border/60 bg-muted/30 px-3 py-1.5 text-xs text-muted-foreground"
          data-testid="document-section-unavailable"
        >
          {t("task:sectionUnavailable")}
        </div>
      )}
    </>
  );
}

function buildHeadingIntentKey(
  taskId: string | null,
  documentKey: string,
  headingSlug: string | null,
  requestId: number | undefined,
): string | null {
  if (!headingSlug || !taskId || !documentKey) return null;
  return `${taskId}:${documentKey}:${requestId ?? 0}:${headingSlug}`;
}

function resolveReviewDisplayState(
  review: ReturnType<typeof useTaskDocumentReview>,
  hasCurrentDetail: boolean,
  scopeTransitioning: boolean,
): "loading" | "error" | "empty" | "ready" {
  if (!hasCurrentDetail) {
    if (review.status === "loading" || scopeTransitioning) return "loading";
    if (review.status === "error") return "error";
    return "empty";
  }
  return "ready";
}

/** Read-only Review surface for a non-plan task document. The Plan key keeps
 *  using the editable TaskPlanPanel; this component never edits or comments. */
export function TaskDocumentReviewContent({
  panelId,
  taskId,
  documentKey,
  headingIntent,
  onReturnToDocuments,
}: Props) {
  const review = useTaskDocumentReview(taskId, documentKey);
  const provenance = useArtifactProvenance(taskId);
  const activeSessionId = useAppStore((state) => state.tasks.activeSessionId);
  const bodyRef = useRef<HTMLDivElement>(null);
  const [revisionsOpen, setRevisionsOpen] = useState(false);
  const headingSlugPrefix = useDocumentHeadingSlugPrefix();
  const headingSlug = validateDocumentHeadingQuery(headingIntent?.headingSlug);
  const currentDetail = review.detail && review.detail.key === documentKey ? review.detail : null;
  const scopeTransitioning = Boolean(review.detail && !currentDetail);
  const intentKey = buildHeadingIntentKey(
    taskId,
    documentKey,
    headingSlug,
    headingIntent?.requestId,
  );
  const sectionUnavailable = useDocumentSectionHeadingFocus(
    bodyRef,
    headingSlug,
    intentKey,
    currentDetail,
  );

  useEffect(() => {
    if (currentDetail) setPanelTitle(panelId, currentDetail.title);
  }, [panelId, currentDetail]);

  const displayState = resolveReviewDisplayState(
    review,
    Boolean(currentDetail),
    scopeTransitioning,
  );
  if (displayState === "loading") return <ReviewLoadingState />;
  if (displayState === "error") {
    return (
      <ReviewErrorState
        unavailable={review.errorKind === "unavailable"}
        onReturnToDocuments={onReturnToDocuments}
        onRetry={review.reload}
      />
    );
  }
  if (displayState === "empty" || !currentDetail) return <ReviewEmptyState />;

  return (
    <PanelRoot data-testid="task-document-review">
      <ReviewHeader taskId={taskId} detail={currentDetail} provenance={provenance} />
      <ReviewNotices
        refreshFailed={review.status === "error"}
        sectionUnavailable={sectionUnavailable}
        onRetry={review.reload}
      />
      {taskId && documentKey === TASK_CONTRACT_DOCUMENT_KEY && (
        <TaskContractConstraints
          taskId={taskId}
          revision={currentDetail.latest_revision_number}
          onChanged={review.reload}
        />
      )}
      <PanelBody padding={false} scroll>
        <div
          ref={bodyRef}
          className="markdown-body max-w-3xl p-6"
          data-testid="task-document-review-body"
        >
          <MarkdownPreviewRenderer
            content={currentDetail.content}
            taskId={taskId}
            headingSlugPrefix={headingSlugPrefix}
          />
        </div>
      </PanelBody>
      <DocumentSelectionComment
        containerRef={bodyRef}
        documentKey={documentKey}
        revision={currentDetail.latest_revision_number}
        sessionId={activeSessionId ?? null}
      />
      <DocumentRevisionDisclosure
        open={revisionsOpen}
        onToggle={() => setRevisionsOpen((value) => !value)}
        taskId={taskId}
        documentKey={documentKey}
        detail={currentDetail}
        revisions={review.revisions}
        revisionsStatus={review.revisionsStatus}
        hasMore={review.hasMoreRevisions}
        onLoadMore={review.loadMoreRevisions}
        onRetryInitial={review.reload}
      />
    </PanelRoot>
  );
}

function RevisionRowsList({ taskId, rows }: { taskId: string | null; rows: ArtifactListRow[] }) {
  const { t } = useTranslation();
  return (
    <ul className="space-y-1 px-2 pb-2" data-testid="document-revision-list">
      {rows.map((row) => (
        <li
          key={row.id}
          className="flex min-w-0 flex-col gap-1 rounded-md px-2 py-1.5 text-xs"
          data-testid="document-revision-row"
        >
          <div className="flex min-w-0 items-start gap-2">
            <span className="min-w-0 flex-1 truncate font-medium">
              {t("task:artifactTitleWithRevision", {
                title: row.title,
                revision: t("task:revisionNumber", { number: row.revisionNumber }),
              })}
            </span>
            <ArtifactSourceAction
              href={row.sourceHref}
              label={row.sourceLabel}
              testId="revision-source-action"
              artifactTaskId={taskId}
              sourceTaskId={row.sourceTaskId}
              sourceSessionId={row.sourceSessionId}
              documentKey={row.sourceDocumentKey}
              revisionId={row.sourceRevisionId}
              revisionNumber={row.revisionNumber}
            />
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <ArtifactStatusBadge status={row.status} />
            <ArtifactAuthorBadge label={row.authorLabel} />
            <ArtifactTimestamps createdAt={row.createdAt} updatedAt={row.updatedAt} />
          </div>
        </li>
      ))}
    </ul>
  );
}

function RevisionNoMatch({
  filter,
  onClearFilters,
}: {
  filter: ArtifactFilter;
  onClearFilters: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col items-start gap-2 px-3 py-2 text-xs text-muted-foreground">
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

function RevisionLoadError({ showRetry, onRetry }: { showRetry: boolean; onRetry: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col items-start gap-2 px-3 py-3 text-xs text-muted-foreground">
      <span>{t("task:artifactCouldNotLoadRevisionHistory")}</span>
      {showRetry && (
        <Button
          variant="outline"
          size="sm"
          className="min-h-11 cursor-pointer md:min-h-7"
          onClick={onRetry}
        >
          {t(RETRY_KEY)}
        </Button>
      )}
    </div>
  );
}

function RevisionFooter({
  hasMore,
  revisionsStatus,
  onLoadMore,
}: {
  hasMore: boolean;
  revisionsStatus: string;
  onLoadMore: () => void;
}) {
  const { t } = useTranslation();
  if (!hasMore) return null;
  return (
    <div className="px-3 pb-2">
      <Button
        variant="ghost"
        size="sm"
        className="min-h-11 cursor-pointer text-xs md:min-h-7"
        onClick={onLoadMore}
        disabled={revisionsStatus === "loading"}
      >
        {t("task:loadMoreRevisions")}
      </Button>
    </div>
  );
}

function DocumentRevisionBody({
  taskId,
  documentKey,
  detail,
  revisions,
  revisionsStatus,
  hasMore,
  onLoadMore,
  onRetryInitial,
}: {
  taskId: string | null;
  documentKey: string;
  detail: TaskDocumentDetail;
  revisions: TaskDocumentRevision[];
  revisionsStatus: string;
  hasMore: boolean;
  onLoadMore: () => void;
  onRetryInitial: () => void;
}) {
  const { t } = useTranslation();
  const provenance = useArtifactProvenance(taskId);
  const [filter, setFilter] = useState<ArtifactFilter>(defaultArtifactFilter("revision-desc"));
  useEffect(() => {
    setFilter(defaultArtifactFilter("revision-desc"));
  }, [taskId, documentKey]);
  const rows = useMemo(
    () => buildDocumentRevisionRows(detail, revisions, provenance, t),
    [detail, revisions, provenance, t],
  );
  const facets = useMemo(() => collectArtifactFacets(rows), [rows]);
  const visibleRows = useMemo(
    () => filterArtifactRows(rows, filter, new Set(), provenance.locale),
    [rows, filter, provenance.locale],
  );
  const loadError = revisionsStatus === "error";
  const clearFilters = () =>
    setFilter({
      ...filter,
      query: "",
      typeKey: null,
      status: null,
      sourceSessionId: null,
      authorKey: null,
    });

  return (
    <div className="max-h-80 overflow-y-auto" data-testid="document-revisions-body">
      <ArtifactBrowseControls
        filter={filter}
        onChange={setFilter}
        facets={facets}
        showType={false}
        searchPlaceholder={t("task:artifactSearchRevisionsPlaceholder")}
        searchLabel={t("task:artifactSearchRevisionsLabel")}
        scopeNote={hasMore ? t("task:artifactLoadedPagesScope") : null}
        testIdPrefix="revisions-"
      />
      {revisionsStatus === "loading" && revisions.length === 0 && (
        <div className="flex items-center gap-2 px-3 py-3 text-xs text-muted-foreground">
          <IconLoader2 className="h-3.5 w-3.5 animate-spin" />
          {t("task:loading")}
        </div>
      )}
      {loadError && revisions.length === 0 && (
        <RevisionLoadError showRetry onRetry={onRetryInitial} />
      )}
      {revisions.length > 0 && <RevisionRowsList taskId={taskId} rows={visibleRows} />}
      {revisions.length > 0 && visibleRows.length === 0 && (
        <RevisionNoMatch filter={filter} onClearFilters={clearFilters} />
      )}
      {revisions.length === 0 && revisionsStatus === "success" && (
        <p className="px-3 py-2 text-xs text-muted-foreground">{t("task:noRevisionsYet")}</p>
      )}
      {loadError && revisions.length > 0 && (
        <div className="flex items-center justify-between gap-2 px-3 py-2 text-xs text-muted-foreground">
          <span>{t("task:artifactCouldNotLoadRevisionHistory")}</span>
          <Button
            variant="outline"
            size="sm"
            className="min-h-11 cursor-pointer md:min-h-7"
            onClick={onLoadMore}
          >
            {t(RETRY_KEY)}
          </Button>
        </div>
      )}
      <RevisionFooter hasMore={hasMore} revisionsStatus={revisionsStatus} onLoadMore={onLoadMore} />
    </div>
  );
}

function DocumentRevisionDisclosure({
  open,
  onToggle,
  taskId,
  documentKey,
  detail,
  revisions,
  revisionsStatus,
  hasMore,
  onLoadMore,
  onRetryInitial,
}: {
  open: boolean;
  onToggle: () => void;
  taskId: string | null;
  documentKey: string;
  detail: TaskDocumentDetail;
  revisions: TaskDocumentRevision[];
  revisionsStatus: string;
  hasMore: boolean;
  onLoadMore: () => void;
  onRetryInitial: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="shrink-0 border-t border-border/60" data-testid="document-revisions">
      <button
        type="button"
        className="flex w-full cursor-pointer items-center gap-1.5 px-3 py-2 text-xs text-muted-foreground hover:bg-accent/40"
        onClick={onToggle}
        aria-expanded={open}
        data-testid="document-revisions-toggle"
      >
        {open ? (
          <IconChevronDown className="h-3.5 w-3.5" />
        ) : (
          <IconChevronRight className="h-3.5 w-3.5" />
        )}
        <IconClock className="h-3.5 w-3.5" />
        {t("task:revisionHistory")}
      </button>
      {open && (
        <DocumentRevisionBody
          taskId={taskId}
          documentKey={documentKey}
          detail={detail}
          revisions={revisions}
          revisionsStatus={revisionsStatus}
          hasMore={hasMore}
          onLoadMore={onLoadMore}
          onRetryInitial={onRetryInitial}
        />
      )}
    </div>
  );
}
