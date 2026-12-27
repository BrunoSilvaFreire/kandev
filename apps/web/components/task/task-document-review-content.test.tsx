import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { TaskDocumentReviewContent } from "./task-document-review-content";

const ISO_TIMESTAMP = "2026-01-01T00:00:00Z";
const REVISION_ROW_TEST_ID = "document-revision-row";
const REVISIONS_TOGGLE_TEST_ID = "document-revisions-toggle";
const SECTION_UNAVAILABLE_TEST_ID = "document-section-unavailable";

const mockReview = vi.hoisted(() => ({
  value: {
    detail: null as unknown,
    status: "loading",
    errorKind: null as "unavailable" | "error" | null,
    revisions: [] as unknown[],
    revisionsStatus: "success",
    hasMoreRevisions: false,
    loadMoreRevisions: vi.fn(),
    reload: vi.fn(),
  } as {
    detail: unknown;
    status: string;
    errorKind?: "unavailable" | "error" | null;
    revisions: unknown[];
    revisionsStatus: string;
    hasMoreRevisions: boolean;
    loadMoreRevisions: ReturnType<typeof vi.fn>;
    reload: ReturnType<typeof vi.fn>;
  },
}));

vi.mock("@/hooks/domains/task/use-task-documents", () => ({
  useTaskDocumentReview: () => mockReview.value,
}));

vi.mock("@/hooks/domains/task/use-document-source-label", () => ({
  useDocumentSourceLabel: () => null,
}));

const mockStore = vi.hoisted(() => ({ activeSessionId: null as string | null }));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: { tasks: { activeSessionId: string | null } }) => unknown) =>
    selector({ tasks: { activeSessionId: mockStore.activeSessionId } }),
}));

