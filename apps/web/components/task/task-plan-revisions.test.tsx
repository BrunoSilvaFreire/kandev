import { useState, type ComponentProps } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { TaskPlanRevision } from "@/lib/types/http";

import { TaskPlanRevisions } from "./task-plan-revisions";
import {
  PlanRevisionComparisonView,
  type PlanComparisonSelection,
} from "./task-plan-comparison-view";

const COMPARE_BUTTON_TEST_ID = "plan-compare-revisions-button";
const AGENT_AUTHOR = "Claude Sonnet";
const OLDER_LABEL_TEST_ID = "plan-diff-older-label";
const INLINE_CHANGE_TEST_ID = "plan-revision-diff-inline-change";
const DIFF_BODY_TEST_ID = "plan-revision-diff-body";
const DIFF_VIEW_TEST_ID = "plan-revision-diff-view";
const RESTORE_BUTTON_TEST_ID = "plan-revision-diff-restore";
const REVISION_TWO = "revision-2";
const mocks = vi.hoisted(() => ({
  breakpoint: { isFinePointer: true },
  toast: { success: vi.fn(), error: vi.fn() },
  sessions: {} as Record<string, unknown>,
}));

const restorePopoverTestId = "plan-revision-restore-confirm-popover";
const restoreInlineTestId = "plan-revision-restore-inline-confirmation";
const restoreButtonTestId = "plan-revision-revert-button";
const restoreConfirmTestId = "plan-revision-restore-confirm";
const deltaTestId = "plan-revision-delta";

vi.mock("@/hooks/use-responsive-breakpoint", () => ({
  useResponsiveBreakpoint: () => mocks.breakpoint,
}));

vi.mock("@/components/state-provider", () => ({
  useAppStore: (selector: (state: unknown) => unknown) =>
    selector({ tasks: { activeSessionId: null }, taskSessions: { items: mocks.sessions } }),
}));

vi.mock("@/lib/toast/sonner", () => ({ toast: mocks.toast }));
vi.mock("@/components/agent-logo", () => ({ AgentLogo: () => null }));
vi.mock("./task-plan-preview-dialog", () => ({ PlanRevisionPreviewDialog: () => null }));

function revision(
  revisionNumber: number,
  overrides: Partial<TaskPlanRevision> = {},
): TaskPlanRevision {
  return {
    id: `revision-${revisionNumber}`,
    task_id: "task-1",
    revision_number: revisionNumber,
    title: `Version ${revisionNumber}`,
    content: `Plan ${revisionNumber}`,
    author_kind: "user",
    author_name: "user",
    created_at: "2026-08-20T10:00:00.000Z",
    updated_at: "2026-08-20T10:00:00.000Z",
    ...overrides,
  };
}

function renderHistory(
  onRevert = vi.fn().mockResolvedValue(revision(3)),
  revisions: TaskPlanRevision[] = [revision(2), revision(1)],
) {
  const props = {
    taskId: "task-1",
    revisions,
    isLoading: false,
    onOpen: vi.fn(),
    onRevert,
    loadRevisionContent: vi.fn().mockResolvedValue("content"),
    previewRevisionId: null,
    setPreviewRevision: vi.fn(),
    comparison: null,
    onComparisonChange: vi.fn(),
    confirmTarget: null,
    onConfirmTargetChange: vi.fn(),
  };
  const view = render(<TaskPlanRevisions {...props} isSaving={false} />);
  fireEvent.click(screen.getByTestId("plan-rewind-button"));
  return {
    setSaving: (isSaving: boolean) =>
      view.rerender(<TaskPlanRevisions {...props} isSaving={isSaving} />),
  };
}

function revisionRow(revisionNumber: number) {
  return screen
    .getAllByTestId("plan-revision-row")
    .find(
      (row) => row.getAttribute("data-revision-number") === String(revisionNumber),
    ) as HTMLElement;
}

function olderRevisionRow() {
  return revisionRow(1);
}

