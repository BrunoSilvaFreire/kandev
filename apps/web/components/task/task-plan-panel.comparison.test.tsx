import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const fixture = vi.hoisted(() => {
  const taskId = "task-1";
  const user = "user";
  const time3 = "2026-08-20T12:00:00.000Z";
  const time2 = "2026-08-20T11:00:00.000Z";
  const time1 = "2026-08-20T10:00:00.000Z";
  const newerPlan = "Newer plan";
  const revisions = [
    {
      id: "revision-3",
      task_id: taskId,
      revision_number: 3,
      title: "Version 3",
      content: newerPlan,
      author_kind: user,
      author_name: user,
      created_at: time3,
      updated_at: time3,
    },
    {
      id: "revision-2",
      task_id: taskId,
      revision_number: 2,
      title: "Version 2",
      content: "New plan",
      author_kind: user,
      author_name: user,
      created_at: time2,
      updated_at: time2,
    },
    {
      id: "revision-1",
      task_id: taskId,
      revision_number: 1,
      title: "Version 1",
      content: "Old plan",
      author_kind: user,
      author_name: user,
      created_at: time1,
      updated_at: time1,
    },
  ];
  const state = {
    tasks: { activeSessionId: null },
    taskSessions: { items: {}, itemsByTaskId: {} },
    taskSessionsByTask: { itemsByTaskId: {} },
    messages: { bySession: {} },
    connection: { status: "connected" },
  };
  return { revisions, state, taskId, user, time1, time2, time3, newerPlan };
});

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) => selector(fixture.state),
}));
vi.mock("@/hooks/use-responsive-breakpoint", () => ({
  useResponsiveBreakpoint: () => ({
    breakpoint: "desktop",
    isMobile: false,
    isFinePointer: true,
  }),
}));
vi.mock("@/hooks/domains/session/use-task-plan", () => ({
  useTaskPlan: () => ({
    plan: {
      id: "plan-1",
      task_id: fixture.taskId,
      title: "Plan",
      content: fixture.newerPlan,
      created_by: fixture.user,
      created_at: fixture.time3,
      updated_at: fixture.time3,
    },
    isLoading: false,
    isSaving: false,
    saveError: null,
    savePlan: vi.fn(),
    revisions: fixture.revisions,
    revisionsError: null,
    isLoadingRevisions: false,
    loadRevisions: vi.fn(),
    loadRevisionContent: async (revisionId: string) =>
      fixture.revisions.find((revision) => revision.id === revisionId)?.content ?? "",
    revertTo: vi.fn().mockResolvedValue(null),
    previewRevisionId: null,
    setPreviewRevision: vi.fn(),
  }),
}));
vi.mock("@/hooks/domains/session/use-plan-draft", () => ({
  usePlanDraft: () => ({
    draftContent: fixture.newerPlan,
    setDraftContent: vi.fn(),
    editorKey: 0,
    isEditorFocused: false,
    handleEmptyStateClick: vi.fn(),
    hasUnsavedChanges: false,
    attemptSave: vi.fn(),
  }),
}));
vi.mock("@/hooks/use-task", () => ({
  useTask: () => ({ id: fixture.taskId, updatedAt: fixture.time3 }),
}));
vi.mock("@/hooks/domains/comments/use-plan-comments", () => ({
  usePlanComments: () => ({
    comments: [],
    editingCommentId: null,
    mutationError: null,
    handleDeleteComment: vi.fn(),
    handleAddComment: vi.fn(),
  }),
}));
vi.mock("@/hooks/domains/comments/use-run-comment", () => ({
  useRunComment: () => ({ runComment: vi.fn() }),
  resolvePlanCommentRunAvailability: () => ({ reason: null }),
}));
vi.mock("./use-plan-selection", () => ({
  usePlanSelection: () => ({
    textSelection: null,
    setTextSelection: vi.fn(),
    handleCommentHighlightClick: vi.fn(),
    handleSelectionClose: vi.fn(),
  }),
}));
vi.mock("./use-plan-find-shortcut", () => ({
  usePlanFindShortcut: () => ({
    isOpen: false,
    query: "",
    setQuery: vi.fn(),
    findNext: vi.fn(),
    findPrev: vi.fn(),
    close: vi.fn(),
    matchInfo: "",
  }),
}));
vi.mock("@/hooks/domains/comments/use-plan-comment-migration", () => ({
  usePlanCommentMigration: () => ({ needsAttention: false }),
}));
vi.mock("./plan-comment-migration-notice", () => ({ PlanCommentMigrationNotice: () => null }));
vi.mock("@/lib/api/domains/task-completion-gates-api", () => ({
  getTaskCompletionGate: vi.fn().mockResolvedValue({ approved_head: false }),
}));
vi.mock("@/lib/routing/client-dynamic", () => ({
  default: () => () => <div data-testid="plan-editor-mock" />,
}));
vi.mock("@/hooks/domains/kanban/use-plan-actions", () => ({
  useImplementPlanRunner: () => vi.fn(),
}));
vi.mock("./chat/implement-plan-button", () => ({
  ImplementPlanButton: () => null,
}));
vi.mock("./plan-download-button", () => ({ PlanDownloadButton: () => null }));
vi.mock("./task-plan-preview-dialog", () => ({ PlanRevisionPreviewDialog: () => null }));
vi.mock("./task-plan-revert-confirm-dialog", () => ({ RevertConfirmDialog: () => null }));
vi.mock("@/lib/toast/sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

import { TaskPlanPanel } from "./task-plan-panel";

beforeEach(() => {
  vi.clearAllMocks();
});

afterEach(() => {
  cleanup();
});

describe("TaskPlanPanel inline comparison", () => {
  it("renders the comparison inside the Plan panel instead of a modal and restores the editor on exit", async () => {
    render(<TaskPlanPanel taskId={fixture.taskId} visible />);
    const panel = screen.getByTestId("plan-panel");
    expect(within(panel).getByTestId("plan-editor-mock")).toBeTruthy();

    fireEvent.click(within(panel).getByTestId("plan-compare-revisions-button"));
    const comparison = await within(panel).findByTestId("plan-revision-diff-view");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(within(comparison).getByText("Compare v2 → v3")).toBeTruthy();
    await waitFor(() =>
      expect(within(comparison).getByTestId("plan-revision-diff-body").textContent).toContain(
        "Newer plan",
      ),
    );
    expect(screen.queryByTestId("plan-editor-mock")).toBeNull();

    fireEvent.click(within(comparison).getByTestId("plan-revision-diff-close"));
    expect(screen.queryByTestId("plan-revision-diff-view")).toBeNull();
    expect(within(panel).getByTestId("plan-editor-mock")).toBeTruthy();
  });

  it("switches the older revision inside the same inline Plan view", async () => {
    render(<TaskPlanPanel taskId={fixture.taskId} visible />);
    fireEvent.click(screen.getByTestId("plan-compare-revisions-button"));
    const panel = screen.getByTestId("plan-panel");
    await waitFor(() =>
      expect(within(panel).getByTestId("plan-revision-diff-body").textContent).toContain(
        "Newer plan",
      ),
    );
    fireEvent.change(within(panel).getByTestId("plan-diff-older-select"), {
      target: { value: "revision-1" },
    });
    expect(within(panel).getByTestId("plan-diff-older-label").textContent).toBe(
      "Older revision v1",
    );
    expect(within(panel).getByTestId("plan-revision-diff-view").textContent).toContain(
      "Compare v1 → v3",
    );
    await waitFor(() =>
      expect(within(panel).getByTestId("plan-revision-diff-body").textContent).toContain(
        "Old plan",
      ),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
