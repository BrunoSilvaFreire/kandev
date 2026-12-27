"use client";

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type Dispatch,
  type SetStateAction,
} from "react";
import { useAppStore } from "@/components/state-provider";
import {
  DEFAULT_DOCUMENT_REVISION_PAGE_SIZE,
  getTaskDocument,
  listTaskDocumentCatalog,
  listTaskDocumentRevisions,
  searchTaskDocumentCatalog,
} from "@/lib/api/domains/task-document-api";
import { WebSocketRequestError } from "@/lib/ws/request-error";
import { useTaskArtifactInvalidation } from "./use-task-artifact-invalidation";
import type {
  TaskDocumentCatalogGroup,
  TaskDocumentDetail,
  TaskDocumentRevision,
} from "@/lib/types/task-document";

export type DocumentLoadStatus = "idle" | "loading" | "success" | "error";
export type DocumentCatalogErrorKind = "unavailable" | "error" | null;

const EMPTY_GROUPS: TaskDocumentCatalogGroup[] = [];
const EMPTY_REVISIONS: TaskDocumentRevision[] = [];
const EMPTY_KEYS: string[] = [];
const CATALOG_QUERY_DEBOUNCE_MS = 250;

export type TaskDocumentsCatalogOptions = {
  enabled?: boolean;
  query?: string;
};

export type TaskDocumentsCatalogState = {
  groups: TaskDocumentCatalogGroup[];
  status: DocumentLoadStatus;
  errorKind: DocumentCatalogErrorKind;
  contentMatchKeys: string[];
  searchUnavailable: boolean;
  refreshing: boolean;
  reload: () => void;
};

function isNotFoundError(error: unknown): boolean {
  return error instanceof WebSocketRequestError && error.code === "NOT_FOUND";
}

function isStaleCatalogRequest(
  cancelled: boolean,
  requestId: number,
  generation: number,
  requestRef: { current: number },
  generationRef: { current: number },
): boolean {
  return cancelled || requestRef.current !== requestId || generationRef.current !== generation;
}

type CatalogEffectArgs = {
  enabled: boolean;
  key: string | null;
  query: string;
  generationRef: { current: number };
  requestRef: { current: number };
  lastRequestedScopeRef: { current: string };
  loadedScopeRef: { current: string };
  setGroups: Dispatch<SetStateAction<TaskDocumentCatalogGroup[]>>;
  setContentMatchKeys: Dispatch<SetStateAction<string[]>>;
  setSearchUnavailable: Dispatch<SetStateAction<boolean>>;
  setErrorKind: Dispatch<SetStateAction<DocumentCatalogErrorKind>>;
  setRefreshing: Dispatch<SetStateAction<boolean>>;
  setStatus: Dispatch<SetStateAction<DocumentLoadStatus>>;
};

function applyCatalogSuccess(
  result: Awaited<ReturnType<typeof searchTaskDocumentCatalog>>,
  query: string,
  scopeKey: string,
  args: CatalogEffectArgs,
): void {
  args.setGroups(result.groups ?? EMPTY_GROUPS);
  if (query) {
    const keys = result.content_match_keys;
    if (Array.isArray(keys)) {
      args.setContentMatchKeys(keys);
      args.setSearchUnavailable(false);
    } else {
      args.setContentMatchKeys(EMPTY_KEYS);
      args.setSearchUnavailable(true);
    }
  }
  args.loadedScopeRef.current = scopeKey;
  args.setStatus("success");
  args.setErrorKind(null);
  args.setRefreshing(false);
}

function applyCatalogError(error: unknown, hasLoadedScope: boolean, args: CatalogEffectArgs): void {
  const unavailable = isNotFoundError(error);
  if (unavailable || !hasLoadedScope) {
    args.setGroups(EMPTY_GROUPS);
    args.setContentMatchKeys(EMPTY_KEYS);
    args.setSearchUnavailable(false);
    args.loadedScopeRef.current = "";
  }
  args.setErrorKind(unavailable ? "unavailable" : "error");
  args.setStatus("error");
  args.setRefreshing(false);
}

