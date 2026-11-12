import { describe, expect, it } from "vitest";
import type { ClarificationInboxBundle } from "@/lib/types/clarification-inbox";
import {
  applyTriageView,
  bundleKind,
  defaultTriageView,
  distinctSessionStates,
  distinctTaskIDs,
  filterTriageBundles,
  groupTriageBundles,
  isTriageViewDefault,
  loadTriageView,
  parseTriageView,
  saveTriageView,
  sortTriageBundles,
  triageViewStorageKey,
  type TriageView,
} from "./triage-view";

const NOW = Date.parse("2026-10-13T12:00:00Z");

function bundle(
  overrides: Partial<ClarificationInboxBundle> & { pending_id: string },
): ClarificationInboxBundle {
  return {
    task_id: "task-1",
    session_id: "session-1",
    session_state: "WAITING_FOR_INPUT",
    task_title: "Task one",
    created_at: "2026-10-13T11:30:00Z",
    context: "",
    messages: [{ content: "hello" } as ClarificationInboxBundle["messages"][number]],
    ...overrides,
  };
}

function view(overrides: Partial<TriageView> = {}): TriageView {
  return { ...defaultTriageView(), ...overrides };
}

describe("bundleKind", () => {
  it("is approval when the bundle carries approval metadata, otherwise question", () => {
    expect(bundleKind(bundle({ pending_id: "a" }))).toBe("question");
    expect(
      bundleKind(bundle({ pending_id: "b", approval: { subject: "task_plan" } as never })),
    ).toBe("approval");
  });
});

describe("filterTriageBundles", () => {
  const bundles = [
    bundle({
      pending_id: "q1",
      task_id: "t1",
      task_title: "Alpha",
      session_state: "WAITING_FOR_INPUT",
      created_at: "2026-10-13T11:00:00Z",
    }),
    bundle({
      pending_id: "a1",
      task_id: "t2",
      task_title: "Beta",
      approval: { subject: "task_plan" } as never,
      created_at: "2026-10-12T18:00:00Z",
    }),
    bundle({
      pending_id: "q2",
      task_id: "t2",
      task_title: "Beta",
      session_state: "RUNNING",
      created_at: "2026-10-07T11:00:00Z",
    }),
  ];

  it("filters by kind", () => {
    expect(
      filterTriageBundles(bundles, view({ kinds: ["approval"] }), NOW).map((b) => b.pending_id),
    ).toEqual(["a1"]);
    expect(
      filterTriageBundles(bundles, view({ kinds: ["question"] }), NOW).map((b) => b.pending_id),
    ).toEqual(["q1", "q2"]);
  });

  it("filters by task", () => {
    expect(
      filterTriageBundles(bundles, view({ taskId: "t2" }), NOW).map((b) => b.pending_id),
    ).toEqual(["a1", "q2"]);
  });

  it("filters by session state", () => {
    expect(
      filterTriageBundles(bundles, view({ sessionStates: ["RUNNING"] }), NOW).map(
        (b) => b.pending_id,
      ),
    ).toEqual(["q2"]);
  });

  it("filters by age", () => {
    expect(filterTriageBundles(bundles, view({ age: "1h" }), NOW).map((b) => b.pending_id)).toEqual(
      ["q1"],
    );
    expect(
      filterTriageBundles(bundles, view({ age: "24h" }), NOW).map((b) => b.pending_id),
    ).toEqual(["q1", "a1"]);
    expect(filterTriageBundles(bundles, view({ age: "7d" }), NOW)).toHaveLength(3);
  });

  it("searches task title, context, and message text", () => {
    const searchable = [
      bundle({ pending_id: "s1", task_title: "Fix login" }),
      bundle({ pending_id: "s2", task_title: "Other", context: "about billing" }),
      bundle({
        pending_id: "s3",
        task_title: "Other",
        messages: [{ content: "need a decision" } as never],
      }),
    ];
    expect(
      filterTriageBundles(searchable, view({ query: "login" }), NOW).map((b) => b.pending_id),
    ).toEqual(["s1"]);
    expect(
      filterTriageBundles(searchable, view({ query: "billing" }), NOW).map((b) => b.pending_id),
    ).toEqual(["s2"]);
    expect(
      filterTriageBundles(searchable, view({ query: "DECISION" }), NOW).map((b) => b.pending_id),
    ).toEqual(["s3"]);
  });
});

describe("sortTriageBundles", () => {
  const bundles = [
    bundle({ pending_id: "old", created_at: "2026-10-01T00:00:00Z", task_title: "Zeta" }),
    bundle({ pending_id: "new", created_at: "2026-10-10T00:00:00Z", task_title: "Alpha" }),
  ];

  it("sorts newest first", () => {
    expect(sortTriageBundles(bundles, "newest").map((b) => b.pending_id)).toEqual(["new", "old"]);
  });

  it("sorts oldest first", () => {
    expect(sortTriageBundles(bundles, "oldest").map((b) => b.pending_id)).toEqual(["old", "new"]);
  });

  it("sorts by task title", () => {
    expect(sortTriageBundles(bundles, "task").map((b) => b.pending_id)).toEqual(["new", "old"]);
  });
});

