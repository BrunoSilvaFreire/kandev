"use client";

import { useCallback, useId, useMemo, useState } from "react";
import { IconInfoCircle } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import { Checkbox } from "@kandev/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@kandev/ui/dialog";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerTitle,
} from "@kandev/ui/drawer";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kandev/ui/select";
import { Tooltip, TooltipContent, TooltipTrigger } from "@kandev/ui/tooltip";
import { useTouchDrawer } from "@/hooks/use-compact-task-chrome";
import { useAppStore } from "@/components/state-provider";
import { useTaskSessions } from "@/hooks/use-task-sessions";
import { cn } from "@/lib/utils";
import { useTranslation } from "react-i18next";
import type { HandoffDiscovery } from "@/lib/api/domains/session-api";
import type { WorkflowMoveEntryOptions } from "@/lib/api/domains/kanban-api";
import {
  HandoffInstructionsField,
  HandoffOptionsFields,
} from "@/components/task/handoff/handoff-options-fields";

import { useWorkflowMoveSubmit, workflowMoveShortcutLabel } from "./use-workflow-move-submit";
import {
  WorkflowMovePreviewFooter,
  type WorkflowMovePreviewTarget,
} from "./workflow-move-preview-footer";

/** Recipient select sentinel: force a fresh session with the step's profile. */
export const MOVE_RECIPIENT_NEW_SESSION = "new";
/** Recipient select sentinel: keep the workflow/step default routing. Radix
 *  Select forbids an empty item value, so the sentinel is non-empty and mapped
 *  back to "no recipient" in the payload. */
export const MOVE_RECIPIENT_DEFAULT = "workflow-default";

export type WorkflowMoveOptionsDraft = {
  resetContext: boolean;
  instructions: string;
  /** Skip the durable step prompt while still starting a turn with instructions.
   *  Only meaningful while autoStart is on. */
  skipStepPrompt: boolean;
  /** Start a turn automatically on entry. Off lands the task idle and drops
   *  instructions and handoff (they would have no turn to ride). */
  autoStart: boolean;
  /** Recipient select value: default, {@link MOVE_RECIPIENT_NEW_SESSION}, or a session id. */
  recipient: string;
  handoffEnabled: boolean;
  handoffAttachedSessionIds: string[];
  handoffDiscovery: HandoffDiscovery;
  /** Human-confirmed takeover of a stale or conflicting step coordinator. */
  forceCoordinator: boolean;
};

export const EMPTY_MOVE_OPTIONS_DRAFT: WorkflowMoveOptionsDraft = {
  resetContext: false,
  instructions: "",
  skipStepPrompt: false,
  autoStart: true,
  recipient: MOVE_RECIPIENT_DEFAULT,
  handoffEnabled: false,
  handoffAttachedSessionIds: [],
  handoffDiscovery: "none",
  forceCoordinator: false,
};

export function workflowMoveOptionsPayload(
  draft: WorkflowMoveOptionsDraft,
): WorkflowMoveEntryOptions | undefined {
  const payload: WorkflowMoveEntryOptions = {};
  if (draft.resetContext) payload.reset_context = true;
  if (!draft.autoStart) {
    // Off enters the step without a turn. Instructions and a handoff would be
    // dropped, so they are deliberately not sent.
    payload.skip_step_prompt = true;
  } else {
    if (draft.skipStepPrompt) payload.skip_step_prompt = true;
    const instructions = draft.instructions.trim();
    if (instructions) payload.instructions = instructions;
    if (draft.handoffEnabled) {
      payload.handoff = {
        attached_session_ids: draft.handoffAttachedSessionIds,
        discovery: draft.handoffDiscovery,
      };
    }
  }
  if (draft.recipient === MOVE_RECIPIENT_NEW_SESSION) payload.new_session = true;
  else if (draft.recipient && draft.recipient !== MOVE_RECIPIENT_DEFAULT) {
    payload.session_id = draft.recipient;
  }
  if (draft.forceCoordinator) payload.override_coordinator = true;
  return Object.keys(payload).length > 0 ? payload : undefined;
}

