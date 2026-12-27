import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  getTaskDocument: vi.fn(),
  listTaskDocumentRevisions: vi.fn(),
  getWebSocketClient: vi.fn(() => null),
}));

vi.mock("@/lib/api/domains/task-document-api", () => ({
  DEFAULT_DOCUMENT_REVISION_PAGE_SIZE: 20,
  getTaskDocument: mocks.getTaskDocument,
  listTaskDocumentCatalog: vi.fn(),
  listTaskDocumentRevisions: mocks.listTaskDocumentRevisions,
  searchTaskDocumentCatalog: vi.fn(),
}));

vi.mock("@/hooks/domains/task/use-task-artifact-invalidation", () => ({
  useTaskArtifactInvalidation: () => {},
}));

vi.mock("@/lib/ws/connection", () => ({
  getWebSocketClient: mocks.getWebSocketClient,
}));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) =>
    selector({
      connection: { status: "connected" },
      tasks: { activeSessionId: null },
      taskSessions: { items: {} },
    }),
}));

vi.mock("./markdown-preview-content", () => ({
  MarkdownPreviewRenderer: ({ content }: { content: string }) => (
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

import { TaskDocumentReviewContent } from "./task-document-review-content";

const ISO_TIMESTAMP = "2026-01-01T00:00:00Z";

function documentDetail(key: string, title: string, content: string) {
  return {
    key,
    title,
    type: "custom",
    is_plan: false,
    content,
    latest_revision_number: 1,
    updated_at: ISO_TIMESTAMP,
  };
}

beforeEach(() => {
  mocks.getTaskDocument.mockReset();
  mocks.listTaskDocumentRevisions.mockReset().mockResolvedValue({ revisions: [], limit: 20 });
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("TaskDocumentReviewContent document-to-document section navigation", () => {
  it("focuses the target heading after the shared panel switches documents", async () => {
    let resolveB: (value: ReturnType<typeof documentDetail>) => void = () => {};
    mocks.getTaskDocument.mockImplementation((_taskId: string, key: string) => {
      if (key === "a") {
        return Promise.resolve(documentDetail("a", "Alpha", "# Alpha heading\nBody"));
      }
      return new Promise((resolve) => {
        resolveB = resolve;
      });
    });

    const view = render(
      <TaskDocumentReviewContent panelId="plan" taskId="task-1" documentKey="a" />,
    );
    expect(await screen.findByText("Alpha heading")).toBeTruthy();

    view.rerender(
      <TaskDocumentReviewContent
        panelId="plan"
        taskId="task-1"
        documentKey="b"
        headingIntent={{ headingSlug: "target", requestId: 2 }}
      />,
    );
    expect(screen.queryByText("Alpha heading")).toBeNull();
    expect(screen.queryByTestId("document-section-unavailable")).toBeNull();

    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 20));
      resolveB(documentDetail("b", "Beta", "# Target\nBody"));
    });

    const target = await screen.findByText("Target");
    await waitFor(() => expect(document.activeElement).toBe(target));
    expect(target.getAttribute("data-heading-slug")).toBe("target");
    expect(screen.queryByTestId("document-section-unavailable")).toBeNull();
  });
});
