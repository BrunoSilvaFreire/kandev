"use client";

import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "@/lib/toast/sonner";
import { useAppStore } from "@/components/state-provider";
import { useTaskSessions } from "@/hooks/use-task-sessions";
import { resolveTaskDocumentReference } from "@/lib/api/domains/task-document-api";
import { attemptMessageReferenceActivation } from "@/lib/kandev-links/message-reference-intent";
import {
  documentReferenceActivationIdentity,
  useDocumentReferenceActivationCount,
} from "@/lib/kandev-links/document-reference-activation";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import {
  validateDocumentHeadingQuery,
  type DocumentHeadingIntent,
} from "@/lib/kandev-links/heading-slug";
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
  const setMobileSessionPanel = useAppStore((state) => state.setMobileSessionPanel);
  const dockviewApi = useDockviewStore((state) => state.api);
  const { isMobile } = useResponsiveBreakpoint();
  const { t } = useTranslation();
  const handledReference = useRef<string | null>(null);

  useEffect(() => {
    if (!taskId || !messageReferenceId || !messageReferenceSessionId) return;
    if (!isLoaded && !error) return;
    const identity = `${taskId}:${messageReferenceSessionId}:${messageReferenceId}`;
    if (handledReference.current === identity) return;
    if (!isMobile && !dockviewApi && !error) return;
    if (error) {
      handledReference.current = identity;
      toast.error(t("task:referenceUnavailable"));
      return;
    }
    const result = attemptMessageReferenceActivation({
      taskId,
      sessionId: messageReferenceSessionId,
      sessions,
      dockviewReady: isMobile || Boolean(dockviewApi),
      activate: (session) => {
        setActiveSession(taskId, session.id);
        if (isMobile) {
          setMobileSessionPanel?.(session.id, "chat");
          return useDockviewStore
            .getState()
            .scrollMobileTranscriptToMessage(session.id, messageReferenceId);
        }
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
    isMobile,
    messageReferenceId,
    messageReferenceSessionId,
    sessions,
    setActiveSession,
    setMobileSessionPanel,
    t,
    taskId,
  ]);

  return null;
}

export function DocumentReferenceIntentHandler({
  task,
  documentReferenceId,
  documentReferenceSessionId,
  documentHeading,
  isMobile = false,
}: {
  task: Task | null;
  documentReferenceId?: string;
  documentReferenceSessionId?: string;
  documentHeading?: string;
  isMobile?: boolean;
}) {
  const openDocumentReview = useDockviewStore((state) => state.openDocumentReview);
  const dockviewApi = useDockviewStore((state) => state.api);
  const activeSessionId = useAppStore((state) => state.tasks?.activeSessionId ?? null);
  const setMobileSessionPanel = useAppStore((state) => state.setMobileSessionPanel);
  const setMobileSessionDocument = useAppStore((state) => state.setMobileSessionDocument);
  const { t } = useTranslation();
  const handledReference = useRef<string | null>(null);
  const requestSeqRef = useRef(0);
  const headingSlug = validateDocumentHeadingQuery(documentHeading);
  const activationIdentity =
    task && documentReferenceId && documentReferenceSessionId
      ? documentReferenceActivationIdentity({
          taskId: task.id,
          sessionId: documentReferenceSessionId,
          documentId: documentReferenceId,
          headingSlug,
        })
      : null;
  const activationCount = useDocumentReferenceActivationCount(activationIdentity);

  useEffect(() => {
    if (!task || !documentReferenceId || !documentReferenceSessionId) return;
    const destinationReady = isMobile ? Boolean(activeSessionId) : Boolean(dockviewApi);
    if (!destinationReady) return;
    const identity = `${task.id}:${documentReferenceSessionId}:${documentReferenceId}:${headingSlug ?? ""}:${activationCount}`;
    if (handledReference.current === identity) return;
    const requestSeq = ++requestSeqRef.current;
    void resolveTaskDocumentReference(task.id, documentReferenceSessionId, documentReferenceId)
      .then(({ key }) => {
        if (requestSeqRef.current !== requestSeq) return;
        handledReference.current = identity;
        const headingIntent: DocumentHeadingIntent | null = headingSlug
          ? { headingSlug, requestId: requestSeq }
          : null;
        if (isMobile) {
          if (!activeSessionId || !setMobileSessionPanel || !setMobileSessionDocument) {
            toast.error(t("task:documentReferenceUnavailable"));
            return;
          }
          setMobileSessionPanel(activeSessionId, "documents");
          setMobileSessionDocument(activeSessionId, { key, headingIntent });
          return;
        }
        openDocumentReview(key, headingIntent);
      })
      .catch(() => {
        if (requestSeqRef.current !== requestSeq) return;
        handledReference.current = identity;
        toast.error(t("task:documentReferenceUnavailable"));
      });
    return () => {
      requestSeqRef.current += 1;
    };
  }, [
    activationCount,
    activeSessionId,
    dockviewApi,
    documentReferenceId,
    documentReferenceSessionId,
    headingSlug,
    isMobile,
    openDocumentReview,
    setMobileSessionDocument,
    setMobileSessionPanel,
    t,
    task,
  ]);

  return null;
}
