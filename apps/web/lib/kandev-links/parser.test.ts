import { describe, expect, it } from "vitest";
import { parseKandevReference } from "./parser";
import {
  documentHeadingIntentFromParams,
  normalizeDocumentHeading,
  parseDocumentHeadingFragment,
  validateDocumentHeadingQuery,
} from "./heading-slug";
import { rehypeHeadingSlugs } from "@/lib/markdown/rehype-heading-slugs";

const task = "11111111-1111-4111-8111-111111111111";
const session = "22222222-2222-4222-8222-222222222222";
const artifact = "33333333-3333-4333-8333-333333333333";
const CATALOG_SLUG = "catalog-projection";

describe("parseKandevReference", () => {
  it("parses task, session, message, document, and step references", () => {
    expect(parseKandevReference(`kandev://task/${task}`)).toEqual({ kind: "task", taskId: task });
    expect(parseKandevReference(`kandev://task/${task}/session/${session}`)).toEqual({
      kind: "session",
      taskId: task,
      sessionId: session,
    });
    expect(
      parseKandevReference(`kandev://task/${task}/session/${session}/message/${artifact}`),
    ).toEqual({
      kind: "message",
      taskId: task,
      sessionId: session,
      messageId: artifact,
    });
    expect(
      parseKandevReference(`kandev://task/${task}/session/${session}/document/${artifact}`),
    ).toEqual({
      kind: "document",
      taskId: task,
      sessionId: session,
      documentId: artifact,
    });
    expect(parseKandevReference(`kandev://task/${task}/step/${artifact}`)).toEqual({
      kind: "step",
      taskId: task,
      stepId: artifact,
    });
    expect(
      parseKandevReference(
        `kandev://task/${task}/session/${session}/document/${artifact}#transaction-boundaries`,
      ),
    ).toEqual({
      kind: "document",
      taskId: task,
      sessionId: session,
      documentId: artifact,
      headingSlug: "transaction-boundaries",
    });
  });

  it.each([
    "https://example.com/task/11111111-1111-4111-8111-111111111111",
    "kandev://task/not-an-id",
    `kandev://task/${task}/session/${session}/message/%252Fetc`,
    `kandev://task/${task}/unknown/${session}`,
    `kandev://task/${task}?redirect=https://example.com`,
    `kandev://task/${task}/session/${session}/document/${artifact}/extra`,
    `kandev://task/${task}#heading`,
    `kandev://task/${task}/session/${session}#heading`,
    `kandev://task/${task}/session/${session}/message/${artifact}#heading`,
    `kandev://task/${task}/step/${artifact}#heading`,
    `kandev://task/${task}/session/${session}/document/${artifact}#not%20canonical`,
    `kandev://task/${task}/session/${session}/document/${artifact}#has/slash`,
    `kandev://task/${task}/session/${session}/document/${artifact}#query?x=1`,
    `kandev://task/${task}/session/${session}/document/${artifact}#%E0%A4%A`,
    `kandev://task/${task}/session/${session}/document/${artifact}#${"a".repeat(161)}`,
  ])("rejects malformed or unsupported href %s", (href) => {
    expect(parseKandevReference(href)).toBeNull();
  });
});

describe("document heading slug grammar", () => {
  it("normalizes Unicode headings deterministically", () => {
    expect(normalizeDocumentHeading("Transaction Boundaries")).toBe("transaction-boundaries");
    expect(normalizeDocumentHeading("  Catalog: projection!  ")).toBe(CATALOG_SLUG);
    expect(normalizeDocumentHeading("Café  résumé")).toBe("café-résumé");
    expect(normalizeDocumentHeading("Foo -- Bar")).toBe("foo-bar");
    expect(normalizeDocumentHeading("!!!")).toBe("");
  });

  it("parses only canonical fragments once", () => {
    expect(parseDocumentHeadingFragment("#catalog-projection")).toBe(CATALOG_SLUG);
    expect(parseDocumentHeadingFragment(CATALOG_SLUG)).toBe(CATALOG_SLUG);
    expect(parseDocumentHeadingFragment("#caf%C3%A9-r%C3%A9sum%C3%A9")).toBe("café-résumé");
    expect(parseDocumentHeadingFragment("#catalog%2Dprojection")).toBe(CATALOG_SLUG);
    expect(parseDocumentHeadingFragment("#Not-Canonical")).toBeNull();
    expect(parseDocumentHeadingFragment("#two words")).toBeNull();
    expect(parseDocumentHeadingFragment("#%252F")).toBeNull();
    expect(validateDocumentHeadingQuery(CATALOG_SLUG)).toBe(CATALOG_SLUG);
    expect(validateDocumentHeadingQuery("Not Canonical")).toBeNull();
  });

  it("extracts transient heading intents from dockview params", () => {
    expect(
      documentHeadingIntentFromParams({
        documentHeading: "section-references",
        documentHeadingRequestId: 4,
      }),
    ).toEqual({ headingSlug: "section-references", requestId: 4 });
    expect(documentHeadingIntentFromParams({ documentHeading: "Bad Slug" })).toBeNull();
    expect(documentHeadingIntentFromParams({ documentHeading: null })).toBeNull();
  });

  it("assigns deterministic unique heading slugs and instance-scoped ids", () => {
    const heading = (value: string) => ({
      type: "element",
      tagName: "h2",
      properties: {},
      children: [{ type: "text", value }],
    });
    const tree = {
      type: "root",
      children: [
        { type: "element", tagName: "div", properties: { id: "reserved" }, children: [] },
        heading("Transaction boundaries"),
        {
          type: "element",
          tagName: "h2",
          properties: {},
          children: [
            { type: "text", value: "Transaction " },
            { type: "element", tagName: "em", children: [{ type: "text", value: "boundaries" }] },
          ],
        },
        heading("Section references"),
      ],
    };
    rehypeHeadingSlugs("doc-1")()(tree);
    expect(tree.children[1].properties).toMatchObject({
      id: "doc-1-transaction-boundaries",
      "data-heading-slug": "transaction-boundaries",
      tabIndex: -1,
    });
    expect(tree.children[2].properties).toMatchObject({
      id: "doc-1-transaction-boundaries-2",
      "data-heading-slug": "transaction-boundaries-2",
    });
    expect(tree.children[3].properties).toMatchObject({
      id: "doc-1-section-references",
      "data-heading-slug": "section-references",
    });
  });
});
