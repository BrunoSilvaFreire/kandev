"use client";

import { useCallback, useEffect, useMemo, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Checkbox } from "@kandev/ui/checkbox";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@kandev/ui/select";
import { Textarea } from "@kandev/ui/textarea";
import { EnhancePromptButton } from "@/components/enhance-prompt-button";
import { PromptResultRecovery } from "@/components/prompt-result-recovery";
import { usePromptResultDelivery } from "@/hooks/use-prompt-result-delivery";
import { useUtilityAgentGenerator } from "@/hooks/use-utility-agent-generator";
import { useIsUtilityConfigured } from "@/hooks/use-is-utility-configured";
import { useTaskSessions } from "@/hooks/use-task-sessions";
import type { HandoffDiscovery } from "@/lib/api/domains/session-api";
import { presentTaskSessions } from "../handoff-session-presentation";

/** Cap on sessions a user may attach to one handoff, shared with the backend. */
export const MAX_HANDOFF_ATTACHMENTS = 3;

export type HandoffOptionsValue = {
  instructions: string;
  attachedSessionIds: string[];
  discovery: HandoffDiscovery;
};

export const EMPTY_HANDOFF_OPTIONS: HandoffOptionsValue = {
  instructions: "",
  attachedSessionIds: [],
  discovery: "none",
};

const DISCOVERY_OPTIONS: HandoffDiscovery[] = ["none", "task", "related"];

type HandoffInstructionsFieldProps = {
  /** Stable key scoping the enhance delivery; a task/source pair per surface. */
  scopeKey: string;
  value: string;
  onChange: (next: string) => void;
  rows: number;
  disabled?: boolean;
  showLabel?: boolean;
  autoFocus?: boolean;
};

/** Optional handoff instructions with Enhance Prompt with AI. Shared by the
 *  handoff panel, the transfer dialogs, and the move options form. */
export function HandoffInstructionsField({
  scopeKey,
  value,
  onChange,
  rows,
  disabled = false,
  showLabel = true,
  autoFocus = false,
}: HandoffInstructionsFieldProps) {
  const { t } = useTranslation();
  const isUtilityConfigured = useIsUtilityConfigured();
  const { enhancePrompt, isEnhancingPrompt, enhancePromptPhase } = useUtilityAgentGenerator({
    sessionId: null,
  });
  const valueRef = useRef(value);
  valueRef.current = value;
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;

  const delivery = usePromptResultDelivery({
    scopeKey,
    getCurrent: () => valueRef.current,
    apply: (next) => {
      onChangeRef.current(next);
      return true;
    },
  });

  const handleEnhance = useCallback(async () => {
    const current = valueRef.current;
    if (!current.trim()) return;
    const generation = delivery.captureScope();
    await enhancePrompt(current, (result) => delivery.deliver(current, result, generation));
  }, [enhancePrompt, delivery]);

  return (
    <div className="flex flex-col gap-1">
      {showLabel ? (
        <span className="text-xs text-muted-foreground">{t("task:handoffInstructionsLabel")}</span>
      ) : null}
      <div className="flex items-start gap-2">
        <Textarea
          value={value}
          rows={rows}
          disabled={disabled}
          autoFocus={autoFocus}
          onChange={(event) => onChange(event.target.value)}
          placeholder={t("task:handoffInstructionsPlaceholder")}
          className="min-h-0 flex-1"
          data-testid="handoff-instructions"
        />
        <EnhancePromptButton
          onClick={() => void handleEnhance()}
          isLoading={isEnhancingPrompt}
          isConfigured={isUtilityConfigured}
          phase={enhancePromptPhase}
        />
      </div>
      <PromptResultRecovery
        pendingResult={delivery.pendingResult}
        onApply={delivery.applyPending}
        onCopy={delivery.copyPending}
      />
    </div>
  );
}

type HandoffAttachmentPickerProps = {
  sessions: { id: string; name?: string | null; label?: string; ordinal?: number }[];
  selectedIds?: string[];
  onToggle: (sessionId: string, checked: boolean) => void;
};

