"use client";

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { IconLoader2 } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import { ToggleGroup, ToggleGroupItem } from "@kandev/ui/toggle-group";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import type { TaskPlanRevision } from "@/lib/types/http";
import { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";
import {
  buildDiffBlocks,
  inlineLineDiff,
  diffSummary,
  type DiffBlock,
  type DiffLine,
  type DiffLineKind,
  type DiffInlinePart,
  type DiffViewLine,
  type DiffAlignedRow,
  type DiffHunkBlock,
  type DiffContextBlock,
} from "./task-plan-diff";
import { ComparisonSelectionHeader } from "./task-plan-diff-selection-header";

export type PlanComparisonSelection = { beforeId: string; afterId: string };

type Props = {
  taskId: string;
  selection: PlanComparisonSelection;
  revisions: TaskPlanRevision[];
  loadContent: (revisionId: string) => Promise<string>;
  onClose: () => void;
  onSelectBefore: (revisionId: string) => void;
  /** Restore the older revision (the "before" side). */
  onRestoreOlder: (revisionId: string) => void;
};

type DiffMode = "unified" | "split";

type ComparisonLoad =
  | { key: string; state: "loading" }
  | { key: string; state: "error" }
  | { key: string; state: "ready"; before: string; after: string };

const KIND_CLASS: Record<DiffLineKind, string> = {
  add: "bg-emerald-500/10 border-l-2 border-emerald-500/60",
  remove: "bg-rose-500/10 border-l-2 border-rose-500/60",
  context: "border-l-2 border-transparent",
};

const KIND_PREFIX: Record<DiffLineKind, string> = {
  add: "+",
  remove: "−",
  context: " ",
};

const ROW_CLASS = "flex min-w-0 gap-2 whitespace-pre-wrap break-words px-3 py-0.5 leading-relaxed";
const GUTTER_CLASS =
  "w-8 shrink-0 select-none text-right text-[10px] text-muted-foreground tabular-nums";
const HUNK_HEADER_CLASS =
  "border-y border-border/70 bg-muted/50 px-3 py-1 text-[11px] text-muted-foreground";

function ComparisonUnavailable({ onClose, testId }: { onClose: () => void; testId: string }) {
  const { t } = useTranslation();
  return (
    <div
      className="flex min-h-0 flex-1 flex-col"
      data-testid={testId}
      data-legacy-testid="plan-revision-diff-dialog"
    >
      <div
        className="flex flex-1 items-center justify-center p-6 text-sm text-muted-foreground"
        data-testid="plan-revision-diff-unavailable"
      >
        {t("task:selectedRevisionUnavailable")}
      </div>
      <ComparisonFooter onClose={onClose} />
    </div>
  );
}

function ComparisonFooter({
  before,
  onClose,
  onRestoreOlder,
}: {
  before?: TaskPlanRevision;
  onClose: () => void;
  onRestoreOlder?: (revisionId: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-border/60 pt-2"
      data-testid="plan-revision-diff-footer"
    >
      <Button
        variant="outline"
        onClick={onClose}
        className="min-h-11 cursor-pointer md:min-h-7"
        data-testid="plan-revision-diff-close"
      >
        {t("task:close")}
      </Button>
      {before && onRestoreOlder && (
        <Button
          onClick={() => onRestoreOlder(before.id)}
          className="min-h-11 cursor-pointer md:min-h-7"
          data-testid="plan-revision-diff-restore"
        >
          {t("task:restoreVersion", { version: before.revision_number })}
        </Button>
      )}
    </div>
  );
}

/** Inline comparison view rendered inside the Plan panel. It never mounts a
 *  dialog, overlay or drawer; leaving comparison returns to the same Plan. */
export function PlanRevisionComparisonView({
  taskId,
  selection,
  revisions,
  loadContent,
  onClose,
  onSelectBefore,
  onRestoreOlder,
}: Props): ReactNode {
  const { t } = useTranslation();
  const provenance = useArtifactProvenance(taskId);
  const before = revisions.find((revision) => revision.id === selection.beforeId) ?? null;
  const after = revisions.find((revision) => revision.id === selection.afterId) ?? null;
  if (!before || !after) {
    return <ComparisonUnavailable onClose={onClose} testId="plan-revision-diff-view" />;
  }
  const title = t("task:compareRevisions", {
    before: before.revision_number,
    after: after.revision_number,
  });
  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-2 p-2"
      data-testid="plan-revision-diff-view"
      data-legacy-testid="plan-revision-diff-dialog"
      role="region"
      aria-label={title}
    >
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        <h2 className="min-w-0 truncate text-sm font-medium" data-testid="plan-revision-diff-title">
          {title}
        </h2>
        <span className="text-[11px] text-muted-foreground">
          {t("task:lineLevelDiffBetweenTheTwo")}
        </span>
      </div>
      <ComparisonBody
        before={before}
        after={after}
        revisions={revisions}
        provenance={provenance}
        loadContent={loadContent}
        onClose={onClose}
        onSelectBefore={onSelectBefore}
        onRestoreOlder={onRestoreOlder}
      />
    </div>
  );
}

function ComparisonBody({
  before,
  after,
  revisions,
  provenance,
  loadContent,
  onClose,
  onSelectBefore,
  onRestoreOlder,
}: {
  before: TaskPlanRevision;
  after: TaskPlanRevision;
  revisions: TaskPlanRevision[];
  provenance: ReturnType<typeof useArtifactProvenance>;
  loadContent: (revisionId: string) => Promise<string>;
  onClose: () => void;
  onSelectBefore: (revisionId: string) => void;
  onRestoreOlder: (revisionId: string) => void;
}) {
  const olderOptions = useMemo(
    () =>
      [...revisions]
        .filter((revision) => revision.revision_number < after.revision_number)
        .sort((a, b) => b.revision_number - a.revision_number),
    [revisions, after],
  );
  const headRevisionNumber = Math.max(0, ...revisions.map((revision) => revision.revision_number));
  return (
    <>
      <ComparisonSelectionHeader
        before={before}
        after={after}
        afterIsCurrent={after.revision_number === headRevisionNumber}
        olderOptions={olderOptions}
        provenance={provenance}
        onSelectBefore={onSelectBefore}
      />
      <DiffBody
        before={before}
        after={after}
        loadContent={loadContent}
        onRestoreOlder={onRestoreOlder}
        onClose={onClose}
      />
    </>
  );
}

function DiffBody({
  before,
  after,
  loadContent,
  onRestoreOlder,
  onClose,
}: {
  before: TaskPlanRevision;
  after: TaskPlanRevision;
  loadContent: (revisionId: string) => Promise<string>;
  onRestoreOlder: (revisionId: string) => void;
  onClose: () => void;
}) {
  const [mode, setMode] = useState<DiffMode>("unified");
  const [retryToken, setRetryToken] = useState(0);
  const load = useComparisonLoad(before, after, loadContent, retryToken);
  const ready = load.state === "ready";
  const lines = useMemo(() => {
    if (!ready) return null;
    return inlineLineDiff(load.before, load.after);
  }, [ready, load]);
  const blocks = useMemo(() => (lines ? buildDiffBlocks(lines) : null), [lines]);
  const summary = lines ? diffSummary(lines) : null;
  const hasChanges = Boolean(summary && (summary.added > 0 || summary.removed > 0));

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2" data-testid="plan-revision-diff-content">
      <DiffToolbar
        summary={summary}
        isLoading={load.state === "loading"}
        mode={mode}
        onModeChange={setMode}
      />
      <DiffViewport
        load={load}
        mode={mode}
        blocks={blocks}
        hasChanges={hasChanges}
        onRetry={() => setRetryToken((token) => token + 1)}
      />
      <ComparisonFooter before={before} onClose={onClose} onRestoreOlder={onRestoreOlder} />
    </div>
  );
}

