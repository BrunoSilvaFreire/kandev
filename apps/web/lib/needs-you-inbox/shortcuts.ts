// Keyboard-shortcut resolution for the Needs-you Inbox (REQ-TASKS-MCPOPS-007.5).
// The guard is the testable part: a shortcut must not fire while the user is
// typing in a field, holding a modifier, or while an overlay owns the screen.
export type TriageShortcut =
  | "next"
  | "previous"
  | "toggleSelect"
  | "expand"
  | "dismiss"
  | "snooze"
  | "search";

const KEY_SHORTCUTS: Record<string, TriageShortcut> = {
  j: "next",
  k: "previous",
  x: "toggleSelect",
  Enter: "expand",
  e: "dismiss",
  s: "snooze",
  "/": "search",
};

export type ShortcutEventLike = {
  key: string;
  target: EventTarget | null;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
  repeat?: boolean;
};

export function isEditableElement(target: EventTarget | null): boolean {
  if (!target || typeof target !== "object") return false;
  const element = target as {
    tagName?: string;
    isContentEditable?: boolean;
    closest?: (selector: string) => unknown;
  };
  const tag = element.tagName?.toLowerCase();
  if (tag === "input" || tag === "textarea" || tag === "select") return true;
  if (element.isContentEditable) return true;
  if (typeof element.closest === "function") {
    return element.closest("[contenteditable='true'], [role='textbox']") !== null;
  }
  return false;
}

// resolveTriageShortcut returns the shortcut for the event, or null when the
// event must be ignored. overlayOpen is the caller's own "a dialog, sheet, menu,
// or command palette is open" signal.
export function resolveTriageShortcut(
  event: ShortcutEventLike,
  overlayOpen: boolean,
): TriageShortcut | null {
  if (overlayOpen) return null;
  if (event.metaKey || event.ctrlKey || event.altKey) return null;
  if (event.repeat) return null;
  if (isEditableElement(event.target)) return null;
  return KEY_SHORTCUTS[event.key] ?? null;
}
