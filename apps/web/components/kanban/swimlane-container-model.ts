"use client";

/**
 * Derivation model for the swimlane container. Owns the empty-state message,
 * the rendered workflow layout, mobile navigation, and every value the
 * container needs before it renders. Split out of `swimlane-container.tsx` to
 * keep that module under its line budget; behaviour is unchanged.
 */
import { useEffect, useMemo } from "react";
import { useAppStore } from "@/components/state-provider";
import type { Task } from "@/components/kanban-card";
import type { WorkflowSnapshotData } from "@/lib/state/slices/kanban/types";
import { t } from "@/lib/i18n";
import { selectVisibleWorkflows } from "@/lib/kanban/workflow-swimlanes";
import { getEffectiveView, type MobileWorkflowNavigation } from "@/lib/kanban/view-registry";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import { useKanbanDisplaySettings } from "@/hooks/use-kanban-display-settings";
import { useSwimlaneCollapse } from "@/hooks/domains/kanban/use-swimlane-collapse";
import { useWorkflowBoardDemand } from "@/hooks/domains/kanban/use-workflow-board-demand";
import {
  useStableWorkflowList,
  useSwimlaneRenderData,
} from "@/hooks/domains/kanban/use-swimlane-render-data";
import {
  useBoardGrouping,
  useVcsSearchIndex,
  useWorkflowReorder,
} from "./swimlane-container-hooks";
import type { SwimlaneContainerProps } from "./swimlane-container";

const EMPTY_SELECTED_REPOSITORY_IDS: string[] = [];

type EmptyMessageOptions = {
  isLoading: boolean;
  snapshots: Record<string, unknown>;
  orderedWorkflows: { id: string; name: string }[];
  visibleWorkflows: { id: string; name: string }[];
  showEmptyBoard: boolean;
};

function getEmptyMessage({
  isLoading,
  snapshots,
  orderedWorkflows,
  visibleWorkflows,
  showEmptyBoard,
}: EmptyMessageOptions): string | null {
  if (isLoading && Object.keys(snapshots).length === 0 && orderedWorkflows.length === 0)
    return t("common:loading");
  if (orderedWorkflows.length === 0) return t("kanban:noWorkflowsAvailableYet");
  if (visibleWorkflows.length === 0 && !showEmptyBoard) return t("kanban:noTasksYet");
  return null;
}

function getRenderedWorkflows(
  isMobileKanban: boolean,
  focusedWorkflowId: string | null,
  visibleWorkflows: { id: string; name: string }[],
) {
  if (!isMobileKanban || !focusedWorkflowId) return visibleWorkflows;
  return visibleWorkflows.filter((workflow) => workflow.id === focusedWorkflowId);
}

function shouldHideHeaders(
  isMobile: boolean,
  isMobileKanban: boolean,
  workflowFilter: string | null,
  workflowCount: number,
): boolean {
  if (!isMobile) return false;
  return isMobileKanban || workflowFilter !== null || workflowCount === 1;
}

function usePublishMobileFocus(focusedWorkflowId: string | null) {
  const setMobileKanbanFocusedWorkflow = useAppStore(
    (state) => state.setMobileKanbanFocusedWorkflow,
  );
  useEffect(() => {
    setMobileKanbanFocusedWorkflow(focusedWorkflowId);
  }, [focusedWorkflowId, setMobileKanbanFocusedWorkflow]);
}

type RenderedWorkflowLayoutOptions = {
  workflowFilter: string | null;
  orderedWorkflows: { id: string; name: string }[];
  getFilteredTasks: (workflowId: string) => Task[];
  snapshots: Record<string, WorkflowSnapshotData>;
  hasLiveHiddenSteps: (workflowId: string) => boolean;
  isMobileKanban: boolean;
  workflowOptions: MobileWorkflowNavigation["workflows"];
  onWorkflowChange: SwimlaneContainerProps["onWorkflowChange"];
};

function useRenderedWorkflowLayout({
  workflowFilter,
  orderedWorkflows,
  getFilteredTasks,
  snapshots,
  hasLiveHiddenSteps,
  isMobileKanban,
  workflowOptions,
  onWorkflowChange,
}: RenderedWorkflowLayoutOptions) {
  const visibleWorkflows = useStableWorkflowList(
    selectVisibleWorkflows({
      workflowFilter,
      orderedWorkflows,
      hasTasks: (workflowId) => !snapshots[workflowId] || getFilteredTasks(workflowId).length > 0,
      hasLiveHiddenSteps,
      showEmptyBoard: isMobileKanban,
    }),
  );
  const focusedWorkflowId = visibleWorkflows[0]?.id ?? null;
  usePublishMobileFocus(isMobileKanban ? focusedWorkflowId : null);
  const renderedWorkflows = useStableWorkflowList(
    getRenderedWorkflows(isMobileKanban, focusedWorkflowId, visibleWorkflows),
  );
  const sortableWorkflowIds = useMemo(
    () => renderedWorkflows.map((workflow) => workflow.id),
    [renderedWorkflows],
  );
  const mobileWorkflowNavigation = useMobileWorkflowNavigation(
    isMobileKanban,
    focusedWorkflowId,
    workflowOptions,
    onWorkflowChange,
  );
  return { visibleWorkflows, renderedWorkflows, sortableWorkflowIds, mobileWorkflowNavigation };
}

