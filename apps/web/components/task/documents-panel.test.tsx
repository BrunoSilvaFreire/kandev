import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { DocumentsPanel } from "./documents-panel";

const SESSION_ARCHITECT = "s-architect";
const TECHNICAL_DESIGN_KEY = "technical-design";
const TECHNICAL_DESIGN_ROW = "document-row-technical-design";
const TECHNICAL_DESIGN_WRAPPER = "document-row-wrapper-technical-design";
const ARTIFACT_TYPE_FILTER = "artifact-type-filter";
const ARTIFACT_SEARCH_INPUT = "artifact-search-input";

const mockCatalog = vi.hoisted(() => ({
  value: {
    groups: [] as unknown[],
    status: "success",
    errorKind: null as "unavailable" | "error" | null,
    contentMatchKeys: [] as string[],
    searchUnavailable: false,
    reload: vi.fn(),
  },
}));

const mockSessions = vi.hoisted(() => ({
  items: {} as Record<string, unknown>,
}));

vi.mock("@/hooks/domains/task/use-task-documents", () => ({
  useTaskDocumentsCatalog: () => mockCatalog.value,
}));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) =>
    selector({ taskSessions: { items: mockSessions.items } }),
}));

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-12-21T14:00:00Z"));
  mockSessions.items = {
    [SESSION_ARCHITECT]: { id: SESSION_ARCHITECT, name: "Architect", task_id: "task-1" },
    "s-session": { id: "s-session", name: "Session Alpha", task_id: "task-1" },
  };
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  mockCatalog.value = {
    groups: [],
    status: "success",
    errorKind: null,
    contentMatchKeys: [],
    searchUnavailable: false,
    reload: vi.fn(),
  };
});

function entry(overrides: Record<string, unknown> = {}) {
  return {
    key: TECHNICAL_DESIGN_KEY,
    title: "Technical design",
    type: "custom",
    is_plan: false,
    latest_revision_number: 3,
    created_at: "2026-12-21T12:00:00Z",
    updated_at: "2026-12-21T13:45:00Z",
    author_kind: "agent",
    author_name: "Claude Sonnet",
    source_task_id: "task-1",
    source_session_id: SESSION_ARCHITECT,
    ...overrides,
  };
}

function setCatalog(groups: unknown[], overrides: Record<string, unknown> = {}) {
  mockCatalog.value = {
    groups,
    status: "success",
    errorKind: null,
    contentMatchKeys: [],
    searchUnavailable: false,
    reload: vi.fn(),
    ...overrides,
  };
}

