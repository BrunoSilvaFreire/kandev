// Selection state for the Needs-you Inbox bulk actions (REQ-TASKS-MCPOPS-007.4).
// Selection is keyed by pending_id and pruned whenever a row leaves the list.
export type SelectionState = { selected: string[] };

export type SelectionAction =
  | { type: "toggle"; pendingId: string }
  | { type: "selectAll"; pendingIds: readonly string[] }
  | { type: "set"; pendingIds: readonly string[] }
  | { type: "clear" }
  | { type: "prune"; visibleIds: readonly string[] };

export const emptySelection: SelectionState = { selected: [] };

// pruneSelection keeps only the selected ids that are still visible, preserving
// the previous order so a reconcile does not reshuffle the select-all state.
export function pruneSelection(
  selected: readonly string[],
  visibleIds: readonly string[],
): string[] {
  const visible = new Set(visibleIds);
  return selected.filter((id) => visible.has(id));
}

export function selectionReducer(state: SelectionState, action: SelectionAction): SelectionState {
  switch (action.type) {
    case "toggle": {
      const selected = state.selected.includes(action.pendingId)
        ? state.selected.filter((id) => id !== action.pendingId)
        : [...state.selected, action.pendingId];
      return { selected };
    }
    case "selectAll":
      return { selected: [...new Set(action.pendingIds)] };
    case "set":
      return { selected: [...new Set(action.pendingIds)] };
    case "clear":
      return emptySelection;
    case "prune": {
      const selected = pruneSelection(state.selected, action.visibleIds);
      return selected.length === state.selected.length ? state : { selected };
    }
    default:
      return state;
  }
}

export function selectionCount(state: SelectionState): number {
  return state.selected.length;
}

// allMatchingSelected reports whether every visible row is already selected, so
// the select-all affordance can render as "clear all".
export function allMatchingSelected(
  selected: readonly string[],
  visibleIds: readonly string[],
): boolean {
  if (visibleIds.length === 0) return false;
  const chosen = new Set(selected);
  return visibleIds.every((id) => chosen.has(id));
}
