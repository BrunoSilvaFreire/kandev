"use client";

import { useState } from "react";
import { IconCheck, IconCircleDashed, IconCircleMinus, IconHistory } from "@tabler/icons-react";
import { Badge } from "@kandev/ui/badge";
import { Button } from "@kandev/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@kandev/ui/dialog";
import { Textarea } from "@kandev/ui/textarea";
import { useTranslation } from "react-i18next";
import type { TaskCompletionCriterion } from "@/lib/api/domains/task-completion-gates-api";
import { useTaskCompletionGate } from "@/hooks/domains/task/use-task-completion-gate";

type TaskCompletionGatePanelProps = {
  taskId: string;
};

export type PendingCompletionAction =
  | { kind: "mark-met"; criterion: TaskCompletionCriterion }
  | { kind: "remove"; criterion: TaskCompletionCriterion }
  | null;

export function TaskCompletionGatePanel({ taskId }: TaskCompletionGatePanelProps) {
  const { t } = useTranslation();
  const { snapshot, history, error, loading, markCriterionMet, weakenOrRemoveCriteria } =
    useTaskCompletionGate(taskId);
  const [pending, setPending] = useState<PendingCompletionAction>(null);
  const [reason, setReason] = useState("");
  const [actionError, setActionError] = useState(false);
  const [busy, setBusy] = useState(false);

  if (loading) {
    return (
      <div className="px-3 py-2 text-sm text-muted-foreground">{t("task:completionLoading")}</div>
    );
  }
  if (error || !snapshot) {
    return (
      <div className="px-3 py-2 text-sm text-muted-foreground">
        {t("task:completionUnavailable")}
      </div>
    );
  }

  const verified = snapshot.criteria.filter((c) => c.state === "verified").length;

  const runAction = async () => {
    if (!pending) return;
    setBusy(true);
    setActionError(false);
    const result =
      pending.kind === "mark-met"
        ? await markCriterionMet(pending.criterion.id, reason.trim())
        : await weakenOrRemoveCriteria(
            snapshot.criteria
              .filter((c) => c.id !== pending.criterion.id)
              .map((c) => ({
                id: c.id,
                description: c.description,
                evidence_subject: c.evidence_subject,
                required_level: c.required_level,
                critical_path: c.critical_path,
              })),
            reason.trim(),
          );
    setBusy(false);
    if (result.ok) {
      setPending(null);
      setReason("");
    } else {
      setActionError(true);
    }
  };

  return (
    <div className="flex flex-col gap-2 px-3 py-2" data-testid="task-completion-gate-panel">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm font-medium">{t("task:completionRequirements")}</span>
        <span className="flex items-center gap-2">
          <span className="text-xs text-muted-foreground">
            {t("task:completionVerifiedCount", { verified, total: snapshot.criteria.length })}
          </span>
          {snapshot.blocked && <Badge variant="destructive">{t("task:completionBlocked")}</Badge>}
        </span>
      </div>

      {snapshot.criteria.length === 0 ? (
        <div className="text-sm text-muted-foreground">{t("task:completionNoCriteria")}</div>
      ) : (
        <ul className="flex flex-col gap-1">
          {snapshot.criteria.map((criterion) => (
            <CompletionCriterionRow
              key={criterion.id}
              criterion={criterion}
              onMarkMet={() => {
                setReason("");
                setActionError(false);
                setPending({ kind: "mark-met", criterion });
              }}
              onRemove={() => {
                setReason("");
                setActionError(false);
                setPending({ kind: "remove", criterion });
              }}
            />
          ))}
        </ul>
      )}

      {history.length > 0 && (
        <CompletionHistory historyLength={history.length} items={history.map((h) => h.action)} />
      )}

      <CompletionActionDialog
        pending={pending}
        reason={reason}
        busy={busy}
        actionError={actionError}
        onReasonChange={setReason}
        onConfirm={() => void runAction()}
        onCancel={() => setPending(null)}
      />
    </div>
  );
}

function CompletionCriterionRow({
  criterion,
  onMarkMet,
  onRemove,
}: {
  criterion: TaskCompletionCriterion;
  onMarkMet: () => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const isWaived = criterion.state === "waived";
  const isSatisfied = isWaived || criterion.state === "verified";
  return (
    <li className="flex items-center justify-between gap-2" data-testid="task-completion-gate-row">
      <span className="flex min-w-0 items-center gap-2 text-sm">
        <CriterionStateIcon state={criterion.state} />
        <span className="truncate" title={criterion.description}>
          {criterion.id}: {criterion.description}
        </span>
        {isWaived && (
          <Badge variant="outline" title={criterion.waived_by_source}>
            {t("task:completionWaivedBy", { source: criterion.waived_by_source })}
          </Badge>
        )}
      </span>
      {!isSatisfied && (
        <span className="flex shrink-0 items-center gap-1">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-7 cursor-pointer"
            onClick={onMarkMet}
          >
            {t("task:completionMarkMet")}
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-7 cursor-pointer text-muted-foreground"
            onClick={onRemove}
          >
            {t("task:completionRemove")}
          </Button>
        </span>
      )}
    </li>
  );
}

function CriterionStateIcon({ state }: { state: TaskCompletionCriterion["state"] }) {
  if (state === "verified") {
    return <IconCheck className="h-4 w-4 shrink-0 text-green-600" aria-hidden />;
  }
  const Icon = state === "waived" ? IconCircleMinus : IconCircleDashed;
  return <Icon className="h-4 w-4 shrink-0 text-muted-foreground" aria-hidden />;
}

function CompletionHistory({ historyLength, items }: { historyLength: number; items: string[] }) {
  const { t } = useTranslation();
  return (
    <details className="text-xs text-muted-foreground">
      <summary className="flex cursor-pointer items-center gap-1">
        <IconHistory className="h-3.5 w-3.5" aria-hidden />
        {t("task:completionHistory", { count: historyLength })}
      </summary>
      <ul className="mt-1 flex flex-col gap-1 pl-2">
        {items.map((item, index) => (
          <li key={`${item}-${index}`}>{item}</li>
        ))}
      </ul>
    </details>
  );
}

function CompletionActionDialog({
  pending,
  reason,
  busy,
  actionError,
  onReasonChange,
  onConfirm,
  onCancel,
}: {
  pending: PendingCompletionAction;
  reason: string;
  busy: boolean;
  actionError: boolean;
  onReasonChange: (value: string) => void;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  const isMarkMet = pending?.kind === "mark-met";
  return (
    <Dialog open={pending !== null} onOpenChange={(open) => !open && onCancel()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {isMarkMet ? t("task:completionMarkMetTitle") : t("task:completionRemoveTitle")}
          </DialogTitle>
          <DialogDescription>
            {isMarkMet
              ? t("task:completionMarkMetDescription")
              : t("task:completionRemoveDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2">
          <label htmlFor="completion-gate-reason" className="text-sm font-medium">
            {t("task:completionReasonLabel")}
          </label>
          <Textarea
            id="completion-gate-reason"
            value={reason}
            onChange={(event) => onReasonChange(event.target.value)}
            placeholder={t("task:completionReasonPlaceholder")}
          />
          {actionError && (
            <span role="status" className="text-sm text-destructive">
              {t("task:completionFailedToUpdate")}
            </span>
          )}
        </div>
        <DialogFooter>
          <Button type="button" variant="ghost" className="cursor-pointer" onClick={onCancel}>
            {t("common:cancel")}
          </Button>
          <Button
            type="button"
            className="cursor-pointer"
            disabled={reason.trim().length === 0 || busy}
            onClick={onConfirm}
          >
            {t("common:confirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