function DiffToolbar({
  summary,
  isLoading,
  mode,
  onModeChange,
}: {
  summary: ReturnType<typeof diffSummary> | null;
  isLoading: boolean;
  mode: DiffMode;
  onModeChange: (mode: DiffMode) => void;
}) {
  const { t } = useTranslation();
  let summaryText: string | null = null;
  if (summary) {
    summaryText = t("task:addedRemoved", { added: summary.added, removed: summary.removed });
  } else if (isLoading) {
    summaryText = t("task:loading2");
  }
  return (
    <div className="flex shrink-0 items-center justify-between gap-2">
      <div className="text-[11px] text-muted-foreground" data-testid="plan-revision-diff-summary">
        {summaryText}
      </div>
      <ToggleGroup
        type="single"
        size="sm"
        value={mode}
        onValueChange={(value) => {
          if (value === "unified" || value === "split") onModeChange(value);
        }}
        data-testid="plan-revision-diff-mode-toggle"
      >
        <ToggleGroupItem
          value="unified"
          className="cursor-pointer px-2 text-xs"
          data-testid="plan-revision-diff-mode-unified"
        >
          {t("task:unified")}
        </ToggleGroupItem>
        <ToggleGroupItem
          value="split"
          className="cursor-pointer px-2 text-xs"
          data-testid="plan-revision-diff-mode-split"
        >
          {t("task:split")}
        </ToggleGroupItem>
      </ToggleGroup>
    </div>
  );
}

