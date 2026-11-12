import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { taskAuxClickProps } from "./task-aux-click";

const openMock = vi.fn(() => null);

function TaskRow({ taskId }: { taskId?: string | null }) {
  return (
    <div data-testid="task-row" {...taskAuxClickProps(taskId)}>
      <span data-testid="task-title">Task title</span>
      <button type="button" data-testid="task-menu">
        Menu
      </button>
    </div>
  );
}

function dispatchMouseEvent(element: HTMLElement, type: string, button: number): MouseEvent {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, button });
  fireEvent(element, event);
  return event;
}

beforeEach(() => {
  openMock.mockClear();
  vi.spyOn(window, "open").mockImplementation(openMock);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("taskAuxClickProps", () => {
  it("opens the task route in a new tab on middle click", () => {
    render(<TaskRow taskId="task-1" />);

    const event = dispatchMouseEvent(screen.getByTestId("task-row"), "auxclick", 1);

    expect(openMock).toHaveBeenCalledWith("/t/task-1", "_blank", "noopener,noreferrer");
    expect(event.defaultPrevented).toBe(true);
  });

  it("ignores non-middle mouse buttons", () => {
    render(<TaskRow taskId="task-1" />);

    const event = dispatchMouseEvent(screen.getByTestId("task-row"), "auxclick", 0);

    expect(openMock).not.toHaveBeenCalled();
    expect(event.defaultPrevented).toBe(false);
  });

  it("leaves middle clicks on nested controls alone", () => {
    render(<TaskRow taskId="task-1" />);

    dispatchMouseEvent(screen.getByTestId("task-menu"), "auxclick", 1);

    expect(openMock).not.toHaveBeenCalled();
  });

  it("suppresses the browser autoscroll on middle mousedown", () => {
    render(<TaskRow taskId="task-1" />);

    const event = dispatchMouseEvent(screen.getByTestId("task-row"), "mousedown", 1);

    expect(event.defaultPrevented).toBe(true);
  });

  it("does nothing when the row has no task id", () => {
    render(<TaskRow />);

    dispatchMouseEvent(screen.getByTestId("task-row"), "auxclick", 1);

    expect(openMock).not.toHaveBeenCalled();
  });
});
