"use client";

import { useCallback, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { useAppStore } from "@/components/state-provider";
import { toast } from "@/lib/toast/sonner";
import {
  dismissClarificationInboxBundle,
  restoreClarificationInboxBundle,
  snoozeClarificationInboxBundle,
} from "@/lib/api/domains/clarification-inbox-api";
import type {
  ClarificationInboxBundle,
  ClarificationInboxSnoozeDuration,
} from "@/lib/types/clarification-inbox";
import { runBulk } from "@/lib/needs-you-inbox/bulk-actions";
import { allMatchingSelected } from "@/lib/needs-you-inbox/selection";
import {
  distinctSessionStates,
  distinctTaskIDs,
  type TriageGroup,
  type TriageView,
} from "@/lib/needs-you-inbox/triage-view";
import { useInboxSelection } from "@/hooks/domains/needs-you-inbox/use-inbox-selection";
import { useTriageShortcuts } from "@/hooks/domains/needs-you-inbox/use-triage-shortcuts";
import { useLateClarificationMessage } from "@/hooks/use-late-clarification-message";
import { NeedsYouInboxRow } from "@/components/needs-you-inbox/needs-you-inbox-row";
import { NeedsYouInboxHiddenPanel } from "@/components/needs-you-inbox/needs-you-inbox-hidden-panel";
import { TriageToolbar } from "@/components/needs-you-inbox/triage-toolbar";
import { TriageGroups } from "@/components/needs-you-inbox/triage-groups";
import { TriageBulkBar } from "@/components/needs-you-inbox/triage-bulk-bar";

const DEFAULT_SNOOZE: ClarificationInboxSnoozeDuration = "4h";

export type TriageListProps = {
  bundles: readonly ClarificationInboxBundle[];
  groups: TriageGroup[];
  view: TriageView;
  setView: (view: TriageView) => void;
  hasMore: boolean;
  hiddenCount: number;
  listRevision: number;
};

function TriageRow({
  bundle,
  selected,
  focused,
  onToggleSelected,
}: {
  bundle: ClarificationInboxBundle;
  selected: boolean;
  focused: boolean;
  onToggleSelected: (pendingId: string) => void;
}) {
  const lateAnswer = useLateClarificationMessage(bundle.messages[0]);
  return (
    <NeedsYouInboxRow
      bundle={bundle}
      selected={selected}
      focused={focused}
      onToggleSelected={onToggleSelected}
      onLateAnswer={lateAnswer.send}
      lateAnswerState={lateAnswer.state}
    />
  );
}

function useBulkActions(bumpRefreshTick: () => void) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);

  const undo = useCallback(
    async (ids: string[]) => {
      await runBulk(ids, (id) => restoreClarificationInboxBundle(id));
      bumpRefreshTick();
    },
    [bumpRefreshTick],
  );

  const runAction = useCallback(
    async (ids: readonly string[], action: (id: string) => Promise<void>, successKey: string) => {
      if (ids.length === 0) return;
      setBusy(true);
      const result = await runBulk(ids, action);
      setBusy(false);
      // The selection is not rewritten here: the refresh prunes hidden rows,
      // and a failed row stays selected. Resetting it would drop unrelated
      // selections when a single-row shortcut (e/s) fails.
      if (result.succeeded.length > 0) {
        toast(t(successKey, { count: result.succeeded.length }), {
          action: { label: t("needsYouInbox:undo"), onClick: () => void undo(result.succeeded) },
        });
      }
      if (result.failed.length > 0) {
        toast.error(t("needsYouInbox:bulkPartialFailure", { count: result.failed.length }));
      }
      bumpRefreshTick();
    },
    [bumpRefreshTick, t, undo],
  );

  const dismiss = useCallback(
    (ids: readonly string[]) =>
      void runAction(
        ids,
        (id) => dismissClarificationInboxBundle(id),
        "needsYouInbox:bulkDismissed",
      ),
    [runAction],
  );
  const snooze = useCallback(
    (ids: readonly string[], duration: ClarificationInboxSnoozeDuration) =>
      void runAction(
        ids,
        (id) => snoozeClarificationInboxBundle(id, duration),
        "needsYouInbox:bulkSnoozed",
      ),
    [runAction],
  );

  return { busy, dismiss, snooze };
}

