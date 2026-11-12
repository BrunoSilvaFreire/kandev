import { describe, expect, it, vi } from "vitest";
import {
  attemptMessageReferenceActivation,
  messageReferenceRouteHref,
  resolveMessageReferenceSession,
} from "./message-reference-intent";

describe("message reference route intent", () => {
  it("keeps the intent pending until a ready Dockview can queue the message", () => {
    const taskId = "task-1";
    const sessionId = "session-1";
    const sessions = [{ id: sessionId, task_id: taskId, name: "Agent" }];
    const activate = vi.fn(() => true);

    expect(
      attemptMessageReferenceActivation({
        taskId,
        sessionId,
        sessions,
        dockviewReady: false,
        activate,
      }),
    ).toBe("waiting");
    expect(activate).not.toHaveBeenCalled();
    expect(
      attemptMessageReferenceActivation({
        taskId,
        sessionId,
        sessions,
        dockviewReady: true,
        activate,
      }),
    ).toBe("activated");
    expect(activate).toHaveBeenCalledWith(sessions[0]);
    expect(
      attemptMessageReferenceActivation({
        taskId,
        sessionId,
        sessions,
        dockviewReady: true,
        activate: () => false,
      }),
    ).toBe("waiting");
  });

  it("targets a message in another task and carries the session intent", () => {
    expect(
      messageReferenceRouteHref({ taskId: "task/b", sessionId: "session/2", messageId: "msg/3" }),
    ).toBe("/t/task%2Fb?sessionId=session%2F2&messageRef=msg%2F3&messageSession=session%2F2");
  });

  it("rejects a missing or foreign-task session after the destination loads", () => {
    const sessions = [{ id: "session-1", task_id: "task-a" }];

    expect(resolveMessageReferenceSession("task-b", "session-missing", sessions)).toBeNull();
    expect(resolveMessageReferenceSession("task-b", "session-1", sessions)).toBeNull();
  });

  it("accepts only a session owned by the destination task", () => {
    const session = { id: "session-1", task_id: "task-b", name: "Review" };
    expect(resolveMessageReferenceSession("task-b", "session-1", [session])).toBe(session);
  });
});
