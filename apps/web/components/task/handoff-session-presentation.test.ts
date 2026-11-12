import { describe, expect, it } from "vitest";
import { presentTaskSessions } from "./handoff-session-presentation";
import type { TaskSession } from "@/lib/types/http";

function session(id: string, started_at: string, extra: Partial<TaskSession> = {}): TaskSession {
  return { id, task_id: "task", state: "COMPLETED", started_at, ...extra } as TaskSession;
}

describe("presentTaskSessions", () => {
  it("sorts deterministically and labels unnamed sessions from their profile snapshot", () => {
    const result = presentTaskSessions([
      session("b", "2026-01-01T00:00:00.000Z", { agent_profile_snapshot: { name: "Builder" } }),
      session("a", "2026-01-01T00:00:00.000Z", { name: "Named" }),
      session("c", "2026-01-02T00:00:00.000Z"),
    ]);
    expect(result.map(({ session: row, ordinal, label }) => [row.id, ordinal, label])).toEqual([
      ["a", 1, "Named"],
      ["b", 2, expect.stringContaining("Builder")],
      ["c", 3, expect.stringContaining("3")],
    ]);
    expect(result.map((row) => row.label).join(" ")).not.toMatch(/\b[0-9a-f]{8}-[0-9a-f-]{27}\b/i);
  });
});
