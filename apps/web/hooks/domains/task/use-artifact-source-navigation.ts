"use client";

import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import { useAppStore } from "@/components/state-provider";
import { useDockviewStore } from "@/lib/state/dockview-store";
import { useRouter } from "@/lib/routing/client-router";
import { linkToTask } from "@/lib/links";
import { resolveTaskDocumentSourceMessage } from "@/lib/api/domains/task-document-api";
import { markSessionTabUserActivationIntent } from "@/components/task/session-tab-activation-intent";
import { addSessionPanel } from "@/lib/state/dockview-panel-actions";
import type { TaskSession } from "@/lib/types/http";

const EMPTY_SESSIONS: Record<string, TaskSession> = {};

export type ArtifactSourceNavigationTarget = {
  href: string;
  /** Task that owns the viewed artifact; used to resolve its source revision. */
  artifactTaskId: string | null;
  /** Task that owns the producing session; may differ from the viewed task. */
  sourceTaskId: string | null;
  sourceSessionId: string | null;
  label: string;
  documentKey?: string | null;
  revisionId?: string | null;
  revisionNumber?: number | null;
};

async function resolveSourceMessageId(
  target: ArtifactSourceNavigationTarget,
): Promise<string | null> {
  if (!target.artifactTaskId || !target.documentKey) return null;
  try {
    const response = await resolveTaskDocumentSourceMessage({
      taskId: target.artifactTaskId,
      key: target.documentKey,
      revisionId: target.revisionId,
      revisionNumber: target.revisionNumber,
    });
    return response.message_id?.trim() || null;
  } catch {
    return null;
  }
}

/**
 * Open an artifact's producing session in the current window. On desktop the
 * session tab is activated in place and its publishing tool invocation is
 * scrolled into view; on phone the session surface switches to chat with the
 * same message target; cross-task sources navigate to the source task route
 * carrying session and message references for the existing intent handler.
 */
export function useArtifactSourceNavigation() {
  const router = useRouter();
  const { t } = useTranslation(["task"]);
  const activeTaskId = useAppStore((state) => state.tasks?.activeTaskId ?? null);
  const sessions = useAppStore((state) => state.taskSessions?.items ?? EMPTY_SESSIONS);
  const setActiveSession = useAppStore((state) => state.setActiveSession);
  const setMobileSessionPanel = useAppStore((state) => state.setMobileSessionPanel);

  return useCallback(
    (target: ArtifactSourceNavigationTarget) => {
      const { sourceTaskId, sourceSessionId } = target;
      if (!sourceTaskId || !sourceSessionId) {
        router.push(target.href);
        return;
      }
      const session = sessions[sourceSessionId];
      const title = session?.name?.trim() || target.label || t("task:chat");
      const messagePromise = resolveSourceMessageId(target);
      const dockviewState = useDockviewStore.getState();
      if (activeTaskId === sourceTaskId) {
        if (dockviewState.api) {
          markSessionTabUserActivationIntent(sourceSessionId);
          addSessionPanel(dockviewState.api, dockviewState.centerGroupId, sourceSessionId, title);
          setActiveSession?.(sourceTaskId, sourceSessionId);
          void messagePromise.then((messageId) => {
            if (!messageId) return;
            useDockviewStore
              .getState()
              .scrollTranscriptToMessage(sourceSessionId, messageId, title);
          });
          return;
        }
        setActiveSession?.(sourceTaskId, sourceSessionId);
        setMobileSessionPanel?.(sourceSessionId, "chat");
        void messagePromise.then((messageId) => {
          if (messageId) {
            useDockviewStore.getState().scrollMobileTranscriptToMessage(sourceSessionId, messageId);
          }
        });
        return;
      }
      void messagePromise.then((messageId) => {
        const searchParams = new URLSearchParams({ sessionId: sourceSessionId });
        if (messageId) {
          searchParams.set("messageRef", messageId);
          searchParams.set("messageSession", sourceSessionId);
        }
        router.push(linkToTask(sourceTaskId, { searchParams }));
      });
    },
    [activeTaskId, router, sessions, setActiveSession, setMobileSessionPanel, t],
  );
}
