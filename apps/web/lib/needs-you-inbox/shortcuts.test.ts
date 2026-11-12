import { describe, expect, it } from "vitest";
import { isEditableElement, resolveTriageShortcut, type ShortcutEventLike } from "./shortcuts";

function event(overrides: Partial<ShortcutEventLike> = {}): ShortcutEventLike {
  return { key: "j", target: null, ...overrides };
}

function element(tagName: string, extras: Record<string, unknown> = {}) {
  return { tagName, closest: () => null, ...extras } as unknown as EventTarget;
}

describe("isEditableElement", () => {
  it("recognizes input, textarea, select, and contenteditable", () => {
    expect(isEditableElement(element("INPUT"))).toBe(true);
    expect(isEditableElement(element("TEXTAREA"))).toBe(true);
    expect(isEditableElement(element("SELECT"))).toBe(true);
    expect(isEditableElement(element("DIV", { isContentEditable: true }))).toBe(true);
    expect(isEditableElement(element("DIV"))).toBe(false);
    expect(isEditableElement(null)).toBe(false);
  });

  it("recognizes a nested textbox role via closest", () => {
    const target = {
      tagName: "SPAN",
      closest: (selector: string) => (selector.includes("role='textbox'") ? {} : null),
    } as unknown as EventTarget;
    expect(isEditableElement(target)).toBe(true);
  });
});

describe("resolveTriageShortcut", () => {
  it("maps the documented keys", () => {
    expect(resolveTriageShortcut(event({ key: "j" }), false)).toBe("next");
    expect(resolveTriageShortcut(event({ key: "k" }), false)).toBe("previous");
    expect(resolveTriageShortcut(event({ key: "x" }), false)).toBe("toggleSelect");
    expect(resolveTriageShortcut(event({ key: "Enter" }), false)).toBe("expand");
    expect(resolveTriageShortcut(event({ key: "e" }), false)).toBe("dismiss");
    expect(resolveTriageShortcut(event({ key: "s" }), false)).toBe("snooze");
    expect(resolveTriageShortcut(event({ key: "/" }), false)).toBe("search");
  });

  it("ignores shortcuts while an overlay is open", () => {
    expect(resolveTriageShortcut(event({ key: "j" }), true)).toBeNull();
  });

  it("ignores shortcuts while typing in a field", () => {
    expect(resolveTriageShortcut(event({ key: "j", target: element("INPUT") }), false)).toBeNull();
  });

  it("ignores modified and repeated keys", () => {
    expect(resolveTriageShortcut(event({ key: "j", metaKey: true }), false)).toBeNull();
    expect(resolveTriageShortcut(event({ key: "j", ctrlKey: true }), false)).toBeNull();
    expect(resolveTriageShortcut(event({ key: "j", altKey: true }), false)).toBeNull();
    expect(resolveTriageShortcut(event({ key: "j", repeat: true }), false)).toBeNull();
  });

  it("returns null for an unmapped key", () => {
    expect(resolveTriageShortcut(event({ key: "q" }), false)).toBeNull();
  });
});
