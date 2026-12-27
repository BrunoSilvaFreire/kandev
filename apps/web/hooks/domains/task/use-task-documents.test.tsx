import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook, waitFor } from "@testing-library/react";
import {
  getTaskDocument,
  listTaskDocumentCatalog,
  listTaskDocumentRevisions,
  searchTaskDocumentCatalog,
} from "@/lib/api/domains/task-document-api";
import { WebSocketRequestError } from "@/lib/ws/request-error";

const wsMock = vi.hoisted(() => {
  const handlers = new Map<string, Set<(message: { payload: Record<string, unknown> }) => void>>();
  const on = vi.fn(
    (action: string, handler: (message: { payload: Record<string, unknown> }) => void) => {
      const set = handlers.get(action) ?? new Set();
      set.add(handler);
      handlers.set(action, set);
      return () => set.delete(handler);
    },
  );
  const unsubscribe = vi.fn();
  const subscribe = vi.fn(() => unsubscribe);
  return {
    handlers,
    on,
    subscribe,
    unsubscribe,
    emit(action: string, payload: Record<string, unknown>) {
      for (const handler of handlers.get(action) ?? []) handler({ payload });
    },
    reset() {
      handlers.clear();
      on.mockClear();
      subscribe.mockClear();
      unsubscribe.mockClear();
    },
  };
});

const connectionState = vi.hoisted(() => ({ status: "connected" }));

vi.mock("@/lib/ws/connection", () => ({
  getWebSocketClient: () => wsMock,
}));
import { useTaskDocumentReview, useTaskDocumentsCatalog } from "./use-task-documents";

const QUERY = "transaction boundary";
const ISO_TIMESTAMP = "2026-01-01T00:00:00Z";
const DOCUMENT_CHANGED = "task.document.changed";

function revisionRow(id: string, revisionNumber: number) {
  return {
    id,
    revision_number: revisionNumber,
    title: "Spec",
    author_kind: "agent",
    author_name: "Agent",
    created_at: ISO_TIMESTAMP,
    updated_at: ISO_TIMESTAMP,
  };
}

function documentDetail(key: string, content: string) {
  return {
    key,
    title: key.toUpperCase(),
    type: "custom",
    is_plan: false,
    content,
    latest_revision_number: 1,
    updated_at: ISO_TIMESTAMP,
  };
}

function deferred<T>() {
  let resolve: (value: T) => void = () => {};
  const promise = new Promise<T>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) =>
    selector({ connection: { status: connectionState.status } }),
}));

vi.mock("@/lib/api/domains/task-document-api", () => ({
  DEFAULT_DOCUMENT_REVISION_PAGE_SIZE: 20,
  getTaskDocument: vi.fn(),
  listTaskDocumentCatalog: vi.fn(),
  listTaskDocumentRevisions: vi.fn(),
  searchTaskDocumentCatalog: vi.fn(),
}));

const catalog = vi.mocked(listTaskDocumentCatalog);
const detail = vi.mocked(getTaskDocument);
const revisions = vi.mocked(listTaskDocumentRevisions);
const search = vi.mocked(searchTaskDocumentCatalog);

beforeEach(() => {
  catalog.mockReset();
  detail.mockReset();
  revisions.mockReset();
  search.mockReset();
  wsMock.reset();
  connectionState.status = "connected";
});

afterEach(() => {
  vi.useRealTimers();
  vi.clearAllMocks();
});

