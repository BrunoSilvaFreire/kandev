import { getWebSocketClient } from "@/lib/ws/connection";
import type {
  CatalogSearchResult,
  TaskContractView,
  TaskDocumentCatalogGroup,
  TaskDocumentDetail,
  TaskDocumentRevision,
  TaskDocumentReference,
  TaskDocumentSourceMessage,
} from "@/lib/types/task-document";

// i18n-exempt: diagnostic thrown to the caller, never rendered.
const WS_CLIENT_UNAVAILABLE = "WebSocket client not available";

/** Server-side page size used when a caller does not request one. */
export const DEFAULT_DOCUMENT_REVISION_PAGE_SIZE = 20;

/**
 * List the merged, metadata-only task document catalog, grouped by the
 * producing session of each entry's latest revision. The authoritative Plan
 * is included by the server with `is_plan: true`.
 */
async function requestTaskDocumentCatalog(
  taskId: string,
  query?: string,
): Promise<CatalogSearchResult> {
  const client = getWebSocketClient();
  if (!client) {
    throw new Error(WS_CLIENT_UNAVAILABLE);
  }
  const payload: { task_id: string; query?: string } = { task_id: taskId };
  if (query !== undefined) payload.query = query;
  const response = await client.request("task.documents.catalog", payload);
  const body = response as {
    groups?: TaskDocumentCatalogGroup[];
    content_match_keys?: unknown;
  };
  const result: CatalogSearchResult = { groups: body?.groups ?? [] };
  if (Array.isArray(body?.content_match_keys)) {
    result.content_match_keys = body.content_match_keys.filter(
      (key): key is string => typeof key === "string",
    );
  }
  return result;
}

export async function listTaskDocumentCatalog(taskId: string): Promise<TaskDocumentCatalogGroup[]> {
  const result = await requestTaskDocumentCatalog(taskId);
  return result.groups;
}

export async function searchTaskDocumentCatalog(
  taskId: string,
  query: string,
): Promise<CatalogSearchResult> {
  return requestTaskDocumentCatalog(taskId, query);
}

/** Fetch a selected document's content and latest-revision provenance. */
export async function getTaskDocument(taskId: string, key: string): Promise<TaskDocumentDetail> {
  const client = getWebSocketClient();
  if (!client) {
    throw new Error(WS_CLIENT_UNAVAILABLE);
  }
  const response = await client.request("task.document.get", { task_id: taskId, key });
  return response as TaskDocumentDetail;
}

/** Resolve a reference only when the source session produced a persisted revision. */
export async function resolveTaskDocumentReference(
  taskId: string,
  sessionId: string,
  documentId: string,
): Promise<TaskDocumentReference> {
  const client = getWebSocketClient();
  if (!client) throw new Error(WS_CLIENT_UNAVAILABLE);
  return (await client.request("task.document.reference", {
    task_id: taskId,
    session_id: sessionId,
    document_id: documentId,
  })) as TaskDocumentReference;
}

/** Locate the producing session's tool-invocation message for one saved revision. */
export async function resolveTaskDocumentSourceMessage(input: {
  taskId: string;
  key: string;
  revisionId?: string | null;
  revisionNumber?: number | null;
}): Promise<TaskDocumentSourceMessage> {
  const client = getWebSocketClient();
  if (!client) throw new Error(WS_CLIENT_UNAVAILABLE);
  const payload: Record<string, string | number> = { task_id: input.taskId, key: input.key };
  if (input.revisionId) {
    payload.revision_id = input.revisionId;
  } else if (input.revisionNumber && input.revisionNumber > 0) {
    payload.revision_number = input.revisionNumber;
  }
  return (await client.request(
    "task.document.source_message",
    payload,
  )) as TaskDocumentSourceMessage;
}

export type DocumentRevisionPage = {
  revisions: TaskDocumentRevision[];
  limit: number;
};

/**
 * Fetch one bounded page of revision metadata (newest-first, no bodies).
 * `beforeRevision` is exclusive and pages backward; the server clamps `limit`.
 */
export async function listTaskDocumentRevisions(
  taskId: string,
  key: string,
  options: { limit?: number; beforeRevision?: number } = {},
): Promise<DocumentRevisionPage> {
  const client = getWebSocketClient();
  if (!client) {
    throw new Error(WS_CLIENT_UNAVAILABLE);
  }
  const limit = options.limit ?? DEFAULT_DOCUMENT_REVISION_PAGE_SIZE;
  const payload: Record<string, string | number> = { task_id: taskId, key, limit };
  if (options.beforeRevision) payload.before_revision = options.beforeRevision;
  const response = await client.request("task.document.revisions.list", payload);
  const revisions = (response as { revisions?: TaskDocumentRevision[] })?.revisions;
  return { revisions: revisions ?? [], limit };
}

/** Read the task contract with its constraints. */
export async function getTaskContract(taskId: string): Promise<TaskContractView> {
  const client = getWebSocketClient();
  if (!client) throw new Error(WS_CLIENT_UNAVAILABLE);
  return (await client.request("task.contract.get", { task_id: taskId })) as TaskContractView;
}

/** Confirm a constraint or take it out of force. Only the user may do this. */
export async function changeTaskContractConstraint(input: {
  taskId: string;
  constraintId: string;
  action: "confirm" | "retire";
  expectedRevision: number;
}): Promise<TaskContractView> {
  const client = getWebSocketClient();
  if (!client) throw new Error(WS_CLIENT_UNAVAILABLE);
  return (await client.request("task.contract.constraint", {
    task_id: input.taskId,
    constraint_id: input.constraintId,
    action: input.action,
    expected_revision: input.expectedRevision,
  })) as TaskContractView;
}
