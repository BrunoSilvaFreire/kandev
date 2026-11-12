import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TooltipProvider } from "@kandev/ui/tooltip";
import { WorkflowMoveOptionsForm } from "./workflow-move-options";

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: { tasks: { activeTaskId: null } }) => unknown) =>
    selector({ tasks: { activeTaskId: null } }),
}));

vi.mock("@/hooks/use-task-sessions", () => ({
  useTaskSessions: () => ({ sessions: [] }),
}));

vi.mock("@kandev/ui/select", () => ({
  Select: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  SelectTrigger: (props: Record<string, unknown>) => (
    <button type="button" data-testid={props["data-testid"] as string} />
  ),
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  SelectItem: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock("@/components/task/handoff/handoff-options-fields", () => ({
  HandoffInstructionsField: ({
    value,
    onChange,
  }: {
    value: string;
    onChange: (next: string) => void;
  }) => (
    <textarea
      data-testid="handoff-instructions"
      value={value}
      onChange={(event) => onChange(event.target.value)}
    />
  ),
  HandoffOptionsFields: () => <div data-testid="handoff-options-fields" />,
}));

afterEach(cleanup);

function setup(onSubmit = vi.fn().mockResolvedValue(false), isMoving = false) {
  render(
    <TooltipProvider>
      <WorkflowMoveOptionsForm isMoving={isMoving} isTouchSurface={false} onSubmit={onSubmit} />
    </TooltipProvider>,
  );
  const input = screen.getByTestId("handoff-instructions");
  fireEvent.change(input, { target: { value: "  Check timeout\nKeep the context  " } });
  return { input, onSubmit };
}

describe("move keyboard submission", () => {
  // @covers AC-TASKS-KEYBOARD-ACTIONS-001.1
  it.each(["metaKey", "ctrlKey"])("submits the full draft with %s+Enter", async (modifier) => {
    const { input, onSubmit } = setup();
    fireEvent.click(screen.getByTestId("workflow-move-reset-context"));
    fireEvent.keyDown(input, { key: "Enter", [modifier]: true });
    await act(async () => {});
    expect(onSubmit).toHaveBeenCalledExactlyOnceWith({
      instructions: "Check timeout\nKeep the context",
      reset_context: true,
    });
  });

  // @covers AC-TASKS-KEYBOARD-ACTIONS-001.2
  it.each([
    {},
    { shiftKey: true },
    { metaKey: true, shiftKey: true },
    { ctrlKey: true, altKey: true },
    { metaKey: true, repeat: true },
    { metaKey: true, isComposing: true },
    { ctrlKey: true, keyCode: 229 },
  ])("leaves editing and composition alone: %j", (modifiers) => {
    const { input, onSubmit } = setup();
    fireEvent.keyDown(input, { key: "Enter", ...modifiers });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  // @covers AC-TASKS-KEYBOARD-ACTIONS-001.3
  it("does not submit a disabled move", () => {
    const { input, onSubmit } = setup(vi.fn(), true);
    fireEvent.keyDown(input, { key: "Enter", metaKey: true });
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("serializes shortcut and click submissions and preserves a failed draft", async () => {
    let finish!: (value: boolean) => void;
    const onSubmit = vi.fn(
      () =>
        new Promise<boolean>((resolve) => {
          finish = resolve;
        }),
    );
    const { input } = setup(onSubmit);
    act(() => {
      fireEvent.keyDown(input, { key: "Enter", metaKey: true });
      fireEvent.click(screen.getByTestId("workflow-move-submit"));
      fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
    });
    expect(onSubmit).toHaveBeenCalledTimes(1);
    await act(async () => finish(false));
    expect((input as HTMLTextAreaElement).value).toBe("  Check timeout\nKeep the context  ");
    fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
    expect(onSubmit).toHaveBeenCalledTimes(2);
    await act(async () => finish(true));
    expect((input as HTMLTextAreaElement).value).toBe("");
  });
});
