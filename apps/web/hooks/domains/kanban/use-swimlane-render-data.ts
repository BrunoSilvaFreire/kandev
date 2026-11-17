"use client";

import { useCallback, useEffect, useMemo, useRef } from "react";
import { useAppStore } from "@/components/state-provider";
import type { Task } from "@/components/kanban-card";
import { mapSelectedRepositoryIds, type RepositorySearchLookup } from "@/lib/kanban/filters";
import { projectWorkflowTasks } from "@/lib/kanban/task-projections";
import { resolveKanbanFilterClauses } from "@/lib/view-model/kanban";
import type { KanbanFilterDimension } from "@/lib/view-model/kanban";
import type { ViewFilterClause } from "@/lib/view-model/types";
import type { RepositoryGroup } from "@/lib/view-model/repository-group";
import { useRepositoryGroups } from "@/hooks/use-repository-groups";
import {
  selectBoardDemandCandidates,
  selectMobileNavigatorWorkflows,
  selectWorkflowSwimlanes,
} from "@/lib/kanban/workflow-swimlanes";
import type { WorkflowSnapshotData, WorkflowsState } from "@/lib/state/slices/kanban/types";
import type { Repository, TaskPriority } from "@/lib/types/http";

export const EMPTY_HIDDEN_STEP_IDS: string[] = [];

type TaskProjectionCacheEntry = {
  snapshot: WorkflowSnapshotData | undefined;
  hiddenStepIds: string[] | undefined;
  repoFilter: Set<string>;
  searchQuery: string;
  vcsSearchTextByTaskId: Record<string, string> | undefined;
  matchesPluginTaskFilters: ((taskId: string) => boolean) | undefined;
  priorityFilterTokens: TaskPriority[];
  repositoriesById: RepositorySearchLookup | undefined;
  clauses: readonly ViewFilterClause<KanbanFilterDimension>[] | undefined;
  repositoryGroups: readonly RepositoryGroup[];
  visibleTasks: Task[];
};

function useStableList<T>(items: T[], itemEqual: (previous: T, next: T) => boolean): T[] {
  const previousRef = useRef(items);
  const previous = previousRef.current;
  const isUnchanged =
    previous.length === items.length &&
    previous.every((previousItem, index) => itemEqual(previousItem, items[index]));
  if (!isUnchanged) previousRef.current = items;
  return isUnchanged ? previous : items;
}

export function useStableWorkflowList<T extends { id: string }>(workflows: T[]): T[] {
  return useStableList(workflows, Object.is);
}

function stringSetsEqual(previous: Set<string>, value: Set<string>): boolean {
  if (previous.size !== value.size) return false;
  for (const item of previous) {
    if (!value.has(item)) return false;
  }
  return true;
}

export function useStableStringSet(value: Set<string>): Set<string> {
  const previousRef = useRef(value);
  const previous = previousRef.current;
  const isUnchanged = stringSetsEqual(previous, value);
  if (!isUnchanged) previousRef.current = value;
  return isUnchanged ? previous : value;
}

function useStableWorkflowOptions(
  options: Array<{ id: string; name: string; taskCount: number | null }>,
): Array<{ id: string; name: string; taskCount: number | null }> {
  return useStableList(
    options,
    (previous, next) =>
      previous.id === next.id &&
      previous.name === next.name &&
      previous.taskCount === next.taskCount,
  );
}

function useOrderedWorkflowLists(
  workflowFilter: string | null | undefined,
  workflows: Parameters<typeof selectWorkflowSwimlanes>[1],
  snapshots: Record<string, unknown>,
) {
  const allOrderedWorkflows = useStableWorkflowList(
    useMemo(
      () => selectWorkflowSwimlanes(null, workflows, snapshots, true),
      [workflows, snapshots],
    ),
  );
  const orderedWorkflows = useStableWorkflowList(
    useMemo(
      () =>
        workflowFilter
          ? selectWorkflowSwimlanes(workflowFilter, workflows, snapshots, true)
          : allOrderedWorkflows,
      [allOrderedWorkflows, workflowFilter, workflows, snapshots],
    ),
  );
  return { allOrderedWorkflows, orderedWorkflows };
}

function useWorkflowRepositoryLookups(
  workflows: WorkflowsState["items"],
  repositoriesByWorkspace: Record<string, Repository[]>,
): Record<string, RepositorySearchLookup | undefined> {
  return useMemo(() => {
    const byWorkspace = new Map(
      Object.entries(repositoriesByWorkspace).map(([workspaceId, repositories]) => [
        workspaceId,
        new Map(repositories.map((repository) => [repository.id, repository])),
      ]),
    );
    return Object.fromEntries(
      workflows.map((workflow) => [workflow.id, byWorkspace.get(workflow.workspaceId)]),
    );
  }, [workflows, repositoriesByWorkspace]);
}

