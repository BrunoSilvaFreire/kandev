"use client";

import { useCallback, useRef, useState, type RefObject } from "react";
import { IconHistory } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerHeader,
  DrawerTitle,
} from "@kandev/ui/drawer";
import { Popover, PopoverAnchor, PopoverContent } from "@kandev/ui/popover";
import { Tooltip, TooltipContent, TooltipTrigger } from "@kandev/ui/tooltip";
import { GridSpinner } from "@/components/grid-spinner";
import { useTouchDrawer } from "@/hooks/use-compact-task-chrome";
import {
  useHandoffAvailability,
  type HandoffUnavailableReason,
} from "@/hooks/domains/session/use-handoff-availability";
import { useResumeWithHandoff } from "@/hooks/domains/session/use-resume-with-handoff";
import {
  EMPTY_HANDOFF_OPTIONS,
  HandoffOptionsFields,
  type HandoffOptionsValue,
} from "@/components/task/handoff/handoff-options-fields";
import { cn } from "@/lib/utils";
import { useTranslation } from "react-i18next";

const REASON_KEYS: Record<HandoffUnavailableReason, string> = {
  no_utility: "task:handoffUnavailableNoUtility",
  not_waiting: "task:handoffUnavailableNotWaiting",
  agent_busy: "task:handoffUnavailableAgentBusy",
  no_live_execution: "task:handoffUnavailableNoLiveExecution",
  no_agent_message: "task:handoffUnavailableNoAgentMessage",
};

type ResumeHandoffControlProps = {
  taskId: string | null;
  sessionId: string | null;
  /** Receives the composed prompt when the send failed after a reset. */
  onHandoffNotSent?: (composedPrompt: string) => void;
  presentation?: "desktop" | "mobile";
};

function ResumeHandoffPanelBody({
  taskId,
  sessionId,
  onHandoffNotSent,
  onClose,
}: {
  taskId: string;
  sessionId: string;
  onHandoffNotSent?: (composedPrompt: string) => void;
  onClose?: () => void;
}) {
  const { t } = useTranslation();
  const { run, isRunning, error } = useResumeWithHandoff(taskId, sessionId, { onHandoffNotSent });
  const [value, setValue] = useState<HandoffOptionsValue>(EMPTY_HANDOFF_OPTIONS);
  const onChange = useCallback(
    (patch: Partial<HandoffOptionsValue>) => setValue((current) => ({ ...current, ...patch })),
    [],
  );

  return (
    <div className="flex flex-col gap-3" data-testid="resume-handoff-panel">
      <HandoffOptionsFields
        taskId={taskId}
        sourceSessionId={sessionId}
        value={value}
        onChange={onChange}
      />
      {error ? (
        <span data-testid="resume-handoff-error" className="text-sm text-destructive">
          {error}
        </span>
      ) : null}
      <Button
        type="button"
        variant="default"
        className="min-h-11 w-full gap-1.5 cursor-pointer sm:min-h-7"
        data-testid="resume-handoff-action"
        disabled={isRunning}
        onClick={async () => {
          const success = await run({
            instructions: value.instructions,
            attached_session_ids: value.attachedSessionIds,
            discovery: value.discovery,
          });
          if (success) onClose?.();
        }}
      >
        {isRunning ? <GridSpinner className="h-3.5 w-3.5" /> : null}
        {t("task:resumeHandoffAction")}
      </Button>
    </div>
  );
}

