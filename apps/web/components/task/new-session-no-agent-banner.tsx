"use client";

import { Trans, useTranslation } from "react-i18next";

export function NewSessionNoAgentBanner({
  noCompatibleProfiles,
  hasProfiles,
  executorProfileName,
}: {
  noCompatibleProfiles: boolean;
  hasProfiles: boolean;
  executorProfileName: string | null;
}) {
  const { t } = useTranslation();
  if (noCompatibleProfiles) {
    return (
      <p className="text-xs text-center text-muted-foreground">
        <Trans i18nKey="task:noAgentProfileConfiguredFor" values={{ name: executorProfileName }}>
          No agent profile is configured for{" "}
          <span className="text-foreground">“{executorProfileName}”</span>. Configure credentials in
          Settings → Executors.
        </Trans>
      </p>
    );
  }
  if (!hasProfiles) {
    return (
      <p className="text-xs text-center text-muted-foreground">
        {t("task:noAgentProfilesConfiguredAddOne")}
      </p>
    );
  }
  return null;
}
