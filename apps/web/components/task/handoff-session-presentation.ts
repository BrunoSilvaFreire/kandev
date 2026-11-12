import type { TaskSession } from "@/lib/types/http";
import { t } from "@/lib/i18n";

export type PresentedTaskSession = {
  session: TaskSession;
  ordinal: number;
  label: string;
};

function snapshotDisplayName(session: TaskSession): string | null {
  const snapshot = session.agent_profile_snapshot;
  for (const key of ["name", "label", "agent_display_name", "agent_name"] as const) {
    const value = snapshot?.[key];
    if (typeof value === "string" && value.trim()) return value.trim();
  }
  return null;
}

export function presentTaskSessions(sessions: readonly TaskSession[]): PresentedTaskSession[] {
  return [...sessions]
    .sort((a, b) => {
      const timeOrder = new Date(a.started_at).getTime() - new Date(b.started_at).getTime();
      return timeOrder || a.id.localeCompare(b.id);
    })
    .map((session, index) => {
      const ordinal = index + 1;
      const name = session.name?.trim();
      const profileName = snapshotDisplayName(session);
      return {
        session,
        ordinal,
        label:
          name ||
          (profileName
            ? t("task:handoffSessionWithProfile", { ordinal, name: profileName })
            : t("task:handoffSessionOrdinal", { ordinal })),
      };
    });
}
