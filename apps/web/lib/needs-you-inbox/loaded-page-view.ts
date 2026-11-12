import type { TriageView } from "./triage-view";
import { parseStrictRfc3339Timestamp } from "@/lib/utils/strict-timestamp";

export type LoadedInboxItem = {
  task_id: string;
  title?: string;
  task_title?: string;
  created_at?: string;
  failure_instant?: string;
  kind?: string;
};

export type LoadedInboxGroup<T> = { key: string; label: string | null; items: T[] };

function timestamp(item: LoadedInboxItem): number {
  const value = parseStrictRfc3339Timestamp(item.created_at ?? item.failure_instant);
  return value === null ? 0 : Number(value / BigInt(1_000_000));
}

export function applyLoadedPageView<T extends LoadedInboxItem>(
  items: readonly T[],
  view: TriageView,
  now: number,
  searchText: (item: T) => string,
): LoadedInboxGroup<T>[] {
  const ageWindows = { "1h": 3_600_000, "24h": 86_400_000, "7d": 604_800_000 };
  const ageWindow = view.age === "all" ? null : ageWindows[view.age];
  const query = view.query.trim().toLocaleLowerCase();
  const filtered = items.filter((item) => {
    if (view.taskId && item.task_id !== view.taskId) return false;
    if (ageWindow !== null && now - timestamp(item) > ageWindow) return false;
    return !query || searchText(item).toLocaleLowerCase().includes(query);
  });
  filtered.sort((a, b) => {
    if (view.sort === "priority") return 0;
    if (view.sort === "task") {
      const byTask = (a.task_title ?? a.title ?? a.task_id).localeCompare(
        b.task_title ?? b.title ?? b.task_id,
      );
      if (byTask) return byTask;
    }
    const delta = timestamp(b) - timestamp(a);
    return view.sort === "oldest" ? -delta : delta;
  });
  const groups = new Map<string, LoadedInboxGroup<T>>();
  for (const item of filtered) {
    let key = "all";
    let label: string | null = null;
    if (view.groupBy === "task") {
      key = item.task_id;
      label = item.task_title ?? item.title ?? item.task_id;
    } else if (view.groupBy === "kind") {
      key = item.kind ?? "unknown";
      label = key;
    } else if (view.groupBy === "day") {
      key = new Date(timestamp(item)).toISOString().slice(0, 10);
      label = key;
    }
    const group = groups.get(key);
    if (group) group.items.push(item);
    else groups.set(key, { key, label, items: [item] });
  }
  return [...groups.values()];
}
