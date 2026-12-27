"use client";

import type { MouseEvent } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@kandev/ui/badge";
import { formatRelativeTime } from "@/lib/i18n/formats";
import type { ArtifactStatus } from "@/lib/task-artifact-discovery";
import { useArtifactSourceNavigation } from "@/hooks/domains/task/use-artifact-source-navigation";

const STATUS_KEY: Record<ArtifactStatus, string> = {
  current: "task:artifactStatusCurrent",
  superseded: "task:artifactStatusSuperseded",
  unversioned: "task:artifactStatusUnversioned",
};

const STATUS_VARIANT: Record<ArtifactStatus, "secondary" | "outline" | "destructive"> = {
  current: "secondary",
  superseded: "outline",
  unversioned: "outline",
};

export function ArtifactTypeBadge({ label }: { label: string }) {
  if (!label) return null;
  return (
    <Badge
      variant="outline"
      className="h-5 max-w-full truncate px-1.5 text-[10px]"
      data-testid="artifact-type-badge"
    >
      {label}
    </Badge>
  );
}

export function ArtifactStatusBadge({ status }: { status: ArtifactStatus }) {
  const { t } = useTranslation();
  return (
    <Badge
      variant={STATUS_VARIANT[status]}
      className="h-5 px-1.5 text-[10px]"
      data-testid="artifact-status-badge"
      data-status={status}
    >
      {t(STATUS_KEY[status])}
    </Badge>
  );
}

export function ArtifactAuthorBadge({
  label,
  testId = "artifact-author-badge",
}: {
  label: string;
  testId?: string;
}) {
  return (
    <Badge
      variant="secondary"
      className="h-5 max-w-full truncate px-1.5 text-[10px]"
      data-testid={testId}
    >
      {label}
    </Badge>
  );
}

export function ArtifactTimestamps({
  createdAt,
  updatedAt,
}: {
  createdAt: string;
  updatedAt: string;
}) {
  const { t } = useTranslation();
  const created = formatRelativeTime(createdAt);
  const updated = formatRelativeTime(updatedAt);
  return (
    <span className="text-[11px] text-muted-foreground" data-testid="artifact-timestamps">
      {t("task:artifactCreatedUpdated", { created, updated })}
    </span>
  );
}

export function ArtifactSourceAction({
  href,
  label,
  testId = "artifact-source-action",
  artifactTaskId = null,
  sourceTaskId = null,
  sourceSessionId = null,
  documentKey = null,
  revisionId = null,
  revisionNumber = null,
}: {
  href: string | null;
  label: string;
  testId?: string;
  artifactTaskId?: string | null;
  sourceTaskId?: string | null;
  sourceSessionId?: string | null;
  documentKey?: string | null;
  revisionId?: string | null;
  revisionNumber?: number | null;
}) {
  const { t } = useTranslation();
  const openSource = useArtifactSourceNavigation();
  if (!href) {
    return (
      <span className="text-xs text-muted-foreground" data-testid={testId}>
        {label}
      </span>
    );
  }
  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    event.stopPropagation();
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return;
    }
    event.preventDefault();
    openSource({
      href,
      label,
      artifactTaskId,
      sourceTaskId,
      sourceSessionId,
      documentKey,
      revisionId,
      revisionNumber,
    });
  };
  return (
    <a
      href={href}
      className="inline-flex min-h-11 cursor-pointer items-center text-xs text-primary underline-offset-2 hover:underline md:min-h-0"
      onClick={handleClick}
      aria-label={t("task:artifactOpenSourceSession", { name: label })}
      data-testid={testId}
    >
      {label}
    </a>
  );
}
