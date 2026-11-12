import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
vi.mock("./use-kandev-reference-click", () => ({ useKandevReferenceClick: () => vi.fn() }));

import { KandevReferenceBadge } from "./KandevReferenceBadge";

afterEach(() => cleanup());

describe("KandevReferenceBadge", () => {
  it("renders malformed Kandev references as visibly unavailable", () => {
    render(
      <KandevReferenceBadge href="kandev://task/not-a-task">Broken target</KandevReferenceBadge>,
    );

    const badge = screen.getByText("Broken target");
    expect(badge.getAttribute("aria-disabled")).toBe("true");
    expect(badge.getAttribute("title")).toBe("task:referenceUnavailable");
    expect(badge.closest("a")).toBeNull();
  });
});
