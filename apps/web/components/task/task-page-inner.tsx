"use client";

import { useCallback, useEffect, useState } from "react";
import { PortForwardingManager } from "./port-forward-dialog";
import { TaskTopBar } from "@/components/task/task-top-bar";
import { TaskLayout } from "@/components/task/task-layout";
import { DebugOverlay } from "@/components/debug-overlay";
import { type Repository, type RepositoryScript, type Task } from "@/lib/types/http";
import type { Terminal } from "@/hooks/domains/session/use-terminals";
import { isDebugUI } from "@/lib/config";
import { TooltipProvider } from "@kandev/ui/tooltip";
import { useAppStore } from "@/components/state-provider";
import type { UseEnsureTaskSessionResult } from "@/hooks/domains/session/use-ensure-task-session";
import {
  getSessionRecoveryRetry,
  SessionRecoveryFeedback,
} from "@/components/task/ensure-session-error";
import { TaskPageEntryFeedback } from "@/components/task/task-page-entry-feedback";
import { useTaskTransitionFailure } from "@/hooks/domains/task/use-task-transition-failure";
import type { Layout } from "react-resizable-panels";
import { TaskArchivedProvider } from "./task-archived-context";
import { TaskCommands } from "@/components/task-commands";
import { SessionCommands } from "@/components/session-commands";
import { TaskPRShortcut } from "@/components/task/task-pr-shortcut";
import { useEmbeddedVscodeSupport } from "@/components/task/task-page-editor-capability";
import { VcsDialogsProvider } from "@/components/vcs/vcs-dialogs";
import { PortForwardingVisibilityProvider } from "@/components/task/port-forwarding-visibility-provider";
import { TaskLaunchErrorProvider } from "@/components/task/task-launch-error-context";
import { SessionBootstrapRecoveryCard } from "@/components/task/chat/session-bootstrap-recovery-card";
import { TaskSharedError } from "@/components/task/task-shared-error";
import {
  buildArchivedValue,
  resolveTaskProps,
  resolveTaskPageBootstrapRecoveryError,
  useTaskActionsMenuBoardRow,
  selectWorkspaceRepositories,
  shouldReservePageLevelMobileFeedbackOffset,
} from "@/components/task/task-page-content-helpers";
import {
  buildTaskLayoutProps,
  buildTaskTopBarProps,
  maybeBuildDebugEntries,
  resolveRemoteExecutor,
  type RemoteExecutorStatus,
} from "./task-page-inner-helpers";
import type { useSessionResumption } from "@/hooks/domains/session/use-session-resumption";
import type { useSessionAgentctl } from "@/hooks/domains/session/use-session-agentctl";
import type {
  useWorkflowStepsMapped,
  useSessionPanelState,
  useMergedAgentState,
} from "./task-page-content";
import { useTranslation } from "react-i18next";
import type { Canvas } from "@/lib/api/domains/canvas-api";
import type { TaskCanvasesLoadStatus } from "@/hooks/domains/task/use-task-canvases";
import { surfaceCapabilities, type AppSurface } from "@/lib/surface/surface-capabilities";
import { useTaskStatusSummary } from "@/hooks/domains/task/use-task-status-summary";
import type { TaskNavigationReadRecovery } from "@/components/task/task-navigation-read-feedback";

import { useAutomaticRecoveryChatOwner } from "@/hooks/domains/session/use-automatic-recovery-chat-owner";

const _PAGE_LEVEL_MOBILE_FEEDBACK_STYLE = {
  paddingTop: "calc(3.5rem + 1px + env(safe-area-inset-top, 0px))",
} as const;

