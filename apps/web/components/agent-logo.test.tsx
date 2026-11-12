import { cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mockTheme = vi.hoisted(() => ({ resolvedTheme: "dark" as "dark" | "light" }));
const mockFetch = vi.fn();

vi.mock("@/components/theme/app-theme", () => ({ useTheme: () => mockTheme }));
vi.mock("@/lib/config", () => ({ getBackendConfig: () => ({ apiBaseUrl: "http://api" }) }));

import { AgentLogo } from "./agent-logo";

afterEach(cleanup);
beforeEach(() => {
  vi.stubGlobal("fetch", mockFetch);
  vi.stubGlobal("URL", { ...URL, createObjectURL: vi.fn(() => "blob:logo") });
  mockFetch.mockReset();
});

describe("AgentLogo", () => {
  it("does not request a logo for the virtual dynamic family", () => {
    const { container } = render(<AgentLogo agentName="dynamic" />);
    expect(container.querySelector("svg")).toBeTruthy();
    expect(mockFetch).not.toHaveBeenCalled();
  });

  it("caches a failed logo request across remounts", async () => {
    mockFetch.mockResolvedValue({ ok: false, status: 404 });
    const first = render(<AgentLogo agentName="unknown-family" />);
    await waitFor(() => expect(mockFetch).toHaveBeenCalledTimes(1));
    first.unmount();
    render(<AgentLogo agentName="unknown-family" />);
    await Promise.resolve();
    expect(mockFetch).toHaveBeenCalledTimes(1);
  });

  it("renders a valid fetched logo", async () => {
    mockFetch.mockResolvedValue({ ok: true, blob: async () => new Blob(["logo"]) });
    const { container } = render(<AgentLogo agentName="valid-family" />);
    await waitFor(() =>
      expect(container.querySelector("img")?.getAttribute("src")).toBe("blob:logo"),
    );
  });
});
