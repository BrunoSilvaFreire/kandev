"use client";

import { useCallback, useSyncExternalStore } from "react";

const activationCounts = new Map<string, number>();
const listeners = new Set<() => void>();

export function documentReferenceActivationIdentity(args: {
  taskId: string;
  sessionId: string;
  documentId: string;
  headingSlug?: string | null;
}): string {
  return `${args.taskId}:${args.sessionId}:${args.documentId}:${args.headingSlug ?? ""}`;
}

/** Record one explicit user activation of a document reference link. */
export function requestDocumentReferenceActivation(identity: string): void {
  activationCounts.set(identity, (activationCounts.get(identity) ?? 0) + 1);
  for (const listener of listeners) listener();
}

function subscribeDocumentReferenceActivation(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Re-render a matching intent handler only when its own reference is activated. */
export function useDocumentReferenceActivationCount(identity: string | null): number {
  const getSnapshot = useCallback(
    () => (identity ? (activationCounts.get(identity) ?? 0) : 0),
    [identity],
  );
  return useSyncExternalStore(subscribeDocumentReferenceActivation, getSnapshot, () => 0);
}

export function clearDocumentReferenceActivationsForTest(): void {
  activationCounts.clear();
  for (const listener of listeners) listener();
}
