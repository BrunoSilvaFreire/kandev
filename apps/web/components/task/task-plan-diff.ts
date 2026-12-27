import { diffLines, diffWordsWithSpace } from "diff";

export type DiffLineKind = "add" | "remove" | "context";

export type DiffInlinePart = { text: string; edited: boolean };

export type DiffLine = {
  kind: DiffLineKind;
  /** Single line of text without the trailing newline. */
  text: string;
  /** Paired changed words for this line. Present only on paired added/removed lines. */
  replacement?: readonly DiffInlinePart[];
};

const MAX_INLINE_LINE_LENGTH = 2048;
const MAX_INLINE_PAIRS = 500;

/**
 * Line-level diff of two strings in unified order. Each input line maps to one
 * `DiffLine`; identical regions are emitted as `context`, lines present only in
 * `before` as `remove`, and lines present only in `after` as `add`.
 *
 * Trailing newlines are normalized away so a final blank line doesn't show up
 * as a phantom diff entry.
 */
export function lineDiff(before: string, after: string): DiffLine[] {
  const out: DiffLine[] = [];
  for (const part of diffLines(before, after)) {
    const kind = partKind(part);
    // Each part.value can contain multiple lines; split and drop a trailing
    // empty string from the inevitable final "\n".
    const lines = part.value.split("\n");
    if (lines.length > 0 && lines[lines.length - 1] === "") {
      lines.pop();
    }
    for (const text of lines) {
      out.push({ kind, text });
    }
  }
  return out;
}

function partKind(part: { added?: boolean; removed?: boolean }): DiffLineKind {
  if (part.added) return "add";
  if (part.removed) return "remove";
  return "context";
}

/** Counts of added and removed lines in a diff sequence. */
export function diffSummary(lines: DiffLine[]): { added: number; removed: number } {
  let added = 0;
  let removed = 0;
  for (const l of lines) {
    if (l.kind === "add") added++;
    else if (l.kind === "remove") removed++;
  }
  return { added, removed };
}

function inlineParts(
  beforeText: string,
  afterText: string,
): { before: DiffInlinePart[]; after: DiffInlinePart[] } | null {
  if (beforeText.length > MAX_INLINE_LINE_LENGTH || afterText.length > MAX_INLINE_LINE_LENGTH) {
    return null;
  }
  const parts = diffWordsWithSpace(beforeText, afterText);
  const before: DiffInlinePart[] = [];
  const after: DiffInlinePart[] = [];
  for (const part of parts) {
    if (!part.added) {
      before.push({ text: part.value, edited: Boolean(part.removed) });
    }
    if (!part.removed) {
      after.push({ text: part.value, edited: Boolean(part.added) });
    }
  }
  if (before.map((part) => part.text).join("") !== beforeText) return null;
  if (after.map((part) => part.text).join("") !== afterText) return null;
  return { before, after };
}

/**
 * Line diff augmented with paired inline word changes. Adjacent removed and
 * added blocks are paired by row ordinal; inline work is bounded per line and
 * per comparison while line kinds and counts stay unchanged.
 */
export function inlineLineDiff(before: string, after: string): DiffLine[] {
  const lines = lineDiff(before, after).map((line) => ({ ...line }));
  let pairCount = 0;
  let index = 0;
  while (index < lines.length) {
    if (lines[index].kind !== "remove") {
      index++;
      continue;
    }
    const removes: number[] = [];
    while (index < lines.length && lines[index].kind === "remove") {
      removes.push(index);
      index++;
    }
    const adds: number[] = [];
    while (index < lines.length && lines[index].kind === "add") {
      adds.push(index);
      index++;
    }
    const pairs = Math.min(removes.length, adds.length);
    for (let i = 0; i < pairs; i++) {
      if (pairCount >= MAX_INLINE_PAIRS) break;
      const removeLine = lines[removes[i]];
      const addLine = lines[adds[i]];
      const parts = inlineParts(removeLine.text, addLine.text);
      if (parts) {
        lines[removes[i]] = { ...removeLine, replacement: parts.before };
        lines[adds[i]] = { ...addLine, replacement: parts.after };
      }
      pairCount++;
    }
  }
  return lines;
}

export type DiffViewLine = DiffLine & {
  /** 1-based line number in the older revision, or null for an added line. */
  oldLineNumber: number | null;
  /** 1-based line number in the newer revision, or null for a removed line. */
  newLineNumber: number | null;
};

