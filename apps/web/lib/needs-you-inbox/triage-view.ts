// Pure Needs-you Inbox triage view model (REQ-TASKS-MCPOPS-007.1 to .3).
// Filtering, sorting, and grouping are all client-side over the bundles already
// loaded; this module has no React or network dependency.
import type { ClarificationInboxBundle } from "@/lib/types/clarification-inbox";

export type TriageKind = "question" | "approval";
export type TriageSort = "priority" | "newest" | "oldest" | "task";
export type TriageGroupBy = "none" | "task" | "kind" | "day";
export type TriageAge = "all" | "1h" | "24h" | "7d";

export type TriageView = {
  kinds: TriageKind[];
  taskId: string | null;
  sessionStates: string[];
  age: TriageAge;
  query: string;
  sort: TriageSort;
  groupBy: TriageGroupBy;
};

export type TriageGroup = {
  key: string;
  label: string | null;
  labelKind: TriageGroupBy;
  items: ClarificationInboxBundle[];
};

const AGE_WINDOWS_MS: Record<Exclude<TriageAge, "all">, number> = {
  "1h": 60 * 60 * 1000,
  "24h": 24 * 60 * 60 * 1000,
  "7d": 7 * 24 * 60 * 60 * 1000,
};

export function defaultTriageView(): TriageView {
  return {
    kinds: ["question", "approval"],
    taskId: null,
    sessionStates: [],
    age: "all",
    query: "",
    sort: "newest",
    groupBy: "none",
  };
}

export function bundleKind(bundle: ClarificationInboxBundle): TriageKind {
  return bundle.approval || bundle.session_resume ? "approval" : "question";
}

function bundleSearchText(bundle: ClarificationInboxBundle): string {
  const parts = [bundle.task_title, bundle.context];
  for (const message of bundle.messages) {
    if (typeof message.content === "string") parts.push(message.content);
  }
  return parts.filter(Boolean).join("\n").toLowerCase();
}

function createdMs(bundle: ClarificationInboxBundle): number {
  const parsed = Date.parse(bundle.created_at);
  return Number.isNaN(parsed) ? 0 : parsed;
}

export function filterTriageBundles(
  bundles: readonly ClarificationInboxBundle[],
  view: TriageView,
  now: number,
): ClarificationInboxBundle[] {
  const query = view.query.trim().toLowerCase();
  const ageMs = view.age === "all" ? null : AGE_WINDOWS_MS[view.age];
  return bundles.filter((bundle) => {
    if (view.kinds.length > 0 && !view.kinds.includes(bundleKind(bundle))) return false;
    if (view.taskId && bundle.task_id !== view.taskId) return false;
    if (view.sessionStates.length > 0 && !view.sessionStates.includes(bundle.session_state)) {
      return false;
    }
    if (ageMs !== null && now - createdMs(bundle) > ageMs) return false;
    if (query && !bundleSearchText(bundle).includes(query)) return false;
    return true;
  });
}

export function sortTriageBundles(
  bundles: readonly ClarificationInboxBundle[],
  sort: TriageSort,
): ClarificationInboxBundle[] {
  const sorted = [...bundles];
  sorted.sort((a, b) => {
    if (sort === "task") {
      const byTitle = (a.task_title || a.task_id).localeCompare(b.task_title || b.task_id);
      if (byTitle !== 0) return byTitle;
      return createdMs(b) - createdMs(a);
    }
    const delta = createdMs(b) - createdMs(a);
    return sort === "oldest" ? -delta : delta;
  });
  return sorted;
}

function dayKey(bundle: ClarificationInboxBundle): string {
  const parsed = Date.parse(bundle.created_at);
  return Number.isNaN(parsed) ? "" : new Date(parsed).toISOString().slice(0, 10);
}

export function groupTriageBundles(
  bundles: readonly ClarificationInboxBundle[],
  groupBy: TriageGroupBy,
): TriageGroup[] {
  if (groupBy === "none") {
    return [{ key: "all", label: null, labelKind: "none", items: [...bundles] }];
  }
  const groups = new Map<string, TriageGroup>();
  for (const bundle of bundles) {
    const { key, label } = groupIdentity(bundle, groupBy);
    const existing = groups.get(key);
    if (existing) {
      existing.items.push(bundle);
      continue;
    }
    groups.set(key, { key, label, labelKind: groupBy, items: [bundle] });
  }
  return [...groups.values()];
}

