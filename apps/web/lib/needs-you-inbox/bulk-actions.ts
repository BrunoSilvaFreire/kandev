// Bounded-concurrency bulk triage actions (REQ-TASKS-MCPOPS-007.4). Each item
// goes through the existing per-row sidecar endpoint; the result attributes a
// partial failure so the caller can leave failed rows selected.
export type BulkResult = {
  succeeded: string[];
  failed: string[];
};

export const BULK_CONCURRENCY = 4;

// runBulk applies action to every id with at most concurrency in flight. It
// never rejects: a per-item error is recorded in failed so the rest continue.
export async function runBulk(
  ids: readonly string[],
  action: (id: string) => Promise<void>,
  concurrency: number = BULK_CONCURRENCY,
): Promise<BulkResult> {
  const succeeded: string[] = [];
  const failed: string[] = [];
  const limit = Math.max(1, concurrency);
  let cursor = 0;

  async function worker(): Promise<void> {
    while (cursor < ids.length) {
      const index = cursor;
      cursor += 1;
      const id = ids[index];
      try {
        await action(id);
        succeeded.push(id);
      } catch {
        failed.push(id);
      }
    }
  }

  const workers = Array.from({ length: Math.min(limit, ids.length) }, () => worker());
  await Promise.all(workers);
  return { succeeded, failed };
}