/**
 * The Needs-you tab body: toolbar, optional bulk bar, and the grouped rows.
 * Owns selection, bulk actions with undo, and the row keyboard shortcuts.
 */
export function TriageList({
  bundles,
  groups,
  view,
  setView,
  hasMore,
  hiddenCount,
  listRevision,
}: TriageListProps) {
  const { t } = useTranslation();
  const bumpRefreshTick = useAppStore((s) => s.bumpNeedsYouInboxRefreshTick);
  const [collapsedKeys, setCollapsedKeys] = useState<readonly string[]>([]);
  const visibleIds = useMemo(
    () => groups.flatMap((group) => group.items.map((item) => item.pending_id)),
    [groups],
  );
  // Shortcut focus skips rows inside a collapsed group: those rows are not
  // rendered, so j/k and e/s must not land on them.
  const focusableIds = useMemo(
    () =>
      groups
        .filter((group) => !collapsedKeys.includes(group.key))
        .flatMap((group) => group.items.map((item) => item.pending_id)),
    [groups, collapsedKeys],
  );
  const selection = useInboxSelection(visibleIds);
  const selectedSet = useMemo(() => new Set(selection.selected), [selection.selected]);
  const allSelected = allMatchingSelected(selection.selected, visibleIds);
  const bulk = useBulkActions(bumpRefreshTick);

  const handleCollapsedChange = useCallback((groupKey: string, collapsed: boolean) => {
    setCollapsedKeys((previous) =>
      collapsed
        ? [...new Set([...previous, groupKey])]
        : previous.filter((key) => key !== groupKey),
    );
  }, []);

  const toggleSelect = useCallback((pendingId: string) => selection.toggle(pendingId), [selection]);
  const dismissOne = useCallback((pendingId: string) => bulk.dismiss([pendingId]), [bulk]);
  const snoozeOne = useCallback(
    (pendingId: string) => bulk.snooze([pendingId], DEFAULT_SNOOZE),
    [bulk],
  );
  const { focusedId } = useTriageShortcuts(focusableIds, {
    onToggleSelect: toggleSelect,
    onDismiss: dismissOne,
    onSnooze: snoozeOne,
  });

  const handleSelectAll = useCallback(() => {
    if (allSelected) selection.clear();
    else selection.selectAll(visibleIds);
  }, [allSelected, selection, visibleIds]);

  const tasks = useMemo(() => distinctTaskIDs(bundles), [bundles]);
  const sessionStates = useMemo(() => distinctSessionStates(bundles), [bundles]);

  return (
    <div className="space-y-3">
      <TriageToolbar
        scope="needs-you"
        view={view}
        onChange={setView}
        tasks={tasks}
        sessionStates={sessionStates}
        limited={hasMore}
      />
      {selection.selected.length > 0 && (
        <TriageBulkBar
          count={selection.selected.length}
          allSelected={allSelected}
          busy={bulk.busy}
          onSelectAll={handleSelectAll}
          onClear={selection.clear}
          onDismiss={() => bulk.dismiss(selection.selected)}
          onSnooze={(duration) => bulk.snooze(selection.selected, duration)}
        />
      )}
      <TriageGroups
        groups={groups}
        onCollapsedChange={handleCollapsedChange}
        renderRow={(bundle) => (
          <TriageRow
            key={bundle.pending_id}
            bundle={bundle}
            selected={selectedSet.has(bundle.pending_id)}
            focused={focusedId === bundle.pending_id}
            onToggleSelected={toggleSelect}
          />
        )}
        emptyState={
          <p className="text-sm text-muted-foreground" data-testid="needs-you-triage-no-matches">
            {t("needsYouInbox:triageNoMatches")}
          </p>
        }
      />
      {hiddenCount > 0 && (
        <NeedsYouInboxHiddenPanel hiddenCount={hiddenCount} listRevision={listRevision} />
      )}
    </div>
  );
}
