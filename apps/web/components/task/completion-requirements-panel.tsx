"use client";

import { useAppStore } from "@/components/state-provider";
import { TaskCompletionGatePanel } from "./task-completion-gate-panel";

/**
 * Dockview/portal content for the completion requirements panel. It reads the
 * active task and renders the same human-attested criteria surface that used to
 * sit inline above the workbench, now as a first-class panel like Usage,
 * Documents, and Task history.
 */
export function CompletionRequirementsPanelContent() {
  const taskId = useAppStore((state) => state.tasks.activeTaskId);
  if (!taskId) return null;
  return (
    <div className="h-full min-h-0 overflow-y-auto">
      <TaskCompletionGatePanel taskId={taskId} />
    </div>
  );
}