// eslint-disable-next-line max-lines-per-function -- catalog cases share one panel fixture.
describe("DocumentsPanel", () => {
  it("hides superseded handoffs until asked", () => {
    setCatalog([
      {
        session_id: SESSION_ARCHITECT,
        entries: [
          entry({ key: "handoff-new", type: "handoff" }),
          entry({ key: "handoff-old", type: "handoff", superseded_by: "handoff-new" }),
        ],
      },
    ]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByTestId("document-row-handoff-new")).toBeTruthy();
    expect(screen.queryByTestId("document-row-handoff-old")).toBeNull();
    fireEvent.click(screen.getByTestId("documents-toggle-superseded"));
    expect(screen.getByTestId("document-row-handoff-old")).toBeTruthy();
  });

  it("shows readable revision metadata, badges, timestamps and linked source", () => {
    setCatalog([{ session_id: SESSION_ARCHITECT, entries: [entry()] }]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);

    const row = screen.getByTestId(TECHNICAL_DESIGN_ROW);
    expect(row.textContent).toContain("Technical design · Revision 3");
    const wrapper = screen.getByTestId(TECHNICAL_DESIGN_WRAPPER);
    expect(within(wrapper).getByTestId("artifact-type-badge").textContent).toBe("Custom");
    expect(within(wrapper).getByTestId("artifact-status-badge").textContent).toBe("Current");
    expect(within(wrapper).getByTestId("artifact-author-badge").textContent).toBe("Claude Sonnet");
    expect(within(wrapper).getByTestId("artifact-timestamps").textContent).toBe(
      "Created 2 hours ago · Updated 15 minutes ago",
    );
    const source = within(wrapper).getByTestId("document-source-technical-design");
    expect(source.tagName).toBe("A");
    expect(source.textContent).toBe("Architect");
    expect(source.getAttribute("href")).toBe("/t/task-1?sessionId=s-architect");
  });

  it("renders Unknown source without a link for legacy provenance", () => {
    setCatalog([
      {
        entries: [
          entry({
            source_task_id: undefined,
            source_session_id: undefined,
            latest_revision_number: 0,
            created_at: undefined,
          }),
        ],
      },
    ]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    const wrapper = screen.getByTestId(TECHNICAL_DESIGN_WRAPPER);
    expect(within(wrapper).getByTestId("artifact-status-badge").textContent).toBe("Unversioned");
    const source = within(wrapper).getByTestId("document-source-technical-design");
    expect(source.tagName).toBe("SPAN");
    expect(source.textContent).toBe("Unknown source");
  });

  it("filters by metadata and content hits, and clears filters from the empty state", () => {
    setCatalog([
      {
        session_id: SESSION_ARCHITECT,
        entries: [
          entry(),
          entry({
            key: "other",
            title: "Other note",
            type: "Notes",
            latest_revision_number: 1,
            author_name: "Other Agent",
            updated_at: "2026-12-21T13:00:00Z",
          }),
        ],
      },
    ]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);

    fireEvent.change(screen.getByTestId(ARTIFACT_TYPE_FILTER), {
      target: { value: "custom" },
    });
    fireEvent.change(screen.getByTestId("artifact-status-filter"), {
      target: { value: "current" },
    });
    fireEvent.change(screen.getByTestId("artifact-source-filter"), {
      target: { value: SESSION_ARCHITECT },
    });
    fireEvent.change(screen.getByTestId("artifact-author-filter"), {
      target: { value: "agent:claude sonnet" },
    });
    expect(screen.getByTestId(TECHNICAL_DESIGN_ROW)).toBeTruthy();
    expect(screen.queryByTestId("document-row-other")).toBeNull();

    fireEvent.change(screen.getByTestId("artifact-author-filter"), {
      target: { value: "agent:other agent" },
    });
    expect(screen.getByText("No matching documents")).toBeTruthy();
    fireEvent.click(screen.getByTestId("documents-empty-clear-filters"));
    expect(screen.getByTestId(TECHNICAL_DESIGN_ROW)).toBeTruthy();
    expect(screen.getByTestId("document-row-other")).toBeTruthy();
  });

  it("matches saved-body hits returned by content search", () => {
    setCatalog(
      [
        {
          entries: [
            entry({
              key: TECHNICAL_DESIGN_KEY,
              title: "Technical design",
            }),
          ],
        },
      ],
      { contentMatchKeys: [TECHNICAL_DESIGN_KEY] },
    );
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    fireEvent.change(screen.getByTestId(ARTIFACT_SEARCH_INPUT), {
      target: { value: "transaction boundary" },
    });
    expect(screen.getByTestId(TECHNICAL_DESIGN_ROW)).toBeTruthy();
  });

  it("shows the older-server content-search notice while keeping metadata rows", () => {
    setCatalog([{ entries: [entry()] }], { searchUnavailable: true });
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    fireEvent.change(screen.getByTestId(ARTIFACT_SEARCH_INPUT), {
      target: { value: "Technical" },
    });
    expect(screen.getByTestId("content-search-unavailable").textContent).toBe(
      "Content search is unavailable",
    );
    expect(screen.getByTestId(TECHNICAL_DESIGN_ROW)).toBeTruthy();
  });

  it("sorts by title while retaining active filters", () => {
    setCatalog([
      {
        entries: [
          entry({ key: "b", title: "Beta", updated_at: "2026-12-21T13:00:00Z" }),
          entry({ key: "a", title: "Alpha", updated_at: "2026-12-21T12:00:00Z" }),
        ],
      },
    ]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    const rowIds = () =>
      screen.getAllByTestId(/^document-row-[ab]$/).map((node) => node.getAttribute("data-testid"));
    expect(rowIds()).toEqual(["document-row-b", "document-row-a"]);
    fireEvent.change(screen.getByTestId(ARTIFACT_TYPE_FILTER), {
      target: { value: "custom" },
    });
    fireEvent.change(screen.getByTestId("artifact-sort-select"), {
      target: { value: "title-asc" },
    });
    expect(rowIds()).toEqual(["document-row-a", "document-row-b"]);
    expect((screen.getByTestId(ARTIFACT_TYPE_FILTER) as HTMLSelectElement).value).toBe("custom");
  });

  it("opens the selected document by key", () => {
    const onOpen = vi.fn();
    setCatalog([{ entries: [entry({ key: "spec", title: "spec.md", type: "SPEC" })] }]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={onOpen} />);
    fireEvent.click(screen.getByTestId("document-row-spec"));
    expect(onOpen).toHaveBeenCalledWith("spec");
  });

  it("renders an empty state", () => {
    setCatalog([]);
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByText("No documents yet.")).toBeTruthy();
  });

  it("keeps controls visible on a query failure and offers retry", () => {
    const reload = vi.fn();
    mockCatalog.value = {
      groups: [],
      status: "error",
      errorKind: "error",
      contentMatchKeys: [],
      searchUnavailable: false,
      reload,
    };
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByTestId(ARTIFACT_SEARCH_INPUT)).toBeTruthy();
    expect(screen.getByText("Could not load documents")).toBeTruthy();
    fireEvent.click(screen.getByText("Retry"));
    expect(reload).toHaveBeenCalled();
  });

  it("maps NOT_FOUND to Task documents unavailable without rows", () => {
    mockCatalog.value = {
      groups: [],
      status: "error",
      errorKind: "unavailable",
      contentMatchKeys: [],
      searchUnavailable: false,
      reload: vi.fn(),
    };
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByText("Task documents unavailable")).toBeTruthy();
    expect(screen.queryByTestId(ARTIFACT_SEARCH_INPUT)).toBeNull();
    expect(screen.queryByTestId(TECHNICAL_DESIGN_ROW)).toBeNull();
  });

  it("keeps controls visible while loading with no stale rows", () => {
    setCatalog([{ entries: [entry()] }], { status: "loading" });
    render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByTestId(ARTIFACT_SEARCH_INPUT)).toBeTruthy();
    expect(screen.getByTestId("documents-loading")).toBeTruthy();
    expect(screen.queryByTestId(TECHNICAL_DESIGN_ROW)).toBeNull();
  });

  it("retains facet options while a new query is loading", () => {
    setCatalog([{ entries: [entry()] }]);
    const view = render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(
      within(screen.getByTestId(ARTIFACT_TYPE_FILTER)).getByRole("option", { name: "Custom" }),
    ).toBeTruthy();

    setCatalog([], { status: "loading" });
    view.rerender(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByTestId("documents-loading")).toBeTruthy();
    expect(
      within(screen.getByTestId(ARTIFACT_TYPE_FILTER)).getByRole("option", { name: "Custom" }),
    ).toBeTruthy();
    expect(
      within(screen.getByTestId("artifact-source-filter")).getByRole("option", {
        name: "Architect",
      }),
    ).toBeTruthy();
  });
});

describe("DocumentsPanel live updates", () => {
  it("adds a newly published matching document without losing the active filter", () => {
    setCatalog([{ entries: [entry()] }]);
    const view = render(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    fireEvent.change(screen.getByTestId(ARTIFACT_TYPE_FILTER), {
      target: { value: "custom" },
    });
    expect((screen.getByTestId(ARTIFACT_TYPE_FILTER) as HTMLSelectElement).value).toBe("custom");

    setCatalog([
      {
        entries: [entry(), entry({ key: "published", title: "Published design", type: "custom" })],
      },
    ]);
    view.rerender(<DocumentsPanel taskId="task-1" onOpenDocument={vi.fn()} />);
    expect(screen.getByTestId("document-row-published")).toBeTruthy();
    expect((screen.getByTestId(ARTIFACT_TYPE_FILTER) as HTMLSelectElement).value).toBe("custom");
  });
});
