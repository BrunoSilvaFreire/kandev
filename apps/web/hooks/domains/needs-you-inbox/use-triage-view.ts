"use client";

import { useCallback, useEffect, useState } from "react";
import { loadTriageView, saveTriageView, type TriageView } from "@/lib/needs-you-inbox/triage-view";

/**
 * Owns the Needs-you tab's triage view: seeded from the per-workspace stored
 * value, reloaded when the workspace changes, and persisted on every change.
 * A storage failure degrades to an in-memory view for the session.
 */
export function useTriageView(workspaceId: string | null) {
  const [view, setViewState] = useState<TriageView>(() => loadTriageView(workspaceId ?? ""));

  useEffect(() => {
    setViewState(loadTriageView(workspaceId ?? ""));
  }, [workspaceId]);

  const setView = useCallback(
    (next: TriageView) => {
      setViewState(next);
      if (workspaceId) saveTriageView(workspaceId, next);
    },
    [workspaceId],
  );

  return { view, setView };
}
