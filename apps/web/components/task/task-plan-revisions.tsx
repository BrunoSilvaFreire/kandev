"use client";

import { useState, useCallback, useEffect, useMemo, useRef } from "react";
import { IconHistory, IconLoader2 } from "@tabler/icons-react";
import { Popover, PopoverContent, PopoverTrigger } from "@kandev/ui/popover";
import { Button } from "@kandev/ui/button";
import { toast } from "@/lib/toast/sonner";
import type { TaskPlanRevision } from "@/lib/types/http";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import { PlanRevisionPreviewDialog } from "./task-plan-preview-dialog";
import type { PlanComparisonSelection } from "./task-plan-comparison-view";
import { RevertConfirmDialog } from "./task-plan-revert-confirm-dialog";
import { PlanRevisionHistoryList } from "./plan-revision-history";
import { useTranslation } from "react-i18next";
import { MobileRevisionRestoreConfirmation } from "./task-plan-revision-restore-actions";
import type { TFunction } from "i18next";

type TaskPlanRevisionsProps = {
  taskId: string;
  revisions: TaskPlanRevision[];
  isLoading: boolean;
  isSaving: boolean;
  onOpen: () => void;
  onRevert: (revisionId: string) => Promise<TaskPlanRevision | null>;
  loadRevisionContent: (revisionId: string) => Promise<string>;
  previewRevisionId: string | null;
  setPreviewRevision: (revisionId: string | null) => void;
  comparison: PlanComparisonSelection | null;
  onComparisonChange: (selection: PlanComparisonSelection | null) => void;
  confirmTarget: TaskPlanRevision | null;
  onConfirmTargetChange: (target: TaskPlanRevision | null) => void;
  revisionsError?: string | null;
  disabled?: boolean;
};

/** Label rendered in the UI for any user-authored revision. Display-only —
 * the backend still stamps its own author_name on the row. */
/** Catalog key, not copy — resolving at module scope freezes the locale. */
const USER_DISPLAY_NAME_KEY = "common:you";

function useMobileRevisionTarget(taskId: string, revisions: TaskPlanRevision[]) {
  const [mobileTarget, setMobileTarget] = useState<TaskPlanRevision | null>(null);
  const pendingMobileTarget = useRef<TaskPlanRevision | null>(null);
  useEffect(() => {
    if (
      mobileTarget &&
      (mobileTarget.task_id !== taskId ||
        !revisions.slice(1).some((revision) => revision.id === mobileTarget.id))
    ) {
      setMobileTarget(null);
    }
  }, [mobileTarget, revisions, taskId]);
  return { mobileTarget, setMobileTarget, pendingMobileTarget };
}

