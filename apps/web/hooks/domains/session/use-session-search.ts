"use client";

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  searchSessionMessages,
  searchTaskMessages,
  type MessageSearchHit,
  type SearchMessagesResponse,
} from "@/lib/api/domains/session-api";

type SessionSearchState = {
  isOpen: boolean;
  query: string;
  hits: MessageSearchHit[];
  isSearching: boolean;
  activeHitId: string | null;
};

/** Task-wide search wiring. Omit to keep the legacy single-session behavior. */
export type SessionSearchTaskScope = {
  taskId: string;
  activeSessionId: string | null;
  activateSession: (sessionId: string) => void;
};

const DEBOUNCE_MS = 180;
const MAX_BACKFILL_ITERATIONS = 40;

export type SessionSearchHook = SessionSearchState & {
  open: () => void;
  close: () => void;
  setQuery: (q: string) => void;
  setActiveHit: (id: string | null) => void;
  /** Task-scope keyset pagination. Always false for a session scoped search. */
  hasMore: boolean;
  loadMore: () => void;
  /** True when the search spans the whole task. */
  taskScoped: boolean;
};

type SearchSetters = {
  setHits: (hits: MessageSearchHit[]) => void;
  setIsSearching: (v: boolean) => void;
  setHasMore: (v: boolean) => void;
};

/** Mutable request state shared by the search, paging and navigation paths. */
type SearchRefs = {
  requestId: React.RefObject<number>;
  cursor: React.RefObject<string | undefined>;
  query: React.RefObject<string>;
  loading: React.RefObject<boolean>;
};

/**
 * One request path for both scopes. Query generation is captured before the
 * debounce and checked at every settlement, so a retired reply can neither
 * populate results nor clear the spinner of a newer request.
 */
function useDebouncedSearch({
  sessionId,
  taskScope,
  refs,
  setters,
  canSearch,
}: {
  sessionId: string | null | undefined;
  taskScope: SessionSearchTaskScope | undefined;
  refs: SearchRefs;
  setters: SearchSetters;
  canSearch: () => boolean;
}) {
  const { setHits, setIsSearching, setHasMore } = setters;
  const taskId = taskScope?.taskId;
  const activeSessionId = taskScope?.activeSessionId;
  const { requestId, cursor, query, loading } = refs;

  return useCallback(
    async (q: string, myId: number) => {
      const isCurrent = () => canSearch() && requestId.current === myId;
      const trimmed = q.trim();
      if (!trimmed || !isCurrent()) return;
      if (!taskId && !sessionId) return;
      query.current = trimmed;
      setIsSearching(true);
      loading.current = true;
      try {
        let resp: SearchMessagesResponse;
        if (taskId) {
          resp = await searchTaskMessages(taskId, activeSessionId, trimmed, { limit: 50 });
        } else {
          resp = await searchSessionMessages(sessionId as string, trimmed, 50);
        }
        if (!isCurrent()) return;
        setHits(resp.hits ?? []);
        setHasMore(Boolean(resp.has_more));
        cursor.current = resp.next_cursor;
      } catch (err) {
        if (!isCurrent()) return;
        // i18n-exempt: request diagnostic logged to the console, never rendered as UI copy.
        console.error("Session search failed:", err);
        setHits([]);
        setHasMore(false);
      } finally {
        loading.current = false;
        if (isCurrent()) setIsSearching(false);
      }
    },
    [
      activeSessionId,
      canSearch,
      cursor,
      loading,
      query,
      requestId,
      sessionId,
      setHasMore,
      setHits,
      setIsSearching,
      taskId,
    ],
  );
}

/** Only committed session and search lifetimes can accept retained callbacks. */
function useSearchContext(
  sessionId: string | null | undefined,
  taskId: string | undefined,
  resetSearch: () => void,
  cancelSearch: () => void,
) {
  const session = useMemo(() => ({ sessionId, taskId }), [sessionId, taskId]);
  const committedSessionRef = useRef<typeof session | null>(null);
  const [queryLifetime, setQueryLifetime] = useState(() => Symbol());
  const committedQueryRef = useRef<symbol | null>(null);

  useLayoutEffect(() => {
    committedSessionRef.current = session;
    committedQueryRef.current = queryLifetime;
    resetSearch();
    return () => {
      committedSessionRef.current = null;
      committedQueryRef.current = null;
      cancelSearch();
    };
  }, [session, queryLifetime, resetSearch, cancelSearch]);

  const isCurrentSession = useCallback(() => committedSessionRef.current === session, [session]);
  const isCurrentQuery = useCallback(
    () => isCurrentSession() && committedQueryRef.current === queryLifetime,
    [isCurrentSession, queryLifetime],
  );
  const retireQuery = useCallback(() => {
    committedQueryRef.current = null;
    setQueryLifetime(Symbol());
  }, []);
  return { isCurrentSession, isCurrentQuery, retireQuery };
}