vi.mock("./markdown-preview-content", () => ({
  MarkdownPreviewRenderer: ({ content }: { content: string; headingSlugPrefix?: string }) => (
    <div data-testid="markdown-body">
      {content.split("\n").map((line, index) => {
        const match = /^(#{1,6})\s+(.*)$/.exec(line);
        if (!match) return <span key={index}>{line}</span>;
        const slug = match[2]
          .normalize("NFC")
          .toLowerCase()
          .replace(/[^\p{L}\p{M}\p{N}\s-]/gu, "")
          .trim()
          .replace(/[\s-]+/gu, "-");
        return (
          <h2 key={index} data-heading-slug={slug} tabIndex={-1}>
            {match[2]}
          </h2>
        );
      })}
    </div>
  ),
}));

afterEach(() => {
  cleanup();
  mockStore.activeSessionId = null;
  vi.restoreAllMocks();
});

function mockSelection(container: Element) {
  const range = {
    commonAncestorContainer: container,
    getBoundingClientRect: () => ({ left: 10, top: 20, width: 40, height: 10, bottom: 30 }),
  };
  vi.spyOn(window, "getSelection").mockReturnValue({
    isCollapsed: false,
    toString: () => "Heading",
    getRangeAt: () => range,
    removeAllRanges: vi.fn(),
  } as unknown as Selection);
}

function renderReview() {
  return render(<TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="spec" />);
}

const detail = {
  key: "spec",
  title: "Architecture",
  type: "SPEC",
  is_plan: false,
  content: "# Heading",
  latest_revision_number: 4,
  updated_at: ISO_TIMESTAMP,
};

describe("TaskDocumentReviewContent", () => {
  it("renders read-only content with legacy provenance when unknown", () => {
    mockReview.value = {
      detail,
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    render(<TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="spec" />);
    expect(screen.getByTestId("markdown-body").textContent).toBe("Heading");
    expect(screen.getByTestId("document-source-label").textContent).toBe("Unknown source");
    expect(screen.queryByText("Save")).toBeNull();
  });

  it("expands the revision history lazily", () => {
    const loadMore = vi.fn();
    mockReview.value = {
      detail,
      status: "success",
      revisions: [
        {
          id: "r4",
          revision_number: 4,
          title: "Architecture",
          author_name: "agent",
          author_kind: "agent",
          created_at: ISO_TIMESTAMP,
          updated_at: ISO_TIMESTAMP,
        },
      ],
      revisionsStatus: "success",
      hasMoreRevisions: true,
      loadMoreRevisions: loadMore,
      reload: vi.fn(),
    };
    render(<TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="spec" />);
    expect(screen.queryByTestId(REVISION_ROW_TEST_ID)).toBeNull();
    fireEvent.click(screen.getByTestId(REVISIONS_TOGGLE_TEST_ID));
    expect(screen.getByTestId(REVISION_ROW_TEST_ID)).toBeTruthy();
    fireEvent.click(screen.getByText("Load more revisions"));
    expect(loadMore).toHaveBeenCalled();
  });

  it("renders a retry action on load failure", () => {
    const reload = vi.fn();
    mockReview.value = {
      detail: null,
      status: "error",
      revisions: [],
      revisionsStatus: "idle",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload,
    };
    render(<TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="spec" />);
    fireEvent.click(screen.getByText("Retry"));
    expect(reload).toHaveBeenCalled();
  });

  it("disables the selection affordance without an active session", async () => {
    mockStore.activeSessionId = null;
    mockReview.value = {
      detail,
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    renderReview();
    const body = screen.getByTestId("task-document-review-body");
    mockSelection(body);
    fireEvent.mouseUp(body);
    expect(await screen.findByTestId("document-comment-disabled")).toHaveProperty("disabled", true);
    expect(screen.queryByTestId("document-selection-popover")).toBeNull();
  });

  it("opens the selection composer with an active session", async () => {
    mockStore.activeSessionId = "session-1";
    mockReview.value = {
      detail,
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    renderReview();
    const body = screen.getByTestId("task-document-review-body");
    mockSelection(body);
    fireEvent.mouseUp(body);
    expect(await screen.findByTestId("document-selection-popover")).toBeTruthy();
    expect(screen.queryByTestId("document-comment-disabled")).toBeNull();
  });
});

// eslint-disable-next-line max-lines-per-function -- revision browsing cases share the review fixture.
describe("TaskDocumentReviewContent revision browsing", () => {
  const detailWithCreated = { ...detail, created_at: ISO_TIMESTAMP };
  const baseRevision = {
    id: "r4",
    revision_number: 4,
    title: "Architecture",
    author_name: "Claude Sonnet",
    author_kind: "agent",
    created_at: ISO_TIMESTAMP,
    updated_at: ISO_TIMESTAMP,
  };

  it("filters loaded revision history by status and title metadata", () => {
    mockReview.value = {
      detail: detailWithCreated,
      status: "success",
      revisions: [
        baseRevision,
        {
          ...baseRevision,
          id: "r2",
          revision_number: 2,
          title: "Rollback plan",
          author_kind: "user",
          author_name: "User",
        },
      ],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    renderReview();
    fireEvent.click(screen.getByTestId(REVISIONS_TOGGLE_TEST_ID));
    fireEvent.change(screen.getByTestId("revisions-artifact-status-filter"), {
      target: { value: "superseded" },
    });
    fireEvent.change(screen.getByTestId("revisions-artifact-search-input"), {
      target: { value: "Rollback" },
    });
    const rows = screen.getAllByTestId(REVISION_ROW_TEST_ID);
    expect(rows).toHaveLength(1);
    expect(rows[0].textContent).toContain("Rollback plan · Revision 2");
    expect(rows[0].textContent).toContain("Superseded");
  });

  it("keeps loaded rows and retry when a later history page fails", () => {
    const loadMore = vi.fn();
    mockReview.value = {
      detail: detailWithCreated,
      status: "success",
      revisions: [baseRevision],
      revisionsStatus: "error",
      hasMoreRevisions: true,
      loadMoreRevisions: loadMore,
      reload: vi.fn(),
    };
    renderReview();
    fireEvent.click(screen.getByTestId(REVISIONS_TOGGLE_TEST_ID));
    expect(screen.queryByText("Rollback plan")).toBeNull();
    expect(screen.getByTestId(REVISION_ROW_TEST_ID)).toBeTruthy();
    expect(screen.getByText("Could not load revision history")).toBeTruthy();
    fireEvent.click(screen.getByText("Retry"));
    expect(loadMore).toHaveBeenCalled();
    expect(screen.getByText("Load more revisions")).toBeTruthy();
  });

  it("shows the revision history error with retry on first-page failure", () => {
    const reload = vi.fn();
    mockReview.value = {
      detail: detailWithCreated,
      status: "success",
      revisions: [],
      revisionsStatus: "error",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload,
    };
    renderReview();
    fireEvent.click(screen.getByTestId(REVISIONS_TOGGLE_TEST_ID));
    expect(screen.getByText("Could not load revision history")).toBeTruthy();
    fireEvent.click(screen.getByText("Retry"));
    expect(reload).toHaveBeenCalled();
  });

  it("shows linked source and status badges in the review header", () => {
    mockReview.value = {
      detail: {
        ...detailWithCreated,
        author_kind: "agent",
        author_name: "Claude Sonnet",
        source_task_id: "task-1",
        source_session_id: "session-1",
      },
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    renderReview();
    const source = screen.getByTestId("document-source-label");
    expect(source.tagName).toBe("A");
    expect(source.textContent).toBe("Source session");
    expect(source.getAttribute("href")).toBe("/t/task-1?sessionId=session-1");
    expect(screen.getAllByTestId("artifact-status-badge")[0].textContent).toBe("Current");
  });
});

describe("TaskDocumentReviewContent heading intents", () => {
  const headingDetail = { ...detail, content: "# Transaction boundaries\nBody" };

  it("focuses and scrolls to the matching heading for a validated intent", async () => {
    const scrollIntoView = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoView;
    mockReview.value = {
      detail: headingDetail,
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    render(
      <TaskDocumentReviewContent
        panelId="plan"
        taskId="task-1"
        documentKey="spec"
        headingIntent={{ headingSlug: "transaction-boundaries", requestId: 1 }}
      />,
    );
    const heading = screen.getByText("Transaction boundaries");
    expect(heading.getAttribute("data-heading-slug")).toBe("transaction-boundaries");
    expect(document.activeElement).toBe(heading);
    expect(scrollIntoView).toHaveBeenCalled();
    expect(screen.queryByTestId(SECTION_UNAVAILABLE_TEST_ID)).toBeNull();
  });

  it("opens at the top with Section unavailable when the heading is missing", async () => {
    mockReview.value = {
      detail: { ...detail, content: "# Different heading\nBody" },
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    render(
      <TaskDocumentReviewContent
        panelId="plan"
        taskId="task-1"
        documentKey="spec"
        headingIntent={{ headingSlug: "section-references", requestId: 1 }}
      />,
    );
    expect(await screen.findByTestId(SECTION_UNAVAILABLE_TEST_ID)).toHaveProperty(
      "textContent",
      "Section unavailable",
    );
    expect(screen.getByTestId("task-document-review-body").textContent).toContain(
      "Different heading",
    );
  });

  it("does not show Section unavailable for an invalid heading slug or root form", () => {
    mockReview.value = {
      detail: headingDetail,
      status: "success",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    const view = render(
      <TaskDocumentReviewContent
        panelId="plan"
        taskId="task-1"
        documentKey="spec"
        headingIntent={{ headingSlug: "Not Canonical", requestId: 1 }}
      />,
    );
    expect(screen.queryByTestId(SECTION_UNAVAILABLE_TEST_ID)).toBeNull();
    view.rerender(<TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="spec" />);
    expect(screen.queryByTestId(SECTION_UNAVAILABLE_TEST_ID)).toBeNull();
  });
});

describe("TaskDocumentReviewContent live refresh states", () => {
  it("shows Document unavailable with a way back to Documents after deletion", () => {
    const back = vi.fn();
    mockReview.value = {
      detail: null,
      status: "error",
      errorKind: "unavailable",
      revisions: [],
      revisionsStatus: "idle",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload: vi.fn(),
    };
    render(
      <TaskDocumentReviewContent
        panelId="plan"
        taskId="task-1"
        documentKey="spec"
        onReturnToDocuments={back}
      />,
    );
    expect(screen.getByText("Document unavailable")).toBeTruthy();
    fireEvent.click(screen.getByTestId("document-return-to-documents"));
    expect(back).toHaveBeenCalled();
  });

  it("keeps the current body while showing a retryable transient refresh error", () => {
    const reload = vi.fn();
    mockReview.value = {
      detail: { ...detail, created_at: ISO_TIMESTAMP },
      status: "error",
      errorKind: "error",
      revisions: [],
      revisionsStatus: "success",
      hasMoreRevisions: false,
      loadMoreRevisions: vi.fn(),
      reload,
    };
    renderReview();
    expect(screen.getByTestId("markdown-body").textContent).toBe("Heading");
    expect(screen.getByTestId("document-refresh-error")).toBeTruthy();
    fireEvent.click(screen.getByText("Retry"));
    expect(reload).toHaveBeenCalled();
  });
});
