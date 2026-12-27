/**
 * Canonical heading-slug grammar shared by Kandev document references and the
 * task document preview's heading assignment.
 */

const MAX_HEADING_SLUG_CODE_POINTS = 160;
const LETTER_MARK_NUMBER = /[\p{L}\p{M}\p{N}]/u;
const SEPARATOR = /[\s\p{Z}-]/u;

export type DocumentHeadingIntent = { headingSlug: string; requestId: number };

/** NFC, lowercase, punctuation stripped, whitespace/separator runs collapsed
 *  to one ASCII hyphen, edge hyphens trimmed. */
export function normalizeDocumentHeading(text: string): string {
  const normalized = text.normalize("NFC").toLowerCase();
  let out = "";
  let pendingSeparator = false;
  for (const char of normalized) {
    if (LETTER_MARK_NUMBER.test(char)) {
      if (pendingSeparator && out.length > 0) out += "-";
      pendingSeparator = false;
      out += char;
    } else if (SEPARATOR.test(char)) {
      pendingSeparator = true;
    }
    // Other punctuation is stripped.
  }
  return out.replace(/^-+|-+$/gu, "");
}

/** Decode a fragment once and require canonical spelling within the length
 *  limit. Rejects malformed encodings, whitespace, slashes, queries and
 *  decorations. Accepts an optional leading `#`. */
export function parseDocumentHeadingFragment(hash: string): string | null {
  if (!hash) return null;
  const raw = hash.startsWith("#") ? hash.slice(1) : hash;
  if (!raw) return null;
  let decoded: string;
  try {
    decoded = decodeURIComponent(raw);
  } catch {
    return null;
  }
  if (!decoded) return null;
  if (/[\s/?#&=]/u.test(decoded)) return null;
  if ([...decoded].length > MAX_HEADING_SLUG_CODE_POINTS) return null;
  if (normalizeDocumentHeading(decoded) !== decoded) return null;
  return decoded;
}

/** Validate a route-query heading value, which is already decoded once by the
 *  router, and return the canonical slug when valid. */
export function validateDocumentHeadingQuery(value: string | null | undefined): string | null {
  if (!value) return null;
  return parseDocumentHeadingFragment(`#${encodeURIComponent(value)}`);
}

/** Read a transient heading intent from dockview/panel params. Invalid slugs
 *  are ignored so the verified document still opens at its root. */
export function documentHeadingIntentFromParams(
  params: Record<string, unknown> | null | undefined,
): DocumentHeadingIntent | null {
  const raw = params?.documentHeading;
  if (typeof raw !== "string") return null;
  const headingSlug = validateDocumentHeadingQuery(raw);
  if (!headingSlug) return null;
  const requestId =
    typeof params?.documentHeadingRequestId === "number" &&
    Number.isFinite(params.documentHeadingRequestId)
      ? params.documentHeadingRequestId
      : 0;
  return { headingSlug, requestId };
}
