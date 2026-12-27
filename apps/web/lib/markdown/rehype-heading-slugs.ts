import { normalizeDocumentHeading } from "@/lib/kandev-links/heading-slug";

type HastNode = {
  type: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: HastNode[];
};

const HEADING_TAGS = new Set(["h1", "h2", "h3", "h4", "h5", "h6"]);

function nodeText(node: HastNode): string {
  if (node.type === "text") return node.value ?? "";
  if (!node.children) return "";
  return node.children.map(nodeText).join("");
}

function collectReservedIds(node: HastNode, reserved: Set<string>): void {
  const id = node.properties?.id;
  if (typeof id === "string" && id) reserved.add(id);
  for (const child of node.children ?? []) collectReservedIds(child, reserved);
}

function assignHeadings(
  node: HastNode,
  prefix: string,
  reserved: Set<string>,
  seen: Map<string, number>,
): void {
  if (node.type === "element" && node.tagName && HEADING_TAGS.has(node.tagName)) {
    const base = normalizeDocumentHeading(nodeText(node));
    if (base) {
      let candidate = base;
      let suffix = seen.get(base) ?? 1;
      const isReserved = (slug: string) => reserved.has(slug) || reserved.has(`${prefix}-${slug}`);
      if (isReserved(candidate)) {
        do {
          suffix += 1;
          candidate = `${base}-${suffix}`;
        } while (isReserved(candidate));
      } else if (seen.has(base)) {
        suffix = Math.max(suffix + 1, 2);
        candidate = `${base}-${suffix}`;
        while (isReserved(candidate)) {
          suffix += 1;
          candidate = `${base}-${suffix}`;
        }
      }
      seen.set(base, suffix);
      reserved.add(candidate);
      node.properties = {
        ...(node.properties ?? {}),
        id: `${prefix}-${candidate}`,
        "data-heading-slug": candidate,
        tabIndex: -1,
      };
    }
  }
  for (const child of node.children ?? []) {
    assignHeadings(child, prefix, reserved, seen);
  }
}

/**
 * Assign deterministic heading slugs and instance-scoped DOM IDs to a rendered
 * task-document preview. Runs after sanitize so the plugin's own attributes are
 * not clobbered; raw HTML remains disabled by the caller.
 */
export function rehypeHeadingSlugs(prefix: string) {
  return () => (tree: HastNode) => {
    const reserved = new Set<string>();
    collectReservedIds(tree, reserved);
    const seen = new Map<string, number>();
    assignHeadings(tree, prefix, reserved, seen);
  };
}