function runCatalogEffect(args: CatalogEffectArgs): () => void {
  const requestId = ++args.requestRef.current;
  if (!args.enabled || !args.key) {
    args.lastRequestedScopeRef.current = "";
    args.loadedScopeRef.current = "";
    args.setGroups(EMPTY_GROUPS);
    args.setContentMatchKeys(EMPTY_KEYS);
    args.setSearchUnavailable(false);
    args.setErrorKind(null);
    args.setRefreshing(false);
    args.setStatus("idle");
    return () => {};
  }
  const key = args.key;
  const scopeKey = `${key}\u0000${args.query}`;
  const sameScope = args.lastRequestedScopeRef.current === scopeKey;
  const hasLoadedScope = args.loadedScopeRef.current === scopeKey;
  args.lastRequestedScopeRef.current = scopeKey;
  const generation = args.generationRef.current;
  if (!sameScope) {
    args.setGroups(EMPTY_GROUPS);
    args.setContentMatchKeys(EMPTY_KEYS);
    args.setSearchUnavailable(false);
    args.setErrorKind(null);
    args.setStatus("loading");
    args.setRefreshing(false);
  } else if (hasLoadedScope) {
    args.setRefreshing(true);
    args.setErrorKind(null);
  } else {
    args.setStatus("loading");
    args.setErrorKind(null);
  }
  let cancelled = false;
  const run = () => {
    if (
      isStaleCatalogRequest(cancelled, requestId, generation, args.requestRef, args.generationRef)
    ) {
      return;
    }
    const request = args.query
      ? searchTaskDocumentCatalog(key, args.query)
      : listTaskDocumentCatalog(key).then((nextGroups) => ({ groups: nextGroups }));
    request
      .then((result) => {
        if (
          isStaleCatalogRequest(
            cancelled,
            requestId,
            generation,
            args.requestRef,
            args.generationRef,
          )
        ) {
          return;
        }
        applyCatalogSuccess(result, args.query, scopeKey, args);
      })
      .catch((error: unknown) => {
        if (
          isStaleCatalogRequest(
            cancelled,
            requestId,
            generation,
            args.requestRef,
            args.generationRef,
          )
        ) {
          return;
        }
        applyCatalogError(error, hasLoadedScope, args);
      });
  };
  let timer: ReturnType<typeof setTimeout> | null = null;
  if (args.query && !sameScope) {
    timer = setTimeout(run, CATALOG_QUERY_DEBOUNCE_MS);
  } else {
    run();
  }
  return () => {
    cancelled = true;
    if (timer !== null) clearTimeout(timer);
    if (args.requestRef.current === requestId) args.requestRef.current += 1;
  };
}

/** Load the grouped, metadata-only document catalog for a task. A nonempty
 *  query is debounced and searches current saved text plus metadata. */
export function useTaskDocumentsCatalog(
  taskId: string | null | undefined,
  optionsOrEnabled: boolean | TaskDocumentsCatalogOptions = true,
): TaskDocumentsCatalogState {
  const connectionStatus = useAppStore((state) => state.connection.status);
  const enabled =
    typeof optionsOrEnabled === "boolean" ? optionsOrEnabled : (optionsOrEnabled.enabled ?? true);
  const rawQuery = typeof optionsOrEnabled === "boolean" ? "" : (optionsOrEnabled.query ?? "");
  const query = rawQuery.trim();
  const key = taskId ?? null;
  const [groups, setGroups] = useState<TaskDocumentCatalogGroup[]>(EMPTY_GROUPS);
  const [status, setStatus] = useState<DocumentLoadStatus>("idle");
  const [errorKind, setErrorKind] = useState<DocumentCatalogErrorKind>(null);
  const [contentMatchKeys, setContentMatchKeys] = useState<string[]>(EMPTY_KEYS);
  const [searchUnavailable, setSearchUnavailable] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [reloadToken, setReloadToken] = useState(0);
  const requestRef = useRef(0);
  const generationRef = useRef(0);
  const lastRequestedScopeRef = useRef("");
  const loadedScopeRef = useRef("");
  const reload = useCallback(() => {
    generationRef.current += 1;
    setReloadToken((token) => token + 1);
  }, []);
  const invalidationScope = useMemo(
    () => (key ? ({ taskId: key, kind: "catalog" } as const) : null),
    [key],
  );
  useTaskArtifactInvalidation(invalidationScope, reload);
  useEffect(
    () =>
      runCatalogEffect({
        enabled,
        key,
        query,
        generationRef,
        requestRef,
        lastRequestedScopeRef,
        loadedScopeRef,
        setGroups,
        setContentMatchKeys,
        setSearchUnavailable,
        setErrorKind,
        setRefreshing,
        setStatus,
      }),
    [enabled, key, query, connectionStatus, reloadToken],
  );
  return {
    groups,
    status,
    errorKind,
    contentMatchKeys,
    searchUnavailable,
    refreshing,
    reload,
  };
}

