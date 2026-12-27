/**
 * Pure browsing view-model shared by the Documents catalog, document revision
 * history and Plan revision history. Metadata search, facet matching and
 * ordering live here so the three surfaces cannot drift.
 */

export type ArtifactStatus = "current" | "superseded" | "unversioned";

export type ArtifactSort = "updated-desc" | "created-desc" | "title-asc" | "revision-desc";

export type ArtifactFilter = {
  query: string;
  typeKey: string | null;
  status: ArtifactStatus | null;
  sourceSessionId: string | "unknown" | null;
  authorKey: string | null;
  sort: ArtifactSort;
};

export type ArtifactListRow = {
  id: string;
  title: string;
  searchKey: string;
  revisionNumber: number;
  typeKey: string;
  typeLabel?: string;
  status: ArtifactStatus;
  createdAt: string;
  updatedAt: string;
  authorKey: string;
  authorLabel: string;
  sourceTaskId: string | null;
  sourceSessionId: string | null;
  sourceLabel: string;
  sourceHref: string | null;
  sourceDocumentKey: string;
  sourceRevisionId?: string | null;
};

export function normalizeArtifactTypeKey(value: string): string {
  return value.trim().toLowerCase();
}

/** Display label for an artifact type; the generic stored `custom` key is localized. */
export function artifactTypeDisplayLabel(type: string, translate: (key: string) => string): string {
  const trimmed = type.trim();
  return normalizeArtifactTypeKey(trimmed) === "custom" ? translate("settings:custom") : trimmed;
}

export function normalizeArtifactText(value: string): string {
  return value.trim().toLowerCase();
}

export function artifactAuthorKey(kind: string, displayName: string): string {
  const normalizedKind = kind.trim().toLowerCase() || "unknown";
  return `${normalizedKind}:${normalizeArtifactText(displayName)}`;
}

export function artifactSearchKey(parts: readonly (string | number | null | undefined)[]): string {
  return parts
    .filter((part): part is string | number => part !== null && part !== undefined && part !== "")
    .map((part) => String(part))
    .join(" ");
}

export function defaultArtifactFilter(sort: ArtifactSort): ArtifactFilter {
  return {
    query: "",
    typeKey: null,
    status: null,
    sourceSessionId: null,
    authorKey: null,
    sort,
  };
}

export function hasActiveArtifactFilters(filters: ArtifactFilter): boolean {
  return (
    filters.query.trim() !== "" ||
    filters.typeKey !== null ||
    filters.status !== null ||
    filters.sourceSessionId !== null ||
    filters.authorKey !== null
  );
}

function matchesMetadata(row: ArtifactListRow, query: string): boolean {
  if (query === "") return true;
  return normalizeArtifactText(row.searchKey).includes(query);
}

function matchesFacets(row: ArtifactListRow, filters: ArtifactFilter): boolean {
  if (filters.typeKey !== null && row.typeKey !== filters.typeKey) return false;
  if (filters.status !== null && row.status !== filters.status) return false;
  if (filters.sourceSessionId !== null) {
    if (filters.sourceSessionId === "unknown") {
      if (row.sourceSessionId !== null) return false;
    } else if (row.sourceSessionId !== filters.sourceSessionId) {
      return false;
    }
  }
  if (filters.authorKey !== null && row.authorKey !== filters.authorKey) return false;
  return true;
}

function compareTimestampsDescending(a: string, b: string): number {
  const aTime = Date.parse(a);
  const bTime = Date.parse(b);
  const aValid = Number.isFinite(aTime);
  const bValid = Number.isFinite(bTime);
  if (aValid && bValid && aTime !== bTime) return bTime - aTime;
  if (aValid !== bValid) return aValid ? -1 : 1;
  return b.localeCompare(a);
}

function compareRows(
  a: ArtifactListRow,
  b: ArtifactListRow,
  sort: ArtifactSort,
  collator: Intl.Collator,
): number {
  let primary = 0;
  switch (sort) {
    case "updated-desc":
      primary = compareTimestampsDescending(a.updatedAt, b.updatedAt);
      break;
    case "created-desc":
      primary = compareTimestampsDescending(a.createdAt, b.createdAt);
      break;
    case "title-asc":
      primary = collator.compare(a.title, b.title);
      break;
    case "revision-desc":
      primary = b.revisionNumber - a.revisionNumber;
      break;
  }
  if (primary !== 0) return primary;
  if (a.revisionNumber !== b.revisionNumber) return b.revisionNumber - a.revisionNumber;
  return a.id.localeCompare(b.id);
}

/**
 * Filter rows by metadata/body match, then AND across active facets, then sort
 * with deterministic revision/ID ties.
 */
export function filterArtifactRows(
  rows: readonly ArtifactListRow[],
  filters: ArtifactFilter,
  contentHits: ReadonlySet<string>,
  locale: string,
): ArtifactListRow[] {
  const query = normalizeArtifactText(filters.query);
  const collator = new Intl.Collator(locale || undefined, { sensitivity: "base", numeric: true });
  const filtered = rows.filter((row) => {
    const queryMatches = matchesMetadata(row, query) || contentHits.has(row.id);
    return queryMatches && matchesFacets(row, filters);
  });
  return [...filtered].sort((a, b) => compareRows(a, b, filters.sort, collator));
}

export type ArtifactOption = { value: string; label: string };

export type ArtifactFacets = {
  types: ArtifactOption[];
  sources: ArtifactOption[];
  authors: ArtifactOption[];
};

/** Derive filter options from the unfiltered metadata available in scope. */
export function collectArtifactFacets(rows: readonly ArtifactListRow[]): ArtifactFacets {
  const types = new Map<string, string>();
  const sources = new Map<string, string>();
  const authors = new Map<string, string>();
  for (const row of rows) {
    if (row.typeKey && !types.has(row.typeKey)) {
      types.set(row.typeKey, row.typeLabel ?? row.typeKey);
    }
    if (row.sourceSessionId && !sources.has(row.sourceSessionId)) {
      sources.set(row.sourceSessionId, row.sourceLabel);
    }
    if (row.authorKey && !authors.has(row.authorKey)) authors.set(row.authorKey, row.authorLabel);
  }
  const byLabel = (a: ArtifactOption, b: ArtifactOption) => a.label.localeCompare(b.label);
  return {
    types: [...types.entries()].map(([value, label]) => ({ value, label })).sort(byLabel),
    sources: [...sources.entries()].map(([value, label]) => ({ value, label })).sort(byLabel),
    authors: [...authors.entries()].map(([value, label]) => ({ value, label })).sort(byLabel),
  };
}
