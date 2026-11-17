import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mockExecuteUtilityPrompt = vi.fn();
const mockToast = vi.fn();
const ACTIONABLE_FAILURE =
  "The utility agent could not complete the request. Check its configuration and try again.";
const PROVIDER_SECRET = "provider secret";
const mockUseSessionGitStatus = vi.fn();

vi.mock("@/lib/api/domains/utility-api", () => ({
  executeUtilityPrompt: (...args: unknown[]) => mockExecuteUtilityPrompt(...args),
}));
vi.mock("@/components/toast-provider", () => ({
  useToast: () => ({ toast: mockToast }),
}));
vi.mock("@/hooks/domains/session/use-session-git-status", () => ({
  useSessionGitStatus: (...args: unknown[]) => mockUseSessionGitStatus(...args),
}));

import { useUtilityAgentGenerator } from "./use-utility-agent-generator";
import { ApiError } from "@/lib/api/client";

beforeEach(() => {
  vi.clearAllMocks();
});

describe("useUtilityAgentGenerator enhancePrompt", () => {
  it("keeps hidden session composers off rich git-status subscriptions", () => {
    renderHook(() => useUtilityAgentGenerator({ sessionId: "session-1", detailActive: false }));

    expect(mockUseSessionGitStatus).toHaveBeenCalledWith("session-1", { detailActive: false });
  });

  it("keeps enhance loading until the successful result is delivered", async () => {
    mockExecuteUtilityPrompt.mockResolvedValue({
      success: true,
      response: "improved prompt",
      call_id: "call-123",
      duration_ms: 80_000,
    });
    let releaseDelivery!: () => void;
    const delivered = new Promise<boolean>((resolve) => {
      releaseDelivery = () => resolve(true);
    });
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    let pending!: Promise<void>;
    act(() => {
      pending = result.current.enhancePrompt("original", async (value) => {
        expect(value).toEqual({
          content: "improved prompt",
          callId: "call-123",
          durationMs: 80_000,
        });
        expect(result.current.isEnhancingPrompt).toBe(true);
        return delivered;
      });
    });
    expect(result.current.isEnhancingPrompt).toBe(true);
    releaseDelivery();
    await act(async () => {
      await pending;
    });

    expect(result.current.isEnhancingPrompt).toBe(false);
  });

  it("sends only the explicitly selected enhancement context", async () => {
    mockExecuteUtilityPrompt.mockResolvedValue({ success: true, response: "improved" });
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    await act(async () => {
      await result.current.enhancePrompt("original", () => true, [
        { kind: "document", label: "Spec", text: "Keep retries bounded." },
      ]);
    });

    expect(mockExecuteUtilityPrompt).toHaveBeenCalledWith(
      expect.objectContaining({
        user_prompt: "original",
        selected_context: [{ kind: "document", label: "Spec", text: "Keep retries bounded." }],
      }),
      expect.any(Object),
    );
  });

  it("does not toast when delivery declines the result", async () => {
    mockExecuteUtilityPrompt.mockResolvedValue({ success: true, response: "improved" });
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    await act(async () => {
      await result.current.enhancePrompt("original", () => false);
    });

    expect(mockToast).not.toHaveBeenCalled();
  });

  it("shows a safe localized failure for API rejection", async () => {
    mockExecuteUtilityPrompt.mockRejectedValue(new Error("network down"));
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    await act(async () => {
      await result.current.enhancePrompt("original", () => true);
    });

    expect(mockToast).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "Generation failed",
        description: "Failed to generate content",
      }),
    );
    expect(result.current.isEnhancingPrompt).toBe(false);
  });
});

describe("useUtilityAgentGenerator failure mapping", () => {
  it("maps sessionless execution failures to safe actionable remediation", async () => {
    mockExecuteUtilityPrompt.mockResolvedValue({
      success: false,
      error: PROVIDER_SECRET,
      error_code: "execution_failed",
    });
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    await act(async () => {
      await result.current.enhancePrompt("original", () => true);
    });

    expect(mockToast).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "Generation failed",
        description: ACTIONABLE_FAILURE,
      }),
    );
    expect(result.current.isEnhancingPrompt).toBe(false);
  });

  it("maps session-bound execution failures to the same safe remediation", async () => {
    mockExecuteUtilityPrompt.mockResolvedValue({
      success: false,
      error: PROVIDER_SECRET,
      error_code: "execution_failed",
    });
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: "session-1" }));

    await act(async () => {
      await result.current.generateCommitMessage(() => {});
    });

    expect(mockToast).toHaveBeenCalledWith(
      expect.objectContaining({
        description: ACTIONABLE_FAILURE,
      }),
    );
  });

  it("maps an API execution error code without exposing its message", async () => {
    mockExecuteUtilityPrompt.mockRejectedValue(
      new ApiError(PROVIDER_SECRET, 500, {
        error: PROVIDER_SECRET,
        error_code: "execution_failed",
      }),
    );
    const { result } = renderHook(() => useUtilityAgentGenerator({ sessionId: null }));

    await act(async () => {
      await result.current.enhancePrompt("original", () => true);
    });

    expect(mockToast).toHaveBeenCalledWith(
      expect.objectContaining({
        description: ACTIONABLE_FAILURE,
      }),
    );
  });
});