/**
 * Draft state shared by every move-options surface (stepper disclosure,
 * proceed popover, dialog, drawer).
 */
export function useWorkflowMoveOptionsForm() {
  const [draft, setDraft] = useState<WorkflowMoveOptionsDraft>(EMPTY_MOVE_OPTIONS_DRAFT);

  const patchDraft = useCallback((patch: Partial<WorkflowMoveOptionsDraft>) => {
    setDraft((current) => ({ ...current, ...patch }));
  }, []);
  const resetDraft = useCallback(() => setDraft(EMPTY_MOVE_OPTIONS_DRAFT), []);

  return {
    draft,
    patchDraft,
    resetDraft,
  };
}

function isTerminalMoveRecipientState(state: string | undefined): boolean {
  return state === "COMPLETED" || state === "FAILED" || state === "CANCELLED";
}

/** Prior non-terminal sessions of the active task, for the recipient select. */
function useMoveRecipientOptions(): { id: string; label: string }[] {
  const { t } = useTranslation();
  const taskId = useAppStore((state) => state.tasks?.activeTaskId ?? null);
  const { sessions } = useTaskSessions(taskId);
  return useMemo(
    () =>
      sessions
        .filter((session) => !isTerminalMoveRecipientState(session.state))
        .map((session) => ({
          id: session.id,
          label: session.name?.trim() || t("task:panelAgent"),
        })),
    [sessions, t],
  );
}

function MoveRecipientSelect({
  value,
  onChange,
  isTouchSurface,
}: {
  value: string;
  onChange: (value: string) => void;
  isTouchSurface: boolean;
}) {
  const { t } = useTranslation();
  const recipients = useMoveRecipientOptions();
  return (
    <div className="grid gap-1.5">
      <span className="font-medium">{t("task:workflowMoveRecipient")}</span>
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger
          className={cn("cursor-pointer", isTouchSurface && "min-h-11")}
          data-testid="workflow-move-recipient"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value={MOVE_RECIPIENT_DEFAULT} className="cursor-pointer">
            {t("task:workflowMoveRecipientDefault")}
          </SelectItem>
          {recipients.map((recipient) => (
            <SelectItem key={recipient.id} value={recipient.id} className="cursor-pointer">
              {recipient.label}
            </SelectItem>
          ))}
          <SelectItem value={MOVE_RECIPIENT_NEW_SESSION} className="cursor-pointer">
            {t("task:workflowMoveRecipientNewSession")}
          </SelectItem>
        </SelectContent>
      </Select>
    </div>
  );
}

type WorkflowMoveOptionsFieldsProps = {
  draft: WorkflowMoveOptionsDraft;
  onDraftChange: (patch: Partial<WorkflowMoveOptionsDraft>) => void;
  isTouchSurface: boolean;
  instructionsRows?: number;
  autoFocusInstructions?: boolean;
};

/** Shared checkbox row for the one-shot move overrides. */
function MoveToggle({
  id,
  testId,
  label,
  checked,
  disabled = false,
  rowClass,
  checkboxClass,
  onCheckedChange,
}: {
  id: string;
  testId: string;
  label: string;
  checked: boolean;
  disabled?: boolean;
  rowClass: string;
  checkboxClass: string;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <div className={rowClass}>
      <Checkbox
        className={checkboxClass}
        checked={checked}
        disabled={disabled}
        onCheckedChange={(next) => onCheckedChange(next === true)}
        id={id}
        data-testid={testId}
      />
      <label className="cursor-pointer leading-snug" htmlFor={id}>
        {label}
      </label>
    </div>
  );
}

/** Human takeover toggle with its explanatory line. */
function MoveForceCoordinatorToggle({
  id,
  checked,
  rowClass,
  checkboxClass,
  onCheckedChange,
}: {
  id: string;
  checked: boolean;
  rowClass: string;
  checkboxClass: string;
  onCheckedChange: (checked: boolean) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="grid gap-1">
      <MoveToggle
        id={id}
        testId="workflow-move-force-coordinator"
        label={t("task:workflowMoveForceCoordinator")}
        checked={checked}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        onCheckedChange={onCheckedChange}
      />
      <p className="pl-7 text-muted-foreground">{t("task:workflowMoveForceCoordinatorHint")}</p>
    </div>
  );
}

