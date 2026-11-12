"use client";

import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@kandev/ui/dropdown-menu";
import { Spinner } from "@kandev/ui/spinner";
import type { ClarificationInboxSnoozeDuration } from "@/lib/types/clarification-inbox";

const SNOOZE_DURATIONS: ClarificationInboxSnoozeDuration[] = ["1h", "4h", "24h"];

const SNOOZE_LABEL_KEYS: Record<ClarificationInboxSnoozeDuration, string> = {
  "1h": "needsYouInbox:snoozeDuration1h",
  "4h": "needsYouInbox:snoozeDuration4h",
  "24h": "needsYouInbox:snoozeDuration24h",
};

/**
 * The bulk action bar shown while at least one row is selected. Dismiss and
 * snooze reuse the per-row sidecar endpoints; "undo" lives on the resulting
 * toast.
 */
export function TriageBulkBar({
  count,
  allSelected,
  busy,
  onSelectAll,
  onClear,
  onDismiss,
  onSnooze,
}: {
  count: number;
  allSelected: boolean;
  busy: boolean;
  onSelectAll: () => void;
  onClear: () => void;
  onDismiss: () => void;
  onSnooze: (duration: ClarificationInboxSnoozeDuration) => void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-muted/40 px-3 py-2"
      data-testid="needs-you-triage-bulk-bar"
    >
      <span className="text-sm font-medium" data-testid="needs-you-triage-selected-count">
        {t("needsYouInbox:selectedCount", { count })}
      </span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="cursor-pointer"
        disabled={busy}
        onClick={onSelectAll}
        data-testid="needs-you-triage-select-all"
      >
        {allSelected ? t("needsYouInbox:clearSelection") : t("needsYouInbox:selectAllMatching")}
      </Button>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="cursor-pointer"
        disabled={busy}
        onClick={onDismiss}
        data-testid="needs-you-triage-bulk-dismiss"
      >
        {t("needsYouInbox:dismiss")}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="cursor-pointer"
            disabled={busy}
            data-testid="needs-you-triage-bulk-snooze"
          >
            {t("needsYouInbox:snooze")}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start">
          {SNOOZE_DURATIONS.map((duration) => (
            <DropdownMenuItem
              key={duration}
              className="cursor-pointer"
              onSelect={() => onSnooze(duration)}
            >
              {t(SNOOZE_LABEL_KEYS[duration])}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="cursor-pointer"
        disabled={busy}
        onClick={onClear}
        data-testid="needs-you-triage-clear-selection"
      >
        {t("needsYouInbox:clearSelectionShort")}
      </Button>
      {busy && (
        <span className="ml-auto">
          <Spinner aria-hidden className="h-4 w-4" />
        </span>
      )}
      <span className="sr-only" role="status" aria-live="polite">
        {busy ? t("needsYouInbox:bulkWorking") : ""}
      </span>
    </div>
  );
}