describe("TaskPlanRevisions restore confirmation", () => {
  beforeEach(() => {
    mocks.breakpoint.isFinePointer = true;
    mocks.toast.success.mockReset();
    mocks.toast.error.mockReset();
  });

  afterEach(cleanup);

  it("anchors desktop confirmation to the revision action and preserves cancel", async () => {
    const onRevert = vi.fn().mockResolvedValue(revision(3));
    renderHistory(onRevert);

    const row = olderRevisionRow();
    const restore = within(row).getByTestId(restoreButtonTestId);
    fireEvent.click(restore);

    const confirmation = await screen.findByTestId(restorePopoverTestId);
    expect(confirmation.textContent).toContain("Restore to version 1?");
    expect(screen.queryByTestId("plan-revert-confirm-dialog")).toBeNull();

    fireEvent.click(within(confirmation).getByRole("button", { name: "Cancel" }));

    await waitFor(() => expect(screen.queryByTestId(restorePopoverTestId)).toBeNull());
    expect(onRevert).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(restore);
  });

  it("confirms the named desktop revision exactly once", async () => {
    const onRevert = vi.fn().mockResolvedValue(revision(3));
    renderHistory(onRevert);

    const row = olderRevisionRow();
    fireEvent.click(within(row).getByTestId(restoreButtonTestId));
    const confirmation = await screen.findByTestId(restorePopoverTestId);
    fireEvent.click(within(confirmation).getByTestId(restoreConfirmTestId));

    await waitFor(() => expect(onRevert).toHaveBeenCalledTimes(1));
    expect(onRevert).toHaveBeenCalledWith("revision-1");
    expect(mocks.toast.success).toHaveBeenCalledWith("Plan restored to v1");
  });

  it("morphs the phone row into 44px inline actions without an overlay", async () => {
    mocks.breakpoint.isFinePointer = false;
    renderHistory();

    const row = olderRevisionRow();
    fireEvent.click(within(row).getByTestId(restoreButtonTestId));

    const confirmation = await screen.findByTestId(restoreInlineTestId);
    expect(confirmation.textContent).toContain("v1");
    expect(screen.queryByTestId(restorePopoverTestId)).toBeNull();
    expect(within(confirmation).getByRole("button", { name: "Restore v1" }).className).toContain(
      "h-11",
    );
    expect(within(confirmation).getByRole("button", { name: "Restore v1" }).className).toContain(
      "min-w-11",
    );
  });

  it("clears the phone confirmation when plan history closes", async () => {
    mocks.breakpoint.isFinePointer = false;
    renderHistory();

    fireEvent.click(within(olderRevisionRow()).getByTestId(restoreButtonTestId));
    await screen.findByTestId(restoreInlineTestId);

    fireEvent.click(screen.getByTestId("plan-rewind-button"));
    await waitFor(() => expect(screen.queryByTestId("plan-revisions-popover")).toBeNull());
    fireEvent.click(screen.getByTestId("plan-rewind-button"));

    await screen.findByTestId("plan-revisions-popover");
    expect(screen.queryByTestId(restoreInlineTestId)).toBeNull();
  });

  it.each([
    { surface: "desktop", isFinePointer: true, testId: restorePopoverTestId },
    {
      surface: "phone",
      isFinePointer: false,
      testId: restoreInlineTestId,
    },
  ])(
    "disables open $surface confirmation actions when saving starts",
    async ({ isFinePointer, testId }) => {
      mocks.breakpoint.isFinePointer = isFinePointer;
      const onRevert = vi.fn().mockResolvedValue(revision(3));
      const { setSaving } = renderHistory(onRevert);

      fireEvent.click(within(olderRevisionRow()).getByTestId(restoreButtonTestId));
      const confirmation = await screen.findByTestId(testId);
      setSaving(true);

      expect(
        (within(confirmation).getByRole("button", { name: "Cancel" }) as HTMLButtonElement)
          .disabled,
      ).toBe(true);
      const confirm = within(confirmation).getByTestId(restoreConfirmTestId);
      expect(confirm).toHaveProperty("disabled", true);
      fireEvent.click(confirm);
      expect(onRevert).not.toHaveBeenCalled();
    },
  );
});