export type DiffHunkHeader = {
  oldStart: number;
  oldCount: number;
  newStart: number;
  newCount: number;
  /** Git-style unified header, e.g. `@@ -3 +3,2 @@`. */
  text: string;
};

/** One row of the side-by-side view. A null side receives a spacer cell. */
export type DiffAlignedRow = {
  before: DiffViewLine | null;
  after: DiffViewLine | null;
};

export type DiffContextBlock = {
  kind: "context";
  rows: DiffAlignedRow[];
};

export type DiffHunkBlock = {
  kind: "hunk";
  index: number;
  header: DiffHunkHeader;
  /** Changed lines paired row-for-row. Pure removals/additions pad the shorter side. */
  rows: DiffAlignedRow[];
  /** Git-ordered changed lines (removals first, then additions) for unified view. */
  lines: DiffViewLine[];
};

export type DiffBlock = DiffContextBlock | DiffHunkBlock;

function formatHunkRange(start: number, count: number): string {
  return count === 1 ? String(start) : `${start},${count}`;
}

function buildHunkHeader(
  oldBefore: number,
  newBefore: number,
  oldCount: number,
  newCount: number,
): DiffHunkHeader {
  const oldStart = oldCount > 0 ? oldBefore : Math.max(0, oldBefore - 1);
  const newStart = newCount > 0 ? newBefore : Math.max(0, newBefore - 1);
  return {
    oldStart,
    oldCount,
    newStart,
    newCount,
    text: `@@ -${formatHunkRange(oldStart, oldCount)} +${formatHunkRange(newStart, newCount)} @@`,
  };
}

function collectChangedLines(
  lines: readonly DiffLine[],
  startIndex: number,
  oldCursor: number,
  newCursor: number,
) {
  const removes: DiffViewLine[] = [];
  const adds: DiffViewLine[] = [];
  let index = startIndex;
  let oldNext = oldCursor;
  let newNext = newCursor;
  while (index < lines.length && lines[index].kind !== "context") {
    const line = lines[index];
    if (line.kind === "remove") {
      removes.push({ ...line, oldLineNumber: oldNext++, newLineNumber: null });
    } else {
      adds.push({ ...line, oldLineNumber: null, newLineNumber: newNext++ });
    }
    index++;
  }
  return { removes, adds, index, oldNext, newNext };
}

function alignHunkRows(
  removes: readonly DiffViewLine[],
  adds: readonly DiffViewLine[],
): DiffAlignedRow[] {
  const rows: DiffAlignedRow[] = [];
  const rowCount = Math.max(removes.length, adds.length);
  for (let index = 0; index < rowCount; index++) {
    rows.push({ before: removes[index] ?? null, after: adds[index] ?? null });
  }
  return rows;
}

/**
 * Group a flat line diff into aligned context sections and Git-ordered change
 * hunks with line numbers and unified-range headers. Every block is linear in
 * the number of diff lines and aligns removed/added lines by ordinal.
 */
export function buildDiffBlocks(lines: readonly DiffLine[]): DiffBlock[] {
  const blocks: DiffBlock[] = [];
  let oldCursor = 1;
  let newCursor = 1;
  let hunkIndex = 0;
  let index = 0;
  while (index < lines.length) {
    if (lines[index].kind === "context") {
      const rows: DiffAlignedRow[] = [];
      while (index < lines.length && lines[index].kind === "context") {
        const line = lines[index];
        const annotated: DiffViewLine = {
          ...line,
          oldLineNumber: oldCursor++,
          newLineNumber: newCursor++,
        };
        rows.push({ before: annotated, after: annotated });
        index++;
      }
      blocks.push({ kind: "context", rows });
      continue;
    }
    const oldBefore = oldCursor;
    const newBefore = newCursor;
    const collected = collectChangedLines(lines, index, oldCursor, newCursor);
    index = collected.index;
    oldCursor = collected.oldNext;
    newCursor = collected.newNext;
    const header = buildHunkHeader(
      oldBefore,
      newBefore,
      collected.removes.length,
      collected.adds.length,
    );
    blocks.push({
      kind: "hunk",
      index: hunkIndex++,
      header,
      rows: alignHunkRows(collected.removes, collected.adds),
      lines: [...collected.removes, ...collected.adds],
    });
  }
  return blocks;
}