export type TaskPageInnerProps = {
  task: Task | null;
  effectiveSessionId: string | null;
  repository: Repository | null;
  merged: ReturnType<typeof useMergedAgentState>;
  resumption: ReturnType<typeof useSessionResumption>;
  sessionPanel: ReturnType<typeof useSessionPanelState>;
  agentctlStatus: ReturnType<typeof useSessionAgentctl>;
  connectionStatus: string;
  workflowSteps: ReturnType<typeof useWorkflowStepsMapped>;
  archivedValue: ReturnType<typeof buildArchivedValue>;
  isMobile: boolean;
  showDebugOverlay: boolean;
  onToggleDebugOverlay: () => void;
  initialScripts: RepositoryScript[];
  initialTerminals?: Terminal[];
  defaultLayouts: Record<string, Layout>;
  initialLayout?: string | null;
  officeTaskHref?: string | null;
  ensureSession: UseEnsureTaskSessionResult;
  onTaskUnarchived: (taskId: string) => void;
  taskCanvases?: Canvas[];
  taskCanvasesStatus?: TaskCanvasesLoadStatus;
  surface?: AppSurface;
  taskReadRecovery?: TaskNavigationReadRecovery;
};

function TaskPageRecoveryFeedback({
  ownedByChat,
  taskId,
  sessionId,
  resumption,
  bootstrapRecoveryError,
  workspaceId,
  isPassthrough,
}: {
  taskId: string;
  sessionId: string | null;
  resumption: TaskPageInnerProps["resumption"];
  ownedByChat: boolean;
  bootstrapRecoveryError: ReturnType<typeof resolveTaskPageBootstrapRecoveryError>;
  workspaceId: string | null;
  isPassthrough: boolean;
}) {
  if (bootstrapRecoveryError) {
    if (!sessionId || !isPassthrough) return null;
    return (
      <SessionBootstrapRecoveryCard
        taskId={taskId}
        sessionId={sessionId}
        workspaceId={workspaceId}
        error={bootstrapRecoveryError}
        automaticRecovery={resumption}
      />
    );
  }
  return (
    <SessionRecoveryFeedback
      ownedByChat={ownedByChat}
      error={resumption.error}
      notice={resumption.notice}
      recoveryFailure={resumption.recoveryFailure}
      onRetry={getSessionRecoveryRetry(resumption)}
      retryDisabled={
        resumption.resumptionState === "checking" || resumption.resumptionState === "resuming"
      }
      workspaceId={workspaceId}
    />
  );
}

function TaskPageLayoutFeedback({
  layoutProps,
  isMobile,
  hasPageLevelMobileFeedback,
}: {
  layoutProps: ReturnType<typeof buildTaskLayoutProps>;
  isMobile: boolean;
  hasPageLevelMobileFeedback: boolean;
}) {
  return (
    <>
      <TaskSharedError reserveMobileTopBar={isMobile && !hasPageLevelMobileFeedback} />
      <div className="flex min-h-0 flex-1 flex-col">
        <TaskLayout {...layoutProps} hasPageLevelFeedback={hasPageLevelMobileFeedback} />
      </div>
    </>
  );
}

function TaskPageCommandSurfaces({
  taskProps,
  debugEntries,
  merged,
  sessionId,
  isPassthrough,
  isArchived,
  pullRequestsEnabled,
}: {
  taskProps: ReturnType<typeof resolveTaskProps>;
  debugEntries: ReturnType<typeof maybeBuildDebugEntries>;
  merged: TaskPageInnerProps["merged"];
  sessionId: string | null;
  isPassthrough: boolean;
  isArchived: boolean;
  pullRequestsEnabled: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      <SessionCommands
        sessionId={sessionId}
        baseBranch={taskProps.baseBranch}
        isAgentRunning={merged.isAgentWorking}
        hasWorktree={Boolean(merged.worktreeBranch)}
        isPassthrough={isPassthrough}
        isTaskArchived={isArchived}
      />
      {pullRequestsEnabled && <TaskPRShortcut taskId={taskProps.taskId} />}
      {debugEntries ? (
        <DebugOverlay title={t("task:taskDebug")} entries={debugEntries} />
      ) : null}{" "}
    </>
  );
}

