import { useCallback, useEffect, useState } from "react";
import { useAppStore } from "@/components/state-provider";
import {
  resumeWithHandoff,
  type HandoffAttachment,
  type HandoffRequestOptions,
} from "@/lib/api/domains/session-api";
import { ApiError } from "@/lib/api/client";
import { CACHE_EXPIRY_MS } from "@/lib/usage/efficiency";
import type { TaskSessionState } from "@/lib/types/http";
import { t } from "@/lib/i18n";

// Shared with the session efficiency inspector so both use one definition.
export { CACHE_EXPIRY_MS };

export const RESUME_HANDOFF_AGENT_ID = "builtin-extract-resume-handoff";

export type ResumeHandoffCandidateInput = {
  state: TaskSessionState | undefined;
  isAgentBusy: boolean;
  hasLiveExecution: boolean;
  hasAgentMessage: boolean;
  lastUsageEventAt: number | null;
  now: number;
};

/**
 * Pure eligibility check for the resume-with-handoff offer. True only for a
 * settled, idle session with a live agent, an agent message, and a newest
 * usage-ledger event older than the cache-expiry window.
 */
export function isResumeHandoffCandidate(input: ResumeHandoffCandidateInput): boolean {
  if (input.state !== "WAITING_FOR_INPUT") return false;
  if (input.isAgentBusy) return false;
  if (!input.hasLiveExecution) return false;
  if (!input.hasAgentMessage) return false;
  if (input.lastUsageEventAt === null) return false;
  return input.now - input.lastUsageEventAt >= CACHE_EXPIRY_MS;
}

export type ResumeWithHandoffOptions = {
  /**
   * Called with the composed prompt when the reset succeeded but the send
   * failed, so the caller can place it in the composer instead of losing it.
   */
  onHandoffNotSent?: (composedPrompt: string) => void;
};

export type ResumeWithHandoffResult = {
  run: (request?: HandoffRequestOptions) => Promise<boolean>;
  isRunning: boolean;
  error: string | null;
  clearError: () => void;
};

export type PromptDispatchFailureBody = {
  handoff?: string;
  prompt?: string;
  attached?: HandoffAttachment[];
};

function parseHandoffAttachments(raw: unknown): HandoffAttachment[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const items = raw.filter(
    (entry): entry is HandoffAttachment =>
      Boolean(entry) &&
      typeof entry === "object" &&
      typeof (entry as { session_id?: unknown }).session_id === "string" &&
      typeof (entry as { label?: unknown }).label === "string",
  );
  return items.length > 0 ? items : undefined;
}

const DISPATCH_FAILURE_KEYS = ["prompt", "handoff", "attached", "sent"] as const;

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === "object" ? (value as Record<string, unknown>) : null;
}

function hasDispatchFailureFields(body: Record<string, unknown>): boolean {
  return DISPATCH_FAILURE_KEYS.some((key) => key in body);
}

/**
 * Extracts the preserved handoff payload from a 502 `prompt_dispatch_failed`
 * `ApiError` so the caller can recover the composed prompt into the composer.
 */
export function parsePromptDispatchFailure(err: unknown): PromptDispatchFailureBody | null {
  if (!(err instanceof ApiError)) return null;
  const body = asRecord(err.body);
  const isDispatchError =
    err.errorCode === "prompt_dispatch_failed" ||
    (err.status === 502 && body !== null && hasDispatchFailureFields(body));
  if (!isDispatchError) return null;
  return {
    handoff: typeof body?.handoff === "string" ? body.handoff : undefined,
    prompt: typeof body?.prompt === "string" ? body.prompt : undefined,
    attached: parseHandoffAttachments(body?.attached),
  };
}

function mapResumeError(errorCode: string | undefined): string {
  switch (errorCode) {
    case "extraction_failed":
      return t("task:resumeHandoffCouldNotExtract");
    case "context_reset_failed":
      return t("task:resumeHandoffContextResetFailed");
    case "task_completed":
      return t("task:resumeHandoffTaskCompleted");
    default:
      return t("task:resumeHandoffFailed");
  }
}

function handleUnsentHandoff(
  sessionId: string,
  recoveredPrompt: string,
  clearContextWindow: (sessionId: string) => void,
  onHandoffNotSent: ((composedPrompt: string) => void) | undefined,
  setError: (message: string) => void,
) {
  // The backend resets the live agent context before dispatching the handoff
  // prompt, so a dispatch failure still leaves the context empty.
  clearContextWindow(sessionId);
  if (recoveredPrompt) {
    onHandoffNotSent?.(recoveredPrompt);
    setError(t("task:resumeHandoffNotSent"));
    return;
  }
  setError(t("task:resumeHandoffFailed"));
}

/**
 * Delegates to the backend's ResumeWithHandoff endpoint, which extracts a
 * facts-only handoff from the transcript, resets the live agent's context, and
 * dispatches the handoff and draft instructions as the first prompt.
 */
export function useResumeWithHandoff(
  taskId: string | null,
  sessionId: string | null,
  options: ResumeWithHandoffOptions = {},
): ResumeWithHandoffResult {
  const [isRunning, setIsRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const clearContextWindow = useAppStore((state) => state.clearContextWindow);
  const { onHandoffNotSent } = options;

  // The composer is not remounted when the active session changes, so a
  // previous session's failure must not surface on the next one.
  useEffect(() => {
    setError(null);
  }, [sessionId]);

  const clearError = useCallback(() => setError(null), []);

  const run = useCallback(
    async (request: HandoffRequestOptions = {}): Promise<boolean> => {
      if (!taskId || !sessionId) return false;
      setIsRunning(true);
      setError(null);
      try {
        const result = await resumeWithHandoff(sessionId, request);
        if (!result.sent) {
          handleUnsentHandoff(
            sessionId,
            result.prompt || result.handoff || "",
            clearContextWindow,
            onHandoffNotSent,
            setError,
          );
          return false;
        }
        clearContextWindow(sessionId);
        return true;
      } catch (err: unknown) {
        // Raw backend/utility messages can carry internal identifiers, so they
        // are logged rather than shown; the offer shows stable translated copy.
        // i18n-exempt: operator diagnostic; the user sees translated copy.
        console.error("Resume with handoff failed", err);
        const dispatchFailure = parsePromptDispatchFailure(err);
        if (dispatchFailure) {
          handleUnsentHandoff(
            sessionId,
            dispatchFailure.prompt || dispatchFailure.handoff || "",
            clearContextWindow,
            onHandoffNotSent,
            setError,
          );
          return false;
        }
        const errorCode = err instanceof ApiError ? err.errorCode : undefined;
        setError(mapResumeError(errorCode));
        return false;
      } finally {
        setIsRunning(false);
      }
    },
    [taskId, sessionId, clearContextWindow, onHandoffNotSent],
  );

  return { run, isRunning, error, clearError };
}
