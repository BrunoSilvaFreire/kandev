import type { MouseEvent as ReactMouseEvent } from "react";

import { linkToTask } from "@/lib/links";

/**
 * Controls nested inside a task row/card keep their own pointer behavior; a
 * middle-click on one of them must not open the task behind it.
 */
const NESTED_INTERACTIVE_SELECTOR =
  "a, button, input, select, textarea, [role='menuitem'], [role='checkbox'], [role='switch'], [contenteditable='true']";

type TaskAuxClickHandlers = {
  onAuxClick: (event: ReactMouseEvent<HTMLElement>) => void;
  onMouseDown: (event: ReactMouseEvent<HTMLElement>) => void;
};

/**
 * Middle-click (`auxclick` with button 1) on a task row or card opens the task
 * route in a new tab. Rows and cards are `div`s rather than anchors, so the
 * browser's native middle-click affordance never fires on its own.
 *
 * The `mousedown` guard suppresses the browser's middle-click autoscroll, which
 * would otherwise start on the page the new tab leaves behind.
 */
export function taskAuxClickProps(
  taskId: string | null | undefined,
): Partial<TaskAuxClickHandlers> {
  if (!taskId) return {};
  return {
    onAuxClick: (event) => openTaskInNewTabOnAuxClick(event, taskId),
    onMouseDown: (event) => {
      if (event.button === 1) event.preventDefault();
    },
  };
}

function openTaskInNewTabOnAuxClick(event: ReactMouseEvent<HTMLElement>, taskId: string): void {
  if (event.button !== 1) return;
  if (hasNestedInteractiveTarget(event)) return;

  event.preventDefault();
  window.open(linkToTask(taskId), "_blank", "noopener,noreferrer");
}

function hasNestedInteractiveTarget(event: ReactMouseEvent<HTMLElement>): boolean {
  const target = event.target;
  if (!(target instanceof Element)) return false;

  for (
    let element: Element | null = target;
    element && element !== event.currentTarget;
    element = element.parentElement
  ) {
    if (element.matches(NESTED_INTERACTIVE_SELECTOR)) return true;
  }
  return false;
}
