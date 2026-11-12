import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defaultTriageView } from "@/lib/needs-you-inbox/triage-view";
import { TriageToolbar } from "./triage-toolbar";

const responsive = vi.hoisted(() => ({ usesDesktopWorkbench: true }));
const SEARCH_TEST_ID = "needs-you-triage-search";
const AGE_FILTER_LABEL = "Filter by age";
const TASK_FILTER_LABEL = "Filter by task";
vi.mock("@/hooks/use-responsive-breakpoint", () => ({
  useResponsiveBreakpoint: () => responsive,
}));

afterEach(() => {
  cleanup();
  responsive.usesDesktopWorkbench = true;
});

describe("TriageToolbar desktop", () => {
  it("keeps kind, task and session-state filters on Needs-you", () => {
    render(
      <TriageToolbar
        scope="needs-you"
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[{ id: "t1", title: "Alpha" }]}
        sessionStates={["WAITING_FOR_INPUT"]}
        limited={false}
      />,
    );
    expect(screen.getByTestId("needs-you-triage-kind-question")).not.toBeNull();
    expect(screen.getByLabelText(TASK_FILTER_LABEL)).not.toBeNull();
    expect(screen.getByLabelText("Filter by session state")).not.toBeNull();
  });

  it("reports a search change", () => {
    const onChange = vi.fn();
    render(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={onChange}
        tasks={[{ id: "t1", title: "Alpha" }]}
        sessionStates={["WAITING_FOR_INPUT"]}
        limited={false}
      />,
    );

    fireEvent.change(screen.getByTestId(SEARCH_TEST_ID), {
      target: { value: "billing" },
    });

    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ query: "billing" }));
  });

  it("shows the limited notice only when the page is bounded", () => {
    const { rerender } = render(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[]}
        sessionStates={[]}
        limited
      />,
    );
    expect(screen.getByTestId("needs-you-inbox-truncated")).not.toBeNull();

    rerender(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[]}
        sessionStates={[]}
        limited={false}
      />,
    );
    expect(screen.queryByTestId("needs-you-inbox-truncated")).toBeNull();
  });
});

describe("TriageToolbar Failed scope", () => {
  it("does not offer kind grouping for Failed rows without a display kind", () => {
    render(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[]}
        sessionStates={[]}
        limited={false}
        scope="failed"
      />,
    );

    fireEvent.click(screen.getByLabelText("Group"));

    expect(screen.queryByTestId("needs-you-triage-group-kind")).toBeNull();
    expect(screen.getByTestId("needs-you-triage-group-task")).not.toBeNull();
    expect(screen.getByTestId("needs-you-triage-group-day")).not.toBeNull();
  });
});

describe("TriageToolbar Triage scope", () => {
  it("provides age, task, triage-priority sort and kind grouping for triage rows", () => {
    render(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[{ id: "t1", title: "Alpha" }]}
        sessionStates={[]}
        limited={false}
        scope="triage"
      />,
    );

    expect(screen.getByLabelText(AGE_FILTER_LABEL)).not.toBeNull();
    expect(screen.getByLabelText(TASK_FILTER_LABEL)).not.toBeNull();
    expect(screen.getByLabelText("Sort")).not.toBeNull();
    fireEvent.click(screen.getByLabelText("Sort"));
    expect(screen.getByTestId("needs-you-triage-sort-priority")).not.toBeNull();
    fireEvent.click(screen.getByLabelText("Group"));
    expect(screen.getByTestId("needs-you-triage-group-kind")).not.toBeNull();
  });
});

describe("TriageToolbar phone filter sheet", () => {
  it("keeps the same scope filters reachable from the phone filter sheet", () => {
    responsive.usesDesktopWorkbench = false;
    render(
      <TriageToolbar
        view={defaultTriageView()}
        onChange={vi.fn()}
        tasks={[{ id: "t1", title: "Alpha" }]}
        sessionStates={["WAITING_FOR_INPUT"]}
        limited={false}
        scope="needs-you"
      />,
    );

    expect(screen.queryByTestId(SEARCH_TEST_ID)).toBeNull();
    fireEvent.click(screen.getByTestId("needs-you-triage-filters-open"));

    expect(screen.getByTestId(SEARCH_TEST_ID)).not.toBeNull();
    expect(screen.getByLabelText(TASK_FILTER_LABEL)).not.toBeNull();
    expect(screen.getByLabelText("Filter by session state")).not.toBeNull();
    expect(screen.getByLabelText(AGE_FILTER_LABEL)).not.toBeNull();
    expect(screen.getByLabelText("Sort")).not.toBeNull();
    expect(screen.getByLabelText("Group")).not.toBeNull();
  });

  it.each(["failed", "history"] as const)(
    "keeps %s task and page filters reachable from the phone filter sheet",
    (scope) => {
      responsive.usesDesktopWorkbench = false;
      render(
        <TriageToolbar
          view={defaultTriageView()}
          onChange={vi.fn()}
          tasks={[{ id: "t1", title: "Alpha" }]}
          sessionStates={[]}
          limited={false}
          scope={scope}
        />,
      );

      fireEvent.click(screen.getByTestId("needs-you-triage-filters-open"));

      expect(screen.getByTestId(SEARCH_TEST_ID)).not.toBeNull();
      expect(screen.getByLabelText(TASK_FILTER_LABEL)).not.toBeNull();
      expect(screen.getByLabelText(AGE_FILTER_LABEL)).not.toBeNull();
      expect(screen.getByLabelText("Sort")).not.toBeNull();
      expect(screen.getByLabelText("Group")).not.toBeNull();
      expect(screen.getByText(/currently loaded/)).not.toBeNull();
    },
  );
});

describe("TriageToolbar clearing", () => {
  it("clears the filters but keeps sort and grouping", () => {
    const onChange = vi.fn();
    render(
      <TriageToolbar
        view={{ ...defaultTriageView(), query: "x", taskId: "t1", sort: "oldest", groupBy: "day" }}
        onChange={onChange}
        tasks={[{ id: "t1", title: "Alpha" }]}
        sessionStates={[]}
        limited={false}
      />,
    );

    fireEvent.click(screen.getByTestId("needs-you-triage-clear"));

    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ query: "", taskId: null, sort: "oldest", groupBy: "day" }),
    );
  });
});
