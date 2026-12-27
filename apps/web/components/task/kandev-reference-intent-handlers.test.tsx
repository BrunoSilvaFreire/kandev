import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  api: null as object | null,
  sessions: [] as { id: string; task_id: string; name?: string }[],
  sessionsLoaded: true,
  sessionsError: null as unknown,
  activeSessionId: null as string | null,
  setActiveSession: vi.fn(),
  setMobileSessionPanel: vi.fn(),
  setMobileSessionDocument: vi.fn(),
  scrollTranscriptToMessage: vi.fn(),
  openDocumentReview: vi.fn(),
  resolveDocument: vi.fn(),
  toastError: vi.fn(),
  push: vi.fn(),
  appStoreState: {
    tasks: { activeTaskId: "task-1" },
    taskSessions: { items: {} as Record<string, unknown> },
  },
}));

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (key: string) => key }) }));
vi.mock("sonner", () => ({ toast: { error: mocks.toastError } }));
vi.mock("@/components/state-provider", () => ({
  useAppStore: (
    selector: (state: {
      tasks: { activeSessionId: string | null };
      setActiveSession: typeof mocks.setActiveSession;
      setMobileSessionPanel: typeof mocks.setMobileSessionPanel;
      setMobileSessionDocument: typeof mocks.setMobileSessionDocument;
    }) => unknown,
  ) =>
    selector({
      tasks: { activeSessionId: mocks.activeSessionId },
      setActiveSession: mocks.setActiveSession,
      setMobileSessionPanel: mocks.setMobileSessionPanel,
      setMobileSessionDocument: mocks.setMobileSessionDocument,
    }),
  useOptionalAppStoreApi: () => ({ getState: () => mocks.appStoreState }),
}));
vi.mock("@/lib/routing/client-router", () => ({
  useRouter: () => ({ push: mocks.push }),
}));
vi.mock("@/hooks/use-task-sessions", () => ({
  useTaskSessions: () => ({
    sessions: mocks.sessions,
    isLoaded: mocks.sessionsLoaded,
    error: mocks.sessionsError,
  }),
}));
vi.mock("@/lib/api/domains/task-document-api", () => ({
  resolveTaskDocumentReference: mocks.resolveDocument,
}));
vi.mock("@/lib/state/dockview-store", () => ({
  useDockviewStore: Object.assign(
    (
      selector: (state: {
        api: object | null;
        openDocumentReview: typeof mocks.openDocumentReview;
      }) => unknown,
    ) => selector({ api: mocks.api, openDocumentReview: mocks.openDocumentReview }),
    {
      getState: () => ({ scrollTranscriptToMessage: mocks.scrollTranscriptToMessage }),
    },
  ),
}));

import {
  DocumentReferenceIntentHandler,
  MessageReferenceIntentHandler,
} from "./kandev-reference-intent-handlers";
import { clearDocumentReferenceActivationsForTest } from "@/lib/kandev-links/document-reference-activation";
import { useKandevReferenceClick } from "@/lib/kandev-links/use-kandev-reference-click";

const DOC_KEY = "technical-design";
const DOC_TITLE = "Technical design";

afterEach(() => cleanup());
beforeEach(() => {
  mocks.api = null;
  mocks.sessions = [];
  mocks.sessionsLoaded = true;
  mocks.sessionsError = null;
  mocks.activeSessionId = null;
  mocks.setActiveSession.mockReset();
  mocks.setMobileSessionPanel.mockReset();
  mocks.setMobileSessionDocument.mockReset();
  mocks.scrollTranscriptToMessage.mockReset().mockReturnValue(true);
  mocks.openDocumentReview.mockReset();
  mocks.resolveDocument.mockReset();
  mocks.toastError.mockReset();
  mocks.push.mockReset();
  clearDocumentReferenceActivationsForTest();
});

