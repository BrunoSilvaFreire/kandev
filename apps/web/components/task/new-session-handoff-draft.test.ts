import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useSessionHandoffDraft } from "./new-session-form-actions";

const mockHandoffDraft = vi.fn();
const mockToast = vi.fn();
const SUMMARY_SESSION_ID = "session-1";

vi.mock("@/lib/api/domains/session-api", () => ({
  handoffDraft: (...args: unknown[]) => mockHandoffDraft(...args),
}));

vi.mock("@/components/toast-provider", () => ({
  useToast: () => ({ toast: mockToast }),
}));

describe("useSessionHandoffDraft", () => {
  const DRAFT_TEXT = "draft text";

  beforeEach(() => {
    vi.clearAllMocks();
  });

  function renderDraftHook() {
    const prompt = { current: "" };
    const { result } = renderHook(() =>
      useSessionHandoffDraft({
        applyPrompt: (value: string) => {
          prompt.current = value;
          return true;
        },
        toast: mockToast,
        setContextValue: vi.fn(),
        setHasPrompt: vi.fn(),
      }),
    );
    return { result, prompt };
  }

  it("keeps source selection inert and drafts or redrafts explicitly with current options", async () => {
    mockHandoffDraft.mockResolvedValue({ prompt: DRAFT_TEXT });
    const { result, prompt } = renderDraftHook();

    act(() => {
      result.current.selectSource(SUMMARY_SESSION_ID);
    });
    expect(mockHandoffDraft).not.toHaveBeenCalled();
    expect(result.current.needsRedraft).toBe(true);

    await act(async () => result.current.redraft());
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
    expect(prompt.current).toBe(DRAFT_TEXT);
    expect(result.current.needsRedraft).toBe(false);

    act(() => {
      result.current.updateHandoffOptions({ discovery: "task", instructions: "Focus on tests" });
    });
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
    expect(result.current.needsRedraft).toBe(true);

    await act(async () => {
      await result.current.redraft();
    });
    expect(mockHandoffDraft).toHaveBeenCalledTimes(2);
    expect(mockHandoffDraft).toHaveBeenLastCalledWith(
      SUMMARY_SESSION_ID,
      expect.objectContaining({ discovery: "task", instructions: "Focus on tests" }),
    );
    expect(result.current.needsRedraft).toBe(false);
  });

  it("ignores a superseded draft response", async () => {
    let resolveFirst!: (value: { prompt: string }) => void;
    let resolveSecond!: (value: { prompt: string }) => void;
    mockHandoffDraft
      .mockImplementationOnce(() => new Promise((resolve) => (resolveFirst = resolve)))
      .mockImplementationOnce(() => new Promise((resolve) => (resolveSecond = resolve)));
    const { result, prompt } = renderDraftHook();

    let first!: Promise<void>;
    act(() => {
      first = result.current.draftHandoff(SUMMARY_SESSION_ID);
    });
    let second!: Promise<void>;
    act(() => {
      second = result.current.redraft();
    });

    await act(async () => {
      resolveSecond({ prompt: "second draft" });
      await second;
    });
    expect(prompt.current).toBe("second draft");

    await act(async () => {
      resolveFirst({ prompt: "stale first draft" });
      await first;
    });
    expect(prompt.current).toBe("second draft");
  });

  it("preserves user edits until an explicit redraft", async () => {
    mockHandoffDraft.mockResolvedValue({ prompt: DRAFT_TEXT });
    const { result, prompt } = renderDraftHook();

    await act(async () => {
      await result.current.draftHandoff(SUMMARY_SESSION_ID);
    });
    expect(prompt.current).toBe(DRAFT_TEXT);

    prompt.current = "user edited the draft";
    act(() => {
      result.current.updateHandoffOptions({ attachedSessionIds: ["session-2"] });
    });
    expect(prompt.current).toBe("user edited the draft");
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
  });
});
