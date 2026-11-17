import { useCallback, useRef, useState, type RefObject } from "react";
import { launchSession } from "@/lib/services/session-launch-service";
import { handoffDraft, type HandoffDiscovery } from "@/lib/api/domains/session-api";
import { useAppStore } from "@/components/state-provider";
import { buildStartRequest } from "@/lib/services/session-launch-helpers";
import {
  hasPendingAttachmentUploads,
  toMessageAttachments,
} from "@/components/task-create-dialog-helpers";
import type { TaskFormInputsHandle } from "@/components/task-create-dialog-types";
import type { FileAttachment } from "@/components/task/chat/file-attachment";
import type { AgentProfileOption } from "@/lib/state/slices";
import { applyHandoffDraftResult, type SummaryToastFn } from "./session-context-summary";
import { t } from "@/lib/i18n";
import { recordAgentProfileRecentUseBestEffort } from "@/lib/agent-profile-recent-use";
import type { AgentProfileRecentUseRecord } from "@/lib/agent-profile-recent-use";

/** The context-select token prefix that marks a handoff-summary option. */
export const SESSION_HANDOFF_PREFIX = "summarize:";

/** The source session named by a `summarize:<id>` context value, or null. */
export function sessionHandoffSourceId(value: string): string | null {
  return value.startsWith(SESSION_HANDOFF_PREFIX)
    ? value.slice(SESSION_HANDOFF_PREFIX.length)
    : null;
}

export type SessionHandoffOptions = {
  instructions: string;
  attachedSessionIds: string[];
  discovery: HandoffDiscovery;
};

export const EMPTY_SESSION_HANDOFF_OPTIONS: SessionHandoffOptions = {
  instructions: "",
  attachedSessionIds: [],
  discovery: "none",
};

type SessionContextChangeOpts = {
  promptRef: RefObject<TaskFormInputsHandle | null>;
  initialPrompt: string | null;
  selectHandoffSource: (sessionId: string) => void;
  setContextValue: (v: string) => void;
  setHasPrompt: (v: boolean) => void;
};

type SessionHandoffDraftOpts = {
  /** Applies the drafted prompt to the host form; false when it is gone. */
  applyPrompt: (value: string) => boolean;
  toast: SummaryToastFn;
  setContextValue: (v: string) => void;
  setHasPrompt: (v: boolean) => void;
};

/**
 * Owns the transfer dialog's handoff options and drafts through the backend.
 * Selecting a source session is inert; the explicit {@link draft} action uses
 * the current options. Changing an option marks the draft stale so one
 * extraction is not spent per toggle and a user's edits are never overwritten
 * silently.
 */
export function useSessionHandoffDraft({
  applyPrompt,
  toast,
  setContextValue,
  setHasPrompt,
}: SessionHandoffDraftOpts) {
  const [handoffOptions, setHandoffOptions] = useState<SessionHandoffOptions>(
    EMPTY_SESSION_HANDOFF_OPTIONS,
  );
  const [isDrafting, setIsDrafting] = useState(false);
  const [needsRedraft, setNeedsRedraft] = useState(false);
  const [hasDraft, setHasDraft] = useState(false);
  const optionsRef = useRef(handoffOptions);
  optionsRef.current = handoffOptions;
  const sourceRef = useRef<string | null>(null);
  // Monotonic request id: a slower, superseded extraction must not overwrite the
  // prompt a newer request already delivered.
  const requestSeqRef = useRef(0);

  const runDraft = useCallback(
    async (sessionId: string, options: SessionHandoffOptions) => {
      requestSeqRef.current += 1;
      const requestSeq = requestSeqRef.current;
      setIsDrafting(true);
      try {
        const result = await handoffDraft(sessionId, {
          instructions: options.instructions,
          attached_session_ids: options.attachedSessionIds,
          discovery: options.discovery,
        });
        if (requestSeq !== requestSeqRef.current) return;
        applyHandoffDraftResult({
          result: { prompt: result.prompt },
          applyPrompt,
          setContextValue,
          setHasPrompt,
          toast,
        });
        setNeedsRedraft(false);
        setHasDraft(true);
      } catch (error) {
        if (requestSeq !== requestSeqRef.current) return;
        applyHandoffDraftResult({
          result: {
            prompt: null,
            // i18n-exempt: operator diagnostic; the user sees translated copy.
            error: error instanceof Error ? error.message : undefined,
          },
          applyPrompt,
          setContextValue,
          setHasPrompt,
          toast,
        });
      } finally {
        if (requestSeq === requestSeqRef.current) setIsDrafting(false);
      }
    },
    [applyPrompt, setContextValue, setHasPrompt, toast],
  );

  const draftHandoff = useCallback(
    async (sessionId: string) => {
      sourceRef.current = sessionId;
      await runDraft(sessionId, optionsRef.current);
    },
    [runDraft],
  );

  /** Re-extract with the current options. Explicit, so a user's edits survive
   *  until they ask for a new draft. */
  const redraft = useCallback(async () => {
    const source = sourceRef.current;
    if (!source) return;
    await runDraft(source, optionsRef.current);
  }, [runDraft]);

  const selectSource = useCallback((sessionId: string) => {
    if (sourceRef.current !== sessionId) setNeedsRedraft(true);
    sourceRef.current = sessionId;
  }, []);

  const updateHandoffOptions = useCallback((patch: Partial<SessionHandoffOptions>) => {
    const next = { ...optionsRef.current, ...patch };
    optionsRef.current = next;
    setHandoffOptions(next);
    if (sourceRef.current) setNeedsRedraft(true);
  }, []);

  return {
    handoffOptions,
    updateHandoffOptions,
    draftHandoff,
    selectSource,
    redraft,
    needsRedraft,
    hasDraft,
    isDrafting,
  };
}

