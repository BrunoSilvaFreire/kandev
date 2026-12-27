"use client";

import { useEffect, useId, useMemo, useRef, useState, type RefObject } from "react";

import type { TaskDocumentDetail } from "@/lib/types/task-document";

/** Instance-scoped prefix for deterministic task-document heading DOM IDs. */
export function useDocumentHeadingSlugPrefix(): string {
  const instanceId = useId();
  return useMemo(() => `task-doc-${instanceId.replace(/[^a-zA-Z0-9_-]/gu, "")}`, [instanceId]);
}

/** Focus the heading named by a validated section intent after the document renders. */
export function useDocumentSectionHeadingFocus(
  bodyRef: RefObject<HTMLDivElement | null>,
  headingSlug: string | null,
  intentKey: string | null,
  detail: TaskDocumentDetail | null,
): boolean {
  const [sectionUnavailable, setSectionUnavailable] = useState(false);
  const consumedIntentRef = useRef<string | null>(null);
  useEffect(() => {
    if (!intentKey || !headingSlug || !detail) {
      if (!intentKey) setSectionUnavailable(false);
      return;
    }
    if (consumedIntentRef.current === intentKey) return;
    const body = bodyRef.current;
    if (!body) return;
    const target = Array.from(body.querySelectorAll<HTMLElement>("h1,h2,h3,h4,h5,h6")).find(
      (heading) => heading.getAttribute("data-heading-slug") === headingSlug,
    );
    consumedIntentRef.current = intentKey;
    if (target) {
      setSectionUnavailable(false);
      target.scrollIntoView?.({ block: "center" });
      target.focus();
      return;
    }
    setSectionUnavailable(true);
    const scrollContainer = body.parentElement;
    if (scrollContainer) scrollContainer.scrollTop = 0;
  }, [bodyRef, detail, headingSlug, intentKey]);
  return sectionUnavailable;
}