function groupIdentity(
  bundle: ClarificationInboxBundle,
  groupBy: Exclude<TriageGroupBy, "none">,
): { key: string; label: string | null } {
  if (groupBy === "task") {
    return { key: bundle.task_id, label: bundle.task_title || bundle.task_id };
  }
  if (groupBy === "kind") {
    const kind = bundleKind(bundle);
    return { key: kind, label: kind };
  }
  const day = dayKey(bundle);
  return { key: day, label: day };
}

// applyTriageView is the single ordered projection the UI renders: filter,
// sort, then group, preserving the sort order inside every group.
export function applyTriageView(
  bundles: readonly ClarificationInboxBundle[],
  view: TriageView,
  now: number,
): TriageGroup[] {
  const filtered = filterTriageBundles(bundles, view, now);
  const sorted = sortTriageBundles(filtered, view.sort);
  return groupTriageBundles(sorted, view.groupBy);
}

// distinctTaskIDs returns the task options for the task filter, newest first.
export function distinctTaskIDs(
  bundles: readonly ClarificationInboxBundle[],
): { id: string; title: string }[] {
  const seen = new Map<string, string>();
  for (const bundle of bundles) {
    if (!seen.has(bundle.task_id)) {
      seen.set(bundle.task_id, bundle.task_title || bundle.task_id);
    }
  }
  return [...seen.entries()].map(([id, title]) => ({ id, title }));
}

export function distinctSessionStates(bundles: readonly ClarificationInboxBundle[]): string[] {
  return [...new Set(bundles.map((bundle) => bundle.session_state).filter(Boolean))];
}

// isTriageViewDefault reports whether the view equals the default, so the UI
// can hide the "clear filters" affordance.
export function isTriageViewDefault(
  view: TriageView,
  scope?: "needs-you" | "triage" | "failed" | "history",
): boolean {
  const defaultSort = scope === "triage" ? "priority" : "newest";
  return (
    view.taskId === null &&
    view.sessionStates.length === 0 &&
    view.age === "all" &&
    view.query.trim() === "" &&
    view.sort === defaultSort &&
    view.groupBy === "none" &&
    view.kinds.length === 2
  );
}

const STORAGE_PREFIX = "kandev.needsYouInbox.triageView.";

export function triageViewStorageKey(workspaceId: string): string {
  return `${STORAGE_PREFIX}${workspaceId}`;
}

// parseTriageView coerces an unreadable or partial stored value to the default
// view field by field, so a corrupt entry never blanks the list.
export function parseTriageView(raw: string | null): TriageView {
  const fallback = defaultTriageView();
  if (!raw) return fallback;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return fallback;
  }
  if (typeof parsed !== "object" || parsed === null) return fallback;
  const value = parsed as Record<string, unknown>;
  return {
    kinds: parseKinds(value.kinds, fallback.kinds),
    taskId: typeof value.taskId === "string" && value.taskId ? value.taskId : null,
    sessionStates: parseStringArray(value.sessionStates),
    age: parseEnum(value.age, ["all", "1h", "24h", "7d"], fallback.age),
    query: typeof value.query === "string" ? value.query : "",
    sort: parseEnum(value.sort, ["priority", "newest", "oldest", "task"], fallback.sort),
    groupBy: parseEnum(value.groupBy, ["none", "task", "kind", "day"], fallback.groupBy),
  };
}

function parseKinds(value: unknown, fallback: TriageKind[]): TriageKind[] {
  if (!Array.isArray(value)) return fallback;
  const kinds = value.filter(
    (entry): entry is TriageKind => entry === "question" || entry === "approval",
  );
  return kinds.length > 0 ? [...new Set(kinds)] : fallback;
}

function parseStringArray(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((entry): entry is string => typeof entry === "string" && entry.length > 0);
}

function parseEnum<T extends string>(value: unknown, allowed: readonly T[], fallback: T): T {
  return typeof value === "string" && (allowed as readonly string[]).includes(value)
    ? (value as T)
    : fallback;
}

type StorageLike = Pick<Storage, "getItem" | "setItem">;

function safeStorage(): StorageLike | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

export function loadTriageView(
  workspaceId: string,
  storage: StorageLike | null = safeStorage(),
): TriageView {
  if (!storage || !workspaceId) return defaultTriageView();
  try {
    return parseTriageView(storage.getItem(triageViewStorageKey(workspaceId)));
  } catch {
    return defaultTriageView();
  }
}

export function saveTriageView(
  workspaceId: string,
  view: TriageView,
  storage: StorageLike | null = safeStorage(),
): void {
  if (!storage || !workspaceId) return;
  try {
    storage.setItem(triageViewStorageKey(workspaceId), JSON.stringify(view));
  } catch {
    // A full or disabled storage must never break triage; the in-memory view
    // keeps working for the session.
  }
}
