"use client";

import { memo, useState, useCallback, useEffect, useRef, useMemo } from "react";
import { PanelRoot, PanelBody } from "./panel-primitives";
import { PlanPanelHeader } from "./task-plan-panel-header";
import dynamic from "@/lib/routing/client-dynamic";
import { IconLoader2 } from "@tabler/icons-react";
import { cn } from "@/lib/utils";
import { useTaskPlan } from "@/hooks/domains/session/use-task-plan";
import { useTask } from "@/hooks/use-task";
import { usePlanDraft } from "@/hooks/domains/session/use-plan-draft";
import { TaskPlanSaveErrorBanner } from "./task-plan-save-error-banner";
import { PlanRevisionComparisonView } from "./task-plan-comparison-view";
import { usePlanComparisonState } from "@/hooks/domains/task/use-plan-comparison";
import { PlanEmptyState } from "./plan-empty-state";
import { useAppStore } from "@/components/state-provider";
import { PlanSelectionPopover } from "./plan-selection-popover";
import { usePlanComments } from "@/hooks/domains/comments/use-plan-comments";
import {
  resolvePlanCommentRunAvailability,
  useRunComment,
} from "@/hooks/domains/comments/use-run-comment";
import type { PlanComment } from "@/lib/state/slices/comments";
import type {
  TextSelection,
  CommentForEditor,
} from "@/components/editors/tiptap/tiptap-plan-editor";
import type { Editor } from "@tiptap/core";
import { PanelSearchBar } from "@/components/search/panel-search-bar";
import { usePlanFindShortcut } from "./use-plan-find-shortcut";
import { usePlanSelection } from "./use-plan-selection";
import { useTranslation } from "react-i18next";
import { t } from "@/lib/i18n";
import { usePlanCommentMigration } from "@/hooks/domains/comments/use-plan-comment-migration";
import { PlanCommentMigrationNotice } from "./plan-comment-migration-notice";
import {
  getTaskCompletionGate,
  type TaskCompletionGateSnapshot,
} from "@/lib/api/domains/task-completion-gates-api";

// Dynamic import to avoid SSR issues with TipTap
const PlanEditor = dynamic(
  () =>
    import("@/components/editors/tiptap/tiptap-plan-editor").then((mod) => mod.TipTapPlanEditor),
  {
    ssr: false,
    loading: () => (
      <div className="flex h-full items-center justify-center text-muted-foreground text-sm">
        {t("task:loadingEditor")}
      </div>
    ),
  },
);

type TaskPlanPanelProps = {
  taskId: string | null;
  visible?: boolean;
  /** Internal mobile layout offset for the docked formatting strip. */
  mobileBottomOffset?: string;
};

type TaskOwnedEditor = {
  taskId: string | null;
  editor: Editor;
} | null;

export function getAvailableTaskEditor(
  ownedEditor: TaskOwnedEditor,
  selectedTaskId: string | null,
): Editor | null {
  if (!ownedEditor || ownedEditor.taskId !== selectedTaskId || ownedEditor.editor.isDestroyed) {
    return null;
  }
  return ownedEditor.editor;
}

function formatPendingActionRev(rev: { epoch?: string; sequence?: number } | undefined): string {
  return rev ? `${rev.epoch ?? ""}:${rev.sequence ?? ""}` : "";
}

function usePlanApprovalRefreshKey(taskId: string | null, activeSessionId: string | null): string {
  const sessionPendingKey = useAppStore((state) => {
    if (!taskId) return "";
    const byTask = state.taskSessionsByTask.itemsByTaskId[taskId] ?? [];
    const active = activeSessionId ? state.taskSessions.items[activeSessionId] : undefined;
    const parts = byTask.map(
      (s) =>
        `${s.id}:${s.pending_action ?? ""}:${formatPendingActionRev(s.pending_action_revision)}`,
    );
    if (active) {
      parts.push(
        `active:${active.id}:${active.pending_action ?? ""}:${formatPendingActionRev(active.pending_action_revision)}`,
      );
    }
    return parts.join("|");
  });
  const answeredClarificationCount = useAppStore((state) => {
    if (!activeSessionId) return 0;
    const msgs = state.messages.bySession[activeSessionId] ?? [];
    let count = 0;
    for (const msg of msgs) {
      if (msg.type === "clarification_request" && msg.metadata?.status !== "pending") {
        count += 1;
      }
    }
    return count;
  });
  return `${sessionPendingKey}#${answeredClarificationCount}`;
}

