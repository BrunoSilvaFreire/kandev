"use client";

/** Prompt enhancement + delivery controller for the new-session composer. */
import { useCallback, useRef } from "react";
import type { RefObject } from "react";
import { useTranslation } from "react-i18next";
import { useToast } from "@/components/toast-provider";
import type { TaskFormInputsHandle } from "@/components/task-create-dialog-types";
import { useUtilityAgentGenerator } from "@/hooks/use-utility-agent-generator";
import { usePromptResultDelivery } from "@/hooks/use-prompt-result-delivery";

export function useSessionPromptController(
  promptRef: RefObject<TaskFormInputsHandle | null>,
  taskId: string,
) {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { enhancePrompt, isEnhancingPrompt, enhancePromptPhase } = useUtilityAgentGenerator({
    sessionId: null,
  });
  const latestPromptValueRef = useRef("");
  const promptResultDelivery = usePromptResultDelivery({
    scopeKey: `new-session:${taskId}`,
    getCurrent: () => promptRef.current?.getValue() ?? latestPromptValueRef.current,
    apply: (value) => {
      const promptInput = promptRef.current;
      if (!promptInput) return false;
      promptInput.setValue(value);
      return true;
    },
  });

  const handleEnhancePrompt = useCallback(async () => {
    const current = promptRef.current?.getValue() ?? "";
    if (!current.trim()) return;
    latestPromptValueRef.current = current;
    const generation = promptResultDelivery.captureScope();

    await enhancePrompt(current, (enhanced) => {
      const delivered = promptResultDelivery.deliver(current, enhanced, generation);
      if (delivered) {
        toast({ description: t("task:enhancedPromptApplied"), variant: "success" });
      }

      return delivered;
    });
  }, [enhancePrompt, promptRef, promptResultDelivery, toast]);

  return {
    handleEnhancePrompt,
    isEnhancingPrompt,
    enhancePromptPhase,
    pendingResult: promptResultDelivery.pendingResult,
    applyPending: promptResultDelivery.applyPending,
    copyPending: promptResultDelivery.copyPending,
  };
}
