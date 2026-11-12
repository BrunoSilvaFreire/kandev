"use client";

import { useCallback, useEffect, useState } from "react";
import { listPlanRevisions } from "@/lib/api/domains/plan-api";
import {
  getTaskCompletionGate,
  listTaskCompletionGateHistory,
  setTaskCompletionCriteria,
  verifyTaskCompletionCriterion,
  type SetTaskCompletionCriteriaRequest,
  type TaskCompletionCriterionInput,
  type TaskCompletionGateHistory,
  type TaskCompletionGateSnapshot,
} from "@/lib/api/domains/task-completion-gates-api";

export type CompletionGateMutationResult =
  | { ok: true; snapshot: TaskCompletionGateSnapshot }
  | { ok: false; error: unknown };

/**
 * Reads a task's completion gate and history on demand, and exposes the two
 * human recovery mutations (mark a criterion met, weaken/remove criteria).
 * The panel owns this state; it re-reads after each successful mutation.
 */
export function useTaskCompletionGate(taskId: string | null) {
  const [snapshot, setSnapshot] = useState<TaskCompletionGateSnapshot | null>(null);
  const [history, setHistory] = useState<TaskCompletionGateHistory[]>([]);
  const [error, setError] = useState<unknown>(null);
  const [loading, setLoading] = useState(false);
  const [currentPlanRevisionId, setCurrentPlanRevisionId] = useState<string | null>(null);

  const reload = useCallback(async () => {
    if (!taskId) return;
    setLoading(true);
    setError(null);
    try {
      const [gate, items, revisions] = await Promise.all([
        getTaskCompletionGate(taskId),
        listTaskCompletionGateHistory(taskId),
        listPlanRevisions(taskId),
      ]);
      setSnapshot(gate);
      setHistory(items);
      setCurrentPlanRevisionId(revisions[0]?.id ?? null);
    } catch (err) {
      setError(err);
    } finally {
      setLoading(false);
    }
  }, [taskId]);

  useEffect(() => {
    void reload();
  }, [reload]);

  const markCriterionMet = useCallback(
    async (criterionId: string, reason: string): Promise<CompletionGateMutationResult> => {
      if (!taskId || !snapshot) return { ok: false, error: null };
      try {
        const next = await verifyTaskCompletionCriterion(taskId, criterionId, {
          expected_revision: snapshot.revision,
          evidence: {
            subject: { kind: "human_attestation", id: criterionId },
            summary: reason,
          },
        });
        setSnapshot(next);
        return { ok: true, snapshot: next };
      } catch (err) {
        return { ok: false, error: err };
      }
    },
    [taskId, snapshot],
  );

  const weakenOrRemoveCriteria = useCallback(
    async (
      criteria: TaskCompletionCriterionInput[],
      reason: string,
    ): Promise<CompletionGateMutationResult> => {
      if (!taskId || !snapshot) return { ok: false, error: null };
      try {
        const request: SetTaskCompletionCriteriaRequest = {
          expected_revision: snapshot.revision,
          replacement_intent: true,
          plan_revision_id: currentPlanRevisionId ?? snapshot.plan_revision_id,
          criteria,
          human_confirmation: { expected_revision: snapshot.revision, reason },
        };
        const next = await setTaskCompletionCriteria(taskId, request);
        setSnapshot(next);
        return { ok: true, snapshot: next };
      } catch (err) {
        return { ok: false, error: err };
      }
    },
    [taskId, snapshot, currentPlanRevisionId],
  );

  return { snapshot, history, error, loading, reload, markCriterionMet, weakenOrRemoveCriteria };
}
