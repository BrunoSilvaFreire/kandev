import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { InboxHistoryBundle } from "@/lib/types/inbox-history";

vi.mock("./inbox-history-row", () => ({
  InboxHistoryRow: ({ bundle }: { bundle: InboxHistoryBundle }) => (
    <div data-testid="inbox-history-row">{bundle.task_title}</div>
  ),
}));

import { InboxHistoryList } from "./inbox-history-list";

function bundle(): InboxHistoryBundle {
  return {
    pending_id: "p1",
    task_id: "t1",
    session_id: "s1",
    session_state: "COMPLETED",
    task_title: "Task",
    created_at: "2026-09-03T04:54:02Z",
    context: "",
    messages: [],
    kind: "clarification",
    reason: "session_ended",
    asking_turn_id: "turn-1",
  };
}

function bundleFor(taskId: string, title: string): InboxHistoryBundle {
  return { ...bundle(), pending_id: `p-${taskId}`, task_id: taskId, task_title: title };
}

afterEach(() => cleanup());

describe("InboxHistoryList pagination", () => {
  it("filters the loaded page and labels the bounded search scope", () => {
    render(
      <InboxHistoryList
        bundles={[bundle()]}
        hasMore
        isLoadingMore={false}
        loadMoreError={false}
        onLoadMore={vi.fn()}
      />,
    );
    expect(screen.getByText(/currently loaded/)).not.toBeNull();
    expect(screen.getByLabelText("Filter by age")).not.toBeNull();
    expect(screen.getByLabelText("Sort")).not.toBeNull();
    expect(screen.getByLabelText("Group")).not.toBeNull();
    fireEvent.change(screen.getByTestId("needs-you-triage-search"), {
      target: { value: "no match" },
    });
    expect(screen.getByTestId("inbox-history-no-matches")).not.toBeNull();
  });

  it("filters History rows by task title from the loaded page", () => {
    render(
      <InboxHistoryList
        bundles={[bundleFor("t1", "First task"), bundleFor("t2", "Second task")]}
        hasMore
        isLoadingMore={false}
        loadMoreError={false}
        onLoadMore={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByLabelText("Filter by task"));
    fireEvent.click(screen.getAllByText("Second task").at(-1)!);

    expect(screen.getAllByTestId("inbox-history-row")).toHaveLength(1);
    expect(screen.getByTestId("inbox-history-row").textContent).toBe("Second task");
  });
  it("offers a load-more action for a truncated page", () => {
    const onLoadMore = vi.fn();
    render(
      <InboxHistoryList
        bundles={[bundle()]}
        hasMore
        isLoadingMore={false}
        loadMoreError={false}
        onLoadMore={onLoadMore}
      />,
    );

    fireEvent.click(screen.getByTestId("inbox-history-load-more"));

    expect(onLoadMore).toHaveBeenCalledOnce();
  });

  it("keeps the action disabled and reports a page error while loading more", () => {
    render(
      <InboxHistoryList
        bundles={[bundle()]}
        hasMore
        isLoadingMore
        loadMoreError
        onLoadMore={vi.fn()}
      />,
    );

    expect((screen.getByTestId("inbox-history-load-more") as HTMLButtonElement).disabled).toBe(
      true,
    );
    expect(screen.getByTestId("inbox-history-load-more-error").getAttribute("role")).toBe("alert");
  });
});
