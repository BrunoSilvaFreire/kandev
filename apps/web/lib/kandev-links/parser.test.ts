import { describe, expect, it } from "vitest";
import { parseKandevReference } from "./parser";

const task = "11111111-1111-4111-8111-111111111111";
const session = "22222222-2222-4222-8222-222222222222";
const artifact = "33333333-3333-4333-8333-333333333333";

describe("parseKandevReference", () => {
  it("parses task, session, message, document, and step references", () => {
    expect(parseKandevReference(`kandev://task/${task}`)).toEqual({ kind: "task", taskId: task });
    expect(parseKandevReference(`kandev://task/${task}/session/${session}`)).toEqual({
      kind: "session",
      taskId: task,
      sessionId: session,
    });
    expect(
      parseKandevReference(`kandev://task/${task}/session/${session}/message/${artifact}`),
    ).toEqual({
      kind: "message",
      taskId: task,
      sessionId: session,
      messageId: artifact,
    });
    expect(
      parseKandevReference(`kandev://task/${task}/session/${session}/document/${artifact}`),
    ).toEqual({
      kind: "document",
      taskId: task,
      sessionId: session,
      documentId: artifact,
    });
    expect(parseKandevReference(`kandev://task/${task}/step/${artifact}`)).toEqual({
      kind: "step",
      taskId: task,
      stepId: artifact,
    });
  });

  it.each([
    "https://example.com/task/11111111-1111-4111-8111-111111111111",
    "kandev://task/not-an-id",
    `kandev://task/${task}/session/${session}/message/%252Fetc`,
    `kandev://task/${task}/unknown/${session}`,
    `kandev://task/${task}?redirect=https://example.com`,
    `kandev://task/${task}/session/${session}/document/${artifact}/extra`,
  ])("rejects malformed or unsupported href %s", (href) => {
    expect(parseKandevReference(href)).toBeNull();
  });
});
