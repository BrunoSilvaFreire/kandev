"use client";

import { useEffect, useRef, useState, type RefObject } from "react";
import { IconDotsVertical } from "@tabler/icons-react";
import { Button } from "@kandev/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "@kandev/ui/dropdown-menu";
import { useResponsiveBreakpoint } from "@/hooks/use-responsive-breakpoint";
import { useAppStore } from "@/components/state-provider";
import {
  isSessionStoppable,
  isSessionDeletable,
  isSessionResumable,
} from "@/hooks/domains/session/use-session-actions";
import { HandoffDropdownMenuSub } from "../handoff-profile-menu-items";
import { useTranslation } from "react-i18next";
import {
  getTaskTransitionSummary,
  reassignTaskSessionStepVisit,
  type StepVisit,
} from "@/lib/api/domains/task-activity-api";
import { useToast } from "@/components/toast-provider";
import { MobilePickerSheet } from "./mobile-picker-sheet";
import { useSessionMenuOpeningGesture } from "./use-session-menu-opening-gesture";
import type { TaskSessionState } from "@/lib/types/http";

function useStepVisits(taskId: string, open: boolean) {
  const [visits, setVisits] = useState<StepVisit[]>([]);
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLoading(true);
    getTaskTransitionSummary(taskId)
      .then((summary) => {
        if (!cancelled) setVisits(summary.visits);
      })
      .catch(() => {
        if (!cancelled) setVisits([]);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [taskId, open]);
  return { visits, loading };
}

function visitLabel(visit: StepVisit, t: (key: string, options?: { number: number }) => string) {
  const ordinal = t("task:workflowVisitOrdinal", { number: visit.ordinal ?? 0 });
  return `${visit.step_name ?? visit.step_id} ${ordinal}`;
}

function VisitAssignmentItem({
  taskId,
  sessionId,
  associatedStepVisitID,
  targetVisitId,
  label,
  selected,
}: {
  taskId: string;
  sessionId: string;
  associatedStepVisitID?: string;
  targetVisitId: string;
  label: string;
  selected: boolean;
}) {
  const { t } = useTranslation();
  const { toast } = useToast();
  const session = useAppStore((state) => state.taskSessions.items[sessionId]);
  const setTaskSession = useAppStore((state) => state.setTaskSession);
  const assignVisit = async () => {
    try {
      await reassignTaskSessionStepVisit(
        taskId,
        sessionId,
        targetVisitId,
        associatedStepVisitID ?? "",
      );
      if (session)
        setTaskSession({ ...session, associated_step_visit_id: targetVisitId || undefined });
    } catch {
      toast({ title: t("task:sessionVisitUpdateFailed"), variant: "error" });
    }
  };
  return (
    <DropdownMenuItem
      className="[@media(pointer:coarse)]:min-h-11"
      onSelect={() => void assignVisit()}
    >
      <span className="flex-1 truncate">{label}</span>
      {selected && <span>{t("kanban:current")}</span>}
    </DropdownMenuItem>
  );
}

function VisitAssignmentButton({
  taskId,
  sessionId,
  associatedStepVisitID,
  targetVisitId,
  label,
  selected,
  onAssigned,
}: {
  taskId: string;
  sessionId: string;
  associatedStepVisitID?: string;
  targetVisitId: string;
  label: string;
  selected: boolean;
  onAssigned: () => void;
}) {
  const { t } = useTranslation();
  const { toast } = useToast();
  const session = useAppStore((state) => state.taskSessions.items[sessionId]);
  const setTaskSession = useAppStore((state) => state.setTaskSession);
  const assignVisit = async () => {
    try {
      await reassignTaskSessionStepVisit(
        taskId,
        sessionId,
        targetVisitId,
        associatedStepVisitID ?? "",
      );
      if (session)
        setTaskSession({ ...session, associated_step_visit_id: targetVisitId || undefined });
      onAssigned();
    } catch {
      toast({ title: t("task:sessionVisitUpdateFailed"), variant: "error" });
    }
  };
  return (
    <Button
      type="button"
      variant="ghost"
      className="min-h-11 w-full justify-start"
      onClick={() => void assignVisit()}
    >
      <span className="flex-1 truncate text-left">{label}</span>
      {selected && <span>{t("kanban:current")}</span>}
    </Button>
  );
}

type VisitMenuProps = {
  taskId: string;
  sessionId: string;
  associatedStepVisitID?: string;
  visits: StepVisit[];
  loading: boolean;
};

function eligibleVisits(visits: StepVisit[]) {
  return visits.filter((visit) => visit.visit_id && visit.eligible);
}

function SessionStepVisitMenuItems({
  taskId,
  sessionId,
  associatedStepVisitID,
  visits,
  loading,
}: VisitMenuProps) {
  const { t } = useTranslation();
  return (
    <>
      <VisitAssignmentItem
        taskId={taskId}
        sessionId={sessionId}
        associatedStepVisitID={associatedStepVisitID}
        targetVisitId=""
        label={t("task:workflowVisitUnassigned")}
        selected={!associatedStepVisitID}
      />
      {loading ? (
        <DropdownMenuItem disabled>{t("common:loading")}</DropdownMenuItem>
      ) : (
        eligibleVisits(visits).map((visit) => (
          <VisitAssignmentItem
            key={visit.visit_id}
            taskId={taskId}
            sessionId={sessionId}
            associatedStepVisitID={associatedStepVisitID}
            targetVisitId={visit.visit_id!}
            label={visitLabel(visit, t)}
            selected={visit.visit_id === associatedStepVisitID}
          />
        ))
      )}
    </>
  );
}

function MobileSessionVisitSheet({
  open,
  onOpenChange,
  taskId,
  sessionId,
  associatedStepVisitID,
  visits,
  loading,
}: VisitMenuProps & { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const close = () => onOpenChange(false);
  return (
    <MobilePickerSheet
      open={open}
      onOpenChange={onOpenChange}
      title={t("task:associateWorkflowStep")}
      contentTestId="mobile-session-step-visits"
    >
      <div className="space-y-1">
        <VisitAssignmentButton
          taskId={taskId}
          sessionId={sessionId}
          associatedStepVisitID={associatedStepVisitID}
          targetVisitId=""
          label={t("task:workflowVisitUnassigned")}
          selected={!associatedStepVisitID}
          onAssigned={close}
        />
        {loading ? (
          <Button disabled variant="ghost" className="min-h-11 w-full justify-start">
            {t("common:loading")}
          </Button>
        ) : (
          eligibleVisits(visits).map((visit) => (
            <VisitAssignmentButton
              key={visit.visit_id}
              taskId={taskId}
              sessionId={sessionId}
              associatedStepVisitID={associatedStepVisitID}
              targetVisitId={visit.visit_id!}
              label={visitLabel(visit, t)}
              selected={visit.visit_id === associatedStepVisitID}
              onAssigned={close}
            />
          ))
        )}
      </div>
    </MobilePickerSheet>
  );
}

function SessionActionsTrigger({
  triggerRef,
  label,
  triggerProps,
}: {
  triggerRef: RefObject<HTMLButtonElement | null>;
  label: string;
  triggerProps: ReturnType<typeof useSessionMenuOpeningGesture>["triggerProps"];
}) {
  return (
    <DropdownMenuTrigger asChild>
      <Button
        ref={triggerRef}
        variant="ghost"
        size="icon-sm"
        className="cursor-pointer h-11 w-11 md:h-7 md:w-7"
        {...triggerProps}
        aria-label={label}
      >
        <IconDotsVertical className="h-4 w-4" />
      </Button>
    </DropdownMenuTrigger>
  );
}

/** Runs the delete confirmation after the menu has closed and restored focus. */
function confirmDeleteAfterClose(
  event: Event,
  pendingDelete: React.RefObject<boolean>,
  onAskDelete: () => void,
): void {
  if (!pendingDelete.current) return;
  event.preventDefault();
  pendingDelete.current = false;
  onAskDelete();
}

/** Workflow-step association entry: a sheet action on touch, a submenu on desktop. */
function SessionActionsVisitEntry({
  isMobile,
  visitMenuOpen,
  setVisitMenuOpen,
  visitProps,
}: {
  isMobile: boolean;
  visitMenuOpen: boolean;
  setVisitMenuOpen: (open: boolean) => void;
  visitProps: React.ComponentProps<typeof SessionStepVisitMenuItems>;
}) {
  const { t } = useTranslation();
  if (isMobile) {
    return (
      <DropdownMenuItem
        className="[@media(pointer:coarse)]:min-h-11"
        onSelect={() => setVisitMenuOpen(true)}
      >
        {t("task:associateWorkflowStep")}
      </DropdownMenuItem>
    );
  }
  return (
    <DropdownMenuSub open={visitMenuOpen} onOpenChange={setVisitMenuOpen}>
      <DropdownMenuSubTrigger className="[@media(pointer:coarse)]:min-h-11">
        {t("task:associateWorkflowStep")}
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="max-h-72 w-64 overflow-y-auto">
        <SessionStepVisitMenuItems {...visitProps} />
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  );
}

/** Lifecycle actions plus the handoff submenu, split out of the menu content. */
function SessionActionsMenuFooter({
  state,
  onStop,
  onResume,
  onRestart,
  isRestarting,
  requestDelete,
  hasLifecycleAction,
  taskId,
  onHandoffProfile,
}: {
  state: TaskSessionState | null;
  onStop: () => void;
  onResume: () => void;
  onRestart: () => void;
  isRestarting: boolean;
  requestDelete: () => void;
  hasLifecycleAction: boolean;
  taskId: string;
  onHandoffProfile: (profileId: string) => void;
}) {
  return (
    <>
      <DropdownMenuSeparator />
      <SessionLifecycleMenuItems
        state={state}
        onStop={onStop}
        onResume={onResume}
        onRestart={onRestart}
        isRestarting={isRestarting}
        onDelete={requestDelete}
      />
      {hasLifecycleAction && <DropdownMenuSeparator />}
      <HandoffDropdownMenuSub taskId={taskId} onSelectProfile={onHandoffProfile} />
    </>
  );
}

/** Keeps restart visible while pending and disables competing actions for the same target. */
function SessionLifecycleMenuItems({
  state,
  onStop,
  onResume,
  onRestart,
  isRestarting,
  onDelete,
}: {
  state: TaskSessionState | null;
  onStop: () => void;
  onResume: () => void;
  onRestart: () => void;
  isRestarting: boolean;
  onDelete: () => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      {state && isSessionStoppable(state) && (
        <DropdownMenuItem className="cursor-pointer" onSelect={onStop} disabled={isRestarting}>
          {t("task:stop")}
        </DropdownMenuItem>
      )}
      {(isRestarting || (state && isSessionStoppable(state))) && (
        <DropdownMenuItem
          className="cursor-pointer max-md:min-h-11 [@media(pointer:coarse)]:min-h-11"
          onSelect={onRestart}
          disabled={isRestarting}
        >
          {t("task:restartSession")}
        </DropdownMenuItem>
      )}
      {state && isSessionResumable(state) && (
        <DropdownMenuItem className="cursor-pointer" onSelect={onResume} disabled={isRestarting}>
          {t("task:resume")}
        </DropdownMenuItem>
      )}
      {state && isSessionDeletable(state) && (
        <DropdownMenuItem
          className="cursor-pointer text-destructive focus:text-destructive"
          disabled={isRestarting}
          onSelect={onDelete}
        >
          {t("task:delete")}
        </DropdownMenuItem>
      )}
    </>
  );
}

export function SessionActionsMenu({
  triggerRef,
  taskId,
  sessionId,
  associatedStepVisitID,
  state,
  isPrimary,
  onSetPrimary,
  onStop,
  onResume,
  onRestart,
  isRestarting = false,
  onAskDelete,
  onHandoffProfile,
}: {
  triggerRef: RefObject<HTMLButtonElement | null>;
  taskId: string;
  sessionId: string;
  associatedStepVisitID?: string;
  state: TaskSessionState | null;
  isPrimary: boolean;
  onSetPrimary: () => void;
  onStop: () => void;
  onResume: () => void;
  onRestart?: () => void;
  isRestarting?: boolean;
  onAskDelete: () => void;
  onHandoffProfile: (profileId: string) => void;
}) {
  const { isMobile } = useResponsiveBreakpoint();
  const { open, setOpen, triggerProps } = useSessionMenuOpeningGesture();
  const pendingDelete = useRef(false);
  const [visitMenuOpen, setVisitMenuOpen] = useState(false);
  const { visits, loading: visitsLoading } = useStepVisits(taskId, visitMenuOpen);
  const hasLifecycleAction = sessionHasLifecycleAction(state);
  const visitProps = { taskId, sessionId, associatedStepVisitID, visits, loading: visitsLoading };
  const requestDelete = () => {
    if (isMobile) pendingDelete.current = true;
    else onAskDelete();
  };

  return (
    <SessionActionsMenuContent
      triggerRef={triggerRef}
      menuOpen={open}
      onMenuOpenChange={setOpen}
      triggerProps={triggerProps}
      isRestarting={isRestarting}
      onRestart={onRestart ?? (() => {})}
      isPrimary={isPrimary}
      state={state}
      isMobile={isMobile}
      visitMenuOpen={visitMenuOpen}
      setVisitMenuOpen={setVisitMenuOpen}
      visitProps={visitProps}
      onSetPrimary={onSetPrimary}
      onStop={onStop}
      onResume={onResume}
      requestDelete={requestDelete}
      pendingDelete={pendingDelete}
      onAskDelete={onAskDelete}
      taskId={taskId}
      onHandoffProfile={onHandoffProfile}
      hasLifecycleAction={hasLifecycleAction}
    />
  );
}

/** True when the session exposes at least one lifecycle action. */
function sessionHasLifecycleAction(state: TaskSessionState | null): boolean {
  return (
    !!state && (isSessionStoppable(state) || isSessionResumable(state) || isSessionDeletable(state))
  );
}

/** Menu + sheet markup for the session actions trigger. */
function SessionActionsMenuContent({
  triggerRef,
  menuOpen,
  onMenuOpenChange,
  triggerProps,
  isRestarting,
  onRestart,
  isPrimary,
  state,
  isMobile,
  visitMenuOpen,
  setVisitMenuOpen,
  visitProps,
  onSetPrimary,
  onStop,
  onResume,
  requestDelete,
  pendingDelete,
  onAskDelete,
  taskId,
  onHandoffProfile,
  hasLifecycleAction,
}: {
  triggerRef: React.RefObject<HTMLButtonElement | null>;
  menuOpen: boolean;
  onMenuOpenChange: (open: boolean) => void;
  triggerProps: React.ComponentProps<typeof SessionActionsTrigger>["triggerProps"];
  isRestarting: boolean;
  onRestart: () => void;
  isPrimary: boolean;
  state: TaskSessionState | null;
  isMobile: boolean;
  visitMenuOpen: boolean;
  setVisitMenuOpen: (open: boolean) => void;
  visitProps: React.ComponentProps<typeof SessionStepVisitMenuItems>;
  onSetPrimary: () => void;
  onStop: () => void;
  onResume: () => void;
  requestDelete: () => void;
  pendingDelete: React.RefObject<boolean>;
  onAskDelete: () => void;
  taskId: string;
  onHandoffProfile: (profileId: string) => void;
  hasLifecycleAction: boolean;
}) {
  const { t } = useTranslation();
  return (
    <>
      <DropdownMenu modal open={menuOpen} onOpenChange={onMenuOpenChange}>
        <SessionActionsTrigger
          triggerRef={triggerRef}
          label={t("task:sessionActions")}
          triggerProps={triggerProps}
        />
        <DropdownMenuContent
          align="end"
          onClick={(e) => e.stopPropagation()}
          onCloseAutoFocus={(event) => confirmDeleteAfterClose(event, pendingDelete, onAskDelete)}
        >
          <DropdownMenuItem
            className="cursor-pointer"
            onSelect={onSetPrimary}
            disabled={isPrimary || !state}
          >
            {t("task:setAsPrimary")}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <SessionActionsVisitEntry
            isMobile={isMobile}
            visitMenuOpen={visitMenuOpen}
            setVisitMenuOpen={setVisitMenuOpen}
            visitProps={visitProps}
          />
          <SessionActionsMenuFooter
            state={state}
            onStop={onStop}
            onResume={onResume}
            onRestart={onRestart}
            isRestarting={isRestarting}
            requestDelete={requestDelete}
            hasLifecycleAction={hasLifecycleAction}
            taskId={taskId}
            onHandoffProfile={onHandoffProfile}
          />
        </DropdownMenuContent>
      </DropdownMenu>
      {isMobile && (
        <MobileSessionVisitSheet
          open={visitMenuOpen}
          onOpenChange={setVisitMenuOpen}
          {...visitProps}
        />
      )}
    </>
  );
}