describe("groupTriageBundles", () => {
  const bundles = [
    bundle({
      pending_id: "q1",
      task_id: "t1",
      task_title: "Alpha",
      created_at: "2026-10-13T11:00:00Z",
    }),
    bundle({
      pending_id: "a1",
      task_id: "t2",
      task_title: "Beta",
      approval: { subject: "task_plan" } as never,
      created_at: "2026-10-12T11:00:00Z",
    }),
    bundle({
      pending_id: "q2",
      task_id: "t2",
      task_title: "Beta",
      created_at: "2026-10-12T09:00:00Z",
    }),
  ];

  it("returns one unlabelled group when grouping is off", () => {
    const groups = groupTriageBundles(bundles, "none");
    expect(groups).toHaveLength(1);
    expect(groups[0].label).toBeNull();
    expect(groups[0].items).toHaveLength(3);
  });

  it("groups by task", () => {
    const groups = groupTriageBundles(bundles, "task");
    expect(groups.map((g) => g.label)).toEqual(["Alpha", "Beta"]);
    expect(groups[1].items.map((b) => b.pending_id)).toEqual(["a1", "q2"]);
  });

  it("groups by kind", () => {
    const groups = groupTriageBundles(bundles, "kind");
    expect(groups.map((g) => g.label).sort()).toEqual(["approval", "question"]);
  });

  it("groups by day", () => {
    const groups = groupTriageBundles(bundles, "day");
    expect(groups.map((g) => g.label)).toEqual(["2026-10-13", "2026-10-12"]);
  });
});

describe("applyTriageView", () => {
  it("filters, sorts, then groups", () => {
    const bundles = [
      bundle({
        pending_id: "old",
        task_id: "t2",
        task_title: "Beta",
        created_at: "2026-10-01T00:00:00Z",
      }),
      bundle({
        pending_id: "new",
        task_id: "t2",
        task_title: "Beta",
        created_at: "2026-10-10T00:00:00Z",
      }),
      bundle({
        pending_id: "other",
        task_id: "t1",
        task_title: "Alpha",
        created_at: "2026-10-05T00:00:00Z",
      }),
    ];
    const groups = applyTriageView(
      bundles,
      view({ taskId: "t2", sort: "newest", groupBy: "task" }),
      NOW,
    );
    expect(groups).toHaveLength(1);
    expect(groups[0].items.map((b) => b.pending_id)).toEqual(["new", "old"]);
  });
});

describe("distinct helpers", () => {
  it("lists distinct tasks and session states", () => {
    const bundles = [
      bundle({ pending_id: "1", task_id: "t1", task_title: "Alpha", session_state: "RUNNING" }),
      bundle({ pending_id: "2", task_id: "t2", task_title: "Beta", session_state: "RUNNING" }),
      bundle({
        pending_id: "3",
        task_id: "t1",
        task_title: "Alpha",
        session_state: "WAITING_FOR_INPUT",
      }),
    ];
    expect(distinctTaskIDs(bundles)).toEqual([
      { id: "t1", title: "Alpha" },
      { id: "t2", title: "Beta" },
    ]);
    expect(distinctSessionStates(bundles).sort()).toEqual(["RUNNING", "WAITING_FOR_INPUT"]);
  });
});

describe("isTriageViewDefault", () => {
  it("is true only for the default view", () => {
    expect(isTriageViewDefault(defaultTriageView())).toBe(true);
    expect(isTriageViewDefault(view({ query: "x" }))).toBe(false);
    expect(isTriageViewDefault(view({ sort: "priority" }), "triage")).toBe(true);
  });
});

describe("persistence", () => {
  function memoryStorage(initial: Record<string, string> = {}) {
    const map = new Map(Object.entries(initial));
    return {
      getItem: (key: string) => map.get(key) ?? null,
      setItem: (key: string, value: string) => {
        map.set(key, value);
      },
      dump: () => map,
    };
  }

  it("round-trips a view per workspace", () => {
    const storage = memoryStorage();
    saveTriageView("ws-1", view({ query: "hello", groupBy: "day" }), storage);
    expect(loadTriageView("ws-1", storage).query).toBe("hello");
    expect(loadTriageView("ws-1", storage).groupBy).toBe("day");
    expect(loadTriageView("ws-2", storage)).toEqual(defaultTriageView());
  });

  it("falls back to the default on unreadable values", () => {
    const storage = memoryStorage({ [triageViewStorageKey("ws-1")]: "{not json" });
    expect(loadTriageView("ws-1", storage)).toEqual(defaultTriageView());
    expect(parseTriageView(null)).toEqual(defaultTriageView());
    expect(parseTriageView("42")).toEqual(defaultTriageView());
  });

  it("coerces partial or invalid fields field by field", () => {
    const parsed = parseTriageView(
      JSON.stringify({
        kinds: ["bogus"],
        age: "9d",
        sort: "sideways",
        groupBy: "week",
        query: 5,
        taskId: "",
      }),
    );
    expect(parsed.kinds).toEqual(["question", "approval"]);
    expect(parsed.age).toBe("all");
    expect(parsed.sort).toBe("newest");
    expect(parsed.groupBy).toBe("none");
    expect(parsed.query).toBe("");
    expect(parsed.taskId).toBeNull();
  });

  it("preserves the Triage priority sort", () => {
    expect(parseTriageView(JSON.stringify({ sort: "priority" })).sort).toBe("priority");
  });

  it("never throws when storage is unavailable", () => {
    expect(loadTriageView("ws-1", null)).toEqual(defaultTriageView());
    expect(() => saveTriageView("ws-1", defaultTriageView(), null)).not.toThrow();
  });
});
