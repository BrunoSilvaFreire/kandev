// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: only unconfirmed constraints offer Confirm, and a refused change
// is shown to the user.

import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { TaskContractConstraints } from "./task-contract-constraints";

const api = vi.hoisted(() => ({ get: vi.fn(), change: vi.fn() }));
vi.mock("@/lib/api/domains/task-document-api", () => ({
  getTaskContract: api.get,
  changeTaskContractConstraint: api.change,
}));

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const view = {
  revision: 2,
  constraints: [
    { id: "c1", text: "Do not push", origin_state: "verified" },
    { id: "c2", text: "No tests", origin_state: "origin_unverified" },
  ],
};

describe("TaskContractConstraints", () => {
  it("confirms an unverified constraint against the revision shown", async () => {
    api.get.mockResolvedValue(view);
    api.change.mockResolvedValue({
      revision: 3,
      constraints: [
        view.constraints[0],
        { ...view.constraints[1], origin_state: "confirmed_by_user" },
      ],
    });
    const onChanged = vi.fn();
    render(<TaskContractConstraints taskId="t1" revision={2} onChanged={onChanged} />);
    await screen.findByText("No tests");
    const confirm = screen.getAllByRole("button", { name: "Confirm" });
    expect(confirm).toHaveLength(1);
    fireEvent.click(confirm[0]);
    await waitFor(() => expect(onChanged).toHaveBeenCalled());
    expect(api.change).toHaveBeenCalledWith({
      taskId: "t1",
      constraintId: "c2",
      action: "confirm",
      expectedRevision: 2,
    });
    expect(screen.queryByRole("button", { name: "Confirm" })).toBeNull();
  });

  it("reports a refused change", async () => {
    api.get.mockResolvedValue(view);
    api.change.mockRejectedValue(new Error("contract_conflict"));
    render(<TaskContractConstraints taskId="t1" revision={2} onChanged={vi.fn()} />);
    await screen.findByText("Do not push");
    fireEvent.click(screen.getAllByRole("button", { name: "Remove" })[0]);
    expect(await screen.findByRole("alert")).toBeTruthy();
  });
});
