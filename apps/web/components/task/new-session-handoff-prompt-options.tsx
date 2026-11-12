"use client";

import { useTranslation } from "react-i18next";
import { Button } from "@kandev/ui/button";
import { HandoffOptionsFields, type HandoffOptionsValue } from "./handoff/handoff-options-fields";
import type { SessionHandoffOptions } from "./new-session-form-actions";

export function NewSessionHandoffPromptOptions({
  taskId,
  sourceSessionId,
  value,
  isDrafting,
  needsRedraft,
  hasDraft,
  onChange,
  onDraft,
}: {
  taskId: string;
  sourceSessionId: string;
  value: HandoffOptionsValue;
  isDrafting: boolean;
  needsRedraft: boolean;
  hasDraft: boolean;
  onChange: (patch: Partial<SessionHandoffOptions>) => void;
  onDraft: () => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-2">
      <HandoffOptionsFields
        taskId={taskId}
        sourceSessionId={sourceSessionId}
        showInstructions
        value={value}
        onChange={onChange}
      />
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="self-start cursor-pointer"
        disabled={isDrafting || !needsRedraft}
        onClick={onDraft}
        data-testid="handoff-redraft"
      >
        {hasDraft ? t("task:handoffRedraft") : t("task:handoffInstructionsLabel")}
      </Button>
    </div>
  );
}