describe("useTaskDocumentsCatalog", () => {
  it("stays idle without a task", () => {
    const { result } = renderHook(() => useTaskDocumentsCatalog(null));
    expect(result.current.status).toBe("idle");
    expect(catalog).not.toHaveBeenCalled();
  });

  it("loads the grouped catalog and exposes a reload", async () => {
    catalog.mockResolvedValueOnce([{ session_id: "s1", entries: [] }]);
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(result.current.status).toBe("success"));
    expect(result.current.groups).toEqual([{ session_id: "s1", entries: [] }]);
  });

  it("surfaces a catalog failure without throwing", async () => {
    catalog.mockRejectedValueOnce(new Error("boom"));
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.groups).toEqual([]);
  });

  it("debounces nonempty catalog queries and returns content hits", async () => {
    vi.useFakeTimers();
    search.mockResolvedValueOnce({
      groups: [{ entries: [] }],
      content_match_keys: ["technical-design"],
    });
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1", { query: QUERY }));
    expect(result.current.status).toBe("loading");
    expect(search).not.toHaveBeenCalled();
    await act(async () => {
      vi.advanceTimersByTime(249);
    });
    expect(search).not.toHaveBeenCalled();
    await act(async () => {
      vi.advanceTimersByTime(1);
      await Promise.resolve();
    });
    expect(search).toHaveBeenCalledWith("task-1", QUERY);
    expect(result.current.status).toBe("success");
    expect(result.current.contentMatchKeys).toEqual(["technical-design"]);
    expect(result.current.searchUnavailable).toBe(false);
  });

  it("flags an older server response that omits content_match_keys", async () => {
    search.mockResolvedValueOnce({ groups: [{ entries: [] }] });
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1", { query: "Retention" }));
    await waitFor(() => expect(result.current.status).toBe("success"));
    expect(result.current.searchUnavailable).toBe(true);
    expect(result.current.contentMatchKeys).toEqual([]);
  });

  it("ignores a slower response from an older query", async () => {
    vi.useFakeTimers();
    let resolveFirst: (value: {
      groups: unknown[];
      content_match_keys: string[];
    }) => void = () => {};
    const first = new Promise<{ groups: unknown[]; content_match_keys: string[] }>((resolve) => {
      resolveFirst = resolve;
    });
    search.mockReturnValueOnce(first as never).mockResolvedValueOnce({
      groups: [{ entries: [{ key: "newer" }] }],
      content_match_keys: [],
    } as never);
    const { result, rerender } = renderHook(
      ({ query }) => useTaskDocumentsCatalog("task-1", { query }),
      { initialProps: { query: "first" } },
    );
    await act(async () => {
      vi.advanceTimersByTime(250);
    });
    rerender({ query: "second" });
    await act(async () => {
      vi.advanceTimersByTime(250);
      await Promise.resolve();
    });
    expect(result.current.status).toBe("success");
    expect(result.current.groups).toEqual([{ entries: [{ key: "newer" }] }]);
    await act(async () => {
      resolveFirst({ groups: [{ entries: [{ key: "older" }] }], content_match_keys: [] });
      await Promise.resolve();
    });
    expect(result.current.groups).toEqual([{ entries: [{ key: "newer" }] }]);
  });

  it("maps NOT_FOUND to the unavailable error kind", async () => {
    catalog.mockRejectedValueOnce(
      new WebSocketRequestError("Task documents unavailable", "NOT_FOUND"),
    );
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(result.current.status).toBe("error"));
    expect(result.current.errorKind).toBe("unavailable");
  });
});