function launchErrorDescription(error: unknown): string {
  if (error instanceof Error) return error.message;
  return t("common:unknownError");
}

function recordTaskSessionProfileUse(
  profileId: string,
  applyAgentProfileRecentUse: (
    context: "task_session",
    record: AgentProfileRecentUseRecord,
  ) => void,
) {
  recordAgentProfileRecentUseBestEffort("task_session", profileId, (record) =>
    applyAgentProfileRecentUse("task_session", record),
  );
}

type ActivateSession = (
  sessionId: string,
  taskId: string,
  tabLabel: string,
  groupId: string | undefined,
  setActiveSession: (taskId: string, sessionId: string) => void,
) => void;

function activateLaunchedSession(params: {
  sessionId: string;
  taskId: string;
  effectiveProfileId: string;
  agentProfiles: AgentProfileOption[];
  groupId?: string;
  applyAgentProfileRecentUse: (
    context: "task_session",
    record: AgentProfileRecentUseRecord,
  ) => void;
  activateSession: ActivateSession;
  setActiveSession: (taskId: string, sessionId: string) => void;
}) {
  recordTaskSessionProfileUse(params.effectiveProfileId, params.applyAgentProfileRecentUse);
  const profile = params.agentProfiles.find(
    (candidate) => candidate.id === params.effectiveProfileId,
  );
  params.activateSession(
    params.sessionId,
    params.taskId,
    profile?.label ?? t("common:agent"),
    params.groupId,
    params.setActiveSession,
  );
}

async function launchNewSession(params: {
  taskId: string;
  profileId: string;
  executorId: string;
  profileExplicit: boolean;
  prompt: string;
  attachments: FileAttachment[];
}) {
  const { request } = buildStartRequest(params.taskId, params.profileId, {
    executorId: params.executorId,
    prompt: params.prompt,
    profileExplicit: params.profileExplicit,
    attachments: toMessageAttachments(params.attachments),
    activationSource: "user_action",
  });
  const response = await launchSession(request);
  if (!response.session_id) throw new Error("Session created but no session ID returned");
  return { sessionId: response.session_id, agentProfileId: response.agent_profile_id };
}

async function promoteActivateAndMove(params: {
  sessionId: string;
  taskId: string;
  effectiveProfileId: string;
  agentProfiles: AgentProfileOption[];
  groupId?: string;
  applyAgentProfileRecentUse: (
    context: "task_session",
    record: AgentProfileRecentUseRecord,
  ) => void;
  activateSession: ActivateSession;
  setActiveSession: (taskId: string, sessionId: string) => void;
  promotePrimary?: (sessionId: string) => Promise<boolean> | boolean;
  onLaunched?: (sessionId: string) => Promise<void> | void;
  onClose: () => void;
}) {
  // Primary promotion precedes local activation so the session the move routes
  // to is the one the user sees active.
  const promoted = params.promotePrimary ? await params.promotePrimary(params.sessionId) : true;
  activateLaunchedSession(params);
  if (promoted) await params.onLaunched?.(params.sessionId);
  params.onClose();
}

