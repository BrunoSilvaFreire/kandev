"use client";

import { useTranslation } from "react-i18next";
import { useMemo, useState } from "react";
import { Button } from "@kandev/ui/button";
import type { InboxHistoryBundle } from "@/lib/types/inbox-history";
import { InboxHistoryRow } from "./inbox-history-row";
import { TriageToolbar } from "@/components/needs-you-inbox/triage-toolbar";
import { defaultTriageView } from "@/lib/needs-you-inbox/triage-view";
import { applyLoadedPageView } from "@/lib/needs-you-inbox/loaded-page-view";

export function InboxHistoryList({
  bundles,
  hasMore,
  isLoadingMore,
  loadMoreError,
  onLoadMore,
}: {
  bundles: readonly InboxHistoryBundle[];
  hasMore: boolean;
  isLoadingMore: boolean;
  loadMoreError: boolean;
  onLoadMore: () => void;
}) {
  const { t } = useTranslation();
  const [view, setView] = useState(defaultTriageView);
  const tasks = useMemo(() => {
    const titles = new Map(bundles.map((bundle) => [bundle.task_id, bundle.task_title]));
    return [...titles].map(([id, title]) => ({ id, title: title || id }));
  }, [bundles]);
  const groups = useMemo(
    () =>
      applyLoadedPageView(
        bundles,
        view,
        Date.now(),
        (bundle) =>
          `${bundle.task_title} ${bundle.messages.map((message) => message.content).join(" ")}`,
      ),
    [bundles, view],
  );
  const visibleCount = groups.reduce((count, group) => count + group.items.length, 0);
  return (
    <>
      <TriageToolbar
        view={view}
        onChange={setView}
        tasks={tasks}
        sessionStates={[]}
        limited={false}
        scope="history"
      />
      <div className="overflow-hidden rounded-lg border border-border divide-y divide-border">
        {groups.map((group) => (
          <div key={group.key}>
            {group.label && (
              <h3 className="bg-muted/40 px-3 py-2 text-xs font-medium text-muted-foreground">
                {group.label}
              </h3>
            )}
            {group.items.map((bundle) => (
              <InboxHistoryRow key={bundle.pending_id} bundle={bundle} />
            ))}
          </div>
        ))}
      </div>
      {visibleCount === 0 && bundles.length > 0 && (
        <p className="text-sm text-muted-foreground" data-testid="inbox-history-no-matches">
          {t("inboxHistory:noMatches")}
        </p>
      )}
      {hasMore && (
        <div className="flex flex-col items-start gap-2 pt-2">
          <p className="text-xs text-muted-foreground" data-testid="inbox-history-truncated">
            {t("inboxHistory:truncatedNotice")}
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
            onClick={onLoadMore}
            disabled={isLoadingMore}
            aria-busy={isLoadingMore}
            data-testid="inbox-history-load-more"
          >
            {isLoadingMore ? t("common:loading") : t("inboxHistory:loadMore")}
          </Button>
          {loadMoreError && (
            <p
              className="text-xs text-destructive"
              role="alert"
              data-testid="inbox-history-load-more-error"
            >
              {t("inboxHistory:loadMoreError")}
            </p>
          )}
        </div>
      )}
    </>
  );
}
