import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { TooltipProvider } from "@kandev/ui/tooltip";

// Context-backed popover primitives: the content renders only while open, so a
// dropped trigger handler (the control must own the click) fails the test.
vi.mock("@kandev/ui/popover", async () => {
  const React = await import("react");
  const Context = React.createContext<{ open: boolean; setOpen: (open: boolean) => void } | null>(
    null,
  );
  return {
    Popover: ({
      open,
      onOpenChange,
      children,
    }: React.PropsWithChildren<{ open: boolean; onOpenChange: (open: boolean) => void }>) => (
      <Context.Provider value={{ open, setOpen: onOpenChange }}>{children}</Context.Provider>
    ),
    PopoverAnchor: ({ virtualRef }: { virtualRef: { current: unknown } }) => {
      mocks.popoverAnchorRef.current = virtualRef;
      return null;
    },
    PopoverContent: ({
      children,
      onFocusOutside,
      ...props
    }: React.HTMLAttributes<HTMLDivElement> & {
      onFocusOutside?: (event: { preventDefault: () => void }) => void;
    }) => {
      mocks.onFocusOutside.current = onFocusOutside;
      const value = React.useContext(Context)!;
      return value.open ? <div {...props}>{children}</div> : null;
    },
  };
});

const mocks = vi.hoisted(() => ({
  availability: {
    eligible: true,
    reason: null as string | null,
    warning: "none" as "none" | "near" | "cold",
  },
  run: vi.fn().mockResolvedValue(true),
  popoverAnchorRef: { current: null as { current: unknown } | null },
  onFocusOutside: {
    current: undefined as ((event: { preventDefault: () => void }) => void) | undefined,
  },
}));

vi.mock("@/hooks/domains/session/use-handoff-availability", () => ({
  useHandoffAvailability: () => mocks.availability,
}));

vi.mock("@/hooks/domains/session/use-resume-with-handoff", () => ({
  useResumeWithHandoff: () => ({
    run: mocks.run,
    isRunning: false,
    error: null,
    clearError: vi.fn(),
  }),
}));

vi.mock("@/hooks/use-compact-task-chrome", () => ({ useTouchDrawer: () => false }));

vi.mock("@/components/task/handoff/handoff-options-fields", () => ({
  EMPTY_HANDOFF_OPTIONS: { instructions: "", attachedSessionIds: [], discovery: "none" },
  // Emits one option change so a test can prove the panel body is not remounted.
  HandoffOptionsFields: ({
    onChange,
  }: {
    onChange: (patch: { attachedSessionIds: string[] }) => void;
  }) => (
    <button
      type="button"
      data-testid="mock-handoff-toggle"
      onClick={() => onChange({ attachedSessionIds: ["session-2"] })}
    />
  ),
}));

import { ResumeHandoffControl } from "./resume-handoff-control";

const CONTROL_TEST_ID = "resume-handoff-control";

function renderControl() {
  return render(
    <TooltipProvider>
      <ResumeHandoffControl taskId="task-1" sessionId="session-1" />
    </TooltipProvider>,
  );
}

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  mocks.popoverAnchorRef.current = null;
  mocks.onFocusOutside.current = undefined;
});

describe("ResumeHandoffControl", () => {
  it("renders a compact, unlabeled control when there is no cache warning", () => {
    mocks.availability = { eligible: true, reason: null, warning: "none" };
    renderControl();
    const button = screen.getByTestId(CONTROL_TEST_ID) as HTMLButtonElement;
    expect(button.disabled).toBe(false);
    expect(button.textContent ?? "").not.toContain("Resume with handoff");
  });

  it("renders a labeled highlighted control near cache expiry", () => {
    mocks.availability = { eligible: true, reason: null, warning: "near" };
    renderControl();
    expect(screen.getByTestId(CONTROL_TEST_ID).textContent ?? "").toContain("Resume with handoff");
  });

  it("stays visible but disabled when the session cannot be resumed", () => {
    mocks.availability = { eligible: false, reason: "agent_busy", warning: "none" };
    renderControl();
    expect((screen.getByTestId(CONTROL_TEST_ID) as HTMLButtonElement).disabled).toBe(true);
  });

  it("anchors the desktop popover to the control button", () => {
    mocks.availability = { eligible: true, reason: null, warning: "none" };
    renderControl();
    expect(mocks.popoverAnchorRef.current?.current).toBe(screen.getByTestId(CONTROL_TEST_ID));
  });

  it("opens the handoff panel when clicked", () => {
    mocks.availability = { eligible: true, reason: null, warning: "none" };
    renderControl();
    expect(screen.queryByTestId("resume-handoff-popover")).toBeNull();
    fireEvent.click(screen.getByTestId(CONTROL_TEST_ID));
    expect(screen.getByTestId("resume-handoff-popover")).toBeTruthy();
  });

  it("keeps the panel action mounted across option changes", () => {
    mocks.availability = { eligible: true, reason: null, warning: "none" };
    renderControl();
    fireEvent.click(screen.getByTestId(CONTROL_TEST_ID));
    const action = screen.getByTestId("resume-handoff-action");

    fireEvent.click(screen.getByTestId("mock-handoff-toggle"));

    // Same DOM node: an attachment (or any option) change must not remount the
    // panel body, which closes the popover and drops the user's edits.
    expect(screen.getByTestId("resume-handoff-action")).toBe(action);
    expect(screen.getByTestId("resume-handoff-popover")).toBeTruthy();
  });

  it("stays open when focus transiently leaves the popover", () => {
    renderControl();
    fireEvent.click(screen.getByTestId(CONTROL_TEST_ID));

    let prevented = false;
    mocks.onFocusOutside.current?.({
      preventDefault: () => {
        prevented = true;
      },
    });

    expect(prevented).toBe(true);
  });
});
