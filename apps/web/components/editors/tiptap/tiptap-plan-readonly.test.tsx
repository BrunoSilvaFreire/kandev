import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@/components/theme/app-theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("@/lib/kandev-links/use-kandev-reference-click", () => ({
  useKandevReferenceClick: () => vi.fn(),
}));

import { PlanReadOnlyMarkdown } from "./tiptap-plan-readonly";

afterEach(() => cleanup());

describe("PlanReadOnlyMarkdown Kandev references", () => {
  it("renders supported references as badges and unsupported steps as disabled", async () => {
    render(
      <PlanReadOnlyMarkdown
        content={
          "[Task](kandev://task/11111111-1111-4111-8111-111111111111) [Step](kandev://task/11111111-1111-4111-8111-111111111111/step/22222222-2222-4222-8222-222222222222)"
        }
      />,
    );

    await waitFor(() => expect(screen.getByRole("link", { name: "Task" })).toBeTruthy());
    expect(screen.getByRole("link", { name: "Task" }).className).toContain(
      "kandev-reference-badge",
    );
    expect(screen.getByRole("link", { name: "Step" }).getAttribute("aria-disabled")).toBe("true");
  });
});
