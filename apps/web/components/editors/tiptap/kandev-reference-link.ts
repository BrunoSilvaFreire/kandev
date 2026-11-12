import Link from "@tiptap/extension-link";
import { mergeAttributes } from "@tiptap/core";
import { parseKandevReference } from "@/lib/kandev-links/parser";

const BADGE_CLASSES =
  "kandev-reference-badge inline-flex items-center rounded-md border px-2 py-0.5 text-xs font-medium no-underline align-baseline bg-secondary text-secondary-foreground border-border";
const UNAVAILABLE_CLASSES = "kandev-reference-unavailable opacity-60 cursor-not-allowed";

/** Link mark shared by editable and read-only plan content. */
export const KandevReferenceLink = Link.extend({
  renderHTML({ HTMLAttributes }) {
    const href = typeof HTMLAttributes.href === "string" ? HTMLAttributes.href : "";
    if (!href.toLowerCase().startsWith("kandev:")) return ["a", HTMLAttributes, 0];

    const reference = parseKandevReference(href);
    const available = reference !== null && reference.kind !== "step";
    return [
      "a",
      mergeAttributes(HTMLAttributes, {
        class: available ? BADGE_CLASSES : `${BADGE_CLASSES} ${UNAVAILABLE_CLASSES}`,
        "aria-disabled": available ? null : "true",
        target: "_self",
      }),
      0,
    ];
  },
});