export function TaskPlanRevisions(props: TaskPlanRevisionsProps) {
  const { isFinePointer, isMobile } = useResponsiveBreakpoint();
  const [open, setOpen] = useState(false);
  const [rowConfirmTarget, setRowConfirmTarget] = useState<TaskPlanRevision | null>(null);
  const { mobileTarget, setMobileTarget, pendingMobileTarget } = useMobileRevisionTarget(
    props.taskId,
    props.revisions,
  );
  const historyTriggerRef = useRef<HTMLButtonElement>(null);
  const triggerOpenChange = useTriggerOnFirstOpen(setOpen, props.onOpen);
  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) setRowConfirmTarget(null);
      triggerOpenChange(nextOpen);
    },
    [triggerOpenChange],
  );
  const closePopover = useCallback(() => handleOpenChange(false), [handleOpenChange]);
  const closeComparison = useCallback(
    () => props.onComparisonChange(null),
    [props.onComparisonChange],
  );

  const handleRevert = useRevisionRestore(props, closePopover, closeComparison);

  const previewRevision = useMemo(
    () => props.revisions.find((r) => r.id === props.previewRevisionId) ?? null,
    [props.revisions, props.previewRevisionId],
  );
  const headRevision = props.revisions[0] ?? null;
  const openToolbarComparison = useCallback(() => {
    const sorted = [...props.revisions].sort((a, b) => b.revision_number - a.revision_number);
    if (sorted.length < 2) return;
    props.onComparisonChange({ beforeId: sorted[1].id, afterId: sorted[0].id });
  }, [props.revisions, props.onComparisonChange]);
  return (
    <>
      <PlanCompareButton
        taskId={props.taskId}
        revisions={props.revisions}
        isLoading={props.isLoading}
        revisionsError={props.revisionsError}
        onCompare={openToolbarComparison}
      />
      <RevisionsPopover
        historyTriggerRef={historyTriggerRef}
        onCloseAutoFocus={(event) => {
          const target = pendingMobileTarget.current;
          pendingMobileTarget.current = null;
          if (!target || target.task_id !== props.taskId) return;
          event.preventDefault();
          setMobileTarget(target);
        }}
        open={open}
        onOpenChange={handleOpenChange}
        rowConfirmTarget={rowConfirmTarget}
        isFinePointer={isFinePointer}
        onRowRevertRequest={(revision) => {
          if (!isMobile) return setRowConfirmTarget(revision);
          pendingMobileTarget.current = revision;
          closePopover();
        }}
        onRowRevertCancel={() => setRowConfirmTarget(null)}
        onRowRevert={handleRevert}
        revisionsError={props.revisionsError}
        onRetryRevisions={props.onOpen}
        {...props}
      />
      <MobileRevisionRestoreConfirmation
        taskId={props.taskId}
        target={mobileTarget}
        anchorRef={historyTriggerRef}
        isSaving={props.isSaving}
        onClose={() => setMobileTarget(null)}
        onRevert={handleRevert}
      />
      <RevisionsDialogStack
        revisions={props.revisions}
        previewRevision={previewRevision}
        onComparisonChange={props.onComparisonChange}
        confirmTarget={props.confirmTarget}
        isSaving={props.isSaving}
        loadRevisionContent={props.loadRevisionContent}
        headRevision={headRevision}
        onRevert={handleRevert}
        setConfirmTarget={props.onConfirmTargetChange}
        setPreviewRevision={props.setPreviewRevision}
      />
    </>
  );
}

function useRevisionRestore(
  props: Pick<TaskPlanRevisionsProps, "onRevert" | "setPreviewRevision">,
  closePopover: () => void,
  closeComparison: () => void,
) {
  const { t } = useTranslation();
  return useCallback(
    async (revision: TaskPlanRevision) => {
      try {
        const result = await props.onRevert(revision.id);
        if (result) {
          toast.success(t("task:planRestoredToV", { revisionnumber: revision.revision_number }));
          closePopover();
          props.setPreviewRevision(null);
          closeComparison();
        } else {
          // The persistence hook reports a failed restore as null.
          toast.error(t("task:failedToRestorePlan"));
        }
      } catch (err) {
        toast.error(err instanceof Error ? err.message : t("task:failedToRestorePlan"));
      }
    },
    [closeComparison, closePopover, props.onRevert, props.setPreviewRevision, t],
  );
}

/** Lazy-load revisions on the first popover open; subsequent opens reuse the
 * cached list. Wraps the open setter so callers don't need a ref of their own. */
function useTriggerOnFirstOpen(setOpen: (v: boolean) => void, onOpen: () => void) {
  const loadedRef = useRef(false);
  return useCallback(
    (next: boolean) => {
      setOpen(next);
      if (next && !loadedRef.current) {
        loadedRef.current = true;
        onOpen();
      }
    },
    [setOpen, onOpen],
  );
}

function compareHelpText(
  t: TFunction,
  revisionsCount: number,
  isLoading: boolean,
  revisionsError?: string | null,
): string | undefined {
  if (revisionsError) return t("task:artifactCouldNotLoadRevisionHistory");
  if (isLoading) return t("task:loading");
  if (revisionsCount < 2) return t("task:atLeastTwoRevisionsRequired");
  return undefined;
}

