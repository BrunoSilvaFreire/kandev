"use client";

import { Badge } from "@kandev/ui/badge";
import type { TaskPlanRevision } from "@/lib/types/http";
import { formatPreciseTime } from "@/lib/utils";
import { useArtifactProvenance } from "@/hooks/domains/task/use-artifact-provenance";
import { useTranslation } from "react-i18next";

function displayAuthor(
  revision: TaskPlanRevision,
  provenance: ReturnType<typeof useArtifactProvenance>,
  t: (key: string) => string,
): string {
  const author = provenance.resolveAuthor(
    revision.author_kind,
    revision.author_name,
    revision.author_session_id,
  );
  if (revision.author_kind === "user") return t("common:you");
  return author.authorLabel || t("task:artifactAuthorAgent");
}

export function ComparisonSelectionHeader({
  before,
  after,
  afterIsCurrent,
  olderOptions,
  provenance,
  onSelectBefore,
}: {
  before: TaskPlanRevision;
  after: TaskPlanRevision;
  afterIsCurrent: boolean;
  olderOptions: TaskPlanRevision[];
  provenance: ReturnType<typeof useArtifactProvenance>;
  onSelectBefore: (revisionId: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="grid grid-cols-1 gap-2 rounded-md border border-border bg-muted/20 p-2 text-xs md:grid-cols-2"
      data-testid="plan-revision-diff-selection"
    >
      <div className="min-w-0 space-y-1">
        <label
          htmlFor="plan-diff-older-select"
          className="block font-medium"
          data-testid="plan-diff-older-label"
        >
          {t("task:artifactOlderRevision", { version: before.revision_number })}
        </label>
        <select
          id="plan-diff-older-select"
          value={before.id}
          onChange={(event) => onSelectBefore(event.target.value)}
          className="h-8 min-h-11 w-full cursor-pointer rounded-md border border-border bg-background px-2 text-xs md:min-h-0"
          data-testid="plan-diff-older-select"
        >
          {olderOptions.map((option) => (
            <option key={option.id} value={option.id}>
              {t("task:artifactOlderRevision", { version: option.revision_number })}
            </option>
          ))}
        </select>
        <p className="truncate text-[11px] text-muted-foreground">
          {displayAuthor(before, provenance, t)} · {formatPreciseTime(before.updated_at)}
        </p>
      </div>
      <div className="min-w-0 space-y-1">
        <div className="flex items-center gap-1.5" data-testid="plan-diff-newer-label">
          <span className="font-medium">
            {afterIsCurrent
              ? t("task:artifactCurrentRevision", { version: after.revision_number })
              : t("task:artifactNewerRevision", { version: after.revision_number })}
          </span>
          {afterIsCurrent && (
            <Badge
              variant="secondary"
              className="h-4 px-1.5 text-[10px]"
              data-testid="plan-diff-current-badge"
            >
              {t("task:current")}
            </Badge>
          )}
        </div>
        <p className="truncate text-[11px] text-muted-foreground">
          {displayAuthor(after, provenance, t)} · {formatPreciseTime(after.updated_at)}
        </p>
      </div>
    </div>
  );
}
