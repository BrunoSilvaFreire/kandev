import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  api: null as object | null,
  sessions: [] as { id: string; task_id: string; name?: string }[],
  sessionsLoaded: true,
  sessionsError: null as unknown,
  setActiveSession: vi.fn(),
  scrollTranscriptToMessage: vi.fn(),
  openDocumentReview: vi.fn(),
  resolveDocument: vi.fn(),
  toastError: vi.fn(),
}));

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (key: string) => key }) }));
vi.mock("sonner", () => ({ toast: { error: mocks.toastError } }));
vi.mock("@/components/state-provider", () => ({
  useAppStore: (
    selector: (state: { setActiveSession: typeof mocks.setActiveSession }) => unknown,
  ) => selector({ setActiveSession: mocks.setActiveSession }),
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

afterEach(() => cleanup());
beforeEach(() => {
  mocks.api = null;
  mocks.sessions = [];
  mocks.sessionsLoaded = true;
  mocks.sessionsError = null;
  mocks.setActiveSession.mockReset();
  mocks.scrollTranscriptToMessage.mockReset().mockReturnValue(true);
  mocks.openDocumentReview.mockReset();
  mocks.resolveDocument.mockReset();
  mocks.toastError.mockReset();
});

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

    await waitFor(() => expect(mocks.toastError).toHaveBeenCalledWith("task:referenceUnavailable"));
    expect(JSON.stringify(mocks.toastError.mock.calls)).not.toContain("private-document-id");
    expect(JSON.stringify(mocks.toastError.mock.calls)).not.toContain("private backend detail");
  });
});