function _resolveSessionPrompt(
  promptRef: RefObject<TaskFormInputsHandle | null>,
  contextValue: string,
  initialPrompt: string | null,
): string {
  const typed = promptRef.current?.getValue().trim() ?? "";
  return contextValue === "copy_prompt" && !typed && initialPrompt ? initialPrompt : typed;
}

function buildSessionStartOptions(
  executorId: string,
  prompt: string,
  profileExplicit: boolean,
  attachments: ReturnType<typeof toMessageAttachments>,
  mcpServerIds: string[] | undefined,
) {
  const options = { executorId, prompt, profileExplicit, attachments };
  return mcpServerIds?.length ? { ...options, mcpServerIds } : options;
}

function requireSessionId(sessionId: string | null | undefined): string {
  if (!sessionId) throw new Error("Session created but no session ID returned");
  return sessionId;
}

type SessionLaunchActionArgs = {
  taskId: string;
  selectedProfileId: string;
  profileExplicit: boolean;
  executorId: string;
  prompt: string;
  selectedAttachments: ReturnType<typeof toMessageAttachments>;
  mcpServerIds: string[] | undefined;
  agentProfiles: AgentProfileOption[];
  groupId: string | undefined;
  setActiveSession: (taskId: string, sessionId: string) => void;
  activateSession: (
    sessionId: string,
    taskId: string,
    tabLabel: string,
    groupId: string | undefined,
    setActiveSession: (taskId: string, sessionId: string) => void,
  ) => void;
  applyAgentProfileRecentUse: (
    context: "task_session",
    record: AgentProfileRecentUseRecord,
  ) => void;
};

async function launchAndActivateSession({
  taskId,
  selectedProfileId,
  profileExplicit,
  executorId,
  prompt,
  selectedAttachments,
  mcpServerIds,
  agentProfiles,
  groupId,
  setActiveSession,
  activateSession,
  applyAgentProfileRecentUse,
}: SessionLaunchActionArgs) {
  const { request } = buildStartRequest(
    taskId,
    selectedProfileId,
    buildSessionStartOptions(
      executorId,
      prompt,
      profileExplicit,
      selectedAttachments,
      mcpServerIds,
    ),
  );
  const response = await launchSession(request);
  const sessionId = requireSessionId(response.session_id);
  const effectiveProfileId = response.agent_profile_id ?? selectedProfileId;
  recordTaskSessionProfileUse(effectiveProfileId, applyAgentProfileRecentUse);
  const profile = agentProfiles.find((item) => item.id === effectiveProfileId);
  activateSession(
    sessionId,
    taskId,
    profile?.label ?? t("common:agent"),
    groupId,
    setActiveSession,
  );
}

export function useSessionContextChange(opts: SessionContextChangeOpts) {
  const { promptRef, initialPrompt, selectHandoffSource, setContextValue, setHasPrompt } = opts;
  return useCallback(
    async (value: string) => {
      if (!value) return;
      setContextValue(value);
      if (value === "copy_prompt" && initialPrompt && promptRef.current) {
        promptRef.current.setValue(initialPrompt);
        setHasPrompt(true);
      } else if (value === "blank" && promptRef.current) {
        promptRef.current.setValue("");
        setHasPrompt(false);
      } else if (value.startsWith(SESSION_HANDOFF_PREFIX)) {
        selectHandoffSource(value.slice(SESSION_HANDOFF_PREFIX.length));
      }
    },
    [initialPrompt, promptRef, selectHandoffSource, setContextValue, setHasPrompt],
  );
}

