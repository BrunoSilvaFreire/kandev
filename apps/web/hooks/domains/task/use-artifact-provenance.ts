"use client";

import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { useAppStore } from "@/components/state-provider";
import { linkToTask } from "@/lib/links";
import { artifactAuthorKey } from "@/lib/task-artifact-discovery";
import type { TaskSession } from "@/lib/types/http";

const EMPTY_SESSIONS: Record<string, TaskSession> = {};

export type ResolvedArtifactSource = {
  sourceTaskId: string | null;
  sourceSessionId: string | null;
  sourceLabel: string;
  sourceHref: string | null;
  session: TaskSession | null;
};

export type ResolvedArtifactAuthor = {
  authorKey: string;
  authorLabel: string;
  authorKind: string;
};

function snapshotProfileName(session: TaskSession | null | undefined): string | null {
  const snapshot = session?.agent_profile_snapshot as
    | { label?: unknown; name?: unknown }
    | null
    | undefined;
  const name = typeof snapshot?.name === "string" ? snapshot.name.trim() : "";
  if (name) return name;
  const label = typeof snapshot?.label === "string" ? snapshot.label.trim() : "";
  return label || null;
}

/**
 * Resolve document/revision provenance against loaded task sessions. Source
 * links only point at a verified task/session pair; otherwise the reader sees
 * a localized fallback rather than an inferred destination.
 */
export function useArtifactProvenance(taskId: string | null) {
  const { t, i18n } = useTranslation();
  const sessions = useAppStore((state) => state.taskSessions?.items ?? EMPTY_SESSIONS);

  return useMemo(() => {
    const resolveGeneralSource = (
      sourceTaskId: string | null | undefined,
      sourceSessionId: string | null | undefined,
    ): ResolvedArtifactSource => {
      const session = sourceSessionId ? (sessions[sourceSessionId] ?? null) : null;
      if (sourceTaskId && sourceSessionId) {
        return {
          sourceTaskId,
          sourceSessionId,
          sourceLabel: session?.name?.trim() || t("task:artifactSourceSession"),
          sourceHref: linkToTask(sourceTaskId, { sessionId: sourceSessionId }),
          session,
        };
      }
      return {
        sourceTaskId: null,
        sourceSessionId: null,
        sourceLabel: t("task:legacySource"),
        sourceHref: null,
        session,
      };
    };

    const resolvePlanRevisionSource = (
      authorSessionId: string | null | undefined,
    ): ResolvedArtifactSource => {
      const session = authorSessionId ? (sessions[authorSessionId] ?? null) : null;
      const belongsToTask = Boolean(
        taskId && authorSessionId && session && session.task_id === taskId,
      );
      if (belongsToTask && authorSessionId) {
        return {
          sourceTaskId: taskId,
          sourceSessionId: authorSessionId,
          sourceLabel: session?.name?.trim() || t("task:artifactSourceSession"),
          sourceHref: linkToTask(taskId as string, { sessionId: authorSessionId }),
          session,
        };
      }
      return {
        sourceTaskId: null,
        sourceSessionId: null,
        sourceLabel: t("task:legacySource"),
        sourceHref: null,
        session,
      };
    };

    const resolveAuthor = (
      authorKind: string | null | undefined,
      authorName: string | null | undefined,
      sourceSessionId: string | null | undefined,
    ): ResolvedArtifactAuthor => {
      const kind = (authorKind ?? "").trim().toLowerCase();
      if (kind === "user") {
        const label = t("task:artifactAuthorUser");
        return { authorKey: artifactAuthorKey(kind, label), authorLabel: label, authorKind: kind };
      }
      if (kind === "agent") {
        const raw = (authorName ?? "").trim();
        const generic = raw === "" || raw.toLowerCase() === "agent";
        const snapshotName = generic
          ? snapshotProfileName(sourceSessionId ? sessions[sourceSessionId] : null)
          : null;
        const label = snapshotName || (generic ? t("task:artifactAuthorAgent") : raw);
        return { authorKey: artifactAuthorKey(kind, label), authorLabel: label, authorKind: kind };
      }
      const label = t("task:artifactAuthorUnknown");
      return {
        authorKey: artifactAuthorKey(kind || "unknown", label),
        authorLabel: label,
        authorKind: kind || "unknown",
      };
    };

    return {
      locale: i18n.language || "en",
      sessions,
      resolveGeneralSource,
      resolvePlanRevisionSource,
      resolveAuthor,
    };
  }, [i18n.language, sessions, t, taskId]);
}