function DiffViewport({
  load,
  mode,
  blocks,
  hasChanges,
  onRetry,
}: {
  load: ComparisonLoad;
  mode: DiffMode;
  blocks: DiffBlock[] | null;
  hasChanges: boolean;
  onRetry: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="min-h-0 flex-1 overflow-auto overscroll-contain rounded border border-border bg-muted/20 font-mono text-xs"
      data-testid="plan-revision-diff-body"
      role="region"
      aria-label={t("task:lineLevelDiffBetweenTheTwo")}
      tabIndex={0}
    >
      {load.state === "loading" && <DiffLoading />}
      {load.state === "error" && <DiffError onRetry={onRetry} />}
      {load.state === "ready" && blocks && !hasChanges && (
        <DiffMessage>{t("task:artifactNoChangesBetweenRevisions")}</DiffMessage>
      )}
      {load.state === "ready" && blocks && hasChanges && mode === "split" && (
        <SplitDiff blocks={blocks} />
      )}
      {load.state === "ready" && blocks && hasChanges && mode === "unified" && (
        <UnifiedDiff blocks={blocks} />
      )}
    </div>
  );
}

function DiffError({ onRetry }: { onRetry: () => void }) {
  const { t } = useTranslation();
  return (
    <div
      className="flex flex-col items-start gap-2 p-3 text-destructive"
      role="alert"
      data-testid="plan-revision-diff-error"
    >
      <span>{t("task:artifactCouldNotLoadRevisions")}</span>
      <Button
        variant="outline"
        size="sm"
        className="min-h-11 cursor-pointer md:min-h-7"
        onClick={onRetry}
        data-testid="plan-revision-diff-retry"
      >
        {t("task:retry")}
      </Button>
    </div>
  );
}

function useComparisonLoad(
  before: TaskPlanRevision,
  after: TaskPlanRevision,
  loadContent: (revisionId: string) => Promise<string>,
  retryToken: number,
): ComparisonLoad {
  const key = `${before.id}:${before.updated_at}:${after.id}:${after.updated_at}:${retryToken}`;
  const [load, setLoad] = useState<ComparisonLoad>({ key, state: "loading" });
  const keyRef = useRef(key);
  keyRef.current = key;
  const beforeRef = useRef(before);
  const afterRef = useRef(after);
  beforeRef.current = before;
  afterRef.current = after;

  useEffect(() => {
    let cancelled = false;
    setLoad({ key, state: "loading" });
    Promise.all([loadContent(beforeRef.current.id), loadContent(afterRef.current.id)])
      .then(([beforeContent, afterContent]) => {
        if (cancelled || keyRef.current !== key) return;
        setLoad({ key, state: "ready", before: beforeContent, after: afterContent });
      })
      .catch(() => {
        if (cancelled || keyRef.current !== key) return;
        setLoad({ key, state: "error" });
      });
    return () => {
      cancelled = true;
    };
  }, [key, loadContent]);

  return load.key === key ? load : { key, state: "loading" };
}

function UnifiedDiff({ blocks }: { blocks: DiffBlock[] }) {
  return (
    <div className="min-w-full" data-testid="plan-revision-diff-unified">
      {blocks.map((block, blockIndex) => {
        if (block.kind === "context") {
          return (
            <UnifiedLines
              key={`context-${blockIndex}`}
              lines={block.rows
                .map((row) => row.after)
                .filter((line): line is DiffViewLine => line !== null)}
            />
          );
        }
        return (
          <DiffHunkSection key={`hunk-${block.index}`} block={block}>
            <div
              className={HUNK_HEADER_CLASS}
              data-testid="plan-revision-diff-hunk-header"
              data-hunk-index={block.index}
            >
              {block.header.text}
            </div>
            <UnifiedLines lines={block.lines} />
          </DiffHunkSection>
        );
      })}
    </div>
  );
}

function DiffHunkSection({ block, children }: { block: DiffHunkBlock; children: ReactNode }) {
  return (
    <div data-testid="plan-revision-diff-hunk" data-hunk-index={block.index}>
      {children}
    </div>
  );
}

function UnifiedLines({ lines }: { lines: readonly DiffViewLine[] }) {
  return (
    <ul className="min-w-full">
      {lines.map((line, index) => (
        <UnifiedLineRow
          key={`${line.kind}-${line.oldLineNumber}-${line.newLineNumber}-${index}`}
          line={line}
        />
      ))}
    </ul>
  );
}