describe("TaskPlanRevisions metadata", () => {
  beforeEach(() => {
    mocks.breakpoint.isFinePointer = true;
  });

  afterEach(cleanup);

  it("shows character count and signed delta vs the previous version", () => {
    renderHistory(vi.fn(), [
      revision(2, { content_length: 1190 }),
      revision(1, { content_length: 41802 }),
    ]);

    const newer = revisionRow(2);
    expect(within(newer).getByTestId("plan-revision-char-count").textContent).toBe("1,190 chars");
    expect(within(newer).getByTestId(deltaTestId).textContent).toBe("−40,612");

    // The oldest revision has no predecessor in the list, so no delta renders.
    const older = revisionRow(1);
    expect(within(older).getByTestId("plan-revision-char-count").textContent).toBe("41,802 chars");
    expect(within(older).queryByTestId(deltaTestId)).toBeNull();
  });

  it("renders a positive delta when content grows", () => {
    renderHistory(vi.fn(), [
      revision(2, { content_length: 150 }),
      revision(1, { content_length: 100 }),
    ]);

    expect(within(revisionRow(2)).getByTestId(deltaTestId).textContent).toBe("+50");
  });

  it("omits the delta entirely when char counts are unknown", () => {
    renderHistory(vi.fn(), [revision(2), revision(1)]);

    expect(within(revisionRow(2)).queryByTestId(deltaTestId)).toBeNull();
  });

  it("renders the workflow step badge stamped on the revision", () => {
    renderHistory(vi.fn(), [
      revision(2, {
        workflow_step_id: "step-build",
        workflow_step_name: "Build",
        workflow_step_color: "bg-blue-500",
      }),
      revision(1),
    ]);

    const badge = within(revisionRow(2)).getByTestId("workflow-message-badge");
    expect(badge.textContent).toContain("Build");
    expect(within(revisionRow(1)).queryByTestId("workflow-message-badge")).toBeNull();
  });

  it("shows a coalesce hint only when updated_at differs from created_at", () => {
    renderHistory(vi.fn(), [
      revision(2, {
        created_at: "2026-08-20T10:00:00.000Z",
        updated_at: "2026-08-20T10:05:00.000Z",
      }),
      revision(1),
    ]);

    expect(within(revisionRow(2)).getByTestId("plan-revision-coalesced-hint")).toBeTruthy();
    expect(within(revisionRow(1)).queryByTestId("plan-revision-coalesced-hint")).toBeNull();
  });
});