function ResumeHandoffTrigger({
  actionRef,
  label,
  disabledReason,
  isHighlighted,
  onOpen,
}: {
  actionRef: RefObject<HTMLButtonElement | null>;
  label: string;
  disabledReason: string | null;
  isHighlighted: boolean;
  onOpen: () => void;
}) {
  const disabled = disabledReason !== null;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          tabIndex={disabled ? 0 : -1}
          className="inline-flex"
          aria-label={disabledReason ?? undefined}
        >
          <Button
            ref={actionRef}
            type="button"
            variant={isHighlighted ? "default" : "ghost"}
            size={isHighlighted ? "sm" : "icon"}
            className={cn(
              "cursor-pointer [@media(pointer:coarse)]:min-h-11 [@media(pointer:coarse)]:min-w-11",
              isHighlighted ? "gap-1.5" : "h-7 w-7 text-muted-foreground hover:bg-muted/40",
            )}
            data-testid="resume-handoff-control"
            onClick={disabled ? undefined : onOpen}
            disabled={disabled}
            aria-label={label}
          >
            {isHighlighted ? <IconHistory className="h-4 w-4" /> : null}
            {isHighlighted ? label : <IconHistory className="h-4 w-4" />}
          </Button>
        </span>
      </TooltipTrigger>
      <TooltipContent>{disabledReason ?? label}</TooltipContent>
    </Tooltip>
  );
}

/**
 * The always-available Resume with Handoff control that sits beside Reset Agent
 * Context. It stays rendered when the desktop toolbar collapses, compact when
 * there is no cache warning, and highlighted and labeled near expiry.
 */
export function ResumeHandoffControl({
  taskId,
  sessionId,
  onHandoffNotSent,
}: ResumeHandoffControlProps) {
  const { t } = useTranslation();
  const usesTouchDrawer = useTouchDrawer();
  const [open, setOpen] = useState(false);
  const actionRef = useRef<HTMLButtonElement>(null);
  const availability = useHandoffAvailability(taskId, sessionId);
  if (!sessionId) return null;

  const label = t("task:resumeHandoffAction");
  const disabledReason = availability.reason ? t(REASON_KEYS[availability.reason]) : null;
  const isHighlighted = availability.eligible && availability.warning !== "none";
  const trigger = (
    <ResumeHandoffTrigger
      actionRef={actionRef}
      label={label}
      disabledReason={disabledReason}
      isHighlighted={isHighlighted}
      onOpen={() => setOpen(true)}
    />
  );

  if (usesTouchDrawer) {
    return (
      <>
        {trigger}
        <Drawer open={open} onOpenChange={setOpen}>
          <DrawerContent data-testid="resume-handoff-drawer">
            <DrawerHeader>
              <DrawerTitle>{label}</DrawerTitle>
              <DrawerDescription>{t("task:resumeHandoffPanelDescription")}</DrawerDescription>
            </DrawerHeader>
            <div className="px-4 pb-6">
              {taskId ? (
                <ResumeHandoffPanelBody
                  taskId={taskId}
                  sessionId={sessionId}
                  onHandoffNotSent={onHandoffNotSent}
                  onClose={() => setOpen(false)}
                />
              ) : null}
            </div>
          </DrawerContent>
        </Drawer>
      </>
    );
  }

  return (
    <>
      {trigger}
      <Popover modal={false} open={open} onOpenChange={setOpen}>
        {/* Radix accepts a null current value at runtime while its public type
            omits it; the button itself owns the click and the anchor only
            positions the popover. */}
        <PopoverAnchor virtualRef={actionRef as RefObject<HTMLElement>} />
        <PopoverContent
          align="end"
          className="w-80"
          data-testid="resume-handoff-popover"
          // Keep the panel open when a click briefly moves focus outside the
          // portal (attachment labels do); outside pointer-down and Escape
          // still dismiss it.
          // TODO: only ignore focus-outside caused by a pointer interaction inside the panel, so keyboard Tab out of the popover still closes it (a11y).
          onFocusOutside={(event) => event.preventDefault()}
        >
          {taskId ? (
            <ResumeHandoffPanelBody
              taskId={taskId}
              sessionId={sessionId}
              onHandoffNotSent={onHandoffNotSent}
              onClose={() => setOpen(false)}
            />
          ) : null}
        </PopoverContent>
      </Popover>
    </>
  );
}
