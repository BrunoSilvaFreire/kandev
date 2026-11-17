"use client";

/** Header row of the new-session form, split out to keep the dialog lean. */
import { useTranslation } from "react-i18next";
import { AgentSelector } from "@/components/task-create-dialog-selectors";
import { useAgentProfileOptions } from "@/components/task-create-dialog-options";
import { EnvironmentBadges } from "./session-dialog-shared";
import { NewSessionNoAgentBanner } from "./new-session-no-agent-banner";

export function SessionFormHeader({
  executorLabel,
  worktreeBranch,
  noCompatibleProfiles,
  hasProfiles,
  executorProfileName,
  showAgentSelector,
  profileOptions,
  selectedProfileId,
  isCreating,
  onProfileChange,
}: {
  executorLabel: string | null;
  worktreeBranch: string | null;
  noCompatibleProfiles: boolean;
  hasProfiles: boolean;
  executorProfileName: string | null;
  showAgentSelector: boolean;
  profileOptions: ReturnType<typeof useAgentProfileOptions>;
  selectedProfileId: string;
  isCreating: boolean;
  onProfileChange: (value: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      <EnvironmentBadges executorLabel={executorLabel} worktreeBranch={worktreeBranch} />
      <NewSessionNoAgentBanner
        noCompatibleProfiles={noCompatibleProfiles}
        hasProfiles={hasProfiles}
        executorProfileName={executorProfileName}
      />
      {showAgentSelector && (
        <div className="min-w-0 space-y-1.5">
          <label className="text-xs font-medium text-muted-foreground">
            {t("task:agentProfile")}
          </label>
          <AgentSelector
            options={profileOptions}
            value={selectedProfileId}
            onValueChange={onProfileChange}
            disabled={isCreating}
            placeholder={t("task:selectAgentProfile")}
            popoverPortal
          />
        </div>
      )}
    </>
  );
}

// eslint-disable-next-line max-lines-per-function
