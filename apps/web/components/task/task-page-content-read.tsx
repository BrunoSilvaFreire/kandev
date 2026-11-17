"use client";

/** Panel-open and read-fallback helpers for the task page, split out for size. */
import { useEffect, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { IconAlertTriangle } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import Link from "@/components/routing/app-link";
import { useAppStore } from "@/components/state-provider";
import { GridSpinner } from "@/components/grid-spinner";
import { TaskLoadProgressState } from "@/components/task/task-load-progress-state";
import { resolveTaskContentState } from "@/components/task/task-page-content-helpers";
import { useDockviewStore } from "@/lib/state/dockview-store";
import { useTaskNavigationReadState } from "@/lib/state/task-navigation-reads";
import { linkToTaskOverview } from "@/lib/links";
import type { Task } from "@/lib/types/http";

export function useRequestedPanelOpen(panel: string | undefined): void {
  useEffect(() => {
    if (!panel) return;
    let opened = false;
    const openRequestedPanel = () => {
      if (opened || !useDockviewStore.getState().api) return;
      opened = true;
      const dockview = useDockviewStore.getState();
      if (panel === "plan") dockview.addPlanPanel({ quiet: false, inCenter: true });
      else if (panel === "documents") dockview.addDocumentsPanel({ quiet: false, inCenter: true });
    };
    openRequestedPanel();
    if (opened) return;
    return useDockviewStore.subscribe(openRequestedPanel);
  }, [panel]);
}

export function resolveTaskPageReadFallback({
  isMounted,
  task,
  hasTaskDetails,
  taskLoadError,
  isTemporaryTaskReadError,
  navigationReadState,
  retryTaskRead,
}: {
  isMounted: boolean;
  task: Task | null;
  hasTaskDetails: boolean;
  taskLoadError: unknown;
  isTemporaryTaskReadError: boolean;
  navigationReadState: ReturnType<typeof useTaskNavigationReadState>;
  retryTaskRead: () => void;
}): ReactNode {
  if (!isMounted) return <TaskLoadingState />;
  const hasPermanentTaskReadError = taskLoadError !== null && !isTemporaryTaskReadError;
  const hasPermanentSharedReadFailure =
    navigationReadState.phase === "failed" && !navigationReadState.temporary;
  if (hasPermanentTaskReadError || hasPermanentSharedReadFailure) {
    return <TaskLoadErrorState />;
  }
  const contentState = resolveTaskContentState({
    isMounted,
    hasTask: Boolean(task),
    hasTaskDetails,
    hasTaskLoadError: Boolean(taskLoadError),
  });
  if (contentState === "loading") {
    return isTaskNavigationReadPending(navigationReadState) ? (
      <TaskLoadProgressState onRetry={retryTaskRead} />
    ) : (
      <TaskLoadingState />
    );
  }
  if (contentState === "error") {
    return (
      <TaskLoadErrorState
        temporaryError={isTemporaryTaskReadError}
        retrying={isTaskNavigationReadPending(navigationReadState)}
        onRetry={retryTaskRead}
      />
    );
  }
  if (!task) return <TaskLoadErrorState />;
  return null;
}

function TaskLoadingState() {
  const { t } = useTranslation();

  return (
    <div
      className="flex h-full min-h-0 w-full items-center justify-center bg-background px-4"
      data-testid="task-loading-state"
    >
      <div className="flex min-h-24 min-w-0 flex-col items-center justify-center gap-3 text-center text-sm text-muted-foreground">
        <GridSpinner className="text-primary" />
        <span>{t("common:taskLoading")}</span>
      </div>
    </div>
  );
}

export function TaskLoadErrorState({
  temporaryError = false,
  retrying = false,
  onRetry,
}: {
  temporaryError?: boolean;
  retrying?: boolean;
  onRetry?: () => void;
}) {
  const { t } = useTranslation();
  const activeWorkspaceId = useAppStore((state) => state.workspaces.activeId);

  return (
    <div
      className="flex h-full min-h-0 w-full items-center justify-center bg-background px-4"
      data-testid="task-load-error-state"
    >
      <div
        className="flex min-h-24 max-w-sm min-w-0 flex-col items-center justify-center gap-3 text-center text-sm text-muted-foreground"
        role={temporaryError ? "status" : undefined}
        aria-live={temporaryError ? "polite" : undefined}
        aria-busy={retrying}
      >
        <IconAlertTriangle className="h-5 w-5 text-destructive" aria-hidden="true" />
        <div className="space-y-1">
          <div className="font-medium text-foreground">
            {t(temporaryError ? "common:taskReadTemporarilyUnavailable" : "common:taskUnavailable")}
          </div>
          <div>
            {t(
              temporaryError
                ? "common:taskReadTemporarilyUnavailableDescription"
                : "common:taskUnavailableDescription",
            )}
          </div>
        </div>
        {temporaryError && retrying ? (
          <div className="text-muted-foreground">{t("task:retrying")}</div>
        ) : null}
        {temporaryError && onRetry ? (
          <Button
            size="default"
            className="w-full max-w-xs"
            disabled={retrying}
            onClick={onRetry}
            data-testid="task-read-retry"
          >
            {t("task:retry")}
          </Button>
        ) : null}
        <Button
          asChild
          size="default"
          className="w-full max-w-xs px-3"
          data-testid="task-unavailable-overview-link"
        >
          <Link href={linkToTaskOverview({ workspaceId: activeWorkspaceId ?? undefined })}>
            {t("common:backToTaskOverview")}
          </Link>
        </Button>
      </div>
    </div>
  );
}

export function isTaskNavigationReadPending(readState: ReturnType<typeof useTaskNavigationReadState>) {
  return readState.phase === "loading" || readState.phase === "retrying";
}