export type TaskDocumentReviewState = {
  detail: TaskDocumentDetail | null;
  status: DocumentLoadStatus;
  errorKind: DocumentCatalogErrorKind;
  refreshing: boolean;
  revisions: TaskDocumentRevision[];
  revisionsStatus: DocumentLoadStatus;
  hasMoreRevisions: boolean;
  loadMoreRevisions: () => void;
  reload: () => void;
};

function isStaleReviewRequest(
  requestId: number,
  generation: number,
  requestRef: { current: number },
  generationRef: { current: number },
): boolean {
  return requestRef.current !== requestId || generationRef.current !== generation;
}

type DetailEffectArgs = {
  enabled: boolean;
  taskId: string | null;
  documentKey: string | null;
  detailRequestRef: { current: number };
  detailGenerationRef: { current: number };
  loadedDetailScopeRef: { current: string };
  loadedRevisionsScopeRef: { current: string };
  setDetail: Dispatch<SetStateAction<TaskDocumentDetail | null>>;
  setStatus: Dispatch<SetStateAction<DocumentLoadStatus>>;
  setErrorKind: Dispatch<SetStateAction<DocumentCatalogErrorKind>>;
  setRefreshing: Dispatch<SetStateAction<boolean>>;
  setRevisions: Dispatch<SetStateAction<TaskDocumentRevision[]>>;
  setRevisionsStatus: Dispatch<SetStateAction<DocumentLoadStatus>>;
  setHasMoreRevisions: Dispatch<SetStateAction<boolean>>;
};

function runDetailEffect(args: DetailEffectArgs): () => void {
  const requestId = ++args.detailRequestRef.current;
  if (!args.enabled || !args.taskId || !args.documentKey) {
    args.loadedDetailScopeRef.current = "";
    args.setDetail(null);
    args.setStatus("idle");
    args.setErrorKind(null);
    args.setRefreshing(false);
    return () => {};
  }
  const taskId = args.taskId;
  const documentKey = args.documentKey;
  const scopeKey = `${taskId}:${documentKey}`;
  const hasLoadedScope = args.loadedDetailScopeRef.current === scopeKey;
  const generation = args.detailGenerationRef.current;
  args.setStatus("loading");
  if (hasLoadedScope) {
    args.setRefreshing(true);
    args.setErrorKind(null);
  } else {
    args.loadedDetailScopeRef.current = "";
    args.setDetail(null);
    args.setRefreshing(false);
    args.setErrorKind(null);
  }
  getTaskDocument(taskId, documentKey)
    .then((next) => {
      if (
        isStaleReviewRequest(requestId, generation, args.detailRequestRef, args.detailGenerationRef)
      ) {
        return;
      }
      args.loadedDetailScopeRef.current = scopeKey;
      args.setDetail(next);
      args.setStatus("success");
      args.setErrorKind(null);
      args.setRefreshing(false);
    })
    .catch((error: unknown) => {
      if (
        isStaleReviewRequest(requestId, generation, args.detailRequestRef, args.detailGenerationRef)
      ) {
        return;
      }
      if (isNotFoundError(error)) {
        args.loadedDetailScopeRef.current = "";
        args.loadedRevisionsScopeRef.current = "";
        args.setDetail(null);
        args.setRevisions(EMPTY_REVISIONS);
        args.setRevisionsStatus("idle");
        args.setHasMoreRevisions(false);
        args.setErrorKind("unavailable");
        args.setStatus("error");
        args.setRefreshing(false);
        return;
      }
      if (!hasLoadedScope) args.setDetail(null);
      args.setErrorKind("error");
      args.setStatus("error");
      args.setRefreshing(false);
    });
  return () => {
    if (args.detailRequestRef.current === requestId) args.detailRequestRef.current += 1;
  };
}