function useApprovedPlanHead(
  taskId: string | null,
  visible: boolean,
  planUpdatedAt: string | undefined,
  planContent: string | undefined,
): boolean {
  const [completionGate, setCompletionGate] = useState<TaskCompletionGateSnapshot | null>(null);
  const activeSessionId = useAppStore((state) => state.tasks.activeSessionId ?? null);
  const taskUpdatedAt = useTask(taskId, visible)?.updatedAt;
  const approvalRefreshKey = usePlanApprovalRefreshKey(taskId, activeSessionId);

  useEffect(() => {
    if (!taskId) {
      setCompletionGate(null);
      return;
    }
    let cancelled = false;
    void getTaskCompletionGate(taskId)
      .then((snapshot) => {
        if (!cancelled) setCompletionGate(snapshot);
      })
      .catch(() => {
        if (!cancelled) setCompletionGate(null);
      });
    return () => {
      cancelled = true;
    };
  }, [taskId, visible, planUpdatedAt, planContent, taskUpdatedAt, approvalRefreshKey]);

  return Boolean(completionGate?.approved_head);
}

// eslint-disable-next-line max-lines-per-function -- coordinates plan draft, comments, selection, and revision state
function useTaskPlanPanelState(taskId: string | null, visible: boolean) {
  const {
    plan,
    isLoading,
    isSaving,
    saveError,
    savePlan,
    revisions,
    revisionsError,
    isLoadingRevisions,
    loadRevisions,
    loadRevisionContent,
    revertTo,
    previewRevisionId,
    setPreviewRevision,
  } = useTaskPlan(taskId, { visible });
  const activeSessionId = useAppStore((state) => state.tasks.activeSessionId);
  const activeSession = useAppStore((state) =>
    activeSessionId ? (state.taskSessions.items[activeSessionId] ?? null) : null,
  );
  const sessionState = activeSession?.state;
  const isAgentBusy = sessionState === "STARTING" || sessionState === "RUNNING";

  const editorWrapperRef = useRef<HTMLDivElement>(null);
  const [ownedEditor, setOwnedEditor] = useState<TaskOwnedEditor>(null);
  const editorInstance = getAvailableTaskEditor(ownedEditor, taskId);
  const {
    draftContent,
    setDraftContent,
    editorKey,
    isEditorFocused,
    handleEmptyStateClick,
    hasUnsavedChanges,
    attemptSave,
  } = usePlanDraft({ plan, isSaving, savePlan, editorWrapperRef, taskId, saveError });
  const commentState = usePlanComments(taskId);
  const planCommentMigration = usePlanCommentMigration(taskId);
  const selectionState = usePlanSelection(taskId, plan?.id, commentState);
  const isApprovedHead = useApprovedPlanHead(taskId, visible, plan?.updated_at, plan?.content);

  const handleEditorReady = useCallback(
    (editor: Editor) => setOwnedEditor({ taskId, editor }),
    [taskId],
  );

  const handleCommentDeleted = useCallback(
    (ids: string[]) => {
      for (const id of ids) {
        void commentState.handleDeleteComment(id);
      }
    },
    [commentState],
  );

  const commentHighlights: CommentForEditor[] = useMemo(
    () =>
      commentState.comments.map((c) => ({
        id: c.id,
        selectedText: c.selectedText,
        from: c.from,
        to: c.to,
      })),
    [commentState.comments],
  );

  const isAgentCreatingPlan = isAgentBusy && !plan && draftContent.trim() === "";

  return {
    plan,
    isLoading,
    isSaving,
    saveError,
    savePlan,
    activeSessionId,
    draftContent,
    setDraftContent,
    editorKey,
    isEditorFocused,
    handleEmptyStateClick,
    hasUnsavedChanges,
    attemptSave,
    commentState,
    planCommentMigration,
    selectionState,
    handleEditorReady,
    handleCommentDeleted,
    commentHighlights,
    isAgentBusy,
    isAgentCreatingPlan,
    editorWrapperRef,
    editorInstance,
    revisions,
    revisionsError,
    isLoadingRevisions,
    loadRevisions,
    loadRevisionContent,
    revertTo,
    previewRevisionId,
    setPreviewRevision,
    isApprovedHead,
  };
}

