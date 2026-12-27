"use client";

import { useCallback, useEffect, useState } from "react";
import type { TaskPlanRevision } from "@/lib/types/http";
import type { PlanComparisonSelection } from "@/components/task/task-plan-comparison-view";

/** Task-scoped inline comparison selection and restore-confirmation target. */
export function usePlanComparisonState(taskId: string, revisions: TaskPlanRevision[]) {
  const [comparison, setComparison] = useState<PlanComparisonSelection | null>(null);
  const [confirmTarget, setConfirmTarget] = useState<TaskPlanRevision | null>(null);
  useEffect(() => {
    setComparison(null);
    setConfirmTarget(null);
  }, [taskId]);
  const handleSelectBefore = useCallback((beforeId: string) => {
    setComparison((current) => (current ? { ...current, beforeId } : current));
  }, []);
  const handleRestoreOlder = useCallback(
    (revisionId: string) => {
      const revision = revisions.find((candidate) => candidate.id === revisionId);
      if (revision) setConfirmTarget(revision);
    },
    [revisions],
  );
  return {
    comparison,
    setComparison,
    confirmTarget,
    setConfirmTarget,
    handleSelectBefore,
    handleRestoreOlder,
  };
}
