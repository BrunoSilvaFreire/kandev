import { linkToTask } from "@/lib/links";

export type MessageReferenceTarget = {
  taskId: string;
  sessionId: string;
  messageId: string;
};

export type MessageReferenceSession = {
  id: string;
  task_id: string;
  name?: string | null;
};

export function messageReferenceRouteHref(target: MessageReferenceTarget): string {
  const searchParams = new URLSearchParams({
    sessionId: target.sessionId,
    messageRef: target.messageId,
    messageSession: target.sessionId,
  });
  return linkToTask(target.taskId, { searchParams });
}

export function resolveMessageReferenceSession(
  taskId: string,
  sessionId: string,
  sessions: MessageReferenceSession[],
): MessageReferenceSession | null {
  return sessions.find((session) => session.id === sessionId && session.task_id === taskId) ?? null;
}

export type MessageReferenceActivation = "waiting" | "unavailable" | "activated";

/** A route intent remains pending until Dockview can queue its transcript target. */
export function attemptMessageReferenceActivation({
  taskId,
  sessionId,
  sessions,
  dockviewReady,
  activate,
}: {
  taskId: string;
  sessionId: string;
  sessions: MessageReferenceSession[];
  dockviewReady: boolean;
  activate: (session: MessageReferenceSession) => boolean;
}): MessageReferenceActivation {
  if (!dockviewReady) return "waiting";
  const session = resolveMessageReferenceSession(taskId, sessionId, sessions);
  if (!session) return "unavailable";
  return activate(session) ? "activated" : "waiting";
}