describe("TaskPlanRevisions browsing", () => {
  beforeEach(() => {
    mocks.breakpoint.isFinePointer = true;
    mocks.sessions = {
      "session-architect": { id: "session-architect", name: "Architect", task_id: "task-1" },
    };
  });

  afterEach(cleanup);

  it("filters superseded revisions by title and author while keeping current hidden", () => {
    renderHistory(vi.fn(), [
      revision(4, { title: "Current rollout", author_kind: "user", author_name: "user" }),
      revision(2, {
        title: "Retention rollout",
        author_kind: "agent",
        author_name: AGENT_AUTHOR,
        author_session_id: "session-architect",
      }),
    ]);
    fireEvent.change(screen.getByTestId("plan-history-artifact-status-filter"), {
      target: { value: "superseded" },
    });
    fireEvent.change(screen.getByTestId("plan-history-artifact-search-input"), {
      target: { value: "Retention" },
    });
    fireEvent.change(screen.getByTestId("plan-history-artifact-author-filter"), {
      target: { value: "agent:claude sonnet" },
    });
    expect(screen.getAllByTestId("plan-revision-row")).toHaveLength(1);
    const row = revisionRow(2);
    expect(row.textContent).toContain("Retention rollout · Revision 2");
    expect(within(row).getByTestId("artifact-status-badge").textContent).toBe("Superseded");
    expect(screen.queryByText("Current rollout · Revision 4")).toBeNull();
    const source = within(row).getByTestId("plan-revision-source-action");
    expect(source.textContent).toBe("Architect");
    expect(source.getAttribute("href")).toBe("/t/task-1?sessionId=session-architect");
  });

  it("uses the shared author badge and resolved label for plan revisions", () => {
    renderHistory(vi.fn(), [
      revision(2, { author_kind: "agent", author_name: AGENT_AUTHOR }),
      revision(1, { author_kind: "user", author_name: "user" }),
    ]);
    const agentAuthor = within(revisionRow(2)).getByTestId("plan-revision-author");
    const userAuthor = within(revisionRow(1)).getByTestId("plan-revision-author");
    expect(agentAuthor.textContent).toBe(AGENT_AUTHOR);
    expect(agentAuthor.getAttribute("data-slot")).toBe("badge");
    expect(userAuthor.textContent).toBe("User");
    expect(userAuthor.getAttribute("data-slot")).toBe("badge");
  });

  it("shows Unknown source when the producing session is outside the loaded task", () => {
    renderHistory(vi.fn(), [
      revision(1, {
        title: "External author",
        author_kind: "agent",
        author_name: AGENT_AUTHOR,
        author_session_id: "missing-session",
      }),
    ]);
    const source = within(revisionRow(1)).getByTestId("plan-revision-source-action");
    expect(source.tagName).toBe("SPAN");
    expect(source.textContent).toBe("Unknown source");
  });

  it("shows no matching revisions and clears filters", () => {
    renderHistory(vi.fn(), [revision(2, { title: "Alpha" }), revision(1, { title: "Beta" })]);
    fireEvent.change(screen.getByTestId("plan-history-artifact-search-input"), {
      target: { value: "missing" },
    });
    expect(screen.getByText("No matching revisions")).toBeTruthy();
    fireEvent.click(screen.getByTestId("plan-history-artifact-clear-filters"));
    expect(screen.getAllByTestId("plan-revision-row")).toHaveLength(2);
  });
});

