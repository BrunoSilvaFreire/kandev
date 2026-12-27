"use client";

import { useCallback, type MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { useOptionalAppStoreApi } from "@/components/state-provider";
import { useDockviewStore } from "@/lib/state/dockview-store";
import { useRouter } from "@/lib/routing/client-router";
import { linkToTask } from "@/lib/links";
import { isKandevReferenceHref, parseKandevReference } from "./parser";
import { messageReferenceRouteHref } from "./message-reference-intent";
import {
  documentReferenceActivationIdentity,
  requestDocumentReferenceActivation,
} from "./document-reference-activation";
import type { KandevReference } from "./parser";

function openMessageReference(
  reference: Extract<KandevReference, { kind: "message" }>,
  activeTaskId: string | null | undefined,
  session: { task_id: string; name?: string | null } | undefined,
  title: string,
  push: (href: string) => void,
) {
  if (activeTaskId === reference.taskId && session?.task_id === reference.taskId) {
    const activated = useDockviewStore
      .getState()
      .scrollTranscriptToMessage(reference.sessionId, reference.messageId, title);
    if (activated) return;
  }
  push(
    messageReferenceRouteHref({
      taskId: reference.taskId,
      sessionId: reference.sessionId,
      messageId: reference.messageId,
    }),
  );
}

export function useKandevReferenceClick() {
  const router = useRouter();
  const { t } = useTranslation(["task"]);
  const store = useOptionalAppStoreApi();
  return useCallback(
    (event: MouseEvent<HTMLElement>) => {
      const anchor = (event.target as HTMLElement).closest<HTMLAnchorElement>("a[href]");
      const href = anchor?.getAttribute("href") ?? undefined;
      if (!isKandevReferenceHref(href)) return;
      event.preventDefault();
      const ref = parseKandevReference(href);
      if (!ref) return;
      if (ref.kind === "task" || ref.kind === "session") {
        router.push(
          linkToTask(ref.taskId, ref.kind === "session" ? { sessionId: ref.sessionId } : undefined),
        );
      } else if (ref.kind === "message") {
        const session = store?.getState().taskSessions.items[ref.sessionId];
        const activeTaskId = store?.getState().tasks.activeTaskId;
        openMessageReference(
          ref,
          activeTaskId,
          session,
          session?.name || t("task:chat"),
          router.push,
        );
      } else if (ref.kind === "document") {
        requestDocumentReferenceActivation(
          documentReferenceActivationIdentity({
            taskId: ref.taskId,
            sessionId: ref.sessionId,
            documentId: ref.documentId,
            headingSlug: ref.headingSlug,
          }),
        );
        const searchParams = new URLSearchParams({
          documentRef: ref.documentId,
          documentSourceSession: ref.sessionId,
        });
        if (ref.headingSlug) searchParams.set("documentHeading", ref.headingSlug);
        router.push(linkToTask(ref.taskId, { searchParams }));
      }
    },
    [router, store, t],
  );
}
