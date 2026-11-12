import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import type { InboxTriageItem } from "@/lib/inbox-triage/possible-question-triage";

vi.mock("@/components/routing/app-link", () => ({
  default: ({ href, children, ...rest }: { href: string; children: ReactNode }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}));

// The panel always evaluates its store-backed fallback; the tests drive it
// through the explicit controller instead.
vi.mock("@/hooks/domains/inbox-triage/use-inbox-triage", () => ({
  useInboxTriageNudge: () => ({
    items: [],
    newCount: 0,
    additionalCount: 0,
    acknowledgeAll: () => {},
  }),
}));

import { TriageTabPanel } from "./triage-tab-panel";

function item(overrides: Partial<InboxTriageItem>): InboxTriageItem {
  return {
    id: "interrupted:t1:e1",
    kind: "interrupted",
    reason: "backend_restart",
    taskId: "t1",
    sessionId: "s1",
    title: "Interrupted task",
    since: null,
    ...overrides,
  };
}

function renderPanel(items: InboxTriageItem[]) {
  const acknowledgeAll = vi.fn();
  render(
    <TriageTabPanel controller={{ items, newCount: 0, additionalCount: 0, acknowledgeAll }} />,
  );
  return acknowledgeAll;
}

describe("TriageTabPanel", () => {
  afterEach(cleanup);

  it("explains an interruption and offers Resume on the owning session", () => {
    const acknowledgeAll = renderPanel([item({})]);
    const row = screen.getByTestId("inbox-triage-row-interrupted");
    expect(row.getAttribute("href")).toContain("t1");
    expect(row.getAttribute("href")).toContain("s1");
    expect(screen.getByTestId("inbox-triage-reason").textContent).toContain("restarted");
    expect(screen.getByTestId("inbox-triage-action").textContent).toBe("Resume");
    expect(acknowledgeAll).toHaveBeenCalled();
  });

  it("gives a genuine review a Review action and its own reason", () => {
    renderPanel([item({ id: "review:t2:r1", kind: "review", reason: "review", taskId: "t2" })]);
    expect(screen.getByTestId("inbox-triage-row-review")).toBeTruthy();
    expect(screen.getByTestId("inbox-triage-reason").textContent).toContain(
      "waiting for your review",
    );
    expect(screen.getByTestId("inbox-triage-action").textContent).toBe("Review");
  });

  it("shows completion gate and failed session triage with actionable labels", () => {
    renderPanel([
      item({ id: "gate:t3", kind: "completion_gate", reason: "completion_gate", taskId: "t3" }),
      item({ id: "failure:t4", kind: "session_failure", reason: "session_failure", taskId: "t4" }),
    ]);
    expect(screen.getByTestId("inbox-triage-row-completion_gate")).toBeTruthy();
    expect(screen.getByTestId("inbox-triage-row-session_failure")).toBeTruthy();
    expect(screen.getAllByTestId("inbox-triage-action").map((node) => node.textContent)).toEqual([
      "Review",
      "Resume",
    ]);
  });

  it("renders the empty state when nothing needs attention", () => {
    renderPanel([]);
    expect(screen.getByTestId("inbox-triage-empty")).toBeTruthy();
    expect(screen.getByTestId("inbox-filter-header")).toBeTruthy();
    expect(screen.getByTestId("needs-you-triage-search")).toBeTruthy();
  });

  it("searches the triage lane while retaining the search control when no rows match", () => {
    renderPanel([item({}), item({ id: "review:t2", title: "Other task", taskId: "t2" })]);
    const search = screen.getByTestId("needs-you-triage-search") as HTMLInputElement;
    expect(search.className).toContain("max-md:min-h-11");
    fireEvent.change(search, { target: { value: "Other" } });
    expect(screen.getAllByTestId(/inbox-triage-row-/)).toHaveLength(1);
    expect(screen.getByTestId("needs-you-triage-search")).toBeTruthy();
  });

  it("offers loaded-row age, task, sort and grouping controls", () => {
    renderPanel([item({}), item({ id: "review:t2", title: "Other task", taskId: "t2" })]);
    expect(screen.getByLabelText("Filter by age")).toBeTruthy();
    expect(screen.getByLabelText("Filter by task")).toBeTruthy();
    expect(screen.getByLabelText("Sort")).toBeTruthy();
    expect(screen.getByLabelText("Group")).toBeTruthy();
  });
});
