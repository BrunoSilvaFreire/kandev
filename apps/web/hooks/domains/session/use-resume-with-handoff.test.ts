import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@/lib/api/client";
import {
  CACHE_EXPIRY_MS,
  isResumeHandoffCandidate,
  parsePromptDispatchFailure,
  useResumeWithHandoff,
} from "./use-resume-with-handoff";

const mocks = vi.hoisted(() => ({
  resumeWithHandoff: vi.fn(),
  clearContextWindow: vi.fn(),
}));

vi.mock("@/lib/api/domains/session-api", () => ({
  resumeWithHandoff: (...args: unknown[]) => mocks.resumeWithHandoff(...args),
}));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (
    selector: (state: { clearContextWindow: typeof mocks.clearContextWindow }) => unknown,
  ) =>
    selector({
      clearContextWindow: mocks.clearContextWindow,
    }),
}));

vi.mock("@/lib/i18n", () => ({
  t: (key: string) => key,
}));

const TASK_ID = "task-1";
const SESSION_ID = "session-1";
const HANDOFF_TEXT = "handoff text";
const COMPOSED_PROMPT = "handoff text\n\n## Additional instructions\n\nkeep going";
const RESUME_FAILED_ERROR = "task:resumeHandoffFailed";
const EXTRACT_FAILED_ERROR = "task:resumeHandoffCouldNotExtract";
const CONTEXT_RESET_FAILED_ERROR = "task:resumeHandoffContextResetFailed";
const HANDOFF_NOT_SENT_ERROR = "task:resumeHandoffNotSent";
const TASK_COMPLETED_ERROR = "task:resumeHandoffTaskCompleted";

function candidateInput(overrides: Partial<Parameters<typeof isResumeHandoffCandidate>[0]> = {}) {
  return {
    state: "WAITING_FOR_INPUT" as const,
    isAgentBusy: false,
    hasLiveExecution: true,
    hasAgentMessage: true,
    lastUsageEventAt: 1_000,
    now: 1_000 + CACHE_EXPIRY_MS,
    ...overrides,
  };
}

describe("isResumeHandoffCandidate", () => {
  it("accepts a settled, idle, live session whose cache has expired", () => {
    expect(isResumeHandoffCandidate(candidateInput())).toBe(true);
  });

  it("accepts exactly at the expiry boundary", () => {
    expect(isResumeHandoffCandidate(candidateInput())).toBe(true);
  });

  it("rejects one millisecond before the expiry boundary", () => {
    expect(isResumeHandoffCandidate(candidateInput({ now: 1_000 + CACHE_EXPIRY_MS - 1 }))).toBe(
      false,
    );
  });

  it.each([
    ["state is not waiting for input", { state: "RUNNING" as const }],
    ["the agent is busy", { isAgentBusy: true }],
    ["there is no live execution", { hasLiveExecution: false }],
    ["there is no agent message", { hasAgentMessage: false }],
    ["there is no newest usage event", { lastUsageEventAt: null }],
  ])("rejects when %s", (_label, overrides) => {
    expect(isResumeHandoffCandidate(candidateInput(overrides))).toBe(false);
  });
});

describe("useResumeWithHandoff", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    mocks.resumeWithHandoff.mockResolvedValue({
      handoff: HANDOFF_TEXT,
      prompt: COMPOSED_PROMPT,
      sent: true,
    });
  });

  it("calls resumeWithHandoff, clears the context window, and returns true", async () => {
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run({ instructions: "keep going" });
    });

    expect(success).toBe(true);
    expect(mocks.resumeWithHandoff).toHaveBeenCalledWith(SESSION_ID, {
      instructions: "keep going",
    });
    expect(mocks.clearContextWindow).toHaveBeenCalledWith(SESSION_ID);
    expect(result.current.error).toBeNull();
    expect(result.current.isRunning).toBe(false);
  });

  it("hands off prompt and clears context window when sent is false", async () => {
    mocks.resumeWithHandoff.mockResolvedValue({
      handoff: HANDOFF_TEXT,
      prompt: COMPOSED_PROMPT,
      sent: false,
    });
    const onHandoffNotSent = vi.fn();
    const { result } = renderHook(() =>
      useResumeWithHandoff(TASK_ID, SESSION_ID, { onHandoffNotSent }),
    );

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).toHaveBeenCalledWith(SESSION_ID);
    expect(onHandoffNotSent).toHaveBeenCalledWith(COMPOSED_PROMPT);
    expect(result.current.error).toBe(HANDOFF_NOT_SENT_ERROR);
  });

  it("sets extraction error when ApiError has errorCode extraction_failed", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("extraction failed", 500, { error_code: "extraction_failed" }),
    );
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).not.toHaveBeenCalled();
    expect(result.current.error).toBe(EXTRACT_FAILED_ERROR);
  });

  it("sets generic error when resume fails", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(new Error("network error"));
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).not.toHaveBeenCalled();
    expect(result.current.error).toBe(RESUME_FAILED_ERROR);
  });

  it("clears a previous session's error when the session changes", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(new Error("failed"));
    const { result, rerender } = renderHook(
      ({ sessionId }: { sessionId: string }) => useResumeWithHandoff(TASK_ID, sessionId),
      { initialProps: { sessionId: SESSION_ID } },
    );

    await act(async () => {
      await result.current.run();
    });
    expect(result.current.error).toBe(RESUME_FAILED_ERROR);

    rerender({ sessionId: "session-2" });
    expect(result.current.error).toBeNull();
  });

  it("clears the error on demand so a dismissal can hide it", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(new Error("failed"));
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    await act(async () => {
      await result.current.run();
    });
    expect(result.current.error).toBe(RESUME_FAILED_ERROR);

    act(() => result.current.clearError());
    expect(result.current.error).toBeNull();
  });

  it("does nothing and returns false when taskId or sessionId is missing", async () => {
    const { result } = renderHook(() => useResumeWithHandoff(null, null));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.resumeWithHandoff).not.toHaveBeenCalled();
  });
});

