"use client";

import { useTranslation } from "react-i18next";
import { useMemo, useState } from "react";
import { useAppStore } from "@/components/state-provider";
import {
  selectFailedInboxRows,
  selectFailedInboxStatus,
  selectFailedInboxTruncated,
} from "@/lib/state/slices/failed-inbox/selectors";
import { FailedInboxRow } from "./failed-inbox-row";
import { FailedInboxEmptyState } from "./failed-inbox-empty-state";
import { FailedInboxErrorState } from "./failed-inbox-error-state";
import { TriageToolbar } from "./triage-toolbar";
import { defaultTriageView } from "@/lib/needs-you-inbox/triage-view";
import { applyLoadedPageView } from "@/lib/needs-you-inbox/loaded-page-view";

type ViewMode = "error" | "loading" | "empty" | "list";

function resolveViewMode(status: string, rowCount: number): ViewMode {
  if (status === "error") return "error";
  if ((status === "loading" || status === "idle") && rowCount === 0) return "loading";
  if (rowCount === 0) return "empty";
  return "list";
}

export function FailedInboxTabPanel() {
  const { t } = useTranslation();
  const status = useAppStore(selectFailedInboxStatus);
  const rows = useAppStore(selectFailedInboxRows);
  const truncated = useAppStore(selectFailedInboxTruncated);
  const [view, setView] = useState(defaultTriageView);
  const tasks = useMemo(() => rows.map((row) => ({ id: row.task_id, title: row.title })), [rows]);
  const groups = useMemo(
    () => applyLoadedPageView(rows, view, Date.now(), (row) => `${row.title} ${row.reason}`),
    [rows, view],
  );
  const visibleCount = groups.reduce((count, group) => count + group.items.length, 0);

  const viewMode = resolveViewMode(status, rows.length);

  return (
    <div className="space-y-4">
      <TriageToolbar
        view={view}
        onChange={setView}
        tasks={tasks}
        sessionStates={[]}
        limited={false}
        scope="failed"
      />
      {viewMode === "error" && <FailedInboxErrorState />}
      {viewMode === "loading" && (
        <p className="text-sm text-muted-foreground" role="status" aria-live="polite">
          {t("common:loading")}
        </p>
      )}
      {viewMode === "empty" && <FailedInboxEmptyState />}
      {viewMode === "list" && visibleCount === 0 && (
        <p className="text-sm text-muted-foreground" data-testid="failed-inbox-no-matches">
          {t("failedInbox:noMatches")}
        </p>
      )}
      {viewMode === "list" && visibleCount > 0 && (
        <>
          <div className="overflow-hidden rounded-lg border border-border divide-y divide-border">
            {groups.map((group) => (
              <div key={group.key}>
                {group.label && (
                  <h3 className="bg-muted/40 px-3 py-2 text-xs font-medium text-muted-foreground">
                    {group.label}
                  </h3>
                )}
                {group.items.map((row) => (
                  <FailedInboxRow key={row.task_id} row={row} />
                ))}
              </div>
            ))}
          </div>
          {truncated && (
            <p className="text-xs text-muted-foreground" data-testid="failed-inbox-truncated">
              {t("failedInbox:truncatedNotice")}
            </p>
          )}
        </>
      )}
    </div>
  );
}
