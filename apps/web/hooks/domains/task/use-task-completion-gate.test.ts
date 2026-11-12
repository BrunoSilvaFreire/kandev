import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { useTaskCompletionGate } from "./use-task-completion-gate";
import {
  getTaskCompletionGate,
  listTaskCompletionGateHistory,
  setTaskCompletionCriteria,
} from "@/lib/api/domains/task-completion-gates-api";
import { listPlanRevisions } from "@/lib/api/domains/plan-api";

vi.mock("@/lib/api/domains/task-completion-gates-api", () => ({
  getTaskCompletionGate: vi.fn(),
  listTaskCompletionGateHistory: vi.fn(),
  setTaskCompletionCriteria: vi.fn(),
  verifyTaskCompletionCriterion: vi.fn(),
}));
vi.mock("@/lib/api/domains/plan-api", () => ({
  listPlanRevisions: vi.fn(),
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("useTaskCompletionGate", () => {
  it("sends direct removal with replacement intent and the gate's plan revision", async () => {
    const gate = {
      task_id: "task-1",
      workspace_id: "ws-1",
      revision: 4,
      plan_revision_id: "plan-r4",
      criteria: [],
      blocked: true,
    };
    vi.mocked(getTaskCompletionGate).mockResolvedValue(gate);
    vi.mocked(listTaskCompletionGateHistory).mockResolvedValue([]);
    vi.mocked(setTaskCompletionCriteria).mockResolvedValue(gate);
    vi.mocked(listPlanRevisions).mockResolvedValue([{ id: "plan-r4" } as never]);

    const { result } = renderHook(() => useTaskCompletionGate("task-1"));
    await waitFor(() => expect(result.current.snapshot).toEqual(gate));
    await act(async () => {
      await result.current.weakenOrRemoveCriteria([], "Approved plan replaces this increment.");
    });

    expect(setTaskCompletionCriteria).toHaveBeenCalledWith(
      "task-1",
      expect.objectContaining({
        expected_revision: 4,
        replacement_intent: true,
        plan_revision_id: "plan-r4",
        human_confirmation: {
          expected_revision: 4,
          reason: "Approved plan replaces this increment.",
        },
      }),
    );
  });
});