function PlanCompareButton({
  taskId,
  revisions,
  isLoading,
  revisionsError,
  onCompare,
}: {
  taskId: string;
  revisions: TaskPlanRevision[];
  isLoading: boolean;
  revisionsError?: string | null;
  onCompare: () => void;
}) {
  const { t } = useTranslation();
  const helpId = `plan-compare-revisions-help-${taskId}`;
  const disabled = revisions.length < 2 || isLoading || Boolean(revisionsError);
  const help = compareHelpText(t, revisions.length, isLoading, revisionsError);
  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="min-h-11 shrink-0 cursor-pointer gap-1.5 px-2 text-xs md:min-h-7"
        disabled={disabled}
        onClick={onCompare}
        title={help}
        aria-describedby={help ? helpId : undefined}
        data-testid="plan-compare-revisions-button"
      >
        {t("task:compareRevisionsAction")}
      </Button>
      {help && (
        <span id={helpId} className="sr-only">
          {help}
        </span>
      )}
    </>
  );
}

function RevisionsPopover({
  taskId,
  historyTriggerRef,
  onCloseAutoFocus,
  open,
  onOpenChange,
  rowConfirmTarget,
  isFinePointer,
  onRowRevertRequest,
  onRowRevertCancel,
  onRowRevert,
  revisions,
  isLoading,
  isSaving,
  setPreviewRevision,
  revisionsError,
  onRetryRevisions,
  disabled = false,
}: TaskPlanRevisionsProps & {
  historyTriggerRef: React.RefObject<HTMLButtonElement | null>;
  onCloseAutoFocus: (event: Event) => void;
  open: boolean;
  onOpenChange: (next: boolean) => void;
  rowConfirmTarget: TaskPlanRevision | null;
  isFinePointer: boolean;
  onRowRevertRequest: (revision: TaskPlanRevision) => void;
  onRowRevertCancel: () => void;
  onRowRevert: (revision: TaskPlanRevision) => Promise<void>;
  revisionsError?: string | null;
  onRetryRevisions: () => void;
}) {
  const { t } = useTranslation();
  const hasRevisions = revisions.length > 0;
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>
        <Button
          ref={historyTriggerRef}
          size="icon"
          variant="ghost"
          className="h-11 w-11 md:h-7 md:w-7 cursor-pointer"
          disabled={disabled || !hasRevisions}
          data-testid="plan-rewind-button"
          title={t("task:viewPlanHistory")}
        >
          <IconHistory className="h-4 w-4" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        onCloseAutoFocus={onCloseAutoFocus}
        align="end"
        // Override the popover's default `gap-4` between flex children — it
        // was rendering as visible empty space above the top-most row.
        className="w-96 p-0 gap-0"
        data-testid="plan-revisions-popover"
      >
        <div className="flex items-center justify-between px-3 py-2 border-b">
          <span className="text-sm font-medium">{t("task:planHistory")}</span>
          {isLoading && <IconLoader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" />}
        </div>
        {/* Plain overflow-y-auto is more reliable than ScrollArea inside a Popover
         * — the popover doesn't constrain its child by default, so a fixed
         * max-height with native scroll keeps the list bounded. */}
        {revisionsError && (
          <div className="flex items-center justify-between gap-2 border-b px-3 py-2 text-xs text-muted-foreground">
            <span>{t("task:artifactCouldNotLoadRevisionHistory")}</span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="min-h-11 cursor-pointer md:min-h-7"
              onClick={onRetryRevisions}
              data-testid="plan-history-retry"
            >
              {t("task:retry")}
            </Button>
          </div>
        )}
        <div className="max-h-96 overflow-y-auto">
          <PlanRevisionHistoryList
            taskId={taskId}
            revisions={revisions}
            isLoading={isLoading}
            isSaving={isSaving}
            rowConfirmTarget={rowConfirmTarget}
            isFinePointer={isFinePointer}
            onRevertRequest={onRowRevertRequest}
            onRevertCancel={onRowRevertCancel}
            onRevert={onRowRevert}
            onRowClick={(rev) => setPreviewRevision(rev.id)}
          />
        </div>
      </PopoverContent>
    </Popover>
  );
}