export type SessionLaunchParams = {
  promptRef: RefObject<TaskFormInputsHandle | null>;
  taskId: string;
  selectedProfileId: string;
  profileExplicit: boolean;
  executorId: string;
  contextValue: string;
  initialPrompt: string | null;
  agentProfiles: AgentProfileOption[];
  groupId?: string;
  mcpServerIds?: string[];
  onClose: () => void;
  toast: SummaryToastFn;
  setActiveSession: (taskId: string, sessionId: string) => void;
  activateSession: ActivateSession;
  setIsCreating: (creating: boolean) => void;
  /**
   * Promotes the new session to primary before it is activated locally. A
   * handoff uses it so the subsequent move routes to this session; returning
   * false keeps the session but skips the move. Must not throw.
   */
  promotePrimary?: (sessionId: string) => Promise<boolean> | boolean;
  /**
   * Runs after the new session is promoted and activated, before the dialog
   * closes. A handoff uses it to move the task; it must not throw.
   */
  onLaunched?: (sessionId: string) => Promise<void> | void;
};

export function useSessionLaunchSubmit({
  promptRef,
  taskId,
  selectedProfileId,
  profileExplicit,
  executorId,
  contextValue,
  initialPrompt,
  agentProfiles,
  groupId,
  mcpServerIds,
  onClose,
  toast,
  setActiveSession,
  activateSession,
  setIsCreating,
  promotePrimary,
  onLaunched,
}: SessionLaunchParams) {
  const applyAgentProfileRecentUse = useAppStore((state) => state.applyAgentProfileRecentUse);
  const handleSubmit = useCallback(
    async (event: React.FormEvent) => {
      event.preventDefault();
      await executeSessionLaunch({
        promptRef,
        taskId,
        selectedProfileId,
        profileExplicit,
        executorId,
        contextValue,
        initialPrompt,
        agentProfiles,
        groupId,
        mcpServerIds,
        onClose,
        toast,
        setActiveSession,
        activateSession,
        setIsCreating,
        promotePrimary,
        onLaunched,
        applyAgentProfileRecentUse,
      });
    },
    [
      promptRef,
      taskId,
      selectedProfileId,
      profileExplicit,
      executorId,
      contextValue,
      initialPrompt,
      agentProfiles,
      groupId,
      mcpServerIds,
      onClose,
      toast,
      setActiveSession,
      activateSession,
      setIsCreating,
      promotePrimary,
      onLaunched,
      applyAgentProfileRecentUse,
    ],
  );
  return handleSubmit;
}

function prepareSubmitInput(
  promptRef: RefObject<TaskFormInputsHandle | null>,
  contextValue: string,
  initialPrompt: string | null,
): { prompt: string; attachments: FileAttachment[] } | null {
  const typed = promptRef.current?.getValue().trim() ?? "";
  const prompt = contextValue === "copy_prompt" && !typed && initialPrompt ? initialPrompt : typed;
  if (!prompt) return null;
  const attachments = promptRef.current?.getAttachments() ?? [];
  if (hasPendingAttachmentUploads(attachments)) return null;
  return { prompt, attachments };
}

async function executeSessionLaunch(
  params: SessionLaunchParams & {
    applyAgentProfileRecentUse: (
      context: "task_session",
      record: AgentProfileRecentUseRecord,
    ) => void;
  },
): Promise<void> {
  const input = prepareSubmitInput(params.promptRef, params.contextValue, params.initialPrompt);
  if (!input) return;
  params.setIsCreating(true);
  try {
    const { sessionId, agentProfileId } = await launchNewSession({
      taskId: params.taskId,
      profileId: params.selectedProfileId,
      executorId: params.executorId,
      profileExplicit: params.profileExplicit,
      prompt: input.prompt,
      attachments: input.attachments,
    });
    await promoteActivateAndMove({
      sessionId,
      taskId: params.taskId,
      effectiveProfileId: agentProfileId ?? params.selectedProfileId,
      agentProfiles: params.agentProfiles,
      groupId: params.groupId,
      applyAgentProfileRecentUse: params.applyAgentProfileRecentUse,
      activateSession: params.activateSession,
      setActiveSession: params.setActiveSession,
      promotePrimary: params.promotePrimary,
      onLaunched: params.onLaunched,
      onClose: params.onClose,
    });
  } catch (error) {
    params.toast({
      title: t("task:failedToCreateSession"),
      description: launchErrorDescription(error),
      variant: "error",
    });
  } finally {
    params.setIsCreating(false);
  }
}