type RevisionsEffectArgs = {
  enabled: boolean;
  taskId: string | null;
  documentKey: string | null;
  revisionsRequestRef: { current: number };
  revisionsGenerationRef: { current: number };
  loadedRevisionsScopeRef: { current: string };
  setRevisions: Dispatch<SetStateAction<TaskDocumentRevision[]>>;
  setRevisionsStatus: Dispatch<SetStateAction<DocumentLoadStatus>>;
  setHasMoreRevisions: Dispatch<SetStateAction<boolean>>;
};

function runRevisionsEffect(args: RevisionsEffectArgs): () => void {
  const requestId = ++args.revisionsRequestRef.current;
  if (!args.enabled || !args.taskId || !args.documentKey) {
    args.loadedRevisionsScopeRef.current = "";
    args.setRevisions(EMPTY_REVISIONS);
    args.setRevisionsStatus("idle");
    args.setHasMoreRevisions(false);
    return () => {};
  }
  const taskId = args.taskId;
  const documentKey = args.documentKey;
  const scopeKey = `${taskId}:${documentKey}`;
  const hasLoadedScope = args.loadedRevisionsScopeRef.current === scopeKey;
  const generation = args.revisionsGenerationRef.current;
  args.setRevisionsStatus("loading");
  if (!hasLoadedScope) {
    args.loadedRevisionsScopeRef.current = "";
    args.setRevisions(EMPTY_REVISIONS);
    args.setHasMoreRevisions(false);
  }
  listTaskDocumentRevisions(taskId, documentKey, {
    limit: DEFAULT_DOCUMENT_REVISION_PAGE_SIZE,
  })
    .then((page) => {
      if (
        isStaleReviewRequest(
          requestId,
          generation,
          args.revisionsRequestRef,
          args.revisionsGenerationRef,
        )
      ) {
        return;
      }
      args.loadedRevisionsScopeRef.current = scopeKey;
      args.setRevisions(page.revisions);
      args.setHasMoreRevisions(page.revisions.length >= page.limit);
      args.setRevisionsStatus("success");
    })
    .catch(() => {
      if (
        isStaleReviewRequest(
          requestId,
          generation,
          args.revisionsRequestRef,
          args.revisionsGenerationRef,
        )
      ) {
        return;
      }
      if (!hasLoadedScope) {
        args.setRevisions(EMPTY_REVISIONS);
        args.setHasMoreRevisions(false);
      }
      args.setRevisionsStatus("error");
    });
  return () => {
    if (args.revisionsRequestRef.current === requestId) args.revisionsRequestRef.current += 1;
  };
}

function useLoadMoreRevisions({
  taskId,
  documentKey,
  revisions,
  revisionsStatus,
  revisionsRequestRef,
  revisionsGenerationRef,
  setRevisions,
  setRevisionsStatus,
  setHasMoreRevisions,
}: {
  taskId: string | null;
  documentKey: string | null;
  revisions: TaskDocumentRevision[];
  revisionsStatus: DocumentLoadStatus;
  revisionsRequestRef: { current: number };
  revisionsGenerationRef: { current: number };
  setRevisions: Dispatch<SetStateAction<TaskDocumentRevision[]>>;
  setRevisionsStatus: Dispatch<SetStateAction<DocumentLoadStatus>>;
  setHasMoreRevisions: Dispatch<SetStateAction<boolean>>;
}) {
  return useCallback(() => {
    if (!taskId || !documentKey || revisionsStatus === "loading") return;
    const oldest = revisions[revisions.length - 1];
    if (!oldest) return;
    const requestId = ++revisionsRequestRef.current;
    const generation = revisionsGenerationRef.current;
    setRevisionsStatus("loading");
    listTaskDocumentRevisions(taskId, documentKey, {
      limit: DEFAULT_DOCUMENT_REVISION_PAGE_SIZE,
      beforeRevision: oldest.revision_number,
    })
      .then((page) => {
        if (
          isStaleReviewRequest(requestId, generation, revisionsRequestRef, revisionsGenerationRef)
        ) {
          return;
        }
        setRevisions((current) => [...current, ...page.revisions]);
        setHasMoreRevisions(page.revisions.length >= page.limit);
        setRevisionsStatus("success");
      })
      .catch(() => {
        if (
          isStaleReviewRequest(requestId, generation, revisionsRequestRef, revisionsGenerationRef)
        ) {
          return;
        }
        setRevisionsStatus("error");
      });
  }, [
    documentKey,
    revisions,
    revisionsGenerationRef,
    revisionsRequestRef,
    revisionsStatus,
    setHasMoreRevisions,
    setRevisions,
    setRevisionsStatus,
    taskId,
  ]);
}

