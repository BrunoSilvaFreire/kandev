// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: let the user confirm or remove the constraints in a task contract.
// Connections: shown above the read-only task-contract document; backend rules
// in task/service/contract_service.go. Agents have no tool for either change.

"use client";

import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { changeTaskContractConstraint, getTaskContract } from "@/lib/api/domains/task-document-api";
import type { TaskContractConstraint, TaskContractView } from "@/lib/types/task-document";

const ORIGIN_LABELS: Record<string, string> = {
  verified: "task:taskContractOriginVerified",
  confirmed_by_user: "task:taskContractOriginConfirmed",
};

type Props = { taskId: string; revision: number; onChanged: () => void };

export function TaskContractConstraints({ taskId, revision, onChanged }: Props) {
  const { t } = useTranslation();
  const [view, setView] = useState<TaskContractView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let current = true;
    getTaskContract(taskId)
      .then((next) => {
        if (!current) return;
        setView(next);
        setError(null);
      })
      .catch(() => {
        if (current) setError("task:taskContractLoadFailed");
      });
    return () => {
      current = false;
    };
  }, [taskId, revision]);

  const change = useCallback(
    async (constraintId: string, action: "confirm" | "retire") => {
      if (!view) return;
      setBusy(true);
      try {
        setView(
          await changeTaskContractConstraint({
            taskId,
            constraintId,
            action,
            expectedRevision: view.revision,
          }),
        );
        setError(null);
        onChanged();
      } catch {
        setError("task:taskContractChangeFailed");
        onChanged();
      } finally {
        setBusy(false);
      }
    },
    [onChanged, taskId, view],
  );

  const constraints = view?.constraints ?? [];
  if (constraints.length === 0 && !error) return null;
  return (
    <section
      className="border-b border-border/80 px-3 py-2"
      aria-label={t("task:taskContractConstraints")}
      data-testid="task-contract-constraints"
    >
      <h3 className="text-xs font-medium">{t("task:taskContractConstraints")}</h3>
      {error && (
        <p role="alert" className="mt-1 text-xs text-destructive">
          {t(error)}
        </p>
      )}
      <ul className="mt-1 space-y-1">
        {constraints.map((constraint) => (
          <ConstraintRow
            key={constraint.id}
            constraint={constraint}
            busy={busy}
            onChange={change}
          />
        ))}
      </ul>
    </section>
  );
}

function ConstraintRow({
  constraint,
  busy,
  onChange,
}: {
  constraint: TaskContractConstraint;
  busy: boolean;
  onChange: (id: string, action: "confirm" | "retire") => void;
}) {
  const { t } = useTranslation();
  const unverified = !(constraint.origin_state in ORIGIN_LABELS);
  return (
    <li className="flex flex-wrap items-center gap-2 text-sm">
      <span className="min-w-0 flex-1 break-words">{constraint.text}</span>
      <span className="text-xs text-muted-foreground">
        {t(ORIGIN_LABELS[constraint.origin_state] ?? "task:taskContractOriginUnverified")}
      </span>
      {unverified && (
        <Button
          size="sm"
          className="min-h-11 cursor-pointer md:min-h-7"
          disabled={busy}
          onClick={() => onChange(constraint.id, "confirm")}
        >
          {t("task:taskContractConfirm")}
        </Button>
      )}
      <Button
        variant="outline"
        size="sm"
        className="min-h-11 cursor-pointer md:min-h-7"
        disabled={busy}
        onClick={() => onChange(constraint.id, "retire")}
      >
        {t("task:taskContractRetire")}
      </Button>
    </li>
  );
}
