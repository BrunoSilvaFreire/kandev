import { describe, expect, it } from "vitest";
import {
  allMatchingSelected,
  emptySelection,
  pruneSelection,
  selectionCount,
  selectionReducer,
  type SelectionState,
} from "./selection";

describe("selectionReducer", () => {
  it("toggles a pending id on and off", () => {
    let state = selectionReducer(emptySelection, { type: "toggle", pendingId: "p1" });
    expect(state.selected).toEqual(["p1"]);
    state = selectionReducer(state, { type: "toggle", pendingId: "p1" });
    expect(state.selected).toEqual([]);
  });

  it("selects all matching ids without duplicates", () => {
    const state = selectionReducer(emptySelection, {
      type: "selectAll",
      pendingIds: ["p1", "p2", "p1"],
    });
    expect(state.selected).toEqual(["p1", "p2"]);
  });

  it("clears the selection", () => {
    const state = selectionReducer({ selected: ["p1"] }, { type: "clear" });
    expect(state).toEqual(emptySelection);
  });

  it("prunes ids that left the list and preserves order", () => {
    const state: SelectionState = { selected: ["p1", "p2", "p3"] };
    const pruned = selectionReducer(state, { type: "prune", visibleIds: ["p3", "p1"] });
    expect(pruned.selected).toEqual(["p1", "p3"]);
  });
});

describe("pruneSelection", () => {
  it("keeps only visible ids", () => {
    expect(pruneSelection(["a", "b"], ["b", "c"])).toEqual(["b"]);
  });
});

describe("allMatchingSelected", () => {
  it("is true only when every visible row is selected", () => {
    expect(allMatchingSelected(["a", "b"], ["a", "b"])).toBe(true);
    expect(allMatchingSelected(["a"], ["a", "b"])).toBe(false);
    expect(allMatchingSelected(["a"], [])).toBe(false);
  });
});

describe("selectionCount", () => {
  it("counts the selected ids", () => {
    expect(selectionCount({ selected: ["a", "b"] })).toBe(2);
  });
});