function TaskPageDesktopTopBar({
  isMobile,
  topBarProps,
  onMoveStart,
  onMoveError,
}: {
  isMobile: boolean;
  topBarProps: ReturnType<typeof buildTaskTopBarProps>;
  onMoveStart: () => void;
  onMoveError: (error: unknown) => void;
}) {
  if (isMobile) return null;
  return <TaskTopBar {...topBarProps} onMoveStart={onMoveStart} onMoveError={onMoveError} />;
}

function useTaskPageRecoveryFeedback(
  {
    task,
    effectiveSessionId,
    resumption,
    sessionPanel,
    isMobile,
    ensureSession,
    taskReadRecovery,
  }: Pick<
    TaskPageInnerProps,
    | "task"
    | "effectiveSessionId"
    | "resumption"
    | "sessionPanel"
    | "isMobile"
    | "ensureSession"
    | "taskReadRecovery"
  >,
  taskMoveError: unknown,
) {
  const activeSessionMetadata = useAppStore((state) =>
    effectiveSessionId ? (state.taskSessions.items[effectiveSessionId]?.metadata ?? null) : null,
  );
  const statusSummary = useTaskStatusSummary(task?.id, task?.status_summary);
  const automaticRecoveryOwnedByChat = useAutomaticRecoveryChatOwner({
    taskId: task?.id,
    sessionId: effectiveSessionId,
    recovery: resumption,
    summary: statusSummary,
    disabled: Boolean(task?.archived_at) || sessionPanel.isSessionPassthrough,
  });
  const bootstrapRecoveryError = resolveTaskPageBootstrapRecoveryError(
    statusSummary,
    effectiveSessionId,
    activeSessionMetadata,
  );
  const hasPageLevelMobileFeedback = shouldReservePageLevelMobileFeedbackOffset({
    isMobile,
    hasTaskMoveError: taskMoveError !== null,
    hasEnsureSessionError: ensureSession.status === "error",
    hasBootstrapRecoveryError: bootstrapRecoveryError !== null,
    hasTaskReadRecovery: Boolean(taskReadRecovery?.exhausted),
    effectiveSessionId,
    isSessionPassthrough: sessionPanel.isSessionPassthrough,
    hasComposerRecoveryOwner: automaticRecoveryOwnedByChat,
    hasResumptionError: Boolean(resumption.error),
    hasResumptionNotice: Boolean(resumption.notice),
    hasStatusUnavailable: resumption.recoveryFailure?.outcome === "status_unavailable",
  });
  return {
    activeSessionMetadata,
    bootstrapRecoveryError,
    automaticRecoveryOwnedByChat,
    hasPageLevelMobileFeedback,
  };
}

/**
 * Derives everything the task page renders from its inputs: the resolved task
 * props plus the three prop bundles handed to the debug overlay, top bar, and
 * layout. Kept out of `TaskPageInner` so that component stays a wiring shell.
 */
