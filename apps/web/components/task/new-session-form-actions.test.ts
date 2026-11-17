import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { FormEvent } from "react";
import type { AgentProfileOption } from "@/lib/state/slices";
import type { TaskFormInputsHandle } from "@/components/task-create-dialog-types";
import type { FileAttachment } from "./chat/file-attachment";

const mockLaunchSession = vi.fn();
const mockBuildStartRequest = vi.fn();
const mockToMessageAttachments = vi.fn();
const mockHasPendingAttachmentUploads = vi.fn();
const mockApplyAgentProfileRecentUse = vi.fn();
const mockRecordRecentUse = vi.fn();
const mockHandoffDraft = vi.fn();

vi.mock("@/components/state-provider", () => ({
  useAppStore: (
    selector: (state: {
      applyAgentProfileRecentUse: typeof mockApplyAgentProfileRecentUse;
    }) => unknown,
  ) => selector({ applyAgentProfileRecentUse: mockApplyAgentProfileRecentUse }),
}));

vi.mock("@/lib/services/session-launch-service", () => ({
  launchSession: (...args: Parameters<typeof mockLaunchSession>) => mockLaunchSession(...args),
}));

vi.mock("@/lib/services/session-launch-helpers", () => ({
  buildStartRequest: (...args: Parameters<typeof mockBuildStartRequest>) =>
    mockBuildStartRequest(...args),
}));

vi.mock("@/components/task-create-dialog-helpers", () => ({
  hasPendingAttachmentUploads: (...args: Parameters<typeof mockHasPendingAttachmentUploads>) =>
    mockHasPendingAttachmentUploads(...args),
  toMessageAttachments: (...args: Parameters<typeof mockToMessageAttachments>) =>
    mockToMessageAttachments(...args),
}));

vi.mock("@/lib/agent-profile-recent-use", () => ({
  recordAgentProfileRecentUseBestEffort: (...args: unknown[]) => mockRecordRecentUse(...args),
}));

vi.mock("@/lib/api/domains/session-api", () => ({
  handoffDraft: (...args: unknown[]) => mockHandoffDraft(...args),
}));

import {
  useSessionContextChange,
  useSessionHandoffDraft,
  useSessionLaunchSubmit,
} from "./new-session-form-actions";

const mockToast = vi.fn();

const AGENT_PROFILE_A: AgentProfileOption = {
  id: "profile-a",
  label: "Profile A",
  agent_name: "agent-a",
  agent_id: "agent-id",
  cli_passthrough: false,
};
const AGENT_PROFILE_B: AgentProfileOption = {
  id: "profile-b",
  label: "Profile B",
  agent_name: "agent-b",
  agent_id: "agent-id-b",
  cli_passthrough: false,
};

const ATTACHMENT: FileAttachment = {
  id: "attachment-1",
  data: "dGVzdA==",
  mimeType: "text/plain",
  fileName: "notes.txt",
  size: 42,
  isImage: false,
  deliveryMode: "path",
};
const TASK_ID = "task-1";
const PROFILE_ID = "profile-a";
const EXECUTOR_ID = "executor-1";
const SESSION_ID = "session-2";
const GROUP_ID = "group-1";
const SEED_PROMPT = "seed prompt";
const MESSAGE_ATTACHMENTS = ["message-attachment"];
const SUMMARY_ACTION = "summarize:session-1";
const SUMMARY_SESSION_ID = "session-1";

function createPromptRef(value: string, attachments: FileAttachment[] = []) {
  let currentValue = value;
  return {
    current: {
      getValue: () => currentValue,
      setValue: (next: string) => {
        currentValue = next;
      },
      getAttachments: () => attachments,
    } satisfies TaskFormInputsHandle,
  };
}

