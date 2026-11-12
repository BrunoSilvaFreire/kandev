"use client";

import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@kandev/ui/badge";
import { linkToTask } from "@/lib/links";
import AppLink from "@/components/routing/app-link";
import { useKandevReferenceClick } from "./use-kandev-reference-click";
import { parseKandevReference } from "./parser";

type Props = { href?: string; children?: ReactNode };

/** Turns supported task and session references into internal task links.
 * References without a verified lookup/navigation action stay visibly inert. */
export function KandevReferenceBadge({ href, children }: Props) {
  const { t } = useTranslation(["common", "agents", "task"]);
  const handleReferenceClick = useKandevReferenceClick();
  const ref = parseKandevReference(href);
  if (!ref) {
    return (
      <Badge variant="secondary" aria-disabled="true" title={t("task:referenceUnavailable")}>
        {children ?? t("task:referenceUnavailable")}
      </Badge>
    );
  }

  const navigable =
    ref.kind === "task" ||
    ref.kind === "session" ||
    ref.kind === "message" ||
    ref.kind === "document";
  const label = children ?? t(ref.kind === "session" ? "agents:sessionUnavailable" : "common:task");
  if (!navigable) {
    return (
      <Badge variant="secondary" aria-disabled="true" title={t("common:taskUnavailable")}>
        {label}
      </Badge>
    );
  }
  if (ref.kind === "message" || ref.kind === "document") {
    return (
      <AppLink href={href ?? "#"} onClick={handleReferenceClick}>
        <Badge variant="secondary" className="cursor-pointer">
          {label}
        </Badge>
      </AppLink>
    );
  }
  const sessionId = ref.kind === "session" ? ref.sessionId : undefined;
  return (
    <AppLink href={linkToTask(ref.taskId, sessionId ? { sessionId } : undefined)}>
      <Badge variant="secondary" className="cursor-pointer">
        {label}
      </Badge>
    </AppLink>
  );
}