type TaskProjectionCacheOptions = {
  snapshots: Record<string, WorkflowSnapshotData>;
  repositoryLookups: Record<string, RepositorySearchLookup | undefined>;
  hiddenWorkflowStepIds: Record<string, string[] | undefined>;
  repoFilter: Set<string>;
  searchQuery: string;
  vcsSearchTextByTaskId: Record<string, string> | undefined;
  matchesPluginTaskFilters?: (taskId: string) => boolean;
  priorityFilterTokens: TaskPriority[];
  clauses?: readonly ViewFilterClause<KanbanFilterDimension>[];
  repositoryGroups: readonly RepositoryGroup[];
};

function useTaskProjectionCache({
  snapshots,
  repositoryLookups,
  hiddenWorkflowStepIds,
  repoFilter,
  searchQuery,
  vcsSearchTextByTaskId,
  matchesPluginTaskFilters,
  priorityFilterTokens,
  clauses,
  repositoryGroups,
}: TaskProjectionCacheOptions): (workflowId: string) => Task[] {
  const projectionCacheRef = useRef(new Map<string, TaskProjectionCacheEntry>());
  useEffect(() => {
    for (const workflowId of projectionCacheRef.current.keys()) {
      if (!(workflowId in snapshots)) projectionCacheRef.current.delete(workflowId);
    }
  }, [snapshots]);
  return useCallback(
    (workflowId: string) => {
      const snapshot = snapshots[workflowId];
      const hiddenStepIds = hiddenWorkflowStepIds[workflowId];
      const repositoriesById = repositoryLookups[workflowId];
      const cached = projectionCacheRef.current.get(workflowId);
      if (
        cached &&
        cached.snapshot === snapshot &&
        cached.repositoriesById === repositoriesById &&
        cached.hiddenStepIds === hiddenStepIds &&
        cached.repoFilter === repoFilter &&
        cached.searchQuery === searchQuery &&
        cached.vcsSearchTextByTaskId === vcsSearchTextByTaskId &&
        cached.matchesPluginTaskFilters === matchesPluginTaskFilters &&
        cached.priorityFilterTokens === priorityFilterTokens &&
        cached.clauses === clauses &&
        cached.repositoryGroups === repositoryGroups
      ) {
        return cached.visibleTasks;
      }
      const visibleTasks = projectWorkflowTasks(snapshots, workflowId, repoFilter, {
        searchQuery,
        repositoriesById,
        vcsSearchTextByTaskId,
        matchesPluginTaskFilters,
        hiddenStepIds: hiddenStepIds?.length ? new Set(hiddenStepIds) : undefined,
        priorityFilterTokens,
        clauses,
        repositoryGroups,
      }).visibleTasks;
      projectionCacheRef.current.set(workflowId, {
        snapshot,
        hiddenStepIds,
        repoFilter,
        searchQuery,
        repositoriesById,
        vcsSearchTextByTaskId,
        matchesPluginTaskFilters,
        priorityFilterTokens,
        clauses,
        repositoryGroups,
        visibleTasks,
      });
      return visibleTasks;
    },
    [
      hiddenWorkflowStepIds,
      matchesPluginTaskFilters,
      priorityFilterTokens,
      clauses,
      repositoryGroups,
      repoFilter,
      repositoryLookups,
      searchQuery,
      vcsSearchTextByTaskId,
      snapshots,
    ],
  );
}

function useBoardCandidates(
  options: Parameters<typeof selectBoardDemandCandidates>[1] & {
    workflows: Parameters<typeof selectBoardDemandCandidates>[0];
  },
) {
  const {
    workflows,
    workflowFilter,
    workspaceId,
    coverage,
    snapshots,
    hiddenStepIds,
    autoHideIds,
  } = options;
  return useMemo(
    () =>
      selectBoardDemandCandidates(workflows, {
        workflowFilter,
        workspaceId,
        coverage,
        snapshots,
        hiddenStepIds,
        autoHideIds,
      }),
    [workflows, workflowFilter, workspaceId, coverage, snapshots, hiddenStepIds, autoHideIds],
  );
}

