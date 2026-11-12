"use client";

import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { IconChevronDown, IconChevronRight } from "@tabler/icons-react";
import { Badge } from "@kandev/ui/badge";
import type { ClarificationInboxBundle } from "@/lib/types/clarification-inbox";
import type { TriageGroup } from "@/lib/needs-you-inbox/triage-view";

function groupLabel(group: TriageGroup, t: (key: string) => string): string | null {
  if (group.label === null) return null;
  if (group.labelKind === "kind") {
    return t(
      group.label === "approval"
        ? "needsYouInbox:triageKindApproval"
        : "needsYouInbox:triageKindQuestion",
    );
  }
  return group.label;
}

function TriageGroupSection({
  group,
  renderRow,
  onCollapsedChange,
}: {
  group: TriageGroup;
  renderRow: (bundle: ClarificationInboxBundle) => ReactNode;
  onCollapsedChange?: (groupKey: string, collapsed: boolean) => void;
}) {
  const { t } = useTranslation();
  const [collapsed, setCollapsed] = useState(false);
  const label = groupLabel(group, t);

  const handleToggle = () => {
    const next = !collapsed;
    setCollapsed(next);
    onCollapsedChange?.(group.key, next);
  };

  return (
    <section data-testid="needs-you-triage-group" data-group-key={group.key}>
      {label !== null && (
        <button
          type="button"
          onClick={handleToggle}
          aria-expanded={!collapsed}
          className="flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-accent/50 max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
          data-testid="needs-you-triage-group-toggle"
        >
          {collapsed ? (
            <IconChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
          ) : (
            <IconChevronDown className="h-4 w-4 shrink-0 text-muted-foreground" />
          )}
          <span className="min-w-0 flex-1 truncate text-sm font-medium">{label}</span>
          <Badge variant="secondary" data-testid="needs-you-triage-group-count">
            {group.items.length}
          </Badge>
        </button>
      )}
      {!collapsed && (
        <div className="overflow-hidden rounded-lg border border-border divide-y divide-border">
          {group.items.map(renderRow)}
        </div>
      )}
    </section>
  );
}

/**
 * Renders the ordered, grouped triage projection. A single unlabelled group
 * renders as a plain list; labelled groups are collapsible with per-group
 * counts. An empty projection renders the caller's "no rows match" state.
 */
export function TriageGroups({
  groups,
  renderRow,
  emptyState,
  onCollapsedChange,
}: {
  groups: TriageGroup[];
  renderRow: (bundle: ClarificationInboxBundle) => ReactNode;
  emptyState: ReactNode;
  onCollapsedChange?: (groupKey: string, collapsed: boolean) => void;
}) {
  if (groups.length === 0 || (groups.length === 1 && groups[0].items.length === 0)) {
    return <>{emptyState}</>;
  }
  return (
    <div className="space-y-3" data-testid="needs-you-triage-groups">
      {groups.map((group) => (
        <TriageGroupSection
          key={group.key}
          group={group}
          renderRow={renderRow}
          onCollapsedChange={onCollapsedChange}
        />
      ))}
    </div>
  );
}
