import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mockPush = vi.fn();
const mockScrollTranscriptToMessage = vi.fn();
const TASK_B = "11111111-1111-4111-8111-111111111111";
const SESSION_B = "22222222-2222-4222-8222-222222222222";
const MESSAGE_B = "33333333-3333-4333-8333-333333333333";
const mockStoreState = {
  tasks: { activeTaskId: "task-a" },
  taskSessions: { items: {} as Record<string, { task_id: string; name?: string }> },
};

vi.mock("@/lib/routing/client-router", () => ({ useRouter: () => ({ push: mockPush }) }));
vi.mock("@/components/state-provider", () => ({
  useOptionalAppStoreApi: () => ({ getState: () => mockStoreState }),
}));
vi.mock("@/lib/state/dockview-store", () => ({
  useDockviewStore: {
    getState: () => ({ scrollTranscriptToMessage: mockScrollTranscriptToMessage }),
  },
}));

import { useKandevReferenceClick } from "./use-kandev-reference-click";

function MessageReference() {
  const onClick = useKandevReferenceClick();
  return (
    <a href={`kandev://task/${TASK_B}/session/${SESSION_B}/message/${MESSAGE_B}`} onClick={onClick}>
      Open message
    </a>
  );
}

describe("useKandevReferenceClick", () => {
  afterEach(() => cleanup());
  beforeEach(() => {
    vi.clearAllMocks();
    mockStoreState.tasks.activeTaskId = "task-a";
    mockStoreState.taskSessions.items = {};
  });

  it("routes cross-task message links with a bounded destination intent", () => {
    render(<MessageReference />);

    fireEvent.click(screen.getByRole("link", { name: "Open message" }));

    expect(mockPush).toHaveBeenCalledWith(
      `/t/${TASK_B}?sessionId=${SESSION_B}&messageRef=${MESSAGE_B}&messageSession=${SESSION_B}`,
    );
    expect(mockScrollTranscriptToMessage).not.toHaveBeenCalled();
  });

  it("does not jump to a session that is recorded under a different task", () => {
    mockStoreState.tasks.activeTaskId = TASK_B;
    mockStoreState.taskSessions.items[SESSION_B] = { task_id: "task-other" };
    render(<MessageReference />);

    fireEvent.click(screen.getByRole("link", { name: "Open message" }));

    expect(mockScrollTranscriptToMessage).not.toHaveBeenCalled();
    expect(mockPush).toHaveBeenCalledWith(
      `/t/${TASK_B}?sessionId=${SESSION_B}&messageRef=${MESSAGE_B}&messageSession=${SESSION_B}`,
    );
  });

  it("preserves a same-task message intent when Dockview is not mounted yet", () => {
    mockStoreState.tasks.activeTaskId = TASK_B;
    mockStoreState.taskSessions.items[SESSION_B] = { task_id: TASK_B, name: "Review" };
    mockScrollTranscriptToMessage.mockReturnValue(false);
    render(<MessageReference />);

    fireEvent.click(screen.getByRole("link", { name: "Open message" }));

    expect(mockScrollTranscriptToMessage).toHaveBeenCalledWith(SESSION_B, MESSAGE_B, "Review");
    expect(mockPush).toHaveBeenCalledWith(
      `/t/${TASK_B}?sessionId=${SESSION_B}&messageRef=${MESSAGE_B}&messageSession=${SESSION_B}`,
    );
  });
});
