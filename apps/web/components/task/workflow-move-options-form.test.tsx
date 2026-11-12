import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { TooltipProvider } from "@kandev/ui/tooltip";
import { WorkflowMoveOptions } from "./workflow-move-options";

const touchMocks = vi.hoisted(() => ({ enabled: false }));

const RESET_TEST_ID = "workflow-move-reset-context";
const AUTO_START_TEST_ID = "workflow-move-auto-start";
const HANDOFF_TEST_ID = "workflow-move-handoff";
const RECIPIENT_TEST_ID = "workflow-move-recipient";
const INSTRUCTIONS_TEST_ID = "handoff-instructions";
const SUBMIT_TEST_ID = "workflow-move-submit";

vi.mock("@/hooks/use-compact-task-chrome", () => ({
  useTouchDrawer: () => touchMocks.enabled,
}));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: { tasks: { activeTaskId: null } }) => unknown) =>
    selector({ tasks: { activeTaskId: null } }),
}));

vi.mock("@/hooks/use-task-sessions", () => ({
  useTaskSessions: () => ({ sessions: [] }),
}));

// Radix Select needs a portal host that jsdom does not exercise here; the
// recipient list is covered by the payload tests instead.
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

afterEach(() => {
  cleanup();
  touchMocks.enabled = false;
});

function renderOptions(onSubmit = vi.fn(), onOpenChange = vi.fn(), touch = true) {
  touchMocks.enabled = touch;
  render(
    <TooltipProvider>
      <WorkflowMoveOptions
        open
        onOpenChange={onOpenChange}
        targetStepName="Review"
        onSubmit={onSubmit}
      />
    </TooltipProvider>,
  );
  return { onSubmit, onOpenChange };
}

describe("WorkflowMoveOptions", () => {
  it("exposes the recipient, auto-start, reset-context, instruction, and handoff overrides", () => {
    renderOptions();

    expect(screen.getByTestId(RECIPIENT_TEST_ID)).toBeTruthy();
    expect(screen.getByTestId(AUTO_START_TEST_ID)).toBeTruthy();
    expect(screen.getByTestId("workflow-move-skip-step-prompt")).toBeTruthy();
    expect(screen.getByTestId(RESET_TEST_ID)).toBeTruthy();
    expect(screen.getByTestId(INSTRUCTIONS_TEST_ID)).toBeTruthy();
    expect(screen.getByTestId(HANDOFF_TEST_ID)).toBeTruthy();
  });

  it("submits the draft payload and keeps values when the move fails", async () => {
    const onSubmit = vi.fn().mockResolvedValue(false);
    renderOptions(onSubmit);

    fireEvent.change(screen.getByTestId(INSTRUCTIONS_TEST_ID), {
      target: { value: "  create the PR ready for review  " },
    });
    fireEvent.click(screen.getByTestId(SUBMIT_TEST_ID));
    await act(async () => {});

    expect(onSubmit).toHaveBeenCalledWith({
      instructions: "create the PR ready for review",
    });
    expect((screen.getByTestId(INSTRUCTIONS_TEST_ID) as HTMLTextAreaElement).value).toBe(
      "  create the PR ready for review  ",
    );
  });

  it("sends skip_step_prompt and no instructions when auto-start is turned off", async () => {
    const onSubmit = vi.fn().mockResolvedValue(true);
    renderOptions(onSubmit);

    fireEvent.change(screen.getByTestId(INSTRUCTIONS_TEST_ID), {
      target: { value: "ignored once auto-start is off" },
    });
    fireEvent.click(screen.getByTestId(AUTO_START_TEST_ID));
    fireEvent.click(screen.getByTestId(SUBMIT_TEST_ID));
    await act(async () => {});

    expect(onSubmit).toHaveBeenCalledWith({ skip_step_prompt: true });
  });

  it("reveals the handoff fields only while handoff is enabled", () => {
    renderOptions();

    expect(screen.queryByTestId("handoff-options-fields")).toBeNull();
    fireEvent.click(screen.getByTestId(HANDOFF_TEST_ID));
    expect(screen.getByTestId("handoff-options-fields")).toBeTruthy();
  });
});

describe("WorkflowMoveOptions presentation", () => {
  it("closes through the cancel action", () => {
    const { onOpenChange } = renderOptions();

    fireEvent.click(screen.getByRole("button", { name: /cancel/i }));

    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("uses the Drawer presentation on touch surfaces", () => {
    touchMocks.enabled = true;
    renderOptions();

    expect(screen.getByTestId("workflow-move-options")).toBeTruthy();
    expect(document.querySelector('[data-slot="drawer-content"]')).toBeTruthy();
  });

  it("renders nothing on fine-pointer surfaces (the Dialog wrapper owns those)", () => {
    renderOptions(vi.fn(), vi.fn(), false);

    expect(screen.queryByTestId("workflow-move-options")).toBeNull();
  });
});