// eslint-disable-next-line max-lines-per-function -- toolbar comparison cases share one revision fixture.
describe("TaskPlanRevisions compare revisions toolbar", () => {
  beforeEach(() => {
    mocks.breakpoint.isFinePointer = true;
    mocks.sessions = {};
  });
  afterEach(cleanup);

  const CONTENT: Record<string, string> = {
    "revision-4": "Keep 14 days.\nAdded line\nUnchanged",
    "revision-3": "Keep 7 days.\nRemoved line\nUnchanged",
    [REVISION_TWO]: "Keep 2 days.\nOlder line\nUnchanged",
    "revision-5": "Keep 21 days.\nAdded line\nUnchanged",
  };

  type RevisionsProps = Omit<
    ComponentProps<typeof TaskPlanRevisions>,
    "comparison" | "onComparisonChange" | "confirmTarget" | "onConfirmTargetChange"
  >;

  function ComparisonHarness(props: RevisionsProps) {
    const [comparison, setComparison] = useState<PlanComparisonSelection | null>(null);
    const [confirmTarget, setConfirmTarget] = useState<TaskPlanRevision | null>(null);
    return (
      <>
        <TaskPlanRevisions
          {...props}
          comparison={comparison}
          onComparisonChange={setComparison}
          confirmTarget={confirmTarget}
          onConfirmTargetChange={setConfirmTarget}
        />
        {comparison && (
          <PlanRevisionComparisonView
            taskId={props.taskId}
            selection={comparison}
            revisions={props.revisions}
            loadContent={props.loadRevisionContent}
            onClose={() => setComparison(null)}
            onSelectBefore={(beforeId) =>
              setComparison((current) => (current ? { ...current, beforeId } : current))
            }
            onRestoreOlder={(revisionId) => {
              const revision = props.revisions.find((candidate) => candidate.id === revisionId);
              if (revision) setConfirmTarget(revision);
            }}
          />
        )}
      </>
    );
  }

  function renderToolbar(
    revisions: TaskPlanRevision[],
    load = vi.fn(async (id: string) => CONTENT[id] ?? ""),
  ) {
    const props: RevisionsProps = {
      taskId: "task-1",
      revisions,
      isLoading: false,
      isSaving: false,
      onOpen: vi.fn(),
      onRevert: vi.fn().mockResolvedValue(revision(6)),
      loadRevisionContent: load,
      previewRevisionId: null,
      setPreviewRevision: vi.fn(),
    };
    const view = render(<ComparisonHarness {...props} />);
    return { view, props, load };
  }

  it("opens current versus previous from the toolbar and switches the older revision", async () => {
    const revisions = [revision(4), revision(3), revision(2)];
    const { load } = renderToolbar(revisions);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    const dialog = await screen.findByTestId(DIFF_VIEW_TEST_ID);
    expect(within(dialog).getByText("Compare v3 → v4")).toBeTruthy();
    expect(screen.getByTestId(OLDER_LABEL_TEST_ID).textContent).toBe("Older revision v3");
    expect(screen.getByTestId("plan-diff-newer-label").textContent).toContain(
      "Current revision v4",
    );
    await waitFor(() =>
      expect(screen.getAllByTestId(INLINE_CHANGE_TEST_ID).map((node) => node.textContent)).toEqual(
        expect.arrayContaining(["7", "14"]),
      ),
    );
    expect(screen.getByTestId(DIFF_BODY_TEST_ID).textContent).toContain("Removed line");
    expect(screen.getByTestId(DIFF_BODY_TEST_ID).textContent).toContain("Added line");
    const addLine = screen
      .getAllByTestId("plan-revision-diff-line")
      .find((line) => line.getAttribute("data-line-kind") === "add");
    expect(addLine).toBeTruthy();
    const prefix = addLine?.querySelector<HTMLElement>('[data-testid="plan-revision-diff-prefix"]');
    expect(prefix?.textContent).toBe("+");
    expect(prefix?.getAttribute("aria-hidden")).toBeNull();
    fireEvent.click(screen.getByTestId("plan-revision-diff-mode-split"));
    expect(screen.getAllByTestId(INLINE_CHANGE_TEST_ID).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByTestId("plan-revision-diff-mode-unified"));

    fireEvent.change(screen.getByTestId("plan-diff-older-select"), {
      target: { value: REVISION_TWO },
    });
    await waitFor(() => expect(within(dialog).getByText("Compare v2 → v4")).toBeTruthy());
    expect(screen.getByTestId(OLDER_LABEL_TEST_ID).textContent).toBe("Older revision v2");
    await waitFor(() =>
      expect(screen.getAllByTestId(INLINE_CHANGE_TEST_ID).map((node) => node.textContent)).toEqual(
        expect.arrayContaining(["2", "14"]),
      ),
    );
    expect(load).toHaveBeenCalledWith(REVISION_TWO);
    expect(load).toHaveBeenCalledWith("revision-4");
  });

  it("disables compare with accessible help when fewer than two revisions exist", () => {
    renderToolbar([revision(1)]);
    const button = screen.getByTestId(COMPARE_BUTTON_TEST_ID);
    expect(button).toHaveProperty("disabled", true);
    expect(button.getAttribute("title")).toBe("At least two revisions are required");
    expect(screen.getByText("At least two revisions are required")).toBeTruthy();
  });

  it("keeps the pair through updates and a new head, then reopens on the newest pair", async () => {
    const load = vi.fn(async (id: string) => CONTENT[id] ?? "");
    const { view, props } = renderToolbar([revision(4), revision(3), revision(2)], load);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    await waitFor(() =>
      expect(screen.getAllByTestId(INLINE_CHANGE_TEST_ID).length).toBeGreaterThan(0),
    );
    fireEvent.change(screen.getByTestId("plan-diff-older-select"), {
      target: { value: REVISION_TWO },
    });
    await waitFor(() =>
      expect(screen.getByTestId(OLDER_LABEL_TEST_ID).textContent).toContain("v2"),
    );

    // Coalesced v4 update refreshes the diff for v4.
    const updatedV4 = revision(4, {
      updated_at: "2026-08-20T11:00:00.000Z",
      content: "Keep 21 days.",
    });
    CONTENT["revision-4"] = "Keep 21 days.\nAdded line\nUnchanged";
    view.rerender(
      <ComparisonHarness {...props} revisions={[updatedV4, revision(3), revision(2)]} />,
    );
    await waitFor(() =>
      expect(screen.getAllByTestId(INLINE_CHANGE_TEST_ID).map((n) => n.textContent)).toContain(
        "21",
      ),
    );

    // A new head v5 appears; the open pair stays v2 → v4 and v4 loses its current mark.
    view.rerender(
      <ComparisonHarness
        {...props}
        revisions={[revision(5), updatedV4, revision(3), revision(2)]}
      />,
    );
    expect(screen.getByTestId(OLDER_LABEL_TEST_ID).textContent).toContain("v2");
    expect(screen.getByTestId("plan-diff-newer-label").textContent).toContain("Newer revision v4");
    expect(screen.queryByTestId("plan-diff-current-badge")).toBeNull();

    // Closing and reopening from the toolbar picks the newest pair v4 → v5.
    fireEvent.click(screen.getByTestId("plan-revision-diff-close"));
    await waitFor(() => expect(screen.queryByTestId(DIFF_VIEW_TEST_ID)).toBeNull());
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    await waitFor(() => expect(screen.getByText("Compare v4 → v5")).toBeTruthy());
    expect(screen.getByTestId(OLDER_LABEL_TEST_ID).textContent).toContain("v4");
    expect(screen.getByTestId("plan-diff-newer-label").textContent).toContain(
      "Current revision v5",
    );
  });

  it("shows identical snapshots as no changes", async () => {
    const load = vi.fn(async () => "same content");
    renderToolbar([revision(2), revision(1)], load);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    expect(await screen.findByText("No changes between these revisions")).toBeTruthy();
  });

  it("shows an error with retry and no stale diff when a selected revision fails to load", async () => {
    let failV2 = true;
    const load = vi.fn(async (id: string) => {
      if (id === REVISION_TWO && failV2) throw new Error("boom");
      return CONTENT[id] ?? "";
    });
    renderToolbar([revision(4), revision(3), revision(2)], load);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    await waitFor(() =>
      expect(screen.getByTestId(DIFF_BODY_TEST_ID).textContent).toContain("Keep 7 days."),
    );
    fireEvent.change(screen.getByTestId("plan-diff-older-select"), {
      target: { value: REVISION_TWO },
    });
    expect(await screen.findByText("Could not load revisions")).toBeTruthy();
    expect(screen.getByTestId("plan-revision-diff-summary").textContent).not.toContain("Loading");
    expect(screen.getByTestId(DIFF_BODY_TEST_ID).textContent).not.toContain("Keep 7 days.");
    failV2 = false;
    fireEvent.click(screen.getByTestId("plan-revision-diff-retry"));
    await waitFor(() =>
      expect(screen.getByTestId(DIFF_BODY_TEST_ID).textContent).toContain("Keep 2 days."),
    );
    expect(screen.getByTestId(RESTORE_BUTTON_TEST_ID).textContent).toContain("Restore v2");
  });

  it("shows selected revision unavailable and removes restore when a selection disappears", async () => {
    const { view, props } = renderToolbar([revision(4), revision(3), revision(2)]);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    await screen.findByTestId(RESTORE_BUTTON_TEST_ID);
    view.rerender(<ComparisonHarness {...props} revisions={[revision(4), revision(2)]} />);
    expect(screen.getByText("Selected revision is unavailable")).toBeTruthy();
    expect(screen.queryByTestId(RESTORE_BUTTON_TEST_ID)).toBeNull();
  });

  it("asks for restore confirmation for the older revision", async () => {
    renderToolbar([revision(4), revision(3)]);
    fireEvent.click(screen.getByTestId(COMPARE_BUTTON_TEST_ID));
    await screen.findByTestId(RESTORE_BUTTON_TEST_ID);
    fireEvent.click(screen.getByTestId(RESTORE_BUTTON_TEST_ID));
    expect(await screen.findByTestId("plan-revert-confirm-dialog")).toBeTruthy();
    expect(screen.getByText("Restore to version 3?")).toBeTruthy();
  });
});
