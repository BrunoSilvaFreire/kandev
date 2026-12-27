import { describe, it, expect } from "vitest";
import {
  lineDiff,
  diffSummary,
  inlineLineDiff,
  buildDiffBlocks,
  type DiffHunkBlock,
  type DiffContextBlock,
} from "./task-plan-diff";

describe("lineDiff", () => {
  it("returns all-context for identical strings", () => {
    const result = lineDiff("a\nb\nc", "a\nb\nc");
    expect(result.map((l) => l.kind)).toEqual(["context", "context", "context"]);
    expect(result.map((l) => l.text)).toEqual(["a", "b", "c"]);
  });

  it("marks added lines", () => {
    const result = lineDiff("a\n", "a\nb\n");
    expect(result).toEqual([
      { kind: "context", text: "a" },
      { kind: "add", text: "b" },
    ]);
  });

  it("marks removed lines", () => {
    const result = lineDiff("a\nb\n", "a\n");
    expect(result).toEqual([
      { kind: "context", text: "a" },
      { kind: "remove", text: "b" },
    ]);
  });

  it("handles a mixed diff", () => {
    const result = lineDiff("a\nb\nc\n", "a\nB\nc\n");
    expect(result).toEqual([
      { kind: "context", text: "a" },
      { kind: "remove", text: "b" },
      { kind: "add", text: "B" },
      { kind: "context", text: "c" },
    ]);
  });

  it("empty before", () => {
    const result = lineDiff("", "x\ny\n");
    expect(result.map((l) => l.kind)).toEqual(["add", "add"]);
    expect(result.map((l) => l.text)).toEqual(["x", "y"]);
  });

  it("empty after", () => {
    const result = lineDiff("x\ny\n", "");
    expect(result.map((l) => l.kind)).toEqual(["remove", "remove"]);
  });

  it("does not emit a trailing empty line", () => {
    const result = lineDiff("a\n", "a\n");
    expect(result).toHaveLength(1);
    expect(result[0]).toEqual({ kind: "context", text: "a" });
  });
});

describe("diffSummary", () => {
  it("counts added and removed", () => {
    const result = diffSummary([
      { kind: "context", text: "a" },
      { kind: "add", text: "b" },
      { kind: "add", text: "c" },
      { kind: "remove", text: "d" },
    ]);
    expect(result).toEqual({ added: 2, removed: 1 });
  });

  it("zero on no changes", () => {
    expect(diffSummary([{ kind: "context", text: "a" }])).toEqual({ added: 0, removed: 0 });
  });
});

describe("inlineLineDiff", () => {
  it("marks changed words within paired lines while keeping line kinds and counts", () => {
    const lines = inlineLineDiff("Keep 7 days.\nRemoved\nSame", "Keep 14 days.\nAdded\nSame");
    expect(lines.map((line) => line.kind)).toEqual(["remove", "remove", "add", "add", "context"]);
    expect(lines[0].text).toBe("Keep 7 days.");
    expect(lines[2].text).toBe("Keep 14 days.");
    expect(lines[0].replacement?.map((part) => part.text).join("")).toBe("Keep 7 days.");
    expect(lines[2].replacement?.map((part) => part.text).join("")).toBe("Keep 14 days.");
    expect(lines[0].replacement?.filter((part) => part.edited).map((part) => part.text)).toEqual([
      "7",
    ]);
    expect(lines[2].replacement?.filter((part) => part.edited).map((part) => part.text)).toEqual([
      "14",
    ]);
    expect(lines[4].replacement).toBeUndefined();
  });

  it("leaves unpaired added and removed lines without inline parts", () => {
    const lines = inlineLineDiff("only old", "new one\nnew two");
    expect(lines.map((line) => line.kind)).toEqual(["remove", "add", "add"]);
    expect(lines[0].replacement).toBeDefined();
    expect(lines[1].replacement).toBeDefined();
    expect(lines[2].replacement).toBeUndefined();
  });

  it("skips inline work for lines over the size bound", () => {
    const before = "a".repeat(2049);
    const after = `${"a".repeat(2048)}b`;
    const lines = inlineLineDiff(before, after);
    expect(lines.map((line) => line.kind)).toEqual(["remove", "add"]);
    expect(lines[0].replacement).toBeUndefined();
    expect(lines[1].replacement).toBeUndefined();
  });

  it("bounds inline pair work across a large comparison", () => {
    const before = Array.from({ length: 501 }, (_, index) => `old ${index}`).join("\n");
    const after = Array.from({ length: 501 }, (_, index) => `new ${index}`).join("\n");
    const lines = inlineLineDiff(before, after);
    expect(lines.filter((line) => line.kind === "remove")).toHaveLength(501);
    expect(lines.filter((line) => line.kind === "add")).toHaveLength(501);
    const paired = lines.filter((line) => line.replacement !== undefined);
    expect(paired.length).toBe(1000);
  });
});

function hunksOf(blocks: ReturnType<typeof buildDiffBlocks>): DiffHunkBlock[] {
  return blocks.filter((block): block is DiffHunkBlock => block.kind === "hunk");
}

function contextsOf(blocks: ReturnType<typeof buildDiffBlocks>): DiffContextBlock[] {
  return blocks.filter((block): block is DiffContextBlock => block.kind === "context");
}