function useTaskPageDerivedProps(
  {
    task,
    effectiveSessionId,
    ensureSession,
    isMobile,
    repository,
    merged,
    resumption,
    sessionPanel,
    agentctlStatus,
    connectionStatus,
    workflowSteps,
    showDebugOverlay,
    onToggleDebugOverlay,
    initialScripts,
    initialTerminals,
    defaultLayouts,
    initialLayout,
    officeTaskHref,
    onTaskUnarchived,
    taskCanvases,
    taskCanvasesStatus,
    surface = "task",
    taskReadRecovery,
  }: TaskPageInnerProps,
  taskMoveError: unknown,
) {
  const workspaceRepositories = useAppStore((state) =>
    selectWorkspaceRepositories(state.repositories.itemsByWorkspaceId, task?.workspace_id),
  );
  const taskProps = resolveTaskProps(task, repository, workspaceRepositories);
  const actionsMenuBoardRow = useTaskActionsMenuBoardRow(task);
  // Task-only actions (move, handoff, state) have no meaning on a Quick Chat.

  const { remote, embeddedVscode } = useTaskPageExecutorSignals(
    resumption.sessionStatus,
    effectiveSessionId,
  );
  const {
    activeSessionMetadata,
    bootstrapRecoveryError,
    automaticRecoveryOwnedByChat,
    hasPageLevelMobileFeedback,
  } = useTaskPageRecoveryFeedback(
    {
      task,
      effectiveSessionId,
      resumption,
      sessionPanel,
      isMobile,
      ensureSession,
      taskReadRecovery,
    },
    taskMoveError,
  );
  const debugEntries = buildTaskDebugEntries({
    isVisible: isDebugUI() && showDebugOverlay,
    connectionStatus,
    task,
    effectiveSessionId,
    activeSessionMetadata,
    merged,
    resumption,
    sessionPanel,
    agentctlStatus,
  });
  const topBarProps = buildTaskPageTopBarProps({
    task,
    taskProps,
    actionsMenuBoardRow,
    workflowSteps,
    showDebugOverlay,
    onToggleDebugOverlay,
    effectiveSessionId,
    remote,
    sessionWorkflowStepId: sessionPanel.sessionWorkflowStepId,
    embeddedVscodeSupported: embeddedVscode,
    officeTaskHref,
    onTaskUnarchived,
    surface,
  });
  const layoutProps = buildTaskLayoutProps({
    taskProps,
    repository,
    effectiveSessionId,
    initialScripts,
    initialTerminals,
    defaultLayouts,
    merged,
    remote,
    initialLayout,
    onTaskUnarchived,
    taskCanvases,
    taskCanvasesStatus,
  });

  return {
    taskProps,
    debugEntries,
    topBarProps,
    layoutProps,
    bootstrapRecoveryError,
    automaticRecoveryOwnedByChat,
    hasPageLevelMobileFeedback,
  };
}

/** Top bar props with the surface-dependent action gating applied. */
function buildTaskPageTopBarProps({
  task,
  taskProps,
  actionsMenuBoardRow,
  workflowSteps,
  showDebugOverlay,
  onToggleDebugOverlay,
  effectiveSessionId,
  remote,
  sessionWorkflowStepId,
  embeddedVscodeSupported,
  officeTaskHref,
  onTaskUnarchived,
  surface,
}: {
  task: Task | null;
  taskProps: ReturnType<typeof resolveTaskProps>;
  actionsMenuBoardRow: ReturnType<typeof useTaskActionsMenuBoardRow>;
  workflowSteps: ReturnType<typeof useWorkflowStepsMapped>;
  showDebugOverlay: boolean;
  onToggleDebugOverlay: () => void;
  effectiveSessionId: string | null;
  remote: ReturnType<typeof resolveRemoteExecutor>;
  sessionWorkflowStepId: string | null;
  embeddedVscodeSupported: boolean;
  officeTaskHref?: string | null;
  onTaskUnarchived: (taskId: string) => void;
  surface: AppSurface;
}) {
  return buildTaskTopBarProps({
    task,
    taskProps,
    actionsMenuBoardRow: surfaceCapabilities(surface).taskActions ? actionsMenuBoardRow : null,
    workflowSteps,
    showDebugOverlay,
    onToggleDebugOverlay,
    effectiveSessionId,
    remote,
    sessionWorkflowStepId,
    embeddedVscodeSupported,
    officeTaskHref,
    onTaskUnarchived,
  });
}

/** Debug overlay entries, kept out of the derived-props hook body. */
function buildTaskDebugEntries(
  input: Parameters<typeof maybeBuildDebugEntries>[0],
): ReturnType<typeof maybeBuildDebugEntries> {
  return maybeBuildDebugEntries(input);
}

