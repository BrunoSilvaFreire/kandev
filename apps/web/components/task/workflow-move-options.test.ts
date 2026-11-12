import { describe, expect, it } from "vitest";
import {
  EMPTY_MOVE_OPTIONS_DRAFT,
  MOVE_RECIPIENT_NEW_SESSION,
  workflowMoveOptionsPayload,
} from "./workflow-move-options";

describe("workflowMoveOptionsPayload", () => {
  it("trims instructions and omits empty overrides", () => {
    expect(
      workflowMoveOptionsPayload({
        ...EMPTY_MOVE_OPTIONS_DRAFT,
        instructions: "  create the PR ready for review  ",
      }),
    ).toEqual({ instructions: "create the PR ready for review" });
  });

  it("returns undefined for a destination-only move", () => {
    expect(workflowMoveOptionsPayload({ ...EMPTY_MOVE_OPTIONS_DRAFT })).toBeUndefined();
  });

  it("emits skip_step_prompt and drops instructions and handoff when auto-start is off", () => {
    expect(
      workflowMoveOptionsPayload({
        ...EMPTY_MOVE_OPTIONS_DRAFT,
        autoStart: false,
        instructions: "ignored",
        handoffEnabled: true,
      }),
    ).toEqual({ skip_step_prompt: true });
  });

  it("emits the recipient and handoff overrides", () => {
    expect(
      workflowMoveOptionsPayload({
        ...EMPTY_MOVE_OPTIONS_DRAFT,
        recipient: "session-2",
        handoffEnabled: true,
        handoffAttachedSessionIds: ["session-3"],
        handoffDiscovery: "task",
      }),
    ).toEqual({
      session_id: "session-2",
      handoff: { attached_session_ids: ["session-3"], discovery: "task" },
    });
  });

  it("emits new_session for the forced-fresh-session recipient", () => {
    expect(
      workflowMoveOptionsPayload({
        ...EMPTY_MOVE_OPTIONS_DRAFT,
        recipient: MOVE_RECIPIENT_NEW_SESSION,
      }),
    ).toEqual({ new_session: true });
  });

  it("emits the human coordinator takeover override", () => {
    expect(
      workflowMoveOptionsPayload({
        ...EMPTY_MOVE_OPTIONS_DRAFT,
        forceCoordinator: true,
      }),
    ).toEqual({ override_coordinator: true });
  });
});