type DialogStackProps = {
  revisions: TaskPlanRevision[];
  previewRevision: TaskPlanRevision | null;
  onComparisonChange: (selection: PlanComparisonSelection | null) => void;
  confirmTarget: TaskPlanRevision | null;
  isSaving: boolean;
  loadRevisionContent: (revisionId: string) => Promise<string>;
  headRevision: TaskPlanRevision | null;
  onRevert: (revision: TaskPlanRevision) => Promise<void>;
  setConfirmTarget: (rev: TaskPlanRevision | null) => void;
  setPreviewRevision: (id: string | null) => void;
};

function RevisionsDialogStack({
  revisions,
  previewRevision,
  onComparisonChange,
  confirmTarget,
  isSaving,
  loadRevisionContent,
  headRevision,
  onRevert,
  setConfirmTarget,
  setPreviewRevision,
}: DialogStackProps) {
  const { t } = useTranslation();
  const isPreviewCurrent = previewRevision !== null && previewRevision.id === headRevision?.id;
  const previousRevision = useMemo(() => {
    if (!previewRevision) return null;
    // revisions are sorted newest-first by revision_number; previous = the
    // first entry whose revision_number is strictly less than the previewed one.
    return revisions.find((r) => r.revision_number < previewRevision.revision_number) ?? null;
  }, [revisions, previewRevision]);

  const seedComparePair = useCallback(
    (a: TaskPlanRevision, b: TaskPlanRevision) => {
      const [before, after] = a.revision_number <= b.revision_number ? [a, b] : [b, a];
      onComparisonChange({ beforeId: before.id, afterId: after.id });
      setPreviewRevision(null);
    },
    [onComparisonChange, setPreviewRevision],
  );

  const onCompareWithCurrent = useCallback(() => {
    if (!previewRevision || !headRevision) return;
    seedComparePair(previewRevision, headRevision);
  }, [previewRevision, headRevision, seedComparePair]);

  const onCompareWithPrevious = useMemo(() => {
    if (!previewRevision || !previousRevision) return null;
    return () => seedComparePair(previousRevision, previewRevision);
  }, [previewRevision, previousRevision, seedComparePair]);

  return (
    <>
      <PlanRevisionPreviewDialog
        // Remount on revision change so loader state resets without setState-in-effect.
        key={`preview-${previewRevision?.id ?? "none"}`}
        revision={previewRevision}
        authorLabel={previewRevision ? authorLabel(previewRevision, t) : ""}
        loadContent={loadRevisionContent}
        onClose={() => setPreviewRevision(null)}
        onRestore={() => {
          if (previewRevision) setConfirmTarget(previewRevision);
        }}
        onCompareWithPrevious={onCompareWithPrevious}
        onCompareWithCurrent={onCompareWithCurrent}
        isCurrent={isPreviewCurrent}
      />
      <RevertConfirmDialog
        target={confirmTarget}
        isSaving={isSaving}
        onCancel={() => setConfirmTarget(null)}
        onConfirm={async () => {
          if (!confirmTarget) return;
          try {
            await onRevert(confirmTarget);
          } finally {
            setConfirmTarget(null);
          }
        }}
      />
    </>
  );
}

/** Display label for an author. User revisions always render as "You";
 * agent revisions use the stored author_name (the agent profile display name). */
function authorLabel(revision: TaskPlanRevision, t: TFunction): string {
  if (revision.author_kind === "user") return t(USER_DISPLAY_NAME_KEY);
  return revision.author_name || t("common:agent");
}