export function TaskPageInner(props: TaskPageInnerProps) {
  const { effectiveSessionId, task, merged, sessionPanel, archivedValue, isMobile, ensureSession } =
    props;
  const [taskMoveError, setTaskMoveError] = useState<unknown>(null);
  const clearTaskMoveError = useCallback(() => setTaskMoveError(null), []);
  const reportTaskMoveError = useCallback((error: unknown) => setTaskMoveError(error), []);
  useEffect(() => {
    setTaskMoveError(null);
  }, [task?.id]);
  const transitionFailure = useTaskTransitionFailure(task?.id ?? null);
  const {
    taskProps,
    debugEntries,
    topBarProps,
    layoutProps,
    bootstrapRecoveryError,
    automaticRecoveryOwnedByChat,
    hasPageLevelMobileFeedback,
  } = useTaskPageDerivedProps(props, taskMoveError ?? transitionFailure);
  if (!task) return null;

  return (
    <TooltipProvider>
      <PortForwardingVisibilityProvider
        taskId={taskProps.taskId}
        metadata={task?.metadata}
        sessionId={effectiveSessionId}
        isAgentctlReady={props.agentctlStatus.isReady}
        isArchived={taskProps.isArchived}
      >
        <PortForwardingManager sessionId={effectiveSessionId}>
          <VcsDialogsProvider
            sessionId={effectiveSessionId}
            taskId={taskProps.taskId}
            baseBranch={taskProps.baseBranch}
            pullRequestBaseBranch={taskProps.pullRequestTarget}
            pullRequestTargetsByRepository={taskProps.pullRequestTargetsByRepository}
            taskTitle={taskProps.taskTitle}
            displayBranch={merged.worktreeBranch}
          >
            <TaskPageCommandSurfaces
              taskProps={taskProps}
              debugEntries={debugEntries}
              merged={merged}
              sessionId={effectiveSessionId}
              isPassthrough={sessionPanel.isSessionPassthrough}
              isArchived={archivedValue.isArchived}
              pullRequestsEnabled={surfaceCapabilities(props.surface ?? "task").pullRequests}
            />
            <TaskPageDesktopTopBar
              isMobile={isMobile}
              topBarProps={topBarProps}
              onMoveStart={clearTaskMoveError}
              onMoveError={reportTaskMoveError}
            />
            <TaskPageEntryFeedback
              taskMoveError={taskMoveError}
              transitionFailure={transitionFailure}
              ensureSession={ensureSession}
              workspaceId={task.workspace_id ?? null}
            />
            <TaskArchivedProvider value={archivedValue}>
              <TaskCommands task={task} />
              <TaskLaunchErrorProvider
                value={{
                  taskId: task.id,
                  workspaceId: task.workspace_id,
                  statusSummary: task.status_summary,
                  repositories: task.repositories,
                  automaticRecovery: props.resumption,
                  automaticRecoveryOwnerSessionId: automaticRecoveryOwnedByChat
                    ? effectiveSessionId
                    : null,
                }}
              >
                <TaskPageRecoveryFeedback
                  ownedByChat={automaticRecoveryOwnedByChat}
                  taskId={task.id}
                  sessionId={effectiveSessionId}
                  resumption={props.resumption}
                  bootstrapRecoveryError={bootstrapRecoveryError}
                  workspaceId={task?.workspace_id ?? null}
                  isPassthrough={sessionPanel.isSessionPassthrough}
                />
                <TaskPageLayoutFeedback
                  layoutProps={layoutProps}
                  isMobile={isMobile}
                  hasPageLevelMobileFeedback={hasPageLevelMobileFeedback}
                />
              </TaskLaunchErrorProvider>
            </TaskArchivedProvider>
          </VcsDialogsProvider>
        </PortForwardingManager>
      </PortForwardingVisibilityProvider>
    </TooltipProvider>
  );
}

/** Remote-executor descriptor plus embedded-VSCode support for this session. */
function useTaskPageExecutorSignals(
  sessionStatus: TaskPageInnerProps["resumption"]["sessionStatus"],
  effectiveSessionId: string | null,
) {
  const remote = resolveRemoteExecutor(sessionStatus as RemoteExecutorStatus | null);
  const embeddedVscode = useEmbeddedVscodeSupport(effectiveSessionId, sessionStatus);
  return { remote, embeddedVscode };
}
