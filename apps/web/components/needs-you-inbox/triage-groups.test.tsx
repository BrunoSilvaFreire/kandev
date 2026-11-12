import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { ClarificationInboxBundle } from "@/lib/types/clarification-inbox";
import type { TriageGroup } from "@/lib/needs-you-inbox/triage-view";
import { TriageGroups } from "./triage-groups";

function bundle(pendingId: string): ClarificationInboxBundle {
  return {
    pending_id: pendingId,
    task_id: "task-1",
    session_id: "session-1",
    session_state: "WAITING_FOR_INPUT",
    task_title: "Task",
    created_at: "2026-10-13T11:00:00Z",
    context: "",
    messages: [],
  };
}

afterEach(cleanup);

describe("TriageGroups", () => {
  it("renders a single unlabelled group as a plain list", () => {
    const groups: TriageGroup[] = [
      { key: "all", label: null, labelKind: "none", items: [bundle("p1"), bundle("p2")] },
    ];
    render(
      <TriageGroups
        groups={groups}
        renderRow={(b) => <div key={b.pending_id}>{b.pending_id}</div>}
        emptyState={<div>none</div>}
      />,
    );

    expect(screen.getByText("p1")).not.toBeNull();
    expect(screen.getByText("p2")).not.toBeNull();
    expect(screen.queryByTestId("needs-you-triage-group-count")).toBeNull();
  });

  it("renders labelled groups with counts and collapses them", () => {
    const groups: TriageGroup[] = [
      { key: "t1", label: "Alpha", labelKind: "task", items: [bundle("p1")] },
      { key: "t2", label: "Beta", labelKind: "task", items: [bundle("p2")] },
    ];
    render(
      <TriageGroups
        groups={groups}
        renderRow={(b) => <div key={b.pending_id}>{b.pending_id}</div>}
        emptyState={<div>none</div>}
      />,
    );

    expect(screen.getByText("Alpha")).not.toBeNull();
    expect(screen.getAllByTestId("needs-you-triage-group-count")).toHaveLength(2);
    const alphaToggle = screen.getAllByTestId("needs-you-triage-group-toggle")[0];
    expect(alphaToggle.getAttribute("aria-expanded")).toBe("true");

    fireEvent.click(alphaToggle);

    expect(alphaToggle.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByText("p1")).toBeNull();
    expect(screen.getByText("p2")).not.toBeNull();
  });

  it("renders the empty state when no group has rows", () => {
    const groups: TriageGroup[] = [{ key: "all", label: null, labelKind: "none", items: [] }];
    render(
      <TriageGroups
        groups={groups}
        renderRow={(b) => <div key={b.pending_id}>{b.pending_id}</div>}
        emptyState={<div data-testid="no-match">none</div>}
      />,
    );

    expect(screen.getByTestId("no-match")).not.toBeNull();
  });
});
