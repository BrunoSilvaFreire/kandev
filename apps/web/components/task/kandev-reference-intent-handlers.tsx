"use client";

import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "@/lib/toast/sonner";
import { useAppStore } from "@/components/state-provider";
import { useTaskSessions } from "@/hooks/use-task-sessions";
import { resolveTaskDocumentReference } from "@/lib/api/domains/task-document-api";
import { attemptMessageReferenceActivation } from "@/lib/kandev-links/message-reference-intent";
import { useDockviewStore } from "@/lib/state/dockview-store";
import type { Task } from "@/lib/types/http";

export function MessageReferenceIntentHandler({
  taskId,
  messageReferenceId,
  messageReferenceSessionId,
}: {
  taskId: string | null;
  messageReferenceId?: string;
  messageReferenceSessionId?: string;
}) {
  const { sessions, isLoaded, error } = useTaskSessions(taskId);
  const setActiveSession = useAppStore((state) => state.setActiveSession);
  const dockviewApi = useDockviewStore((state) => state.api);
  const { t } = useTranslation();
  const handledReference = useRef<string | null>(null);

  useEffect(() => {
    if (!taskId || !messageReferenceId || !messageReferenceSessionId) return;
    if (!isLoaded && !error) return;
    const identity = `${taskId}:${messageReferenceSessionId}:${messageReferenceId}`;
    if (handledReference.current === identity) return;
    if (!dockviewApi && !error) return;
    if (error) {
      handledReference.current = identity;
      toast.error(t("task:referenceUnavailable"));
      return;
    }
    const result = attemptMessageReferenceActivation({
      taskId,
      sessionId: messageReferenceSessionId,
      sessions,
      dockviewReady: Boolean(dockviewApi),
      activate: (session) => {
        setActiveSession(taskId, session.id);
        return useDockviewStore
          .getState()
          .scrollTranscriptToMessage(
            session.id,
            messageReferenceId,
            session.name || t("task:chat"),
          );
      },
    });
    if (result === "waiting") return;
    handledReference.current = identity;
    if (result === "unavailable") toast.error(t("task:referenceUnavailable"));
  }, [
    dockviewApi,
    error,
    isLoaded,
    messageReferenceId,
    messageReferenceSessionId,
    sessions,
    setActiveSession,
    t,
    taskId,
  ]);

  return null;
}

export function DocumentReferenceIntentHandler({
  task,
  documentReferenceId,
  documentReferenceSessionId,
}: {
  task: Task | null;
  documentReferenceId?: string;
  documentReferenceSessionId?: string;
}) {
  const openDocumentReview = useDockviewStore((state) => state.openDocumentReview);
  const dockviewApi = useDockviewStore((state) => state.api);
  const { t } = useTranslation();
  const handledReference = useRef<string | null>(null);

  useEffect(() => {
    if (!task || !documentReferenceId || !documentReferenceSessionId || !dockviewApi) return;
    const identity = `${task.id}:${documentReferenceSessionId}:${documentReferenceId}`;
    if (handledReference.current === identity) return;
    void resolveTaskDocumentReference(task.id, documentReferenceSessionId, documentReferenceId)
      .then(({ key }) => {
        handledReference.current = identity;
        openDocumentReview(key);
      })
      .catch(() => {
        handledReference.current = identity;
        toast.error(t("task:referenceUnavailable"));
      });
  }, [dockviewApi, documentReferenceId, documentReferenceSessionId, openDocumentReview, t, task]);

  return null;
}
