import { parseDocumentHeadingFragment } from "./heading-slug";

export type DocumentReference = {
  kind: "document";
  taskId: string;
  sessionId: string;
  documentId: string;
  headingSlug?: string;
};

export type KandevReference =
  | { kind: "task"; taskId: string }
  | { kind: "session"; taskId: string; sessionId: string }
  | { kind: "message"; taskId: string; sessionId: string; messageId: string }
  | DocumentReference
  | { kind: "step"; taskId: string; stepId: string };

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

export function isKandevReferenceHref(href: string | undefined): boolean {
  return href?.toLowerCase().startsWith("kandev:") ?? false;
}

function decodeSegment(value: string): string | null {
  try {
    const decoded = decodeURIComponent(value);
    return UUID.test(decoded) ? decoded : null;
  } catch {
    return null;
  }
}

/** Parse only the documented in-app reference forms. */
export function parseKandevReference(href: string | undefined): KandevReference | null {
  if (!href) return null;
  let url: URL;
  try {
    url = new URL(href);
  } catch {
    return null;
  }
  if (!isTaskReferenceUrl(url)) return null;
  const parts = url.pathname.split("/").filter(Boolean);
  if (![1, 3, 5].includes(parts.length)) return null;
  const taskId = decodeSegment(parts[0]);
  if (!taskId) return null;
  if (parts.length === 1) return url.hash ? null : { kind: "task", taskId };
  if (parts.length === 3) {
    return url.hash ? null : parseThreePartReference(taskId, parts);
  }
  return parseArtifactReference(taskId, parts, url.hash);
}

function isTaskReferenceUrl(url: URL): boolean {
  return (
    url.protocol === "kandev:" &&
    url.hostname === "task" &&
    !url.username &&
    !url.password &&
    !url.search
  );
}

function parseThreePartReference(taskId: string, parts: string[]): KandevReference | null {
  if (parts[1] === "step") {
    const stepId = decodeSegment(parts[2]);
    return stepId ? { kind: "step", taskId, stepId } : null;
  }
  if (parts[1] !== "session") return null;
  const sessionId = decodeSegment(parts[2]);
  return sessionId ? { kind: "session", taskId, sessionId } : null;
}

function parseArtifactReference(
  taskId: string,
  parts: string[],
  hash: string,
): KandevReference | null {
  if (parts[1] !== "session") return null;
  const sessionId = decodeSegment(parts[2]);
  if (!sessionId) return null;
  const artifactId = decodeSegment(parts[4]);
  if (!artifactId) return null;
  if (parts[3] === "message") {
    return hash ? null : { kind: "message", taskId, sessionId, messageId: artifactId };
  }
  if (parts[3] === "document") {
    if (!hash) return { kind: "document", taskId, sessionId, documentId: artifactId };
    const headingSlug = parseDocumentHeadingFragment(hash);
    if (!headingSlug) return null;
    return { kind: "document", taskId, sessionId, documentId: artifactId, headingSlug };
  }
  return null;
}