function UnifiedLineRow({ line }: { line: DiffViewLine }) {
  return (
    <li
      className={cn(ROW_CLASS, KIND_CLASS[line.kind])}
      data-testid="plan-revision-diff-line"
      data-line-kind={line.kind}
      data-old-line-number={line.oldLineNumber ?? undefined}
      data-new-line-number={line.newLineNumber ?? undefined}
    >
      <span className={GUTTER_CLASS} data-testid="plan-revision-diff-old-line-number">
        {line.oldLineNumber ?? ""}
      </span>
      <span className={GUTTER_CLASS} data-testid="plan-revision-diff-new-line-number">
        {line.newLineNumber ?? ""}
      </span>
      <span
        className="w-3 shrink-0 select-none text-muted-foreground"
        data-testid="plan-revision-diff-prefix"
      >
        {KIND_PREFIX[line.kind]}
      </span>
      <DiffLineText line={line} />
    </li>
  );
}

function DiffLineText({ line }: { line: DiffLine }) {
  if (!line.replacement) {
    return <span className="min-w-0 flex-1 break-words">{line.text || " "}</span>;
  }
  return (
    <span className="min-w-0 flex-1 break-words">
      <InlineParts parts={line.replacement} kind={line.kind} />
    </span>
  );
}

function InlineParts({ parts, kind }: { parts: readonly DiffInlinePart[]; kind: DiffLineKind }) {
  return (
    <>
      {parts.map((part, index) =>
        part.edited ? (
          <span
            key={index}
            className={cn("rounded-sm", kind === "add" ? "bg-emerald-500/30" : "bg-rose-500/30")}
            data-testid="plan-revision-diff-inline-change"
            data-edited="true"
          >
            {part.text}
          </span>
        ) : (
          <span key={index}>{part.text}</span>
        ),
      )}
    </>
  );
}

function SplitDiff({ blocks }: { blocks: DiffBlock[] }) {
  return (
    <div className="min-w-full" data-testid="plan-revision-diff-split">
      {blocks.map((block, blockIndex) =>
        block.kind === "context" ? (
          <SplitContextSection key={`context-${blockIndex}`} block={block} />
        ) : (
          <DiffHunkSection key={`hunk-${block.index}`} block={block}>
            <div
              className={HUNK_HEADER_CLASS}
              data-testid="plan-revision-diff-hunk-header"
              data-hunk-index={block.index}
            >
              {block.header.text}
            </div>
            {block.rows.map((row, rowIndex) => (
              <SplitRow key={rowIndex} row={row} hunkIndex={block.index} rowIndex={rowIndex} />
            ))}
          </DiffHunkSection>
        ),
      )}
    </div>
  );
}

function SplitContextSection({ block }: { block: DiffContextBlock }) {
  return (
    <div data-testid="plan-revision-diff-context">
      {block.rows.map((row, rowIndex) => (
        <SplitRow key={rowIndex} row={row} rowIndex={rowIndex} />
      ))}
    </div>
  );
}

function SplitRow({
  row,
  rowIndex,
  hunkIndex,
}: {
  row: DiffAlignedRow;
  rowIndex: number;
  hunkIndex?: number;
}) {
  return (
    <div
      className="grid grid-cols-2 divide-x divide-border"
      data-testid="plan-revision-diff-split-row"
      data-row-index={rowIndex}
      data-hunk-index={hunkIndex}
    >
      <SplitCell side="before" line={row.before} />
      <SplitCell side="after" line={row.after} />
    </div>
  );
}

function SplitCell({ side, line }: { side: "before" | "after"; line: DiffViewLine | null }) {
  if (!line) {
    return (
      <div
        className="min-h-[1.25rem] min-w-0 border-l-2 border-transparent bg-muted/40 px-3 py-0.5 leading-relaxed"
        data-testid="plan-revision-diff-split-cell"
        data-line-kind="empty"
        data-side={side}
        aria-hidden="true"
      />
    );
  }
  const lineNumber = side === "before" ? line.oldLineNumber : line.newLineNumber;
  return (
    <div
      className={cn(ROW_CLASS, KIND_CLASS[line.kind])}
      data-testid="plan-revision-diff-split-cell"
      data-line-kind={line.kind}
      data-side={side}
    >
      <span className={GUTTER_CLASS} data-testid="plan-revision-diff-line-number" data-side={side}>
        {lineNumber ?? ""}
      </span>
      <span
        className="w-3 shrink-0 select-none text-muted-foreground"
        data-testid="plan-revision-diff-prefix"
      >
        {KIND_PREFIX[line.kind]}
      </span>
      <DiffLineText line={line} />
    </div>
  );
}

function DiffLoading() {
  const { t } = useTranslation();
  return (
    <div className="flex items-center gap-2 p-3 text-muted-foreground">
      <IconLoader2 className="h-3.5 w-3.5 animate-spin" />
      {t("task:loading2")}
    </div>
  );
}

function DiffMessage({ children }: { children: ReactNode }) {
  return <div className="p-3 italic text-muted-foreground">{children}</div>;
}
