import { describe, expect, it, beforeEach, afterEach, vi } from "vitest";
import {
  deleteTask,
  moveTask
} from "./kanban-api";

const fetchSpy = vi.fn<typeof fetch>();
const API_BASE_URL = "http://api.test";
const CONFIRMATION_ID = "confirmation-1";
const WORKFLOW_ID = "workflow-1";

beforeEach(() => {
  fetchSpy.mockReset();
  vi.stubGlobal("fetch", fetchSpy);
});

afterEach(() => vi.unstubAllGlobals());

describe("deleteTask", () => {
  it("sends cascade and discard consent independently", async () => {
    fetchSpy.mockResolvedValueOnce(new Response(null, { status: 204 }));

    await deleteTask(
      "task-1",
      {
        cascade: true,
        discardWorktreeChanges: true,
        confirmationId: CONFIRMATION_ID,
      },
      { baseUrl: API_BASE_URL },
    );

    expect(fetchSpy).toHaveBeenCalledOnce();
    const [url, init] = fetchSpy.mock.calls[0];
    expect(url).toBe(
      `${API_BASE_URL}/api/v1/tasks/task-1?cascade=true&discard_worktree_changes=true`,
    );
    expect(init?.method).toBe("DELETE");
    expect(new Headers(init?.headers).get("X-Kandev-Task-Delete-Confirmation")).toBe(
      CONFIRMATION_ID,
    );
  });
});

describe("moveTask completion override", () => {
  it("binds a human override to the selected task move", async () => {
    const taskId = "task-1";
    const workflowId = WORKFLOW_ID;
    const completionStepId = "step-done";
    const overrideReason = "Accepted by the release owner";
    fetchSpy.mockResolvedValueOnce(
      new Response(JSON.stringify({ task: { id: taskId, workflow_step_id: completionStepId } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    await moveTask(
      taskId,
      {
        workflow_id: workflowId,
        workflow_step_id: completionStepId,
        completion_override: { expected_revision: 4, reason: overrideReason },
      },
      { baseUrl: API_BASE_URL },
    );

    expect(fetchSpy.mock.calls[0]).toMatchObject([
      `${API_BASE_URL}/api/v1/tasks/${taskId}/move`,
      {
        method: "POST",
        body: JSON.stringify({
          workflow_id: workflowId,
          workflow_step_id: completionStepId,
          completion_override: { expected_revision: 4, reason: overrideReason },
        }),
      },
    ]);
  });
});

describe("moveTask entry handoff", () => {
  const HANDOFF_TASK_ID = "task-1";
  const HANDOFF_STEP_ID = "step-verify";

  function mockMoveResponse() {
    fetchSpy.mockResolvedValueOnce(
      new Response(JSON.stringify({ task: { id: HANDOFF_TASK_ID } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
  }

  it("keeps the explicit attached/discovery wire shape for an empty handoff", async () => {
    mockMoveResponse();

    await moveTask(
      HANDOFF_TASK_ID,
      {
        workflow_id: WORKFLOW_ID,
        workflow_step_id: HANDOFF_STEP_ID,
        entry_options: { handoff: { attached_session_ids: [], discovery: "none" } },
      },
      { baseUrl: API_BASE_URL },
    );

    const [, init] = fetchSpy.mock.calls[0];
    expect(JSON.parse(String(init?.body))).toEqual({
      workflow_id: WORKFLOW_ID,
      workflow_step_id: HANDOFF_STEP_ID,
      entry_options: { handoff: { attached_session_ids: [], discovery: "none" } },
    });
  });

  it("drops blank attachment ids but keeps the handoff present", async () => {
    mockMoveResponse();

    await moveTask(
      HANDOFF_TASK_ID,
      {
        workflow_id: WORKFLOW_ID,
        workflow_step_id: HANDOFF_STEP_ID,
        entry_options: {
          handoff: { attached_session_ids: ["session-1", "  "], discovery: "task" },
        },
      },
      { baseUrl: API_BASE_URL },
    );

    const [, init] = fetchSpy.mock.calls[0];
    expect(JSON.parse(String(init?.body))).toEqual({
      workflow_id: WORKFLOW_ID,
      workflow_step_id: HANDOFF_STEP_ID,
      entry_options: { handoff: { attached_session_ids: ["session-1"], discovery: "task" } },
    });
  });
});
