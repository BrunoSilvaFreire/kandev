"use client";

import { useCallback, useEffect, useReducer } from "react";
import { emptySelection, selectionReducer } from "@/lib/needs-you-inbox/selection";

/**
 * Owns the Needs-you Inbox selection. The selection is pruned to the currently
 * visible rows on every change, so a row that leaves the filter drops out
 * automatically.
 */
export function useInboxSelection(visibleIds: readonly string[]) {
  const [state, dispatch] = useReducer(selectionReducer, emptySelection);

  useEffect(() => {
    dispatch({ type: "prune", visibleIds });
  }, [visibleIds]);

  const toggle = useCallback((pendingId: string) => dispatch({ type: "toggle", pendingId }), []);
  const selectAll = useCallback(
    (pendingIds: readonly string[]) => dispatch({ type: "selectAll", pendingIds }),
    [],
  );
  const setSelected = useCallback(
    (pendingIds: readonly string[]) => dispatch({ type: "set", pendingIds }),
    [],
  );
  const clear = useCallback(() => dispatch({ type: "clear" }), []);

  return { selected: state.selected, toggle, selectAll, setSelected, clear };
}