export const TaskPlanPanel = memo(function TaskPlanPanel({
  taskId,
  visible = true,
  mobileBottomOffset,
}: TaskPlanPanelProps) {
  const { t } = useTranslation();
  const state = useTaskPlanPanelState(taskId, visible);
  // Ctrl+S to save immediately
  useSaveShortcut({
    hasUnsavedChanges: state.hasUnsavedChanges,
    isSaving: state.isSaving,
    attemptSave: state.attemptSave,
    draftContent: state.draftContent,
    title: state.plan?.title,
  });

  if (state.isLoading && !state.plan) {
    return (
      <div className="flex h-full items-center justify-center text-muted-foreground">
        <IconLoader2 className="h-5 w-5 animate-spin mr-2" />
        <span className="text-sm">{t("task:loadingPlan")}</span>
      </div>
    );
  }

  if (!taskId) {
    return (
      <div className="flex h-full items-center justify-center text-muted-foreground">
        <span className="text-sm">{t("task:noTaskSelected")}</span>
      </div>
    );
  }

  return <PlanPanelContent taskId={taskId} state={state} mobileBottomOffset={mobileBottomOffset} />;
});

type TaskPlanPanelState = ReturnType<typeof useTaskPlanPanelState>;

function PlanPanelContent({
  taskId,
  state,
  mobileBottomOffset,
}: {
  taskId: string;
  state: TaskPlanPanelState;
  mobileBottomOffset?: string;
}) {
  const comparisonState = usePlanComparisonState(taskId, state.revisions);
  return (
    <PanelRoot data-testid="plan-panel">
      <PlanPanelHeader
        taskId={taskId}
        plan={state.plan}
        draftContent={state.draftContent}
        hasUnsavedChanges={state.hasUnsavedChanges}
        activeSessionId={state.activeSessionId ?? null}
        revisions={state.revisions}
        revisionsError={state.revisionsError}
        isLoadingRevisions={state.isLoadingRevisions}
        isSaving={state.isSaving}
        isAgentBusy={state.isAgentBusy}
        attemptSave={state.attemptSave}
        onOpenRevisions={state.loadRevisions}
        onRevert={state.revertTo}
        loadRevisionContent={state.loadRevisionContent}
        previewRevisionId={state.previewRevisionId}
        setPreviewRevision={state.setPreviewRevision}
        comparison={comparisonState.comparison}
        onComparisonChange={comparisonState.setComparison}
        confirmTarget={comparisonState.confirmTarget}
        onConfirmTargetChange={comparisonState.setConfirmTarget}
        isApprovedHead={state.isApprovedHead}
      />
      {comparisonState.comparison ? (
        <PlanRevisionComparisonView
          taskId={taskId}
          selection={comparisonState.comparison}
          revisions={state.revisions}
          loadContent={state.loadRevisionContent}
          onClose={() => comparisonState.setComparison(null)}
          onSelectBefore={comparisonState.handleSelectBefore}
          onRestoreOlder={comparisonState.handleRestoreOlder}
        />
      ) : (
        <PlanEditorRegion taskId={taskId} state={state} mobileBottomOffset={mobileBottomOffset} />
      )}
    </PanelRoot>
  );
}

