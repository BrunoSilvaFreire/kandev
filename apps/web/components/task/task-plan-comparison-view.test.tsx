import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskPlanRevision } from "@/lib/types/http";

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) =>
    selector({
      tasks: { activeSessionId: null },
      taskSessions: { items: {} },
    }),
}));

import { PlanRevisionComparisonView } from "./task-plan-comparison-view";

const BEFORE_REVISION_TWO = "Keep 7 days.\nUnchanged";
const AFTER_REVISION_THREE = "Keep 14 days.\nAdded one\nAdded two\nUnchanged";
const CONTENT: Record<string, string> = {
  "revision-2": BEFORE_REVISION_TWO,
  "revision-3": AFTER_REVISION_THREE,
};
const DIFF_PREFIX_TEST_ID = "plan-revision-diff-prefix";
const SPLIT_ROW_TEST_ID = "plan-revision-diff-split-row";
const SPLIT_CELL_TEST_ID = "plan-revision-diff-split-cell";
const LINE_KIND_ATTR = "data-line-kind";

function revision(revisionNumber: number): TaskPlanRevision {
  return {
    id: `revision-${revisionNumber}`,
    task_id: "task-1",
    revision_number: revisionNumber,
    title: `Version ${revisionNumber}`,
    content: CONTENT[`revision-${revisionNumber}`] ?? "",
    author_kind: "user",
    author_name: "user",
    created_at: "2026-08-20T10:00:00.000Z",
    updated_at: "2026-08-20T10:00:00.000Z",
  };
}

function renderComparison(overrides?: {
  onClose?: () => void;
  onSelectBefore?: (id: string) => void;
  onRestoreOlder?: (id: string) => void;
}) {
  const onClose = overrides?.onClose ?? vi.fn();
  const onSelectBefore = overrides?.onSelectBefore ?? vi.fn();
  const onRestoreOlder = overrides?.onRestoreOlder ?? vi.fn();
  const view = render(
    <PlanRevisionComparisonView
      taskId="task-1"
      selection={{ beforeId: "revision-2", afterId: "revision-3" }}
      revisions={[revision(3), revision(2), revision(1)]}
      loadContent={async (revisionId) => CONTENT[revisionId] ?? ""}
      onClose={onClose}
      onSelectBefore={onSelectBefore}
      onRestoreOlder={onRestoreOlder}
    />,
  );
  return { view, onClose, onSelectBefore, onRestoreOlder };
}

beforeEach(() => {
  vi.clearAllMocks();
});

afterEach(() => {
  cleanup();
});

describe("PlanRevisionComparisonView inline comparison", () => {
  it("renders inside the panel surface without a dialog role and exits through the footer", async () => {
    const { onClose, onRestoreOlder } = renderComparison();
    const root = screen.getByTestId("plan-revision-diff-view");
    expect(root.getAttribute("role")).toBe("region");
    expect(root.getAttribute("data-legacy-testid")).toBe("plan-revision-diff-dialog");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(within(root).getByText("Compare v2 → v3")).toBeTruthy();

    await waitFor(() =>
      expect(within(root).getByTestId("plan-revision-diff-body").textContent).toContain(
        "Added one",
      ),
    );
    const hunkHeader = within(root).getByTestId("plan-revision-diff-hunk-header");
    expect(hunkHeader.textContent).toBe("@@ -1 +1,3 @@");
    const prefixes = within(root).getAllByTestId(DIFF_PREFIX_TEST_ID);
    expect(prefixes.length).toBeGreaterThan(0);
    expect(prefixes.every((prefix) => prefix.getAttribute("aria-hidden") === null)).toBe(true);
    const oldNumbers = within(root).getAllByTestId("plan-revision-diff-old-line-number");
    expect(oldNumbers.map((node) => node.textContent).filter(Boolean)).toEqual(["1", "2"]);
    const newNumbers = within(root).getAllByTestId("plan-revision-diff-new-line-number");
    expect(newNumbers.map((node) => node.textContent).filter(Boolean)).toEqual([
      "1",
      "2",
      "3",
      "4",
    ]);

    fireEvent.click(within(root).getByTestId("plan-revision-diff-restore"));
    expect(onRestoreOlder).toHaveBeenCalledWith("revision-2");
    fireEvent.click(within(root).getByTestId("plan-revision-diff-close"));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("aligns pure additions row-for-row with blank spacer cells in split view", async () => {
    const { onSelectBefore } = renderComparison();
    await waitFor(() =>
      expect(screen.getByTestId("plan-revision-diff-body").textContent).toContain("Added two"),
    );
    fireEvent.click(screen.getByTestId("plan-revision-diff-mode-split"));
    await waitFor(() => expect(screen.getAllByTestId(SPLIT_ROW_TEST_ID)).toHaveLength(4));
    const rows = screen.getAllByTestId(SPLIT_ROW_TEST_ID);
    expect(rows).toHaveLength(4);
    expect(screen.getAllByTestId(SPLIT_CELL_TEST_ID)).toHaveLength(8);
    const emptyCells = screen
      .getAllByTestId(SPLIT_CELL_TEST_ID)
      .filter((cell) => cell.getAttribute(LINE_KIND_ATTR) === "empty");
    expect(emptyCells).toHaveLength(2);
    expect(emptyCells.every((cell) => cell.getAttribute("aria-hidden") === "true")).toBe(true);

    const changedRow = rows[0];
    const changedCells = within(changedRow).getAllByTestId(SPLIT_CELL_TEST_ID);
    expect(changedCells[0].getAttribute(LINE_KIND_ATTR)).toBe("remove");
    expect(changedCells[1].getAttribute(LINE_KIND_ATTR)).toBe("add");
    expect(within(changedCells[0]).getByTestId(DIFF_PREFIX_TEST_ID).textContent).toBe("−");
    expect(within(changedCells[1]).getByTestId(DIFF_PREFIX_TEST_ID).textContent).toBe("+");

    const addedRow = rows[1];
    const addedCells = within(addedRow).getAllByTestId(SPLIT_CELL_TEST_ID);
    expect(addedCells[0].getAttribute(LINE_KIND_ATTR)).toBe("empty");
    expect(addedCells[1].getAttribute(LINE_KIND_ATTR)).toBe("add");
    expect(within(addedCells[1]).getByTestId("plan-revision-diff-line-number").textContent).toBe(
      "2",
    );
    expect(within(addedCells[1]).getByTestId(DIFF_PREFIX_TEST_ID).textContent).toBe("+");
    expect(within(addedCells[1]).getByText("Added one")).toBeTruthy();

    const contextRow = rows[3];
    const contextCells = within(contextRow).getAllByTestId(SPLIT_CELL_TEST_ID);
    expect(contextCells.map((cell) => cell.getAttribute(LINE_KIND_ATTR))).toEqual([
      "context",
      "context",
    ]);

    fireEvent.change(screen.getByTestId("plan-diff-older-select"), {
      target: { value: "revision-1" },
    });
    expect(onSelectBefore).toHaveBeenCalledWith("revision-1");
  });
});