/** Focus a hit in the DOM with scroll + flash animation. */
function focusMessageElement(id: string, navigate?: (id: string) => HTMLElement | null): boolean {
  const el = navigate ? navigate(id) : document.getElementById(`msg-${id}`);
  if (!el) return false;
  if (!navigate) {
    // Without a navigation callback there is no guard against competing chat scrolling.
    el.scrollIntoView({ block: "center", behavior: "auto" });
  }
  el.classList.remove("search-flash");
  // Force reflow so animation replays when re-clicked
  void el.offsetWidth;
  el.classList.add("search-flash");
  window.setTimeout(() => el.classList.remove("search-flash"), 1400);
  return true;
}

/** setActiveHit + backfill loop with generation-based cancellation. */
function useSetActiveHit(
  loadOlder: (() => Promise<number>) | undefined,
  setActiveHitIdState: (id: string | null) => void,
  genRef: React.RefObject<number>,
  navigate?: (id: string) => HTMLElement | null,
) {
  return useCallback(
    async (id: string | null) => {
      setActiveHitIdState(id);
      if (!id) return;
      const myGen = ++genRef.current;
      if (focusMessageElement(id, navigate)) return;
      if (!loadOlder) return;
      for (let i = 0; i < MAX_BACKFILL_ITERATIONS; i++) {
        const loaded = await loadOlder();
        // Superseded by a newer setActiveHit, or close/unmount bumped genRef.
        if (genRef.current !== myGen) return;
        if (loaded === 0) break;
        if (focusMessageElement(id, navigate)) return;
      }
    },
    [loadOlder, setActiveHitIdState, genRef, navigate],
  );
}

function useSearchState() {
  const [isOpen, setIsOpen] = useState(false);
  const [query, setQueryState] = useState("");
  const [hits, setHits] = useState<MessageSearchHit[]>([]);
  const [isSearching, setIsSearching] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [activeHitId, setActiveHitIdState] = useState<string | null>(null);
  return {
    isOpen,
    setIsOpen,
    query,
    setQueryState,
    hits,
    setHits,
    isSearching,
    setIsSearching,
    hasMore,
    setHasMore,
    activeHitId,
    setActiveHitIdState,
  };
}

function useSearchRefs() {
  // Request generation, paging cursor and the query the rows belong to.
  const timeout = useRef<ReturnType<typeof setTimeout> | null>(null);
  const requestId = useRef(0);
  const cursor = useRef<string | undefined>(undefined);
  const query = useRef("");
  const loading = useRef(false);
  const isOpen = useRef(false);
  // Generation counter for setActiveHit — bumping it aborts any in-flight
  // backfill loop (new click, search bar close, or component unmount).
  const activeHitGen = useRef(0);
  // Latest hits for cross-session routing inside setActiveHit.
  const hits = useRef<MessageSearchHit[]>([]);
  // A cross-session hit whose session must activate before the scroll runs.
  const pendingSession = useRef<{ sessionId: string; messageId: string } | null>(null);
  // Stable identity: these refs never change, and callers depend on this object.
  return useMemo(
    () => ({
      timeout,
      requestId,
      cursor,
      query,
      loading,
      isOpen,
      activeHitGen,
      hits,
      pendingSession,
    }),
    [],
  );
}

function useTaskPaging({
  taskScope,
  refs,
  canSearch,
  setHits,
  setIsSearching,
  setHasMore,
}: {
  taskScope: SessionSearchTaskScope | undefined;
  refs: SearchRefs;
  canSearch: () => boolean;
  setHits: (updater: (prev: MessageSearchHit[]) => MessageSearchHit[]) => void;
  setIsSearching: (v: boolean) => void;
  setHasMore: (v: boolean) => void;
}) {
  return useCallback(() => {
    const cursor = refs.cursor.current;
    if (!taskScope?.taskId || !cursor || refs.loading.current || !canSearch()) return;
    const myId = refs.requestId.current;
    const isCurrent = () => canSearch() && refs.requestId.current === myId;
    refs.loading.current = true;
    setIsSearching(true);
    void (async () => {
      try {
        const resp = await searchTaskMessages(
          taskScope.taskId,
          taskScope.activeSessionId,
          refs.query.current,
          { limit: 50, cursor },
        );
        if (!isCurrent()) return;
        refs.cursor.current = resp.next_cursor;
        setHits((prev) => prev.concat(resp.hits ?? []));
        setHasMore(Boolean(resp.has_more));
      } catch (err) {
        if (isCurrent()) console.error("Task search pagination failed:", err);
      } finally {
        refs.loading.current = false;
        if (isCurrent()) setIsSearching(false);
      }
    })();
  }, [canSearch, refs, setHasMore, setHits, setIsSearching, taskScope]);
}

