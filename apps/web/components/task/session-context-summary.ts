import { t } from "@/lib/i18n";

export type SummaryToastFn = (opts: {
  title: string;
  description?: string;
  variant?: "error" | "default";
}) => void;

export type HandoffDraftOutcome = {
  /** The composed handoff prompt, or null when drafting failed. */
  prompt: string | null;
  error?: string;
};

export function sanitizePromptText(value: string): string {
  return value.replace(/\r/g, "").replace(/[<>]/g, " ");
}

/**
 * Apply a backend-drafted handoff to the dialog prompt. On failure the dialog
 * returns to Blank context and shows the error, matching the old client-side
 * summarize behavior. `applyPrompt` returns false when the host prompt is gone.
 */
export function applyHandoffDraftResult({
  result,
  applyPrompt,
  setContextValue,
  setHasPrompt,
  toast,
}: {
  result: HandoffDraftOutcome;
  applyPrompt: (value: string) => boolean;
  setContextValue: (v: string) => void;
  setHasPrompt: (v: boolean) => void;
  toast: SummaryToastFn;
}) {
  if (result.prompt === null) {
    setContextValue("blank");
    applyPrompt("");
    setHasPrompt(false);
    toast({
      title: t("task:handoffDraftFailed"),
      description: result.error ?? t("task:handoffDraftCouldNotGenerate"),
      variant: "error",
    });
    return;
  }

  if (applyPrompt(sanitizePromptText(result.prompt))) {
    setHasPrompt(true);
  }
}
