import { describe, expect, it, vi } from "vitest";
import { runBulk } from "./bulk-actions";

describe("runBulk", () => {
  it("applies the action to every id", async () => {
    const seen: string[] = [];
    const result = await runBulk(["a", "b", "c"], async (id) => {
      seen.push(id);
    });
    expect(seen.sort()).toEqual(["a", "b", "c"]);
    expect(result.succeeded.sort()).toEqual(["a", "b", "c"]);
    expect(result.failed).toEqual([]);
  });

  it("continues after a failure and attributes it", async () => {
    const result = await runBulk(["a", "b", "c"], async (id) => {
      if (id === "b") throw new Error("boom");
    });
    expect(result.succeeded.sort()).toEqual(["a", "c"]);
    expect(result.failed).toEqual(["b"]);
  });

  it("never exceeds the concurrency bound", async () => {
    let active = 0;
    let peak = 0;
    const ids = Array.from({ length: 12 }, (_, index) => `id-${index}`);
    await runBulk(
      ids,
      async () => {
        active += 1;
        peak = Math.max(peak, active);
        await new Promise((resolve) => setTimeout(resolve, 1));
        active -= 1;
      },
      3,
    );
    expect(peak).toBeLessThanOrEqual(3);
  });

  it("runs with a single worker when concurrency is one", async () => {
    const order: string[] = [];
    await runBulk(
      ["a", "b"],
      async (id) => {
        order.push(id);
      },
      1,
    );
    expect(order).toEqual(["a", "b"]);
  });

  it("is a no-op for an empty list", async () => {
    const action = vi.fn();
    const result = await runBulk([], action);
    expect(action).not.toHaveBeenCalled();
    expect(result).toEqual({ succeeded: [], failed: [] });
  });
});
