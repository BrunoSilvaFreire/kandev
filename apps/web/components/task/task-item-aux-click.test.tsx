import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { StateProvider } from "@/components/state-provider";
import { TooltipProvider } from "@kandev/ui/tooltip";
import { TaskItem } from "./task-item";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function renderTaskItem(taskId?: string) {
  return render(
    <StateProvider>
      <TooltipProvider>
        <TaskItem title="Needs answer" state="REVIEW" taskId={taskId} />
      </TooltipProvider>
    </StateProvider>,
  );
}

function middleClickTaskRow() {
  fireEvent(
    screen.getByTestId("sidebar-task-item"),
    new MouseEvent("auxclick", { bubbles: true, cancelable: true, button: 1 }),
  );
}

describe("TaskItem middle click", () => {
  it("opens the task page in a new tab", () => {
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderTaskItem("t1");

    middleClickTaskRow();

    expect(open).toHaveBeenCalledWith("/t/t1", "_blank", "noopener,noreferrer");
  });

  it("does not open a new tab for a row without a task id", () => {
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    renderTaskItem();

    middleClickTaskRow();

    expect(open).not.toHaveBeenCalled();
  });
});