// eslint-disable-next-line max-lines-per-function -- handler cases share one router mock.
describe("reference route intent handlers", () => {
  it("waits for Dockview, then activates the destination message", async () => {
    const session = { id: "session-1", task_id: "task-1", name: "Review" };
    mocks.sessions = [session];
    const view = render(
      <MessageReferenceIntentHandler
        taskId="task-1"
        messageReferenceId="message-1"
        messageReferenceSessionId="session-1"
      />,
    );
    expect(mocks.scrollTranscriptToMessage).not.toHaveBeenCalled();

    mocks.api = {};
    view.rerender(
      <MessageReferenceIntentHandler
        taskId="task-1"
        messageReferenceId="message-1"
        messageReferenceSessionId="session-1"
      />,
    );

    await waitFor(() =>
      expect(mocks.scrollTranscriptToMessage).toHaveBeenCalledWith(
        "session-1",
        "message-1",
        "Review",
      ),
    );
    expect(mocks.setActiveSession).toHaveBeenCalledWith("task-1", "session-1");
    expect(mocks.toastError).not.toHaveBeenCalled();
  });

  it("shows the same safe unavailable message for a missing or foreign session", async () => {
    mocks.api = {};
    mocks.sessions = [{ id: "session-1", task_id: "another-task" }];
    render(
      <MessageReferenceIntentHandler
        taskId="task-1"
        messageReferenceId="private-message-id"
        messageReferenceSessionId="session-1"
      />,
    );

    await waitFor(() => expect(mocks.toastError).toHaveBeenCalledWith("task:referenceUnavailable"));
    expect(JSON.stringify(mocks.toastError.mock.calls)).not.toContain("private-message-id");
  });

  it("does not expose document lookup errors or target identifiers", async () => {
    mocks.api = {};
    mocks.resolveDocument.mockRejectedValue(new Error("private backend detail"));
    render(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="private-document-id"
        documentReferenceSessionId="session-1"
      />,
    );

    await waitFor(() =>
      expect(mocks.toastError).toHaveBeenCalledWith("task:documentReferenceUnavailable"),
    );
    expect(JSON.stringify(mocks.toastError.mock.calls)).not.toContain("private-document-id");
    expect(JSON.stringify(mocks.toastError.mock.calls)).not.toContain("private backend detail");
  });

  it("forwards a validated section intent to the desktop review destination", async () => {
    mocks.api = {};
    mocks.resolveDocument.mockResolvedValue({ key: DOC_KEY, title: DOC_TITLE });
    render(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="document-1"
        documentReferenceSessionId="session-1"
        documentHeading="section-references"
      />,
    );
    await waitFor(() =>
      expect(mocks.openDocumentReview).toHaveBeenCalledWith(DOC_KEY, {
        headingSlug: "section-references",
        requestId: expect.any(Number),
      }),
    );
  });

  it("opens the document root without a heading intent for the root form", async () => {
    mocks.api = {};
    mocks.resolveDocument.mockResolvedValue({ key: DOC_KEY, title: DOC_TITLE });
    render(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="document-1"
        documentReferenceSessionId="session-1"
      />,
    );
    await waitFor(() => expect(mocks.openDocumentReview).toHaveBeenCalledWith(DOC_KEY, null));
  });

  it("routes the phone destination into the Documents viewer with a heading intent", async () => {
    mocks.activeSessionId = "session-active";
    mocks.resolveDocument.mockResolvedValue({ key: DOC_KEY, title: DOC_TITLE });
    render(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="document-1"
        documentReferenceSessionId="session-1"
        documentHeading="transaction-boundaries"
        isMobile
      />,
    );
    await waitFor(() =>
      expect(mocks.setMobileSessionDocument).toHaveBeenCalledWith("session-active", {
        key: DOC_KEY,
        headingIntent: {
          headingSlug: "transaction-boundaries",
          requestId: expect.any(Number),
        },
      }),
    );
    expect(mocks.setMobileSessionPanel).toHaveBeenCalledWith("session-active", "documents");
    expect(mocks.openDocumentReview).not.toHaveBeenCalled();
  });

  it("re-opens and refocuses the same section link on repeated activation", async () => {
    mocks.api = {};
    mocks.resolveDocument.mockResolvedValue({ key: DOC_KEY, title: DOC_TITLE });
    const taskId = "11111111-1111-4111-8111-111111111111";
    const sessionId = "22222222-2222-4222-8222-222222222222";
    const documentId = "33333333-3333-4333-8333-333333333333";
    const task = { id: taskId } as never;
    const href = `kandev://task/${taskId}/session/${sessionId}/document/${documentId}#section-references`;

    function Host({ active }: { active: boolean }) {
      const onClick = useKandevReferenceClick();
      return (
        <>
          <a href={href} onClick={onClick}>
            Section link
          </a>
          <DocumentReferenceIntentHandler
            task={task}
            documentReferenceId={active ? documentId : undefined}
            documentReferenceSessionId={active ? sessionId : undefined}
            documentHeading={active ? "section-references" : undefined}
          />
        </>
      );
    }

    const view = render(<Host active={false} />);
    const link = screen.getByRole("link", { name: "Section link" });
    fireEvent.click(link);
    expect(mocks.push).toHaveBeenCalledTimes(1);
    expect(mocks.openDocumentReview).not.toHaveBeenCalled();

    view.rerender(<Host active />);
    await waitFor(() => expect(mocks.openDocumentReview).toHaveBeenCalledTimes(1));
    expect(mocks.openDocumentReview).toHaveBeenLastCalledWith(DOC_KEY, {
      headingSlug: "section-references",
      requestId: expect.any(Number),
    });

    view.rerender(<Host active />);
    await Promise.resolve();
    expect(mocks.openDocumentReview).toHaveBeenCalledTimes(1);

    fireEvent.click(link);
    await waitFor(() => expect(mocks.openDocumentReview).toHaveBeenCalledTimes(2));
    expect(mocks.push).toHaveBeenCalledTimes(2);
  });

  it("ignores a slow response from a previous reference identity", async () => {
    mocks.api = {};
    let resolveFirst: (value: { key: string; title: string }) => void = () => {};
    mocks.resolveDocument
      .mockReturnValueOnce(
        new Promise((resolve) => {
          resolveFirst = resolve;
        }),
      )
      .mockResolvedValueOnce({ key: "second-doc", title: "Second" });
    const view = render(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="document-1"
        documentReferenceSessionId="session-1"
      />,
    );
    view.rerender(
      <DocumentReferenceIntentHandler
        task={{ id: "task-1" } as never}
        documentReferenceId="document-2"
        documentReferenceSessionId="session-1"
      />,
    );
    await waitFor(() => expect(mocks.openDocumentReview).toHaveBeenCalledWith("second-doc", null));
    resolveFirst({ key: "first-doc", title: "First" });
    await Promise.resolve();
    expect(mocks.openDocumentReview).not.toHaveBeenCalledWith("first-doc", expect.anything());
  });
});