describe("useTaskDocumentReview", () => {
  it("loads detail and the first revision page independently", async () => {
    detail.mockResolvedValueOnce({
      key: "spec",
      title: "Spec",
      type: "SPEC",
      is_plan: false,
      content: "hello",
      latest_revision_number: 2,
      updated_at: ISO_TIMESTAMP,
    });
    revisions.mockResolvedValueOnce({
      revisions: [revisionRow("r2", 2)],
      limit: 20,
    } as Awaited<ReturnType<typeof listTaskDocumentRevisions>>);
    const { result } = renderHook(() => useTaskDocumentReview("task-1", "spec"));
    await waitFor(() => expect(result.current.status).toBe("success"));
    expect(result.current.detail?.title).toBe("Spec");
    expect(result.current.revisions).toHaveLength(1);
    expect(revisions).toHaveBeenCalledWith("task-1", "spec", { limit: 20 });
  });

  it("pages backward from the oldest loaded revision", async () => {
    detail.mockResolvedValueOnce({ key: "spec", title: "Spec" } as never);
    revisions
      .mockResolvedValueOnce({
        revisions: [revisionRow("r3", 3), revisionRow("r2", 2)],
        limit: 20,
      } as never)
      .mockResolvedValueOnce({ revisions: [revisionRow("r1", 1)], limit: 20 } as never);
    const { result } = renderHook(() => useTaskDocumentReview("task-1", "spec"));
    await waitFor(() => expect(result.current.revisionsStatus).toBe("success"));
    expect(result.current.revisions).toHaveLength(2);
    result.current.loadMoreRevisions();
    await waitFor(() =>
      expect(revisions).toHaveBeenLastCalledWith("task-1", "spec", {
        limit: 20,
        beforeRevision: 2,
      }),
    );
  });

  it("clears the previous document when the key changes", async () => {
    revisions.mockResolvedValue({ revisions: [], limit: 20 } as never);
    detail.mockResolvedValueOnce(documentDetail("a", "alpha") as never);
    const { result, rerender } = renderHook(({ key }) => useTaskDocumentReview("task-1", key), {
      initialProps: { key: "a" },
    });
    await waitFor(() => expect(result.current.detail?.key).toBe("a"));

    const pendingB = deferred<unknown>();
    detail.mockReturnValueOnce(pendingB.promise as never);
    rerender({ key: "b" });
    await waitFor(() => expect(result.current.status).toBe("loading"));
    expect(result.current.detail).toBeNull();
    expect(result.current.revisions).toEqual([]);
    await act(async () => {
      pendingB.resolve(documentDetail("b", "beta"));
    });
    await waitFor(() => expect(result.current.detail?.key).toBe("b"));
  });

  it("preserves the current document during a same-key refresh", async () => {
    revisions.mockResolvedValue({ revisions: [], limit: 20 } as never);
    detail.mockResolvedValueOnce(documentDetail("b", "beta") as never);
    const { result } = renderHook(() => useTaskDocumentReview("task-1", "b"));
    await waitFor(() => expect(result.current.detail?.key).toBe("b"));

    const pendingRefresh = deferred<unknown>();
    detail.mockReturnValueOnce(pendingRefresh.promise as never);
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "b" });
    await waitFor(() => expect(result.current.status).toBe("loading"));
    expect(result.current.detail?.key).toBe("b");
    await act(async () => {
      pendingRefresh.resolve(documentDetail("b", "refreshed"));
    });
    await waitFor(() => expect(result.current.detail?.content).toBe("refreshed"));
  });

  it("does not fetch without a document key", () => {
    renderHook(() => useTaskDocumentReview("task-1", null));
    expect(detail).not.toHaveBeenCalled();
    expect(revisions).not.toHaveBeenCalled();
  });
});