function useMobileWorkflowNavigation(
  isMobileKanban: boolean,
  focusedWorkflowId: string | null,
  workflowOptions: MobileWorkflowNavigation["workflows"],
  onWorkflowChange: SwimlaneContainerProps["onWorkflowChange"],
) {
  return useMemo(
    () =>
      isMobileKanban && focusedWorkflowId && onWorkflowChange
        ? { activeWorkflowId: focusedWorkflowId, workflows: workflowOptions, onWorkflowChange }
        : undefined,
    [focusedWorkflowId, isMobileKanban, onWorkflowChange, workflowOptions],
  );
}

function collapsedWorkflowIds(
  workflows: { id: string }[],
  isCollapsed: (id: string) => boolean,
  hideHeaders: boolean,
) {
  return hideHeaders
    ? []
    : workflows.filter((workflow) => isCollapsed(workflow.id)).map((workflow) => workflow.id);
}

/**
 * Everything the swimlane container derives before it renders: layout, reorder
 * sensors, grouping and the empty-state message. Split out so the component
 * stays a thin DnD shell.
 */
function useSwimlaneContainerModel(containerProps: SwimlaneContainerProps) {
  const {
    viewMode,
    workflowFilter,
    searchQuery,
    selectedRepositoryIds = EMPTY_SELECTED_REPOSITORY_IDS,
  } = containerProps;
  const { isMobile } = useResponsiveBreakpoint();
  const { groups, onToggleStepVisibility, onToggleAutoHideEmpty } = useKanbanDisplaySettings();
  const { isCollapsed, toggleCollapse } = useSwimlaneCollapse();
  const vcsSearchTextByTaskId = useVcsSearchIndex();
  const {
    snapshots,
    isLoading,
    orderedWorkflows,
    workflowOptions,
    getFilteredTasks,
    hasLiveHiddenSteps,
    repoFilter,
  } = useSwimlaneRenderData(
    workflowFilter,
    selectedRepositoryIds,
    searchQuery ?? "",
    containerProps.matchesPluginTaskFilters,
    vcsSearchTextByTaskId,
  );
  const {
    sensors: workflowSensors,
    canSort: canSortWorkflows,
    handleDragEnd: handleWorkflowDragEnd,
  } = useWorkflowReorder(orderedWorkflows, workflowFilter);

  const view = getEffectiveView(viewMode, isMobile);
  const isMobileKanban = isMobile && view.id === "kanban";
  const { visibleWorkflows, renderedWorkflows, sortableWorkflowIds, mobileWorkflowNavigation } =
    useRenderedWorkflowLayout({
      workflowFilter,
      orderedWorkflows,
      getFilteredTasks,
      snapshots,
      hasLiveHiddenSteps,
      isMobileKanban,
      workflowOptions,
      onWorkflowChange: containerProps.onWorkflowChange,
    });

  const { outerKey, laneKeys, outerGroups } = useBoardGrouping({
    groups,
    isMobileKanban,
    renderedWorkflows,
    getFilteredTasks,
  });

  const hideHeaders = shouldHideHeaders(
    isMobile,
    isMobileKanban,
    workflowFilter,
    orderedWorkflows.length,
  );
  const demandRootRef = useWorkflowBoardDemand({
    workflowIds: renderedWorkflows.map((workflow) => workflow.id),
    collapsedIds: collapsedWorkflowIds(renderedWorkflows, isCollapsed, hideHeaders),
    focused: isMobileKanban || workflowFilter !== null,
    onDemandChange: containerProps.onSnapshotDemandChange,
  });

  const emptyMessage = getEmptyMessage({
    isLoading,
    snapshots,
    orderedWorkflows,
    visibleWorkflows,
    showEmptyBoard: isMobileKanban,
  });
  return {
    demandRootRef,
    emptyMessage,
    repoFilter,
    searchQuery,
    workflowSensors,
    canSortWorkflows,
    handleWorkflowDragEnd,
    isMobile,
    onToggleStepVisibility,
    onToggleAutoHideEmpty,
    isCollapsed,
    toggleCollapse,
    vcsSearchTextByTaskId,
    view,
    isMobileKanban,
    renderedWorkflows,
    sortableWorkflowIds,
    mobileWorkflowNavigation,
    outerKey,
    laneKeys,
    outerGroups,
    hideHeaders,
  };
}
export { useSwimlaneContainerModel };