/** Hit selection, cross-session activation, and the resumed scroll after it. */
function useHitSelection({
  refs,
  isCurrentSession,
  sessionId,
  taskScope,
  loadOlder,
  setActiveHitIdState,
  navigate,
}: {
  refs: ReturnType<typeof useSearchRefs>;
  isCurrentSession: () => boolean;
  sessionId: string | null | undefined;
  taskScope: SessionSearchTaskScope | undefined;
  loadOlder?: () => Promise<number>;
  setActiveHitIdState: (id: string | null) => void;
  navigate?: (id: string) => HTMLElement | null;
}) {
  const selectHit = useSetActiveHit(loadOlder, setActiveHitIdState, refs.activeHitGen, navigate);
  const setActiveHit = useCallback(
    (id: string | null) => {
      if (!isCurrentSession()) return;
      if (!id) {
        refs.pendingSession.current = null;
        void selectHit(null);
        return;
      }
      const hit = refs.hits.current.find((candidate) => candidate.id === id);
      const targetSession = hit?.session_id;
      if (taskScope?.taskId && targetSession && sessionId && targetSession !== sessionId) {
        refs.pendingSession.current = { sessionId: targetSession, messageId: id };
        taskScope.activateSession(targetSession);
        return;
      }
      void selectHit(id);
    },
    [isCurrentSession, refs, selectHit, sessionId, taskScope],
  );

  // After a cross-session activation, resume the scroll once the new session
  // is the panel's session. The existing backfill loop handles readiness.
  useEffect(() => {
    const pending = refs.pendingSession.current;
    if (!pending || pending.sessionId !== sessionId) return;
    refs.pendingSession.current = null;
    void selectHit(pending.messageId);
  }, [refs, selectHit, sessionId]);
  return setActiveHit;
}

/** Assembles the public hook shape from state plus the stable action callbacks. */
function buildSearchHook(
  state: ReturnType<typeof useSearchState>,
  taskScoped: boolean,
  actions: Pick<SessionSearchHook, "loadMore" | "open" | "close" | "setQuery" | "setActiveHit">,
): SessionSearchHook {
  return {
    isOpen: state.isOpen,
    query: state.query,
    hits: state.hits,
    isSearching: state.isSearching,
    activeHitId: state.activeHitId,
    hasMore: state.hasMore,
    taskScoped,
    ...actions,
  };
}

export function useSessionSearch(
  sessionId: string | null | undefined,
  loadOlder?: () => Promise<number>,
  navigate?: (id: string) => HTMLElement | null,
  taskScope?: SessionSearchTaskScope,
): SessionSearchHook {
  const state = useSearchState();
  const refs = useSearchRefs();
  refs.hits.current = state.hits;
  const { setHits, setIsSearching, setHasMore, setActiveHitIdState, setQueryState, setIsOpen } =
    state;

  const cancelSearch = useCallback(() => {
    refs.requestId.current++;
    refs.loading.current = false;
    if (refs.timeout.current) clearTimeout(refs.timeout.current);
    refs.timeout.current = null;
    refs.activeHitGen.current++;
  }, [refs]);
  const resetSearch = useCallback(() => {
    cancelSearch();
    setHits([]);
    setHasMore(false);
    refs.cursor.current = undefined;
    refs.query.current = "";
    setActiveHitIdState(null);
    setQueryState("");
    setIsSearching(false);
  }, [cancelSearch, refs, setActiveHitIdState, setHasMore, setHits, setIsSearching, setQueryState]);

  const { isCurrentSession, isCurrentQuery, retireQuery } = useSearchContext(
    sessionId,
    taskScope?.taskId,
    resetSearch,
    cancelSearch,
  );
  const canSearch = useCallback(
    () => isCurrentQuery() && refs.isOpen.current,
    [isCurrentQuery, refs],
  );
  const runSearch = useDebouncedSearch({
    sessionId,
    taskScope,
    refs,
    setters: { setHits, setIsSearching, setHasMore },
    canSearch,
  });

  const setQuery = useCallback(
    (q: string) => {
      if (!canSearch()) return;
      // Retire the pending request now: a reply that lands between this edit and
      // the replacement debounce must not populate results.
      resetSearch();
      setQueryState(q);
      if (!q.trim()) return;
      if (!sessionId && !taskScope?.taskId) return;
      const myId = refs.requestId.current;
      refs.timeout.current = setTimeout(() => void runSearch(q, myId), DEBOUNCE_MS);
    },
    [canSearch, refs, resetSearch, runSearch, sessionId, setQueryState, taskScope?.taskId],
  );

  const loadMore = useTaskPaging({
    taskScope,
    refs,
    canSearch,
    setHits,
    setIsSearching,
    setHasMore,
  });

  const open = useCallback(() => {
    if (!isCurrentSession()) return;
    refs.isOpen.current = true;
    setIsOpen(true);
  }, [isCurrentSession, refs, setIsOpen]);
  const close = useCallback(() => {
    if (!isCurrentSession()) return;
    refs.isOpen.current = false;
    resetSearch();
    retireQuery();
    refs.pendingSession.current = null;
    setIsOpen(false);
  }, [isCurrentSession, refs, resetSearch, retireQuery, setIsOpen]);

  const setActiveHit = useHitSelection({
    refs,
    isCurrentSession,
    sessionId,
    taskScope,
    loadOlder,
    setActiveHitIdState,
    navigate,
  });

  return buildSearchHook(state, Boolean(taskScope?.taskId), {
    loadMore,
    open,
    close,
    setQuery,
    setActiveHit,
  });
}