function PlanEditorRegion({
  taskId,
  state,
  mobileBottomOffset,
}: {
  taskId: string;
  state: TaskPlanPanelState;
  mobileBottomOffset?: string;
}) {
  const { t } = useTranslation();
  const { editorWrapperRef, editorInstance, selectionState } = state;
  const { textSelection, setTextSelection } = selectionState;
  // Ctrl+F in-document find (registers a keydown listener on the editor wrapper)
  const planSearch = usePlanFindShortcut(editorWrapperRef, editorInstance);
  return (
    <>
      {state.saveError && <TaskPlanSaveErrorBanner saveError={state.saveError} />}
      <PlanCommentMigrationNotice {...state.planCommentMigration} />
      <PanelBody
        padding={false}
        scroll={false}
        className={cn(
          "relative transition-colors cursor-text",
          state.isAgentBusy && "bg-background",
        )}
        ref={editorWrapperRef}
        onClick={state.handleEmptyStateClick}
        data-panel-kind="plan"
      >
        <PlanEditor
          key={`${taskId}-${state.editorKey}`}
          taskId={taskId}
          value={state.draftContent}
          readOnly={state.isLoading || state.isApprovedHead}
          onChange={state.setDraftContent}
          placeholder={t("task:startTypingYourPlan")}
          mobileBottomOffset={mobileBottomOffset}
          onSelectionChange={setTextSelection}
          comments={state.commentHighlights}
          onCommentClick={selectionState.handleCommentHighlightClick}
          onCommentDeleted={state.handleCommentDeleted}
          onEditorReady={state.handleEditorReady}
        />
        <PlanEmptyState
          isLoading={state.isLoading}
          draftContent={state.draftContent}
          isEditorFocused={state.isEditorFocused}
          isAgentCreatingPlan={state.isAgentCreatingPlan}
          onClick={state.handleEmptyStateClick}
        />
        {planSearch.isOpen && (
          <PanelSearchBar
            value={planSearch.query}
            onChange={planSearch.setQuery}
            onNext={planSearch.findNext}
            onPrev={planSearch.findPrev}
            onClose={planSearch.close}
            matchInfo={planSearch.matchInfo}
          />
        )}
      </PanelBody>

      <PlanSelectionPopoverWrapper
        textSelection={textSelection}
        taskId={taskId}
        commentState={state.commentState}
        editor={editorInstance}
        onClose={selectionState.handleSelectionClose}
      />
    </>
  );
}

function removeCommentMark(editor: Editor | null, commentId: string) {
  if (!editor || editor.isDestroyed) return;
  const markType = editor.state.schema.marks.commentMark;
  if (!markType) return;
  const { tr } = editor.state;
  tr.removeMark(0, editor.state.doc.content.size, markType.create({ commentId }));
  editor.view.dispatch(tr);
}

function planCommentRunDisabledReason(
  reason: ReturnType<typeof resolvePlanCommentRunAvailability>["reason"],
) {
  if (reason === "no-primary-session") return t("task:noPrimarySessionForPlanComment");
  if (reason === "primary-session-unavailable") {
    return t("task:primarySessionUnavailableForPlanComment");
  }
  return null;
}

