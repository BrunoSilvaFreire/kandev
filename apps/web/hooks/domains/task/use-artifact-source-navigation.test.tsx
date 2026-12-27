import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { useArtifactSourceNavigation } from "./use-artifact-source-navigation";

const mocks = vi.hoisted(() => ({
  activeTaskId: null as string | null,
  sessions: {} as Record<string, { id: string; name?: string; task_id: string }>,
  setActiveSession: vi.fn(),
  setMobileSessionPanel: vi.fn(),
  push: vi.fn(),
  resolveSourceMessage: vi.fn(),
  addSessionPanel: vi.fn(),
  scrollTranscriptToMessage: vi.fn(),
  scrollMobileTranscriptToMessage: vi.fn(),
  dockviewApi: null as object | null,
  centerGroupId: "center",
}));

vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: (key: string) => key }) }));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (
    selector: (state: {
      tasks: { activeTaskId: string | null };
      taskSessions: { items: typeof mocks.sessions };
      setActiveSession: typeof mocks.setActiveSession;
      setMobileSessionPanel: typeof mocks.setMobileSessionPanel;
    }) => unknown,
  ) =>
    selector({
      tasks: { activeTaskId: mocks.activeTaskId },
      taskSessions: { items: mocks.sessions },
      setActiveSession: mocks.setActiveSession,
      setMobileSessionPanel: mocks.setMobileSessionPanel,
    }),
}));

vi.mock("@/lib/routing/client-router", () => ({
  useRouter: () => ({ push: mocks.push }),
}));

vi.mock("@/lib/api/domains/task-document-api", () => ({
  resolveTaskDocumentSourceMessage: mocks.resolveSourceMessage,
}));

vi.mock("@/lib/state/dockview-panel-actions", () => ({
  addSessionPanel: mocks.addSessionPanel,
}));

vi.mock("@/lib/state/dockview-store", () => ({
  useDockviewStore: {
    getState: () => ({
      api: mocks.dockviewApi,
      centerGroupId: mocks.centerGroupId,
      scrollTranscriptToMessage: mocks.scrollTranscriptToMessage,
      scrollMobileTranscriptToMessage: mocks.scrollMobileTranscriptToMessage,
    }),
  },
}));

const baseTarget = {
  href: "/t/task-1?sessionId=session-1",
  artifactTaskId: "task-1",
  sourceTaskId: "task-1",
  sourceSessionId: "session-1",
  label: "Architect",
  documentKey: "technical-design",
  revisionId: "revision-1",
};

beforeEach(() => {
  mocks.activeTaskId = "task-1";
  mocks.sessions = {
    "session-1": { id: "session-1", name: "Architect", task_id: "task-1" },
  };
  mocks.setActiveSession.mockReset();
  mocks.setMobileSessionPanel.mockReset();
  mocks.push.mockReset();
  mocks.resolveSourceMessage.mockReset().mockResolvedValue({
    message_id: "message-1",
    session_id: "session-1",
    task_id: "task-1",
  });
  mocks.addSessionPanel.mockReset();
  mocks.scrollTranscriptToMessage.mockReset();
  mocks.scrollMobileTranscriptToMessage.mockReset();
  mocks.dockviewApi = {};
  mocks.centerGroupId = "center";
});

describe("useArtifactSourceNavigation", () => {
  it("activates the same-task session tab and jumps to the publishing message", async () => {
    const { result } = renderHook(() => useArtifactSourceNavigation());

    act(() => result.current(baseTarget));

    expect(mocks.addSessionPanel).toHaveBeenCalledWith(
      mocks.dockviewApi,
      "center",
      "session-1",
      "Architect",
    );
    expect(mocks.setActiveSession).toHaveBeenCalledWith("task-1", "session-1");
    expect(mocks.resolveSourceMessage).toHaveBeenCalledWith(
      expect.objectContaining({
        taskId: "task-1",
        key: "technical-design",
        revisionId: "revision-1",
      }),
    );
    await waitFor(() =>
      expect(mocks.scrollTranscriptToMessage).toHaveBeenCalledWith(
        "session-1",
        "message-1",
        "Architect",
      ),
    );
    expect(mocks.push).not.toHaveBeenCalled();
  });

  it("switches to phone chat and queues the message target", async () => {
    mocks.dockviewApi = null;
    const { result } = renderHook(() => useArtifactSourceNavigation());

    act(() => result.current(baseTarget));

    expect(mocks.setActiveSession).toHaveBeenCalledWith("task-1", "session-1");
    expect(mocks.setMobileSessionPanel).toHaveBeenCalledWith("session-1", "chat");
    await waitFor(() =>
      expect(mocks.scrollMobileTranscriptToMessage).toHaveBeenCalledWith("session-1", "message-1"),
    );
    expect(mocks.addSessionPanel).not.toHaveBeenCalled();
  });

  it("navigates cross-task sources in the current window with message references", async () => {
    mocks.activeTaskId = "task-view";
    mocks.resolveSourceMessage.mockResolvedValue({
      message_id: "message-2",
      session_id: "session-2",
      task_id: "task-source",
    });
    const { result } = renderHook(() => useArtifactSourceNavigation());

    act(() =>
      result.current({
        href: "/t/task-source?sessionId=session-2",
        artifactTaskId: "task-view",
        sourceTaskId: "task-source",
        sourceSessionId: "session-2",
        label: "Source session",
        documentKey: "design",
        revisionNumber: 2,
      }),
    );

    await waitFor(() =>
      expect(mocks.push).toHaveBeenCalledWith(
        "/t/task-source?sessionId=session-2&messageRef=message-2&messageSession=session-2",
      ),
    );
    expect(mocks.setActiveSession).not.toHaveBeenCalled();
  });

  it("falls back to the session route when the publishing message cannot be resolved", async () => {
    mocks.activeTaskId = "task-view";
    mocks.resolveSourceMessage.mockRejectedValue(new Error("not found"));
    const { result } = renderHook(() => useArtifactSourceNavigation());

    act(() =>
      result.current({
        href: "/t/task-source?sessionId=session-2",
        artifactTaskId: "task-view",
        sourceTaskId: "task-source",
        sourceSessionId: "session-2",
        label: "Source session",
        documentKey: "design",
      }),
    );

    await waitFor(() =>
      expect(mocks.push).toHaveBeenCalledWith("/t/task-source?sessionId=session-2"),
    );
  });
});