function HandoffAttachmentPicker({
  sessions,
  selectedIds,
  onToggle,
}: HandoffAttachmentPickerProps) {
  const { t } = useTranslation();
  const selected = selectedIds ?? [];
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs text-muted-foreground">
        {t("task:handoffAttachedSessionsLabel")}
      </span>
      {sessions.length === 0 ? (
        <span className="text-xs text-muted-foreground/70">
          {t("task:handoffNoAttachableSessions")}
        </span>
      ) : (
        <div className="flex flex-col gap-1.5">
          {sessions.map((session) => {
            const checked = selected.includes(session.id);
            const atCap = !checked && selected.length >= MAX_HANDOFF_ATTACHMENTS;
            return (
              <label
                key={session.id}
                className="flex cursor-pointer items-center gap-2 text-sm"
                data-testid={`handoff-attach-${session.id}`}
              >
                <Checkbox
                  checked={checked}
                  disabled={atCap}
                  onCheckedChange={(next) => onToggle(session.id, next === true)}
                />
                <span className="truncate">
                  {session.name?.trim() ||
                    session.label ||
                    t("task:handoffSessionOrdinal", { ordinal: session.ordinal ?? 1 })}
                </span>
              </label>
            );
          })}
        </div>
      )}
    </div>
  );
}

function HandoffDiscoverySelect({
  value,
  onChange,
}: {
  value: HandoffDiscovery;
  onChange: (discovery: HandoffDiscovery) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs text-muted-foreground">{t("task:handoffDiscoveryLabel")}</span>
      <Select value={value} onValueChange={(next) => onChange(next as HandoffDiscovery)}>
        <SelectTrigger className="cursor-pointer" data-testid="handoff-discovery">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {DISCOVERY_OPTIONS.map((option) => (
            <SelectItem key={option} value={option} className="cursor-pointer">
              {t(`task:handoffDiscovery_${option}`)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  );
}

type HandoffOptionsFieldsProps = {
  taskId: string;
  /** The handoff source; excluded from the attached-session picker. */
  sourceSessionId: string | null;
  value: HandoffOptionsValue;
  onChange: (patch: Partial<HandoffOptionsValue>) => void;
  /** Hidden when the host already owns an instructions field. */
  showInstructions?: boolean;
  instructionsRows?: number;
};

/**
 * The shared handoff request fields used by the resume panel, the transfer
 * dialogs, and the move options form: optional instructions with Enhance Prompt
 * with AI, up to three attached same-task sessions, and a discovery scope.
 */
export function HandoffOptionsFields({
  taskId,
  sourceSessionId,
  value,
  onChange,
  showInstructions = true,
  instructionsRows = 3,
}: HandoffOptionsFieldsProps) {
  const { sessions } = useTaskSessions(taskId);
  const valueRef = useRef(value);
  valueRef.current = value;

  const candidates = useMemo(
    () =>
      presentTaskSessions(sessions)
        .filter(({ session }) => session.id !== sourceSessionId)
        .map(({ session, ordinal, label }) => ({ ...session, ordinal, label })),
    [sessions, sourceSessionId],
  );
  const attachedSessionIds = value.attachedSessionIds ?? [];
  const discovery = value.discovery ?? "none";

  const toggleAttachment = useCallback(
    (sessionId: string, checked: boolean) => {
      const current = valueRef.current.attachedSessionIds ?? [];
      if (checked) {
        if (current.includes(sessionId) || current.length >= MAX_HANDOFF_ATTACHMENTS) return;
        onChange({ attachedSessionIds: [...current, sessionId] });
        return;
      }
      onChange({ attachedSessionIds: current.filter((id) => id !== sessionId) });
    },
    [onChange],
  );

  useEffect(() => {
    // Drop an attachment that is no longer a candidate for this task/source.
    const valid = new Set<string>(candidates.map((session) => session.id));
    const current = valueRef.current.attachedSessionIds ?? [];
    const filtered = current.filter((id) => valid.has(id));
    if (filtered.length !== current.length) {
      onChange({ attachedSessionIds: filtered });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [candidates]);

  return (
    <div className="flex flex-col gap-3" data-testid="handoff-options-fields">
      {showInstructions ? (
        <HandoffInstructionsField
          scopeKey={`handoff-options:${taskId}:${sourceSessionId ?? ""}`}
          value={value.instructions}
          onChange={(next) => onChange({ instructions: next })}
          rows={instructionsRows}
        />
      ) : null}
      <HandoffAttachmentPicker
        sessions={candidates}
        selectedIds={attachedSessionIds}
        onToggle={toggleAttachment}
      />
      <HandoffDiscoverySelect value={discovery} onChange={(discovery) => onChange({ discovery })} />
    </div>
  );
}