export function usePlanSelectionCommentActions({
  textSelection,
  commentState,
  editor,
  runComment,
}: {
  textSelection: TextSelection | null;
  commentState: ReturnType<typeof usePlanComments>;
  editor: Editor | null;
  runComment: ReturnType<typeof useRunComment>["runComment"];
}) {
  const [runError, setRunError] = useState<string | null>(null);
  const savedRunCommentRef = useRef<{
    owner: string;
    selection: string;
    body: string;
    comment: PlanComment;
  } | null>(null);
  const ownerIdentity = `${commentState.snapshot?.task_id ?? ""}:${commentState.snapshot?.plan_id ?? ""}`;
  const selectionIdentity = textSelection
    ? `${textSelection.from ?? ""}:${textSelection.to ?? ""}:${textSelection.text}`
    : "";

  useEffect(() => {
    savedRunCommentRef.current = null;
    setRunError(null);
  }, [ownerIdentity]);

  const addCommentAndApplyMark = useCallback(
    async (comment: string, selectedText: string) => {
      const from = textSelection?.from;
      const to = textSelection?.to;
      const saved = await commentState.handleAddComment(comment, selectedText, from, to);
      if (saved && editor && !editor.isDestroyed && from != null && to != null) {
        editor
          .chain()
          .setTextSelection({ from, to })
          .setMark("commentMark", { commentId: saved.id })
          .run();
      }
      return saved;
    },
    [commentState, textSelection, editor],
  );

  const handleAdd = useCallback(
    async (comment: string, selectedText: string) => {
      setRunError(null);
      return Boolean(await addCommentAndApplyMark(comment, selectedText));
    },
    [addCommentAndApplyMark],
  );

  const handleAddAndRun = useCallback(
    async (comment: string, selectedText: string) => {
      setRunError(null);
      const previous = savedRunCommentRef.current;
      const current = previous
        ? commentState.comments.find((candidate) => candidate.id === previous.comment.id)
        : null;
      let saved =
        previous?.owner === ownerIdentity &&
        previous.selection === selectionIdentity &&
        previous.body === comment.trim() &&
        (current == null ||
          (current.version === previous.comment.version && current.text === previous.comment.text))
          ? (current ?? previous.comment)
          : null;
      if (!saved) {
        saved = await addCommentAndApplyMark(comment, selectedText);
        if (!saved) return false;
        savedRunCommentRef.current = {
          owner: ownerIdentity,
          selection: selectionIdentity,
          body: comment.trim(),
          comment: saved,
        };
      }
      try {
        await runComment(saved);
        savedRunCommentRef.current = null;
        return true;
      } catch (error) {
        setRunError(error instanceof Error ? error.message : t("task:failedToRunPlanComment"));
        return false;
      }
    },
    [addCommentAndApplyMark, commentState.comments, ownerIdentity, runComment, selectionIdentity],
  );

  return { handleAdd, handleAddAndRun, runError };
}

/** Conditional selection popover for adding/editing comments */
function PlanSelectionPopoverWrapper({
  textSelection,
  taskId,
  commentState,
  editor,
  onClose,
}: {
  textSelection: TextSelection | null;
  taskId: string | null;
  commentState: ReturnType<typeof usePlanComments>;
  editor: Editor | null;
  onClose: () => void;
}) {
  const { runComment } = useRunComment({
    sessionId: null,
    taskId,
  });
  const runUnavailableReason = useAppStore(
    (state) => resolvePlanCommentRunAvailability(state, taskId).reason,
  );
  const runDisabledReason = planCommentRunDisabledReason(runUnavailableReason);
  const { handleAdd, handleAddAndRun, runError } = usePlanSelectionCommentActions({
    textSelection,
    commentState,
    editor,
    runComment,
  });

  if (!textSelection) return null;
  const editingComment = commentState.editingCommentId
    ? commentState.comments.find((c) => c.id === commentState.editingCommentId)?.text
    : undefined;
  const onDelete = commentState.editingCommentId
    ? async () => {
        const id = commentState.editingCommentId!;
        const deleted = await commentState.handleDeleteComment(id);
        if (deleted) removeCommentMark(editor, id);
        return deleted;
      }
    : undefined;
  return (
    <PlanSelectionPopover
      selectedText={textSelection.text}
      position={textSelection.position}
      onAdd={handleAdd}
      onAddAndRun={editingComment ? undefined : handleAddAndRun}
      onClose={onClose}
      editingComment={editingComment}
      onDelete={onDelete}
      errorMessage={runError || commentState.mutationError}
      runDisabledReason={runDisabledReason}
    />
  );
}

type SaveShortcutOptions = {
  hasUnsavedChanges: boolean;
  isSaving: boolean;
  attemptSave: (content: string, title?: string) => Promise<unknown>;
  draftContent: string;
  title: string | undefined;
};

/** Ctrl+S save shortcut */
function useSaveShortcut({
  hasUnsavedChanges,
  isSaving,
  attemptSave,
  draftContent,
  title,
}: SaveShortcutOptions) {
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key === "s") {
        e.preventDefault();
        if (hasUnsavedChanges && !isSaving) {
          // An explicit save is the user's escape hatch from a suppressed
          // autosave: it proceeds unconditionally, even resubmitting
          // unchanged content.
          attemptSave(draftContent, title);
        }
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [hasUnsavedChanges, isSaving, attemptSave, draftContent, title]);
}