/** Hand-off toggle with a hint tooltip; owned separately so the fields body
 *  stays within the function-length limit. */
function MoveHandoffToggle({
  id,
  checked,
  disabled,
  rowClass,
  checkboxClass,
  hintButtonClass,
  onCheckedChange,
}: {
  id: string;
  checked: boolean;
  disabled: boolean;
  rowClass: string;
  checkboxClass: string;
  hintButtonClass: string;
  onCheckedChange: (checked: boolean) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className={rowClass}>
      <MoveToggle
        id={id}
        testId="workflow-move-handoff"
        label={t("task:workflowMoveHandOffContext")}
        checked={checked}
        disabled={disabled}
        rowClass="flex min-w-0 flex-1 items-start gap-2.5"
        checkboxClass={checkboxClass}
        onCheckedChange={onCheckedChange}
      />
      <Tooltip>
        <TooltipTrigger asChild>
          <button
            type="button"
            className={hintButtonClass}
            aria-label={t("workflows:moreInformation")}
            data-testid="workflow-move-handoff-hint"
          >
            <IconInfoCircle className="size-3.5" />
          </button>
        </TooltipTrigger>
        <TooltipContent side="top" className="max-w-xs leading-relaxed">
          {t("task:workflowMoveHandOffContextHint")}
        </TooltipContent>
      </Tooltip>
    </div>
  );
}

/** The optional handoff picker, kept out of the fields body for its length. */
function MoveHandoffFields({
  taskId,
  draft,
  onDraftChange,
}: {
  taskId: string | null;
  draft: WorkflowMoveOptionsDraft;
  onDraftChange: (patch: Partial<WorkflowMoveOptionsDraft>) => void;
}) {
  return (
    <HandoffOptionsFields
      taskId={taskId ?? ""}
      sourceSessionId={null}
      value={{
        instructions: "",
        attachedSessionIds: draft.handoffAttachedSessionIds,
        discovery: draft.handoffDiscovery,
      }}
      showInstructions={false}
      onChange={(patch) =>
        onDraftChange({
          handoffAttachedSessionIds: patch.attachedSessionIds ?? draft.handoffAttachedSessionIds,
          handoffDiscovery: patch.discovery ?? draft.handoffDiscovery,
        })
      }
    />
  );
}

/**
 * Move fields own their typography because portaled menus do not share the
 * dialog/popover text baseline. Touch surfaces retain larger labels and targets.
 * The task whose sessions the pickers list is the active task.
 */
