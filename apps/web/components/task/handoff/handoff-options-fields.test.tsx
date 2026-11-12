import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach } from "vitest";
import { describe, expect, it, vi } from "vitest";
import { HandoffOptionsFields, type HandoffOptionsValue } from "./handoff-options-fields";

const sessions = [
  { id: "source", name: "Source" },
  { id: "attached", name: "Attached" },
];

vi.mock("@/hooks/use-task-sessions", () => ({
  useTaskSessions: () => ({ sessions }),
}));

vi.mock("@/hooks/use-is-utility-configured", () => ({ useIsUtilityConfigured: () => true }));
vi.mock("@/hooks/use-utility-agent-generator", () => ({
  useUtilityAgentGenerator: () => ({ enhancePrompt: vi.fn(), isEnhancingPrompt: false }),
}));
vi.mock("@/hooks/use-prompt-result-delivery", () => ({
  usePromptResultDelivery: () => ({
    pendingResult: null,
    applyPending: vi.fn(),
    copyPending: vi.fn(),
  }),
}));
vi.mock("@/components/enhance-prompt-button", () => ({ EnhancePromptButton: () => null }));

afterEach(cleanup);

function renderFields(initial: Partial<HandoffOptionsValue> = {}) {
  const value = { instructions: "", attachedSessionIds: [], discovery: "none", ...initial };
  const onChange = vi.fn((patch: Partial<HandoffOptionsValue>) => {
    Object.assign(value, patch);
  });
  render(
    <HandoffOptionsFields
      taskId="task"
      sourceSessionId="source"
      showInstructions={false}
      value={value as HandoffOptionsValue}
      onChange={onChange}
    />,
  );
  return { onChange, value };
}

describe("HandoffOptionsFields", () => {
  it.each(["discovery-first", "attachment-first"] as const)(
    "preserves complete state when toggled %s",
    (order) => {
      const { onChange } = renderFields();
      const select = screen.getByTestId("handoff-discovery");
      const checkbox = screen.getByRole("checkbox");
      if (order === "discovery-first") {
        fireEvent.click(select);
        fireEvent.click(within(document.body).getByRole("option", { name: "This task" }));
        fireEvent.click(checkbox);
      } else {
        fireEvent.click(checkbox);
        fireEvent.click(select);
        fireEvent.click(within(document.body).getByRole("option", { name: "This task" }));
      }
      expect(screen.getByTestId("handoff-options-fields")).toBeTruthy();
      expect(onChange.mock.calls.map(([patch]) => patch)).toContainEqual({ discovery: "task" });
      expect(onChange.mock.calls.map(([patch]) => patch)).toContainEqual({
        attachedSessionIds: ["attached"],
      });
      for (const [patch] of onChange.mock.calls) {
        expect(patch).not.toHaveProperty("discovery", undefined);
        expect(patch).not.toHaveProperty("attachedSessionIds", undefined);
      }
    },
  );

  it("treats absent attachment and discovery fields as empty defaults", () => {
    const { onChange } = renderFields({
      attachedSessionIds: undefined as never,
      discovery: undefined as never,
    });
    expect(screen.getByTestId("handoff-options-fields")).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox"));
    expect(onChange).toHaveBeenCalledWith({ attachedSessionIds: ["attached"] });
  });
});
