"use client";

import { useEffect, useRef } from "react";
import { getWebSocketClient } from "@/lib/ws/connection";
import type { BackendMessageMap } from "@/lib/types/backend";

export type ArtifactInvalidationScope =
  | { taskId: string; kind: "catalog" }
  | { taskId: string; kind: "document"; key: string };

const INVALIDATION_BURST_MS = 100;

type PlanSignalAction =
  | "task.plan.created"
  | "task.plan.updated"
  | "task.plan.deleted"
  | "task.plan.revision.created";

const PLAN_SIGNAL_ACTIONS: PlanSignalAction[] = [
  "task.plan.created",
  "task.plan.updated",
  "task.plan.deleted",
  "task.plan.revision.created",
];

/**
 * Subscribe to task-scoped artifact invalidation hints and invoke `invalidate`
 * at most once per 100ms burst. Listeners are registered before acquiring the
 * ref-counted task subscription; cleanup releases both on scope change/unmount.
 */
export function useTaskArtifactInvalidation(
  scope: ArtifactInvalidationScope | null,
  invalidate: () => void,
): void {
  const invalidateRef = useRef(invalidate);
  invalidateRef.current = invalidate;
  const taskId = scope?.taskId ?? null;
  const kind = scope?.kind ?? null;
  const documentKey = scope?.kind === "document" ? scope.key : null;

  useEffect(() => {
    if (!taskId || !kind) return;
    const client = getWebSocketClient();
    if (!client) return;
    let lastInvalidatedAt = 0;
    let timer: ReturnType<typeof setTimeout> | null = null;
    const trigger = () => {
      const now = Date.now();
      const elapsed = now - lastInvalidatedAt;
      if (elapsed >= INVALIDATION_BURST_MS) {
        lastInvalidatedAt = now;
        invalidateRef.current();
        return;
      }
      if (timer !== null) return;
      timer = setTimeout(() => {
        timer = null;
        lastInvalidatedAt = Date.now();
        invalidateRef.current();
      }, INVALIDATION_BURST_MS - elapsed);
    };

    const cleanups: Array<() => void> = [];
    cleanups.push(
      client.on("task.document.changed", (message) => {
        const payload = message.payload;
        if (!payload || payload.task_id !== taskId) return;
        if (kind === "document" && payload.document_key !== documentKey) return;
        trigger();
      }),
    );
    if (kind === "catalog") {
      for (const action of PLAN_SIGNAL_ACTIONS) {
        cleanups.push(
          client.on(action, (message: BackendMessageMap[PlanSignalAction]) => {
            if (message.payload?.task_id !== taskId) return;
            trigger();
          }),
        );
      }
    }
    const unsubscribe = client.subscribe(taskId);
    return () => {
      for (const cleanup of cleanups) cleanup();
      unsubscribe();
      if (timer !== null) clearTimeout(timer);
    };
  }, [documentKey, kind, taskId]);
}
