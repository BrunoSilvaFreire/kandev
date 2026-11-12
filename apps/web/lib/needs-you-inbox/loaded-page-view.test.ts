import { describe, expect, it } from "vitest";
import { defaultTriageView } from "./triage-view";
import { applyLoadedPageView } from "./loaded-page-view";

const now = Date.parse("2026-10-22T12:00:00Z");

describe("applyLoadedPageView", () => {
  it("filters loaded rows by selected task", () => {
    const rows = [
      { task_id: "a", title: "Alpha" },
      { task_id: "b", title: "Beta" },
    ];
    const groups = applyLoadedPageView(
      rows,
      { ...defaultTriageView(), taskId: "b" },
      Date.now(),
      (row) => row.title,
    );
    expect(groups.flatMap((group) => group.items.map((row) => row.task_id))).toEqual(["b"]);
  });

  const rows = [
    {
      task_id: "a",
      task_title: "Alpha",
      created_at: "2026-10-22T11:30:00Z",
      kind: "question",
      text: "keep",
    },
    {
      task_id: "b",
      task_title: "Beta",
      created_at: "2026-10-21T10:00:00Z",
      kind: "approval",
      text: "older",
    },
  ];

  it("filters age and query, then sorts and groups only the supplied page", () => {
    const result = applyLoadedPageView(
      rows,
      { ...defaultTriageView(), age: "1h", sort: "oldest", groupBy: "task", query: "keep" },
      now,
      (row) => row.text,
    );
    expect(result).toEqual([{ key: "a", label: "Alpha", items: [rows[0]] }]);
  });

  it("orders loaded rows oldest first and groups by kind", () => {
    const result = applyLoadedPageView(
      rows,
      { ...defaultTriageView(), sort: "oldest", groupBy: "kind" },
      now,
      (row) => row.text,
    );
    expect(result.map((group) => [group.label, group.items[0].task_id])).toEqual([
      ["approval", "b"],
      ["question", "a"],
    ]);
  });

  it("preserves the Triage lane's supplied priority order", () => {
    const priorityRows = [rows[1], rows[0]];
    const result = applyLoadedPageView(
      priorityRows,
      { ...defaultTriageView(), sort: "priority" },
      now,
      (row) => row.text,
    );
    expect(result.flatMap((group) => group.items)).toEqual(priorityRows);
  });

  it("sorts and labels Failed Inbox task groups by title, not task ID", () => {
    const failed = [
      { task_id: "a-uuid", title: "Zulu task", failure_instant: "2026-10-22T11:00:00Z" },
      { task_id: "z-uuid", title: "Alpha task", failure_instant: "2026-10-22T10:00:00Z" },
    ];
    const result = applyLoadedPageView(
      failed,
      { ...defaultTriageView(), sort: "task", groupBy: "task" },
      now,
      (row) => row.title ?? "",
    );
    expect(result.map((group) => group.label)).toEqual(["Alpha task", "Zulu task"]);
    expect(result.map((group) => group.label)).not.toContain("a-uuid");
    expect(result.map((group) => group.label)).not.toContain("z-uuid");
  });
});