function useHiddenStepDemand(
  hiddenWorkflowStepIds: Record<string, string[]>,
  snapshots: Record<string, WorkflowSnapshotData>,
  workflowIdsWithAutoHideEmptySteps: string[],
) {
  return useCallback(
    (workflowId: string) => {
      const hidden = hiddenWorkflowStepIds[workflowId];
      if (workflowIdsWithAutoHideEmptySteps.includes(workflowId)) return true;
      if (!hidden?.length) return false;
      const liveStepIds = new Set((snapshots[workflowId]?.steps ?? []).map((step) => step.id));
      return hidden.some((id) => liveStepIds.has(id));
    },
    [hiddenWorkflowStepIds, snapshots, workflowIdsWithAutoHideEmptySteps],
  );
}

export function useSwimlaneRenderData(
  workflowFilter: string | null | undefined,
  selectedRepositoryIds: string[],
  searchQuery: string,
  matchesPluginTaskFilters?: (taskId: string) => boolean,
  vcsSearchTextByTaskId?: Record<string, string>,
) {
  const snapshots = useAppStore((state) => state.kanbanMulti.snapshots);
  const isLoading = useAppStore((state) => state.kanbanMulti.isLoading);
  const workflows = useAppStore((state) => state.workflows.items);
  const activeWorkspaceId = useAppStore((state) => state.workspaces.activeId);
  const workflowCoverage = useAppStore((state) => state.workflows.taskWorkflowCoverage);
  const repositoriesByWorkspace = useAppStore((state) => state.repositories.itemsByWorkspaceId);
  const hiddenWorkflowStepIds = useAppStore((state) => state.userSettings.hiddenWorkflowStepIds);
  const workflowIdsWithAutoHideEmptySteps = useAppStore(
    (state) => state.userSettings.workflowIdsWithAutoHideEmptySteps,
  );
  const priorityFilterTokens = useAppStore(
    (state) => state.userSettings.kanbanPriorityFilterTokens,
  );
  const taskViewFilters = useAppStore((state) => state.userSettings.taskViewFilters);
  const repositoryGroups = useRepositoryGroups();

  const repositories = useMemo(
    () => Object.values(repositoriesByWorkspace).flat() as Repository[],
    [repositoriesByWorkspace],
  );
  const repoFilter = useMemo(
    () => mapSelectedRepositoryIds(repositories, selectedRepositoryIds),
    [repositories, selectedRepositoryIds],
  );
  const clauses = useMemo(
    () =>
      resolveKanbanFilterClauses(
        taskViewFilters?.kanban,
        selectedRepositoryIds,
        priorityFilterTokens,
      ),
    [taskViewFilters?.kanban, selectedRepositoryIds, priorityFilterTokens],
  );
  const workspaceWorkflows = useMemo(
    () =>
      activeWorkspaceId
        ? workflows.filter((workflow) => workflow.workspaceId === activeWorkspaceId)
        : workflows,
    [activeWorkspaceId, workflows],
  );
  const boardCandidates = useBoardCandidates({
    workflows: workspaceWorkflows,
    workflowFilter,
    workspaceId: activeWorkspaceId,
    coverage: workflowCoverage,
    snapshots,
    hiddenStepIds: hiddenWorkflowStepIds,
    autoHideIds: workflowIdsWithAutoHideEmptySteps,
  });
  const { orderedWorkflows } = useOrderedWorkflowLists(workflowFilter, boardCandidates, snapshots);
  const repositoryLookups = useWorkflowRepositoryLookups(workflows, repositoriesByWorkspace);
  const getFilteredTasks = useTaskProjectionCache({
    snapshots,
    repositoryLookups,
    hiddenWorkflowStepIds,
    repoFilter,
    searchQuery,
    vcsSearchTextByTaskId,
    matchesPluginTaskFilters,
    priorityFilterTokens,
    clauses,
    repositoryGroups,
  });

  const hasLiveHiddenSteps = useHiddenStepDemand(
    hiddenWorkflowStepIds,
    snapshots,
    workflowIdsWithAutoHideEmptySteps,
  );

  const workflowOptions = useWorkflowSwimlaneOptions({
    workspaceWorkflows,
    snapshots,
    workflowFilter,
    getFilteredTasks,
    hasLiveHiddenSteps,
    activeWorkspaceId,
    workflowCoverage,
  });

  return {
    snapshots,
    isLoading,
    orderedWorkflows,
    workflowOptions,
    getFilteredTasks,
    hasLiveHiddenSteps,
    repoFilter,
  };
}