export function WorkflowMoveOptionsFields({
  draft,
  onDraftChange,
  isTouchSurface,
  instructionsRows = 4,
  autoFocusInstructions,
}: WorkflowMoveOptionsFieldsProps) {
  const { t } = useTranslation();
  const taskId = useAppStore((state) => state.tasks?.activeTaskId ?? null);
  const resetContextId = useId();
  const autoStartId = useId();
  const skipStepPromptId = useId();
  const forceCoordinatorId = useId();
  const handoffId = useId();
  const rowClass = isTouchSurface
    ? "flex items-center gap-2.5 min-h-11"
    : "flex items-start gap-2.5";
  const checkboxClass = cn("shrink-0", !isTouchSurface && "mt-0.5");
  const hintButtonClass = cn(
    "inline-flex shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
    isTouchSurface ? "size-11" : "mt-0.5 size-4",
  );
  return (
    <div className={cn("grid min-w-0 gap-3 text-xs/relaxed", isTouchSurface && "text-sm/relaxed")}>
      <MoveRecipientSelect
        value={draft.recipient}
        onChange={(recipient) => onDraftChange({ recipient })}
        isTouchSurface={isTouchSurface}
      />
      <MoveToggle
        id={autoStartId}
        testId="workflow-move-auto-start"
        label={t("task:workflowMoveStartAutomatically")}
        checked={draft.autoStart}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        onCheckedChange={(autoStart) => onDraftChange({ autoStart })}
      />
      <MoveToggle
        id={skipStepPromptId}
        testId="workflow-move-skip-step-prompt"
        label={t("task:workflowMoveSkipStepPrompt")}
        checked={draft.skipStepPrompt}
        disabled={!draft.autoStart}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        onCheckedChange={(skipStepPrompt) => onDraftChange({ skipStepPrompt })}
      />
      <MoveToggle
        id={resetContextId}
        testId="workflow-move-reset-context"
        label={t("task:workflowMoveResetContext")}
        checked={draft.resetContext}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        onCheckedChange={(resetContext) => onDraftChange({ resetContext })}
      />
      <MoveForceCoordinatorToggle
        id={forceCoordinatorId}
        checked={draft.forceCoordinator}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        onCheckedChange={(forceCoordinator) => onDraftChange({ forceCoordinator })}
      />
      <HandoffInstructionsField
        scopeKey={`workflow-move:${taskId ?? ""}`}
        value={draft.instructions}
        onChange={(instructions) => onDraftChange({ instructions })}
        rows={instructionsRows}
        disabled={!draft.autoStart}
        showLabel={false}
        autoFocus={autoFocusInstructions}
      />
      <MoveHandoffToggle
        id={handoffId}
        checked={draft.handoffEnabled}
        disabled={!draft.autoStart}
        rowClass={rowClass}
        checkboxClass={checkboxClass}
        hintButtonClass={hintButtonClass}
        onCheckedChange={(handoffEnabled) => onDraftChange({ handoffEnabled })}
      />
      {draft.autoStart && draft.handoffEnabled ? (
        <MoveHandoffFields taskId={taskId} draft={draft} onDraftChange={onDraftChange} />
      ) : null}
    </div>
  );
}

/** Result contract for move-options submits: `false` keeps the form open. */
export type WorkflowMoveOptionsSubmit = (
  options: WorkflowMoveEntryOptions | undefined,
) => boolean | void | Promise<boolean | void>;

type WorkflowMoveOptionsFormProps = {
  previewTarget?: WorkflowMovePreviewTarget;
  isMoving: boolean;
  isTouchSurface: boolean;
  instructionsRows?: number;
  autoFocusInstructions?: boolean;
  onSubmit: WorkflowMoveOptionsSubmit;
  onCancel?: () => void;
};

type WorkflowMoveOptionsStateProps = {
  onSubmit: WorkflowMoveOptionsSubmit;
  isMoving: boolean;
};

function useWorkflowMoveOptionsFormState({ onSubmit, isMoving }: WorkflowMoveOptionsStateProps) {
  const { draft, patchDraft, resetDraft } = useWorkflowMoveOptionsForm();
  const submission = useWorkflowMoveSubmit(isMoving, async () => {
    const result = await onSubmit(workflowMoveOptionsPayload(draft));
    if (result !== false) resetDraft();
  });
  return { draft, patchDraft, ...submission };
}

function WorkflowMoveOptionsActions({
  busy,
  isTouchSurface,
  onCancel,
  onSubmit,
}: {
  busy: boolean;
  isTouchSurface: boolean;
  onCancel?: () => void;
  onSubmit: () => void;
}) {
  const { t } = useTranslation();
  const touchTargetClass = isTouchSurface ? "min-h-11" : "h-7";
  return (
    <div className="flex justify-end gap-2">
      {onCancel && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className={touchTargetClass}
          onClick={onCancel}
        >
          {t("common:cancel")}
        </Button>
      )}
      <Button
        type="button"
        size="sm"
        className={touchTargetClass}
        disabled={busy}
        onClick={onSubmit}
        data-testid="workflow-move-submit"
      >
        {busy ? t("task:moving") : t("task:workflowMoveApply")}
        {!isTouchSurface && (
          <kbd className="ml-1 self-center font-sans text-[10px] leading-none opacity-60">
            {workflowMoveShortcutLabel()}
          </kbd>
        )}
      </Button>
    </div>
  );
}