// eslint-disable-next-line max-lines-per-function
describe("useSessionContextChange", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("copies the initial prompt when copy_prompt is selected", async () => {
    const promptRef = createPromptRef("original");
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const { result } = renderHook(() =>
      useSessionContextChange({
        promptRef,
        initialPrompt: "starter",
        selectHandoffSource: vi.fn(),
        setContextValue,
        setHasPrompt,
      }),
    );

    await act(async () => {
      await result.current("copy_prompt");
    });

    expect(promptRef.current?.getValue()).toBe("starter");
    expect(setContextValue).toHaveBeenCalledWith("copy_prompt");
    expect(setHasPrompt).toHaveBeenCalledWith(true);
    expect(mockToast).not.toHaveBeenCalled();
  });

  it("clears the prompt for blank", async () => {
    const promptRef = createPromptRef("original");
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const { result } = renderHook(() =>
      useSessionContextChange({
        promptRef,
        initialPrompt: null,
        selectHandoffSource: vi.fn(),
        setContextValue,
        setHasPrompt,
      }),
    );

    await act(async () => {
      await result.current("blank");
    });

    expect(promptRef.current?.getValue()).toBe("");
    expect(setContextValue).toHaveBeenCalledWith("blank");
    expect(setHasPrompt).toHaveBeenCalledWith(false);
  });

  it("selects a handoff source without drafting", async () => {
    const promptRef = createPromptRef("stale prompt");
    const selectHandoffSource = vi.fn();
    const setContextValue = vi.fn();
    const setHasPrompt = vi.fn();
    const { result } = renderHook(() =>
      useSessionContextChange({
        promptRef,
        initialPrompt: null,
        selectHandoffSource,
        setContextValue,
        setHasPrompt,
      }),
    );

    await act(async () => {
      await result.current(SUMMARY_ACTION);
    });

    expect(selectHandoffSource).toHaveBeenCalledWith(SUMMARY_SESSION_ID);
    expect(setContextValue).toHaveBeenCalledWith(SUMMARY_ACTION);
  });
});

