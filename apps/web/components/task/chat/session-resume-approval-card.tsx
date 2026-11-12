"use client";

import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { Badge } from "@kandev/ui/badge";
import { formatDateTime } from "@/lib/i18n/formats";
import type { ClarificationAnswer, ClarificationSessionResumeMeta } from "@/lib/types/http";
import { ClarificationMarkdown } from "./clarification-markdown";

type SessionResumeApprovalCardProps = {
  approval: ClarificationSessionResumeMeta;
  questionId: string;
  isSubmitting: boolean;
  onSubmitAnswer: (answer: ClarificationAnswer) => void | Promise<void>;
};

/**
 * SessionResumeApprovalCard is the human decision surface for a cross-task
 * resume. The bundle is system-authored, so the card supplies localized copy
 * for the fixed question instead of rendering the server's English labels.
 */
export function SessionResumeApprovalCard({
  approval,
  questionId,
  isSubmitting,
  onSubmitAnswer,
}: SessionResumeApprovalCardProps) {
  const { t } = useTranslation();
  const decide = (decision: "approve" | "reject") => {
    void onSubmitAnswer({ question_id: questionId, selected_options: [decision] });
  };
  const requester = approval.caller_task_title?.trim() || approval.caller_task_id;
  const target = approval.target_session_name?.trim() || approval.target_session_id;

  return (
    <div className="space-y-3" data-testid="session-resume-approval-card">
      <div className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
        <Badge variant="secondary" className="h-auto min-h-5 text-[10px]">
          {t("needsYouInbox:approvalBadge")}
        </Badge>
        <span>{t("task:sessionResumeApprovalBadge")}</span>
      </div>
      <div className="text-sm font-medium text-foreground">
        {t("task:sessionResumeApprovalTitle")}
      </div>
      <p className="text-xs text-muted-foreground">{t("task:sessionResumeApprovalDescription")}</p>
      <dl className="grid gap-1 text-xs">
        <div className="flex gap-1.5">
          <dt className="shrink-0 text-muted-foreground">
            {t("task:sessionResumeApprovalRequesterLabel")}
          </dt>
          <dd className="min-w-0 truncate text-foreground">{requester}</dd>
        </div>
        <div className="flex gap-1.5">
          <dt className="shrink-0 text-muted-foreground">
            {t("task:sessionResumeApprovalTargetLabel")}
          </dt>
          <dd className="min-w-0 truncate text-foreground">{target}</dd>
        </div>
        <div className="text-muted-foreground">
          {t("task:sessionResumeApprovalExpires", {
            time: formatDateTime(approval.expires_at),
          })}
        </div>
      </dl>
      {approval.instructions_preview ? (
        <div className="space-y-1">
          <div className="text-xs font-medium text-foreground">
            {t("task:sessionResumeApprovalInstructions")}
          </div>
          <ClarificationMarkdown
            variant="block"
            className="max-h-40 overflow-y-auto rounded-md border bg-muted/40 p-2 text-xs text-foreground"
          >
            {approval.instructions_preview}
          </ClarificationMarkdown>
        </div>
      ) : null}
      <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="cursor-pointer [@media(pointer:coarse)]:min-h-11"
          onClick={() => decide("reject")}
          disabled={isSubmitting}
          data-testid="session-resume-approval-reject"
        >
          {t("task:sessionResumeApprovalReject")}
        </Button>
        <Button
          type="button"
          size="sm"
          className="cursor-pointer [@media(pointer:coarse)]:min-h-11"
          onClick={() => decide("approve")}
          disabled={isSubmitting}
          data-testid="session-resume-approval-approve"
        >
          {t("task:sessionResumeApprovalApprove")}
        </Button>
      </div>
    </div>
  );
}