/**
 * Complete self-contained options form: fields plus the Move submit action.
 * A submit that resolves to `false` (failed move) keeps the draft and the
 * form open so nothing the user typed is lost.
 */
export function WorkflowMoveOptionsForm({
  previewTarget,
  isMoving,
  isTouchSurface,
  instructionsRows,
  autoFocusInstructions,
  onSubmit,
  onCancel,
}: WorkflowMoveOptionsFormProps) {
  const { draft, patchDraft, busy, submit, onKeyDown } = useWorkflowMoveOptionsFormState({
    onSubmit,
    isMoving,
  });
  return (
    <div className="grid gap-4" onKeyDown={onKeyDown}>
      <WorkflowMoveOptionsFields
        draft={draft}
        onDraftChange={patchDraft}
        isTouchSurface={isTouchSurface}
        instructionsRows={instructionsRows}
        autoFocusInstructions={autoFocusInstructions}
      />
      <WorkflowMoveOptionsActions
        busy={busy}
        isTouchSurface={isTouchSurface}
        onCancel={onCancel}
        onSubmit={() => void submit()}
      />
      {previewTarget && (
        <WorkflowMovePreviewFooter
          target={previewTarget}
          entryOptions={workflowMoveOptionsPayload(draft)}
          isTouchSurface={isTouchSurface}
        />
      )}
    </div>
  );
}

type WorkflowMoveOptionsProps = {
  previewTarget?: WorkflowMovePreviewTarget;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  targetStepName: string;
  autoFocusInstructions?: boolean;
  isMoving?: boolean;
  onSubmit: WorkflowMoveOptionsSubmit;
};

/** Fine-pointer Dialog wrapper around the shared form. */
export function WorkflowMoveDialog({
  previewTarget,
  open,
  onOpenChange,
  targetStepName,
  autoFocusInstructions,
  isMoving = false,
  onSubmit,
}: WorkflowMoveOptionsProps) {
  const { t } = useTranslation();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md" data-testid="workflow-move-options">
        <DialogHeader>
          <DialogTitle>{t("task:workflowMoveOptionsTitle", { step: targetStepName })}</DialogTitle>
          <DialogDescription>{t("task:workflowMoveOptionsDescription")}</DialogDescription>
        </DialogHeader>
        <WorkflowMoveOptionsForm
          autoFocusInstructions={autoFocusInstructions}
          previewTarget={previewTarget}
          isMoving={isMoving}
          isTouchSurface={false}
          onSubmit={onSubmit}
          onCancel={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  );
}

/** Touch Drawer wrapper around the shared form. */
export function WorkflowMoveOptions({
  previewTarget,
  open,
  onOpenChange,
  targetStepName,
  autoFocusInstructions,
  isMoving = false,
  onSubmit,
}: WorkflowMoveOptionsProps) {
  const { t } = useTranslation();
  const usesTouchDrawer = useTouchDrawer();
  if (!usesTouchDrawer) return null;
  return (
    <Drawer open={open} onOpenChange={onOpenChange}>
      <DrawerContent className="!top-0 !bottom-auto !mt-0 !h-dvh !max-h-dvh min-h-0 overflow-hidden pb-[env(safe-area-inset-bottom,0px)]">
        <DrawerHeader className="shrink-0 text-left">
          <DrawerTitle>{t("task:workflowMoveOptionsTitle", { step: targetStepName })}</DrawerTitle>
          <DrawerDescription>{t("task:workflowMoveOptionsDescription")}</DrawerDescription>
        </DrawerHeader>
        <div
          className="min-h-0 flex-1 overflow-y-auto px-4"
          data-vaul-no-drag
          data-testid="workflow-move-options"
        >
          <WorkflowMoveOptionsForm
            autoFocusInstructions={autoFocusInstructions}
            previewTarget={previewTarget}
            isMoving={isMoving}
            isTouchSurface
            onSubmit={onSubmit}
            onCancel={() => onOpenChange(false)}
          />
        </div>
      </DrawerContent>
    </Drawer>
  );
}