// eslint-disable-next-line max-lines-per-function
describe("useSessionLaunchSubmit", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockHasPendingAttachmentUploads.mockReturnValue(false);
    mockBuildStartRequest.mockReturnValue({
      request: {
        task_id: TASK_ID,
        profile_id: PROFILE_ID,
        executor_id: EXECUTOR_ID,
      },
    });
    mockToMessageAttachments.mockReturnValue(MESSAGE_ATTACHMENTS);
    mockLaunchSession.mockResolvedValue({ session_id: SESSION_ID });
    mockRecordRecentUse.mockReset();
    mockApplyAgentProfileRecentUse.mockReset();
  });

  it("creates a session and activates it with the typed prompt", async () => {
    const promptRef = createPromptRef("  hello ", [ATTACHMENT]);
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        groupId: GROUP_ID,
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );
    const event = {
      preventDefault: vi.fn(),
    } as unknown as FormEvent;

    await act(async () => {
      await result.current(event);
    });

    expect(mockBuildStartRequest).toHaveBeenCalledWith(TASK_ID, PROFILE_ID, {
      executorId: EXECUTOR_ID,
      prompt: "hello",
      profileExplicit: true,
      attachments: MESSAGE_ATTACHMENTS,
      activationSource: "user_action",
    });
    expect(mockLaunchSession).toHaveBeenCalledWith({
      task_id: TASK_ID,
      profile_id: PROFILE_ID,
      executor_id: EXECUTOR_ID,
    });
    expect(mockActivateSession).toHaveBeenCalledWith(
      SESSION_ID,
      TASK_ID,
      "Profile A",
      GROUP_ID,
      mockSetActiveSession,
    );
    expect(mockOnClose).toHaveBeenCalled();
    expect(mockRecordRecentUse).toHaveBeenCalledWith(
      "task_session",
      PROFILE_ID,
      expect.any(Function),
    );
    expect(mockSetIsCreating).toHaveBeenNthCalledWith(1, true);
    expect(mockSetIsCreating).toHaveBeenLastCalledWith(false);
  });

  it("passes session MCP additions to the launch request", async () => {
    const promptRef = createPromptRef("hello");
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        mcpServerIds: ["mcp-server-1"],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );

    await act(async () => {
      await result.current({ preventDefault: vi.fn() } as unknown as FormEvent);
    });

    expect(mockBuildStartRequest).toHaveBeenCalledWith(
      TASK_ID,
      PROFILE_ID,
      expect.objectContaining({ mcpServerIds: ["mcp-server-1"] }),
    );
  });

  it("marks the picker profile explicit and labels the tab from the effective response profile", async () => {
    mockLaunchSession.mockResolvedValueOnce({
      session_id: SESSION_ID,
      agent_profile_id: AGENT_PROFILE_B.id,
    });
    const promptRef = createPromptRef("hello");
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: AGENT_PROFILE_A.id,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A, AGENT_PROFILE_B],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );

    await act(async () => {
      await result.current({ preventDefault: vi.fn() } as unknown as FormEvent);
    });

    expect(mockBuildStartRequest).toHaveBeenCalledWith(
      TASK_ID,
      AGENT_PROFILE_A.id,
      expect.objectContaining({ profileExplicit: true }),
    );
    expect(mockActivateSession).toHaveBeenCalledWith(
      SESSION_ID,
      TASK_ID,
      AGENT_PROFILE_B.label,
      undefined,
      mockSetActiveSession,
    );
    expect(mockRecordRecentUse).toHaveBeenCalledWith(
      "task_session",
      AGENT_PROFILE_B.id,
      expect.any(Function),
    );
  });

  it("uses initial prompt when context is copy_prompt and user did not type anything", async () => {
    const promptRef = createPromptRef("   ", [ATTACHMENT]);
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "copy_prompt",
        initialPrompt: SEED_PROMPT,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );
    const event = {
      preventDefault: vi.fn(),
    } as unknown as FormEvent;

    await act(async () => {
      await result.current(event);
    });

    expect(mockBuildStartRequest).toHaveBeenCalledWith(
      TASK_ID,
      PROFILE_ID,
      expect.objectContaining({ prompt: SEED_PROMPT }),
    );
    expect(mockActivateSession).toHaveBeenCalledWith(
      SESSION_ID,
      TASK_ID,
      "Profile A",
      undefined,
      mockSetActiveSession,
    );
    expect(mockOnClose).toHaveBeenCalled();
  });

  it("does not call launch when prompt is empty", async () => {
    const promptRef = createPromptRef("   ", [ATTACHMENT]);
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );
    const event = {
      preventDefault: vi.fn(),
    } as unknown as FormEvent;

    await act(async () => {
      await result.current(event);
    });

    expect(mockBuildStartRequest).not.toHaveBeenCalled();
    expect(mockLaunchSession).not.toHaveBeenCalled();
    expect(mockSetIsCreating).not.toHaveBeenCalled();
    expect(mockOnClose).not.toHaveBeenCalled();
  });

  it("does not launch while an attachment upload is pending", async () => {
    mockHasPendingAttachmentUploads.mockReturnValue(true);
    const promptRef = createPromptRef("hello", [ATTACHMENT]);
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );

    await act(async () => {
      await result.current({ preventDefault: vi.fn() } as unknown as FormEvent);
    });

    expect(mockHasPendingAttachmentUploads).toHaveBeenCalledWith([ATTACHMENT]);
    expect(mockBuildStartRequest).not.toHaveBeenCalled();
    expect(mockLaunchSession).not.toHaveBeenCalled();
    expect(mockSetIsCreating).not.toHaveBeenCalled();
    expect(mockOnClose).not.toHaveBeenCalled();
  });

  it("shows a toast when launching fails", async () => {
    mockLaunchSession.mockRejectedValueOnce(new Error("launch failed"));
    const promptRef = createPromptRef("hello", [ATTACHMENT]);
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn();
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn();

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
      }),
    );
    const event = {
      preventDefault: vi.fn(),
    } as unknown as FormEvent;

    await act(async () => {
      await result.current(event);
    });

    expect(mockToast).toHaveBeenCalledWith({
      title: "Failed to create session",
      description: "launch failed",
      variant: "error",
    });
    expect(mockRecordRecentUse).not.toHaveBeenCalled();
    expect(mockActivateSession).not.toHaveBeenCalled();
    expect(mockSetIsCreating).toHaveBeenLastCalledWith(false);
  });

  it("runs onLaunched after activating the session and before closing", async () => {
    const promptRef = createPromptRef("hello");
    const order: string[] = [];
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn(() => order.push("activate"));
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn(() => order.push("close"));
    const promotePrimary = vi.fn(async () => {
      order.push("promote");
      return true;
    });
    const onLaunched = vi.fn(async (sessionId: string) => {
      order.push(`launch:${sessionId}`);
    });

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
        promotePrimary,
        onLaunched,
      }),
    );

    await act(async () => {
      await result.current({ preventDefault: vi.fn() } as unknown as FormEvent);
    });

    expect(order).toEqual(["promote", "activate", `launch:${SESSION_ID}`, "close"]);
  });

  it("keeps the session but skips the move when promotion fails", async () => {
    const promptRef = createPromptRef("hello");
    const order: string[] = [];
    const mockSetActiveSession = vi.fn();
    const mockActivateSession = vi.fn(() => order.push("activate"));
    const mockSetIsCreating = vi.fn();
    const mockOnClose = vi.fn(() => order.push("close"));
    const promotePrimary = vi.fn(async () => {
      order.push("promote");
      return false;
    });
    const onLaunched = vi.fn(async () => {
      order.push("move");
    });

    const { result } = renderHook(() =>
      useSessionLaunchSubmit({
        promptRef,
        taskId: TASK_ID,
        selectedProfileId: PROFILE_ID,
        profileExplicit: true,
        executorId: EXECUTOR_ID,
        contextValue: "blank",
        initialPrompt: null,
        agentProfiles: [AGENT_PROFILE_A],
        onClose: mockOnClose,
        toast: mockToast,
        setActiveSession: mockSetActiveSession,
        activateSession: mockActivateSession,
        setIsCreating: mockSetIsCreating,
        promotePrimary,
        onLaunched,
      }),
    );

    await act(async () => {
      await result.current({ preventDefault: vi.fn() } as unknown as FormEvent);
    });

    expect(order).toEqual(["promote", "activate", "close"]);
    expect(onLaunched).not.toHaveBeenCalled();
  });
});