/**
 * Load a single document's content and its revision history. Catalog loading
 * is deliberately not part of this hook; the Review surface never needs the
 * catalog. Revision pagination pages backward using the oldest loaded
 * revision number as the exclusive cursor.
 */
export function useTaskDocumentReview(
  taskId: string | null | undefined,
  documentKey: string | null | undefined,
  enabled = true,
): TaskDocumentReviewState {
  const connectionStatus = useAppStore((state) => state.connection.status);
  const [detail, setDetail] = useState<TaskDocumentDetail | null>(null);
  const [status, setStatus] = useState<DocumentLoadStatus>("idle");
  const [errorKind, setErrorKind] = useState<DocumentCatalogErrorKind>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [revisions, setRevisions] = useState<TaskDocumentRevision[]>(EMPTY_REVISIONS);
  const [revisionsStatus, setRevisionsStatus] = useState<DocumentLoadStatus>("idle");
  const [hasMoreRevisions, setHasMoreRevisions] = useState(false);
  const [reloadToken, setReloadToken] = useState(0);
  const detailRequestRef = useRef(0);
  const revisionsRequestRef = useRef(0);
  const detailGenerationRef = useRef(0);
  const revisionsGenerationRef = useRef(0);
  const loadedDetailScopeRef = useRef("");
  const loadedRevisionsScopeRef = useRef("");
  const reload = useCallback(() => {
    detailGenerationRef.current += 1;
    revisionsGenerationRef.current += 1;
    setReloadToken((token) => token + 1);
  }, []);
  const invalidationScope = useMemo(
    () =>
      taskId && documentKey ? ({ taskId, kind: "document", key: documentKey } as const) : null,
    [documentKey, taskId],
  );
  useTaskArtifactInvalidation(invalidationScope, reload);
  const detailArgs: DetailEffectArgs = {
    enabled,
    taskId: taskId ?? null,
    documentKey: documentKey ?? null,
    detailRequestRef,
    detailGenerationRef,
    loadedDetailScopeRef,
    loadedRevisionsScopeRef,
    setDetail,
    setStatus,
    setErrorKind,
    setRefreshing,
    setRevisions,
    setRevisionsStatus,
    setHasMoreRevisions,
  };
  useEffect(
    () => runDetailEffect(detailArgs),
    [connectionStatus, documentKey, enabled, reloadToken, taskId],
  );
  const revisionsArgs: RevisionsEffectArgs = {
    enabled,
    taskId: taskId ?? null,
    documentKey: documentKey ?? null,
    revisionsRequestRef,
    revisionsGenerationRef,
    loadedRevisionsScopeRef,
    setRevisions,
    setRevisionsStatus,
    setHasMoreRevisions,
  };
  useEffect(
    () => runRevisionsEffect(revisionsArgs),
    [connectionStatus, documentKey, enabled, reloadToken, taskId],
  );
  const loadMoreRevisions = useLoadMoreRevisions({
    taskId: taskId ?? null,
    documentKey: documentKey ?? null,
    revisions,
    revisionsStatus,
    revisionsRequestRef,
    revisionsGenerationRef,
    setRevisions,
    setRevisionsStatus,
    setHasMoreRevisions,
  });
  return {
    detail,
    status,
    errorKind,
    refreshing,
    revisions,
    revisionsStatus,
    hasMoreRevisions,
    loadMoreRevisions,
    reload,
  };
}