describe("useResumeWithHandoff context reset errors", () => {
  it("shows the specific error when ApiError has errorCode context_reset_failed", async () => {
    vi.clearAllMocks();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("context reset failed", 500, { error_code: "context_reset_failed" }),
    );
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).not.toHaveBeenCalled();
    expect(result.current.error).toBe(CONTEXT_RESET_FAILED_ERROR);
  });
});

describe("useResumeWithHandoff 502 dispatch errors", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
  });

  it("recovers prompt to composer and clears context window on 502 prompt_dispatch_failed", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("prompt_dispatch_failed", 502, {
        error: "prompt_dispatch_failed",
        error_code: "prompt_dispatch_failed",
        sent: false,
        handoff: HANDOFF_TEXT,
        prompt: COMPOSED_PROMPT,
        attached: [{ session_id: "prior-1", label: "Prior session" }],
      }),
    );
    const onHandoffNotSent = vi.fn();
    const { result } = renderHook(() =>
      useResumeWithHandoff(TASK_ID, SESSION_ID, { onHandoffNotSent }),
    );

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).toHaveBeenCalledWith(SESSION_ID);
    expect(onHandoffNotSent).toHaveBeenCalledWith(COMPOSED_PROMPT);
    expect(result.current.error).toBe(HANDOFF_NOT_SENT_ERROR);
  });

  it("falls back to handoff text on 502 prompt_dispatch_failed when prompt is absent", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("prompt_dispatch_failed", 502, {
        error_code: "prompt_dispatch_failed",
        sent: false,
        handoff: HANDOFF_TEXT,
      }),
    );
    const onHandoffNotSent = vi.fn();
    const { result } = renderHook(() =>
      useResumeWithHandoff(TASK_ID, SESSION_ID, { onHandoffNotSent }),
    );

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).toHaveBeenCalledWith(SESSION_ID);
    expect(onHandoffNotSent).toHaveBeenCalledWith(HANDOFF_TEXT);
    expect(result.current.error).toBe(HANDOFF_NOT_SENT_ERROR);
  });

  it("clears context window and shows generic error on 502 prompt_dispatch_failed with no prompt body", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("prompt_dispatch_failed", 502, {
        error_code: "prompt_dispatch_failed",
        sent: false,
      }),
    );
    const onHandoffNotSent = vi.fn();
    const { result } = renderHook(() =>
      useResumeWithHandoff(TASK_ID, SESSION_ID, { onHandoffNotSent }),
    );

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).toHaveBeenCalledWith(SESSION_ID);
    expect(onHandoffNotSent).not.toHaveBeenCalled();
    expect(result.current.error).toBe(RESUME_FAILED_ERROR);
  });

  it("does not clear context window on a bare proxy 502 without dispatch payload", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(new ApiError("Bad Gateway", 502, null));
    const onHandoffNotSent = vi.fn();
    const { result } = renderHook(() =>
      useResumeWithHandoff(TASK_ID, SESSION_ID, { onHandoffNotSent }),
    );

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).not.toHaveBeenCalled();
    expect(onHandoffNotSent).not.toHaveBeenCalled();
    expect(result.current.error).toBe(RESUME_FAILED_ERROR);
  });
});

describe("useResumeWithHandoff completed task errors", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.spyOn(console, "error").mockImplementation(() => undefined);
  });

  it("sets task completed error when ApiError has errorCode task_completed", async () => {
    mocks.resumeWithHandoff.mockRejectedValue(
      new ApiError("task_completed", 409, {
        error: "task_completed",
        error_code: "task_completed",
        message: "Task is completed. Move the task to a working step before resuming its session.",
      }),
    );
    const { result } = renderHook(() => useResumeWithHandoff(TASK_ID, SESSION_ID));

    let success: boolean | undefined;
    await act(async () => {
      success = await result.current.run();
    });

    expect(success).toBe(false);
    expect(mocks.clearContextWindow).not.toHaveBeenCalled();
    expect(result.current.error).toBe(TASK_COMPLETED_ERROR);
  });
});

describe("parsePromptDispatchFailure", () => {
  it("reads handoff, prompt, and valid attached entries from a 502 ApiError", () => {
    const err = new ApiError("prompt_dispatch_failed", 502, {
      error_code: "prompt_dispatch_failed",
      sent: false,
      handoff: HANDOFF_TEXT,
      prompt: COMPOSED_PROMPT,
      attached: [
        { session_id: "s-1", label: "Session 1" },
        { session_id: 123, label: "Invalid" },
      ],
    });
    expect(parsePromptDispatchFailure(err)).toEqual({
      handoff: HANDOFF_TEXT,
      prompt: COMPOSED_PROMPT,
      attached: [{ session_id: "s-1", label: "Session 1" }],
    });
  });

  it("returns null for non-dispatch errors", () => {
    expect(parsePromptDispatchFailure(new Error("boom"))).toBeNull();
    expect(
      parsePromptDispatchFailure(
        new ApiError("task_completed", 409, { error_code: "task_completed" }),
      ),
    ).toBeNull();
  });
});