describe("useSessionHandoffDraft", () => {
  const DRAFT_TEXT = "draft text";

  beforeEach(() => {
    vi.clearAllMocks();
  });

  function renderDraftHook() {
    const prompt = { current: "" };
    const { result } = renderHook(() =>
      useSessionHandoffDraft({
        applyPrompt: (value: string) => {
          prompt.current = value;
          return true;
        },
        toast: mockToast,
        setContextValue: vi.fn(),
        setHasPrompt: vi.fn(),
      }),
    );
    return { result, prompt };
  }

  it("keeps source selection inert and drafts or redrafts explicitly with current options", async () => {
    mockHandoffDraft.mockResolvedValue({ prompt: DRAFT_TEXT });
    const { result, prompt } = renderDraftHook();

    act(() => {
      result.current.selectSource(SUMMARY_SESSION_ID);
    });
    expect(mockHandoffDraft).not.toHaveBeenCalled();
    expect(result.current.needsRedraft).toBe(true);

    await act(async () => result.current.redraft());
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
    expect(prompt.current).toBe(DRAFT_TEXT);
    expect(result.current.needsRedraft).toBe(false);

    act(() => {
      result.current.updateHandoffOptions({ discovery: "task", instructions: "Focus on tests" });
    });
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
    expect(result.current.needsRedraft).toBe(true);

    await act(async () => {
      await result.current.redraft();
    });
    expect(mockHandoffDraft).toHaveBeenCalledTimes(2);
    expect(mockHandoffDraft).toHaveBeenLastCalledWith(
      SUMMARY_SESSION_ID,
      expect.objectContaining({ discovery: "task", instructions: "Focus on tests" }),
    );
    expect(result.current.needsRedraft).toBe(false);
  });

  it("ignores a superseded draft response", async () => {
    let resolveFirst!: (value: { prompt: string }) => void;
    let resolveSecond!: (value: { prompt: string }) => void;
    mockHandoffDraft
      .mockImplementationOnce(() => new Promise((resolve) => (resolveFirst = resolve)))
      .mockImplementationOnce(() => new Promise((resolve) => (resolveSecond = resolve)));
    const { result, prompt } = renderDraftHook();

    let first!: Promise<void>;
    act(() => {
      first = result.current.draftHandoff(SUMMARY_SESSION_ID);
    });
    let second!: Promise<void>;
    act(() => {
      second = result.current.redraft();
    });

    await act(async () => {
      resolveSecond({ prompt: "second draft" });
      await second;
    });
    expect(prompt.current).toBe("second draft");

    await act(async () => {
      resolveFirst({ prompt: "stale first draft" });
      await first;
    });
    expect(prompt.current).toBe("second draft");
  });

  it("preserves user edits until an explicit redraft", async () => {
    mockHandoffDraft.mockResolvedValue({ prompt: DRAFT_TEXT });
    const { result, prompt } = renderDraftHook();

    await act(async () => {
      await result.current.draftHandoff(SUMMARY_SESSION_ID);
    });
    expect(prompt.current).toBe(DRAFT_TEXT);

    prompt.current = "user edited the draft";
    act(() => {
      result.current.updateHandoffOptions({ attachedSessionIds: ["session-2"] });
    });
    expect(prompt.current).toBe("user edited the draft");
    expect(mockHandoffDraft).toHaveBeenCalledTimes(1);
  });
});
