"use client";

import { useEffect, useMemo, useState } from "react";
import { useAppStore } from "@/components/state-provider";
import { deriveSessionFlags } from "@/hooks/domains/session/use-session-state";
import { useIsUtilityConfigured } from "@/hooks/use-is-utility-configured";
import { useSessionUsageInspector } from "@/hooks/domains/session/use-session-usage-inspector";
import {
  CACHE_RECHECK_MS,
  epochMillisFromWire,
  handoffCacheWarning,
  type HandoffCacheWarning,
} from "@/lib/usage/efficiency";
import type { Message, TaskSessionState } from "@/lib/types/http";

const EMPTY_MESSAGES: Message[] = [];

/** Why a handoff cannot start right now. Closed set; state it in a tooltip. */
export type HandoffUnavailableReason =
  | "no_utility"
  | "not_waiting"
  | "agent_busy"
  | "no_live_execution"
  | "no_agent_message";

export type HandoffAvailabilityInput = {
  state: TaskSessionState | undefined;
  isAgentBusy: boolean;
  hasLiveExecution: boolean;
  hasAgentMessage: boolean;
  lastUsageEventAt: number | null;
  eventCount: number;
  now: number;
  isUtilityConfigured: boolean;
};

export type HandoffAvailability = {
  eligible: boolean;
  reason: HandoffUnavailableReason | null;
  warning: HandoffCacheWarning;
};

/**
 * Pure eligibility: the first unmet precondition, or null when the handoff can
 * start. Mirrors the backend's resume eligibility (settled, idle, a live agent
 * execution, an agent message) plus the configured utility agent.
 */
export function handoffUnavailableReason(
  input: HandoffAvailabilityInput,
): HandoffUnavailableReason | null {
  if (!input.isUtilityConfigured) return "no_utility";
  if (input.state !== "WAITING_FOR_INPUT") return "not_waiting";
  if (input.isAgentBusy) return "agent_busy";
  if (!input.hasLiveExecution) return "no_live_execution";
  if (!input.hasAgentMessage) return "no_agent_message";
  return null;
}

/** Pure availability from one snapshot, so it can be unit-tested without a store. */
export function handoffAvailability(input: HandoffAvailabilityInput): HandoffAvailability {
  const reason = handoffUnavailableReason(input);
  return {
    eligible: reason === null,
    reason,
    warning: handoffCacheWarning({
      lastUsageEventAt: input.lastUsageEventAt,
      eventCount: input.eventCount,
      now: input.now,
    }),
  };
}

function isConversationMessage(message: Message): boolean {
  return message.type === "message" || message.type === "content";
}

/**
 * Availability of the Resume with Handoff control for one task session. The
 * cache warning is re-derived on the shared recheck timer, never on message
 * arrival, so promoting the control never waits for a new message.
 */
export function useHandoffAvailability(
  taskId: string | null,
  sessionId: string | null,
): HandoffAvailability {
  const session = useAppStore((state) =>
    sessionId ? (state.taskSessions.items[sessionId] ?? null) : null,
  );
  const messages = useAppStore((state) =>
    sessionId ? (state.messages.bySession[sessionId] ?? EMPTY_MESSAGES) : EMPTY_MESSAGES,
  );
  const agentctlStatus = useAppStore((state) =>
    sessionId ? state.sessionAgentctl.itemsBySessionId[sessionId]?.status : undefined,
  );
  const { session: usageTotals } = useSessionUsageInspector(taskId, sessionId, { enabled: true });
  const isUtilityConfigured = useIsUtilityConfigured();
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), CACHE_RECHECK_MS);
    return () => clearInterval(timer);
  }, []);

  const hasAgentMessage = useMemo(
    () =>
      messages.some((message) => message.author_type !== "user" && isConversationMessage(message)),
    [messages],
  );

  return useMemo(() => {
    const flags = deriveSessionFlags(session);
    // A pending clarification or permission prompt is a live turn the user must
    // answer, so treat it like a busy agent.
    const isAgentBusy = flags.isAgentBusy || !!session?.pending_action;
    // An agentctl "error" entry means the process is known dead; a missing entry
    // is unknown and must not disable the control.
    const hasLiveExecution = !!sessionId && !isAgentBusy && agentctlStatus !== "error";
    return handoffAvailability({
      state: session?.state,
      isAgentBusy,
      hasLiveExecution,
      hasAgentMessage,
      lastUsageEventAt: epochMillisFromWire(usageTotals?.last_event_at),
      eventCount: usageTotals?.event_count ?? 0,
      now,
      isUtilityConfigured,
    });
  }, [session, sessionId, agentctlStatus, hasAgentMessage, usageTotals, now, isUtilityConfigured]);
}