describe("buildDiffBlocks", () => {
  it("aligns inserted lines with spacer rows and a Git-style hunk header", () => {
    const blocks = buildDiffBlocks(inlineLineDiff("a\nb\nc\nd", "a\nb\nc\nX\nY\nd"));
    expect(blocks.map((block) => block.kind)).toEqual(["context", "hunk", "context"]);
    const contexts = contextsOf(blocks);
    expect(contexts[0].rows.map((row) => row.after?.oldLineNumber)).toEqual([1, 2, 3]);
    expect(contexts[0].rows.map((row) => row.after?.newLineNumber)).toEqual([1, 2, 3]);

    const [hunk] = hunksOf(blocks);
    expect(hunk.header.text).toBe("@@ -3,0 +4,2 @@");
    expect(hunk.rows).toHaveLength(2);
    expect(hunk.rows.map((row) => row.before)).toEqual([null, null]);
    expect(hunk.rows.map((row) => row.after?.text)).toEqual(["X", "Y"]);
    expect(hunk.rows.map((row) => row.after?.newLineNumber)).toEqual([4, 5]);
    expect(hunk.rows.map((row) => row.after?.oldLineNumber)).toEqual([null, null]);

    expect(contexts[1].rows[0].after?.oldLineNumber).toBe(4);
    expect(contexts[1].rows[0].after?.newLineNumber).toBe(6);
  });

  it("aligns pure deletions with spacer rows on the newer side", () => {
    const blocks = buildDiffBlocks(inlineLineDiff("a\nb\nc\nd", "a\nd"));
    const [hunk] = hunksOf(blocks);
    expect(hunk.header.text).toBe("@@ -2,2 +1,0 @@");
    expect(hunk.rows).toHaveLength(2);
    expect(hunk.rows.map((row) => row.after)).toEqual([null, null]);
    expect(hunk.rows.map((row) => row.before?.text)).toEqual(["b", "c"]);
    expect(hunk.rows.map((row) => row.before?.oldLineNumber)).toEqual([2, 3]);
    expect(contextsOf(blocks)[1].rows[0].after?.oldLineNumber).toBe(4);
    expect(contextsOf(blocks)[1].rows[0].after?.newLineNumber).toBe(2);
  });

  it("pairs replacement lines by ordinal and leaves extra removals padded", () => {
    const blocks = buildDiffBlocks(inlineLineDiff("old1\nold2\nold3", "new1"));
    const [hunk] = hunksOf(blocks);
    expect(hunk.header.text).toBe("@@ -1,3 +1 @@");
    expect(hunk.rows).toHaveLength(3);
    expect(hunk.rows[0].before?.text).toBe("old1");
    expect(hunk.rows[0].after?.text).toBe("new1");
    expect(hunk.rows[0].before?.replacement).toBeDefined();
    expect(hunk.rows[0].after?.replacement).toBeDefined();
    expect(hunk.rows[1]).toMatchObject({ before: { text: "old2" }, after: null });
    expect(hunk.rows[2]).toMatchObject({ before: { text: "old3" }, after: null });
    expect(hunk.lines.map((line) => line.kind)).toEqual(["remove", "remove", "remove", "add"]);
  });

  it("separates distant change hunks with aligned context blocks", () => {
    const before = ["l1", "l2", "l3", "l4", "l5", "l6", "l7", "l8"].join("\n");
    const after = ["l1", "changed2", "l3", "l4", "l5", "l6", "l7", "changed8"].join("\n");
    const blocks = buildDiffBlocks(inlineLineDiff(before, after));
    expect(blocks.map((block) => block.kind)).toEqual(["context", "hunk", "context", "hunk"]);
    const hunks = hunksOf(blocks);
    expect(hunks.map((hunk) => hunk.header.text)).toEqual(["@@ -2 +2 @@", "@@ -8 +8 @@"]);
    expect(hunks.map((hunk) => hunk.index)).toEqual([0, 1]);
    expect(contextsOf(blocks)[1].rows.map((row) => row.after?.text)).toEqual([
      "l3",
      "l4",
      "l5",
      "l6",
      "l7",
    ]);
    expect(hunks[1].rows[0].before?.oldLineNumber).toBe(8);
    expect(hunks[1].rows[0].after?.newLineNumber).toBe(8);
  });

  it("handles large insertions without quadratic alignment", () => {
    const inserted = Array.from({ length: 1200 }, (_, index) => `line ${index + 1}`).join("\n");
    const blocks = buildDiffBlocks(inlineLineDiff("start\nend", `start\n${inserted}\nend`));
    const [hunk] = hunksOf(blocks);
    expect(hunk.header.text).toBe("@@ -1,0 +2,1200 @@");
    expect(hunk.rows).toHaveLength(1200);
    expect(hunk.rows.every((row) => row.before === null && row.after !== null)).toBe(true);
    expect(hunk.rows[0].after?.newLineNumber).toBe(2);
    expect(hunk.rows[1199].after?.newLineNumber).toBe(1201);
    expect(contextsOf(blocks)[0].rows[0].after?.oldLineNumber).toBe(1);
    expect(contextsOf(blocks)[1].rows[0].after?.oldLineNumber).toBe(2);
    expect(contextsOf(blocks)[1].rows[0].after?.newLineNumber).toBe(1202);
  });

  it("formats empty old/new ranges like Git", () => {
    expect(hunksOf(buildDiffBlocks(inlineLineDiff("", "x\ny")))[0].header.text).toBe(
      "@@ -0,0 +1,2 @@",
    );
    expect(hunksOf(buildDiffBlocks(inlineLineDiff("x\ny", "")))[0].header.text).toBe(
      "@@ -1,2 +0,0 @@",
    );
  });
});
