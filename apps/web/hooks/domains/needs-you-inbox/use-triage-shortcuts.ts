"use client";

import { useEffect, useRef, useState } from "react";
import { resolveTriageShortcut } from "@/lib/needs-you-inbox/shortcuts";

function clamp(index: number, length: number): number {
  if (length <= 0) return 0;
  return Math.max(0, Math.min(index, length - 1));
}

// An open Radix dialog, alertdialog, menu, or sheet owns the keyboard, so the
// row shortcuts must stand down while one is present.
function overlayOpen(): boolean {
  if (typeof document === "undefined") return false;
  return (
    document.querySelector('[role="dialog"][data-state="open"]') !== null ||
    document.querySelector('[role="alertdialog"][data-state="open"]') !== null ||
    document.querySelector('[role="menu"][data-state="open"]') !== null
  );
}

function clickRowToggle(pendingId: string): void {
  if (typeof document === "undefined") return;
  const row = document.querySelector(
    `[data-testid="needs-you-inbox-row"][data-pending-id="${pendingId}"]`,
  );
  const toggle = row?.querySelector('[data-testid="needs-you-inbox-row-toggle"]');
  if (toggle instanceof HTMLElement) toggle.click();
}

function focusSearch(): void {
  if (typeof document === "undefined") return;
  const input = document.querySelector('[data-testid="needs-you-triage-search"]');
  if (input instanceof HTMLElement) input.focus();
}

export type TriageShortcutCallbacks = {
  onToggleSelect: (pendingId: string) => void;
  onDismiss: (pendingId: string) => void;
  onSnooze: (pendingId: string) => void;
};

/**
 * Row keyboard shortcuts for the Needs-you Inbox (REQ-TASKS-MCPOPS-007.5).
 * j/k move the focused row, x toggles selection, Enter expands, e dismisses,
 * s snoozes, and / focuses search. Every shortcut is suppressed while the user
 * types in a field or an overlay is open, via resolveTriageShortcut.
 */
export function useTriageShortcuts(
  visibleIds: readonly string[],
  callbacks: TriageShortcutCallbacks,
): { focusedId: string | null } {
  const [focusIndex, setFocusIndex] = useState(0);
  const focusIndexRef = useRef(focusIndex);
  const visibleIdsRef = useRef(visibleIds);
  focusIndexRef.current = focusIndex;
  visibleIdsRef.current = visibleIds;
  const callbacksRef = useRef(callbacks);
  callbacksRef.current = callbacks;

  useEffect(() => {
    setFocusIndex((index) => clamp(index, visibleIds.length));
  }, [visibleIds.length]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      const shortcut = resolveTriageShortcut(event, overlayOpen());
      if (!shortcut) return;
      const ids = visibleIdsRef.current;
      const pendingId = ids[clamp(focusIndexRef.current, ids.length)];
      const handlers = callbacksRef.current;
      switch (shortcut) {
        case "next":
          event.preventDefault();
          setFocusIndex(clamp(focusIndexRef.current + 1, ids.length));
          break;
        case "previous":
          event.preventDefault();
          setFocusIndex(clamp(focusIndexRef.current - 1, ids.length));
          break;
        case "toggleSelect":
          if (pendingId) {
            event.preventDefault();
            handlers.onToggleSelect(pendingId);
          }
          break;
        case "expand":
          if (pendingId) {
            event.preventDefault();
            clickRowToggle(pendingId);
          }
          break;
        case "dismiss":
          if (pendingId) {
            event.preventDefault();
            handlers.onDismiss(pendingId);
          }
          break;
        case "snooze":
          if (pendingId) {
            event.preventDefault();
            handlers.onSnooze(pendingId);
          }
          break;
        case "search":
          event.preventDefault();
          focusSearch();
          break;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  return { focusedId: visibleIds[clamp(focusIndex, visibleIds.length)] ?? null };
}