// eslint-disable-next-line max-lines-per-function -- invalidation cases share one WS harness.
describe("task artifact invalidation", () => {
  it("refreshes the catalog on same-task document and plan signals only", async () => {
    catalog.mockResolvedValue([{ session_id: "s1", entries: [] }]);
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(result.current.status).toBe("success"));
    expect(wsMock.subscribe).toHaveBeenCalledWith("task-1");
    catalog.mockClear();

    wsMock.emit(DOCUMENT_CHANGED, { task_id: "other-task", document_key: "spec" });
    wsMock.emit("task.plan.reverted", { task_id: "task-1" });
    await Promise.resolve();
    expect(catalog).not.toHaveBeenCalled();

    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    await waitFor(() => expect(catalog).toHaveBeenCalledTimes(1));
    wsMock.emit("task.plan.updated", { task_id: "task-1" });
    await waitFor(() => expect(catalog).toHaveBeenCalledTimes(2));
  });

  it("preserves the active catalog query on invalidation", async () => {
    search.mockResolvedValue({ groups: [{ entries: [] }], content_match_keys: [] });
    const { result } = renderHook(() => useTaskDocumentsCatalog("task-1", { query: QUERY }));
    await waitFor(() => expect(result.current.status).toBe("success"));
    search.mockClear();
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "technical-design" });
    await waitFor(() => expect(search).toHaveBeenCalledWith("task-1", QUERY));
  });

  it("refreshes Review only for its task and selected key, and clears deleted documents", async () => {
    revisions.mockResolvedValue({ revisions: [], limit: 20 });
    detail.mockResolvedValueOnce({
      key: "spec",
      title: "Spec",
      type: "SPEC",
      is_plan: false,
      content: "old",
      latest_revision_number: 1,
      updated_at: ISO_TIMESTAMP,
    });
    revisions.mockResolvedValueOnce({ revisions: [revisionRow("r1", 1)], limit: 20 });
    const { result } = renderHook(() => useTaskDocumentReview("task-1", "spec"));
    await waitFor(() => expect(result.current.status).toBe("success"));
    detail.mockClear();
    revisions.mockClear();

    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "other" });
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "other-task", document_key: "spec" });
    await Promise.resolve();
    expect(detail).not.toHaveBeenCalled();

    detail.mockResolvedValueOnce({
      key: "spec",
      title: "Spec",
      type: "SPEC",
      is_plan: false,
      content: "new",
      latest_revision_number: 2,
      updated_at: "2026-01-01T00:01:00Z",
    });
    revisions.mockResolvedValueOnce({ revisions: [revisionRow("r2", 2)], limit: 20 });
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    await waitFor(() => expect(result.current.detail?.content).toBe("new"));
    expect(result.current.revisions.map((rev) => rev.id)).toEqual(["r2"]);

    detail.mockRejectedValueOnce(new WebSocketRequestError("Document not found", "NOT_FOUND"));
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    await waitFor(() => expect(result.current.errorKind).toBe("unavailable"));
    expect(result.current.detail).toBeNull();
    expect(result.current.revisions).toEqual([]);

    detail.mockResolvedValueOnce({
      key: "spec",
      title: "Spec",
      type: "SPEC",
      is_plan: false,
      content: "recreated",
      latest_revision_number: 1,
      updated_at: "2026-01-01T00:02:00Z",
    });
    revisions.mockResolvedValueOnce({ revisions: [revisionRow("r3", 1)], limit: 20 });
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    await waitFor(() => expect(result.current.detail?.content).toBe("recreated"));
  });

  it("ignores an older refresh that finishes after a newer invalidation", async () => {
    let resolveFirst: (value: unknown) => void = () => {};
    detail.mockResolvedValueOnce({ key: "spec", title: "Spec", content: "initial" } as never);
    revisions.mockResolvedValue({ revisions: [], limit: 20 });
    const { result } = renderHook(() => useTaskDocumentReview("task-1", "spec"));
    await waitFor(() => expect(result.current.status).toBe("success"));

    detail.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveFirst = resolve;
      }) as never,
    );
    detail.mockResolvedValueOnce({ key: "spec", title: "Spec", content: "fresh" } as never);
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    wsMock.emit(DOCUMENT_CHANGED, { task_id: "task-1", document_key: "spec" });
    await waitFor(() => expect(result.current.detail?.content).toBe("fresh"));
    resolveFirst({ key: "spec", title: "Spec", content: "stale" });
    await Promise.resolve();
    expect(result.current.detail?.content).toBe("fresh");
  });

  it("fetches current state again when the connection reconnects", async () => {
    catalog.mockResolvedValue([{ session_id: "s1", entries: [] }]);
    const { result, rerender } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(result.current.status).toBe("success"));
    catalog.mockClear();
    connectionState.status = "disconnected";
    rerender();
    await waitFor(() => expect(catalog).toHaveBeenCalled());
    catalog.mockClear();
    connectionState.status = "connected";
    rerender();
    await waitFor(() => expect(catalog).toHaveBeenCalledTimes(1));
  });

  it("unsubscribes and removes listeners on unmount", async () => {
    catalog.mockResolvedValue([{ session_id: "s1", entries: [] }]);
    const { unmount } = renderHook(() => useTaskDocumentsCatalog("task-1"));
    await waitFor(() => expect(catalog).toHaveBeenCalled());
    unmount();
    expect(wsMock.unsubscribe).toHaveBeenCalled();
    expect(wsMock.handlers.get(DOCUMENT_CHANGED)?.size ?? 0).toBe(0);
  });
});