/** Workflow options for the swimlane navigator, derived once per input change. */
function useWorkflowSwimlaneOptions({
  workspaceWorkflows,
  snapshots,
  workflowFilter,
  getFilteredTasks,
  hasLiveHiddenSteps,
  activeWorkspaceId,
  workflowCoverage,
}: {
  workspaceWorkflows: Array<{ id: string; name: string; hidden?: boolean }>;
  snapshots: Record<string, WorkflowSnapshotData | undefined>;
  workflowFilter: string | null | undefined;
  getFilteredTasks: (workflowId: string) => unknown[];
  hasLiveHiddenSteps: (workflowId: string) => boolean;
  activeWorkspaceId: string | null;
  workflowCoverage?: { workspace_id: string; workflow_ids: string[] } | null;
}) {
  const candidates = useMemo(
    () =>
      workflowFilter
        ? workspaceWorkflows
        : workspaceWorkflows.filter((workflow) => !workflow.hidden),
    [workflowFilter, workspaceWorkflows],
  );
  const options = useMemo(
    () =>
      selectMobileNavigatorWorkflows(
        candidates,
        workspaceWorkflows,
        getFilteredTasks,
        hasLiveHiddenSteps,
        (workflowId) =>
          !snapshots[workflowId] &&
          workflowCoverage?.workspace_id === activeWorkspaceId &&
          workflowCoverage.workflow_ids.includes(workflowId),
      ).map(({ workflow, tasks }) => ({
        id: workflow.id,
        name: workflow.name,
        taskCount: snapshots[workflow.id] ? tasks.length : null,
      })),
    [
      activeWorkspaceId,
      candidates,
      getFilteredTasks,
      hasLiveHiddenSteps,
      snapshots,
      workflowCoverage,
      workspaceWorkflows,
    ],
  );
  return useStableWorkflowOptions(options);
}

export function useWorkflowSwimlaneData(
  workflowId: string,
  repoFilter: Set<string>,
  searchQuery: string,
  matchesPluginTaskFilters?: (taskId: string) => boolean,
  vcsSearchTextByTaskId?: Record<string, string>,
): {
  snapshot: WorkflowSnapshotData | undefined;
  tasks: Task[];
  occupancyTasks: Task[];
  hiddenStepIds: string[];
  hiddenSet: Set<string>;
  autoHideEmpty: boolean;
} {
  const snapshot = useAppStore((state) => state.kanbanMulti.snapshots[workflowId]);
  const workflows = useAppStore((state) => state.workflows.items);
  const repositoriesByWorkspace = useAppStore((state) => state.repositories.itemsByWorkspaceId);
  const repositoryLookups = useWorkflowRepositoryLookups(workflows, repositoriesByWorkspace);
  const repositoriesById = repositoryLookups[workflowId];
  const hiddenStepIds = useAppStore(
    (state) => state.userSettings.hiddenWorkflowStepIds[workflowId] ?? EMPTY_HIDDEN_STEP_IDS,
  );
  const autoHideEmpty = useAppStore((state) =>
    state.userSettings.workflowIdsWithAutoHideEmptySteps.includes(workflowId),
  );
  const priorityFilterTokens = useAppStore(
    (state) => state.userSettings.kanbanPriorityFilterTokens,
  );
  const taskViewFilters = useAppStore((state) => state.userSettings.taskViewFilters);
  const repositoryGroups = useRepositoryGroups();
  const clauses = useMemo(
    () =>
      taskViewFilters?.kanban && taskViewFilters.kanban.length > 0
        ? (taskViewFilters.kanban as ViewFilterClause<KanbanFilterDimension>[])
        : undefined,
    [taskViewFilters?.kanban],
  );
  const derivedHiddenSet = useMemo(() => {
    if (!snapshot || hiddenStepIds.length === 0) return new Set<string>();
    const liveStepIds = new Set(snapshot.steps.map((step) => step.id));
    return new Set(hiddenStepIds.filter((id) => liveStepIds.has(id)));
  }, [hiddenStepIds, snapshot]);
  const hiddenSet = useStableStringSet(derivedHiddenSet);
  const projection = useMemo(() => {
    if (!snapshot) return { visibleTasks: [], occupancyTasks: [] };
    return projectWorkflowTasks({ [workflowId]: snapshot }, workflowId, repoFilter, {
      searchQuery,
      repositoriesById,
      vcsSearchTextByTaskId,
      matchesPluginTaskFilters,
      hiddenStepIds: hiddenSet,
      priorityFilterTokens,
      clauses,
      repositoryGroups,
    });
  }, [
    hiddenSet,
    matchesPluginTaskFilters,
    priorityFilterTokens,
    clauses,
    repositoryGroups,
    repoFilter,
    repositoriesById,
    searchQuery,
    vcsSearchTextByTaskId,
    snapshot,
    workflowId,
  ]);

  return {
    snapshot,
    tasks: projection.visibleTasks,
    occupancyTasks: projection.occupancyTasks,
    hiddenStepIds,
    hiddenSet,
    autoHideEmpty,
  };
}
