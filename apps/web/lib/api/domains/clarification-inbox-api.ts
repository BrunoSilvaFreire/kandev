import { fetchJson, type ApiRequestOptions } from "../client";
import type {
  ClarificationInboxHiddenPage,
  ClarificationInboxPage,
  ClarificationInboxSnoozeDuration,
} from "@/lib/types/clarification-inbox";

const BASE = "/api/v1/clarification-inbox";

// The server caps one inbox page at 200 bundles. The Needs-you tab triages
// client-side over that single page, so it asks for the maximum and shows a
// truncation notice when the server reports more (design-03).
export const CLARIFICATION_INBOX_PAGE_LIMIT = 200;

// One canonical parameter set (design-02#Control-flow): every caller passes
// only workspaceId and the shared page limit. No cursor -- v1 never
// forward-pages.
export function listClarificationInbox(
  workspaceId: string,
  options?: ApiRequestOptions,
): Promise<ClarificationInboxPage> {
  return fetchJson<ClarificationInboxPage>(
    `${BASE}?workspace_id=${encodeURIComponent(workspaceId)}&limit=${CLARIFICATION_INBOX_PAGE_LIMIT}`,
    options,
  );
}

export function listHiddenClarificationInbox(
  workspaceId: string,
  options?: ApiRequestOptions,
): Promise<ClarificationInboxHiddenPage> {
  return fetchJson<ClarificationInboxHiddenPage>(
    `${BASE}/hidden?workspace_id=${encodeURIComponent(workspaceId)}`,
    options,
  );
}

export function dismissClarificationInboxBundle(
  pendingId: string,
  options?: ApiRequestOptions,
): Promise<void> {
  return fetchJson<void>(`${BASE}/sidecar/${encodeURIComponent(pendingId)}`, {
    ...options,
    init: {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ state: "dismissed" }),
      ...options?.init,
    },
  });
}

export function snoozeClarificationInboxBundle(
  pendingId: string,
  duration: ClarificationInboxSnoozeDuration,
  options?: ApiRequestOptions,
): Promise<void> {
  return fetchJson<void>(`${BASE}/sidecar/${encodeURIComponent(pendingId)}`, {
    ...options,
    init: {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ state: "snoozed", snooze_duration: duration }),
      ...options?.init,
    },
  });
}

export function restoreClarificationInboxBundle(
  pendingId: string,
  options?: ApiRequestOptions,
): Promise<void> {
  return fetchJson<void>(`${BASE}/sidecar/${encodeURIComponent(pendingId)}`, {
    ...options,
    init: { method: "DELETE", ...options?.init },
  });
}
