import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import type { TiptapEditorHTMLElement } from "@tiptap/core";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StateProvider, useAppStoreApi } from "@/components/state-provider";
import { ToastProvider } from "@/components/toast-provider";
import { TooltipProvider } from "@kandev/ui/tooltip";
import type { ResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import type { TaskSession } from "@/lib/types/http";

const mocks = vi.hoisted(() => ({
  getTaskCompletionGate: vi.fn(),
  breakpoint: {
    breakpoint: "desktop",
    isMobile: false,
    isTablet: false,
    isDesktop: true,
    isCompactDesktop: false,
    isFullDesktop: true,
    isFinePointer: true,
    usesDesktopWorkbench: true,
  } as ResponsiveBreakpoint,
}));

vi.mock("@/lib/api/domains/task-completion-gates-api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/api/domains/task-completion-gates-api")>()),
  getTaskCompletionGate: (...args: unknown[]) => mocks.getTaskCompletionGate(...args),
}));
vi.mock("@/lib/ws/connection", () => ({
  getWebSocketClient: () => ({ request: vi.fn(), subscribe: () => () => {} }),
}));
vi.mock("@/hooks/use-responsive-breakpoint", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/use-responsive-breakpoint")>()),
  useResponsiveBreakpoint: () => mocks.breakpoint,
}));
vi.mock("@/components/theme/app-theme", () => ({ useTheme: () => ({ resolvedTheme: "light" }) }));
vi.mock("@/components/shared/mermaid-error-toast", () => ({
  useMermaidErrorToast: () => undefined,
}));
vi.mock("@/hooks/domains/comments/use-plan-comment-migration", () => ({
  usePlanCommentMigration: () => ({ needsAttention: false }),
}));
vi.mock("@/components/editors/tiptap/plan-bubble-menu", () => ({
  PLAN_FORMATTING_TOOLBAR_HEIGHT_PX: 48,
  PlanBubbleMenu: () => null,
}));
vi.mock("@/components/editors/tiptap/plan-drag-handle", () => ({ PlanDragHandle: () => null }));
vi.mock("@/components/editors/tiptap/plan-slash-menu", () => ({ PlanSlashMenu: () => null }));

import { TaskPlanPanel } from "./task-plan-panel";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function renderWithStore(taskId: string) {
  let storeApi: ReturnType<typeof useAppStoreApi> | null = null;
  function CaptureStore() {
    storeApi = useAppStoreApi();
    return null;
  }
  const view = render(
    <StateProvider>
      <CaptureStore />
      <ToastProvider>
        <TooltipProvider>
          <TaskPlanPanel taskId={taskId} visible />
        </TooltipProvider>
      </ToastProvider>
    </StateProvider>,
  );
  return { ...view, store: storeApi! };
}

describe("TaskPlanPanel approved-head presentation (A1)", () => {
  it("shows the approved badge and sets the editor read-only when an approval receipt exists before enrollment", async () => {
    mocks.getTaskCompletionGate.mockResolvedValue({
      task_id: "task-approved",
      workspace_id: "ws-1",
      revision: 0,
      approved_head: true,
      criteria: [],
      blocked: false,
    });

    const { container } = renderWithStore("task-approved");

    await waitFor(() => {
      expect(screen.getByTestId("plan-approved-badge")).toBeTruthy();
    });
    await waitFor(() => {
      const el = container.querySelector<TiptapEditorHTMLElement>(".ProseMirror");
      expect(el?.editor?.isEditable).toBe(false);
    });
  });

  it("refreshes and locks an already-open panel as soon as approval lands before enrollment", async () => {
    const liveTaskId = "task-live-approve";
    const liveSessionId = "sess-live-approve";
    let approved = false;
    mocks.getTaskCompletionGate.mockImplementation(async () => ({
      task_id: liveTaskId,
      workspace_id: "ws-1",
      revision: 0,
      approved_head: approved,
      criteria: [],
      blocked: false,
    }));

    const { container, store } = renderWithStore(liveTaskId);

    act(() => {
      store.getState().setTaskSessionsForTask(
        liveTaskId,
        [
          {
            id: liveSessionId,
            task_id: liveTaskId,
            state: "WAITING_FOR_INPUT",
            pending_action: "clarification",
            pending_action_revision: { epoch: "1", sequence: 1 },
          } as TaskSession,
        ],
        {},
      );
      store.getState().setActiveSession(liveTaskId, liveSessionId);
    });

    await waitFor(() => {
      const el = container.querySelector<TiptapEditorHTMLElement>(".ProseMirror");
      expect(el?.editor?.isEditable).toBe(true);
    });
    expect(screen.queryByTestId("plan-approved-badge")).toBeNull();

    // Simulate approval clearing the clarification pending action without editing the plan or enrolling criteria.
    approved = true;
    act(() => {
      store
        .getState()
        .setTaskSessionPendingAction(liveSessionId, null, { epoch: "1", sequence: 2 }, liveTaskId);
    });

    await waitFor(() => {
      expect(screen.getByTestId("plan-approved-badge")).toBeTruthy();
    });
    await waitFor(() => {
      const el = container.querySelector<TiptapEditorHTMLElement>(".ProseMirror");
      expect(el?.editor?.isEditable).toBe(false);
    });
  });
});
