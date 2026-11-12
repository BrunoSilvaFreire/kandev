import { describe, expect, it, vi } from "vitest";
import { applyHandoffDraftResult } from "./session-context-summary";

describe("applyHandoffDraftResult", () => {
  it("sanitizes unsafe characters before writing the prompt", () => {
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const toast = vi.fn();
    const applyPrompt = vi.fn(() => true);

    applyHandoffDraftResult({
      result: { prompt: "line1\r\n<unsafe>\nline2" },
      applyPrompt,
      setContextValue,
      setHasPrompt,
      toast,
    });

    expect(applyPrompt).toHaveBeenCalledWith("line1\n unsafe \nline2");
    expect(setHasPrompt).toHaveBeenCalledWith(true);
    expect(toast).not.toHaveBeenCalled();
  });

  it("writes an empty prompt as a successful draft", () => {
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const toast = vi.fn();
    const applyPrompt = vi.fn(() => true);

    applyHandoffDraftResult({
      result: { prompt: "" },
      applyPrompt,
      setContextValue,
      setHasPrompt,
      toast,
    });

    expect(applyPrompt).toHaveBeenCalledWith("");
    expect(setHasPrompt).toHaveBeenCalledWith(true);
    expect(toast).not.toHaveBeenCalled();
  });

  it("resets context and prompt state when the draft failed", () => {
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const toast = vi.fn();
    const applyPrompt = vi.fn(() => true);

    applyHandoffDraftResult({
      result: { prompt: null, error: "connection refused" },
      applyPrompt,
      setContextValue,
      setHasPrompt,
      toast,
    });

    expect(setContextValue).toHaveBeenCalledWith("blank");
    expect(applyPrompt).toHaveBeenCalledWith("");
    expect(setHasPrompt).toHaveBeenCalledWith(false);
    expect(toast).toHaveBeenCalledWith({
      title: "Could not draft the handoff summary",
      description: "connection refused",
      variant: "error",
    });
  });

  it("falls back to the generic message when no error is provided", () => {
    const toast = vi.fn();

    applyHandoffDraftResult({
      result: { prompt: null },
      applyPrompt: () => true,
      setContextValue: vi.fn(),
      setHasPrompt: vi.fn(),
      toast,
    });

    expect(toast).toHaveBeenCalledWith(
      expect.objectContaining({
        title: "Could not draft the handoff summary",
        variant: "error",
      }),
    );
  });
});
