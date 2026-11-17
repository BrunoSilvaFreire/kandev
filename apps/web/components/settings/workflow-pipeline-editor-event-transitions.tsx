"use client";

/** Event-raised transition selectors, split out to keep the panels module lean. */
import { useTranslation } from "react-i18next";
import type { WorkflowStep } from "@/lib/types/http";
import { EventTransitionSelect } from "./workflow-pipeline-editor-step-actions";
import type { TransitionEventKey } from "./workflow-pipeline-editor-helpers";

export type EventTransitionSelectsProps = {
  step: WorkflowStep;
  savedStep?: WorkflowStep;
  otherSteps: WorkflowStep[];
  onUpdate: (updates: Partial<WorkflowStep>) => void;
  setEventTransition: (eventKey: TransitionEventKey, type: string, targetStepId?: string) => void;
  readOnly: boolean;
};

/** Transition selectors for events raised outside agent turns. */
export function EventTransitionSelects(props: EventTransitionSelectsProps) {
  const { t } = useTranslation();
  return (
    <>
      <EventTransitionSelect
        {...props}
        eventKey="on_children_completed"
        testIdSegment="children-completed"
        label={t("workflows:whenChildTasksComplete")}
        help={t("workflows:childrenCompletedHelp")}
        helpAria={t("workflows:childrenCompletedHelpAria")}
      />
      <EventTransitionSelect
        {...props}
        eventKey="on_pr_merged"
        testIdSegment="pr-merged"
        label={t("workflows:whenPRMerged")}
        help={t("workflows:prMergedHelp")}
        helpAria={t("workflows:prMergedHelpAria")}
      />
      <EventTransitionSelect
        {...props}
        eventKey="on_pr_closed"
        testIdSegment="pr-closed"
        label={t("workflows:whenPRClosed")}
        help={t("workflows:prClosedHelp")}
        helpAria={t("workflows:prClosedHelpAria")}
      />
    </>
  );
}

