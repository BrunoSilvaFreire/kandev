"use client";

import { useTranslation } from "react-i18next";
import { IconArrowDown, IconArrowUp, IconTrash } from "@tabler/icons-react";
import { Badge } from "@kandev/ui/badge";
import { Button } from "@kandev/ui/button";
import { Switch } from "@kandev/ui/switch";
import { Input } from "@kandev/ui/input";
import { AgentProfilePicker } from "@/components/settings/agent-profile-picker";
import { DynamicPolicyEditor } from "@/components/settings/dynamic-agent-policy-editor";
import { useAgentProfileUtilization } from "@/hooks/domains/settings/use-agent-profile-utilization";
import type { AgentProfileOption } from "@/lib/state/slices/settings/types";
import type { AgentProfile } from "@/lib/types/http";
import type {
  DynamicAgentCandidate,
  DynamicErrorClass,
  DynamicErrorPolicy,
  DynamicSelectionStrategy,
} from "@/lib/types/agent-profile";
import { settingsActionClassName, settingsControlClassName } from "./settings-control";

type DynamicAgentCandidateListProps = {
  candidates: DynamicAgentCandidate[];
  selectionStrategy: DynamicSelectionStrategy;
  concreteProfiles: AgentProfile[];
  availableProfileOptions: AgentProfileOption[];
  enabledLabel: string;
  preferredTags: string[];
  avoidedTags: string[];
  addCandidate: (executionProfileId: string) => void;
  moveCandidate: (index: number, direction: -1 | 1) => void;
  removeCandidate: (index: number) => void;
  updateCandidate: (index: number, patch: Partial<DynamicAgentCandidate>) => void;
  updateCandidatePolicy: (
    index: number,
    errorClass: DynamicErrorClass,
    patch: Partial<DynamicErrorPolicy>,
  ) => void;
};

export type CandidatePreferenceClass = "preferred" | "avoided" | "neutral";

function candidateLabel(candidate: DynamicAgentCandidate, profiles: AgentProfile[]): string {
  return (
    profiles.find((profile) => profile.id === candidate.executionProfileId)?.name ??
    candidate.executionProfileId
  );
}

function candidateTags(candidate: DynamicAgentCandidate, profiles: AgentProfile[]): string[] {
  return profiles.find((profile) => profile.id === candidate.executionProfileId)?.tags ?? [];
}

/** Derived soft-affinity class from a candidate's concrete tags. */
export function candidatePreferenceClass(
  tags: string[],
  preferredTags: string[],
  avoidedTags: string[],
): CandidatePreferenceClass {
  const tagSet = new Set(tags);
  if (preferredTags.some((tag) => tagSet.has(tag))) return "preferred";
  if (avoidedTags.some((tag) => tagSet.has(tag))) return "avoided";
  return "neutral";
}

function preferenceLabel(
  preferenceClass: CandidatePreferenceClass,
  hasPreferences: boolean,
  t: (key: string) => string,
): string | null {
  if (preferenceClass === "preferred") return t("agents:dynamicCandidatePreferred");
  if (preferenceClass === "avoided") return t("agents:dynamicCandidateAvoided");
  return hasPreferences ? t("agents:dynamicCandidateFallback") : null;
}

function quotaLabel(
  item: { state?: string; remaining_pct?: number } | undefined,
  loading: boolean,
  t: (key: string, options?: Record<string, unknown>) => string,
): string {
  if (item?.state === "known" && typeof item.remaining_pct === "number") {
    return t("agents:dynamicCandidateRemaining", { pct: Math.round(item.remaining_pct) });
  }
  if (loading) return t("agents:dynamicCandidateQuotaLoading");
  if (item?.state === "unavailable") return t("agents:dynamicCandidateQuotaUnavailable");
  return t("agents:dynamicCandidateQuotaUnknown");
}

function CandidateHeader({
  candidate,
  index,
  count,
  enabledLabel,
  profiles,
  onMove,
  onRemove,
  onUpdate,
}: {
  candidate: DynamicAgentCandidate;
  index: number;
  count: number;
  enabledLabel: string;
  profiles: AgentProfile[];
  onMove: (index: number, direction: -1 | 1) => void;
  onRemove: (index: number) => void;
  onUpdate: (index: number, patch: Partial<DynamicAgentCandidate>) => void;
}) {
  const { t } = useTranslation();
  const label = candidateLabel(candidate, profiles);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-3">
      <div className="flex min-w-0 basis-full items-center gap-3 sm:basis-auto sm:flex-1">
        <Badge variant="outline">{index + 1}</Badge>
        <span className="min-w-0 truncate text-sm font-medium">{label}</span>
      </div>
      <div className="flex min-h-11 items-center gap-2 rounded-md border px-2">
        <span className="text-xs text-muted-foreground">{enabledLabel}</span>
        <Switch
          checked={candidate.enabled}
          onCheckedChange={(checked) => onUpdate(index, { enabled: checked })}
          aria-label={`${enabledLabel}: ${label}`}
        />
      </div>
      <div className="flex items-center gap-1">
        <Button
          variant="ghost"
          size="icon"
          className={settingsActionClassName("shrink-0 cursor-pointer")}
          onClick={() => onMove(index, -1)}
          disabled={index === 0}
          aria-label={t("agents:moveDynamicCandidateUp")}
        >
          <IconArrowUp className="h-4 w-4" />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className={settingsActionClassName("shrink-0 cursor-pointer")}
          onClick={() => onMove(index, 1)}
          disabled={index === count - 1}
          aria-label={t("agents:moveDynamicCandidateDown")}
        >
          <IconArrowDown className="h-4 w-4" />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className={settingsActionClassName("shrink-0 cursor-pointer text-destructive")}
          onClick={() => onRemove(index)}
          aria-label={t("agents:removeDynamicCandidate")}
        >
          <IconTrash className="h-4 w-4" />
        </Button>
      </div>
    </div>
  );
}

function CandidateStatus({
  candidateID,
  tags,
  quota,
  preferenceClass,
  label,
}: {
  candidateID: string;
  tags: string[];
  quota: string;
  preferenceClass: CandidatePreferenceClass;
  label: string | null;
}) {
  return (
    <div
      className="flex flex-wrap items-center gap-2"
      data-testid={`dynamic-candidate-status-${candidateID}`}
    >
      {tags.length > 0 && (
        <span className="flex flex-wrap gap-1">
          {tags.map((tag) => (
            <Badge key={tag} variant="secondary">
              {tag}
            </Badge>
          ))}
        </span>
      )}
      <Badge variant="outline">{quota}</Badge>
      {label && (
        <Badge variant={preferenceClass === "avoided" ? "destructive" : "default"}>{label}</Badge>
      )}
    </div>
  );
}

function CandidateWeight({
  candidate,
  index,
  profiles,
  onChange,
}: {
  candidate: DynamicAgentCandidate;
  index: number;
  profiles: AgentProfile[];
  onChange: (index: number, patch: Partial<DynamicAgentCandidate>) => void;
}) {
  const { t } = useTranslation();
  const label = t("agents:dynamicCandidateBaseWeight");
  return (
    <div className="grid min-w-0 gap-1 sm:max-w-xs">
      <label className="text-sm font-medium" htmlFor={`dynamic-candidate-weight-${index}`}>
        {label}
      </label>
      <Input
        id={`dynamic-candidate-weight-${index}`}
        aria-label={`${label}: ${candidateLabel(candidate, profiles)}`}
        type="number"
        inputMode="numeric"
        min={1}
        max={100}
        step={1}
        value={candidate.baseWeight ?? 1}
        onChange={(event) => {
          const parsed = Number(event.target.value);
          onChange(index, { baseWeight: Number.isNaN(parsed) ? 0 : parsed });
        }}
        className="min-h-11 w-full"
        data-testid={`dynamic-candidate-weight-${candidate.executionProfileId}`}
      />
      <p className="text-xs text-muted-foreground">{t("agents:dynamicCandidateBaseWeightHelp")}</p>
    </div>
  );
}

function CandidatePicker({
  profiles,
  onAdd,
}: {
  profiles: AgentProfileOption[];
  onAdd: (executionProfileId: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <AgentProfilePicker
      profiles={profiles}
      value=""
      onValueChange={(value) => {
        if (value) onAdd(value);
      }}
      testId="add-dynamic-candidate"
      placeholder={t("agents:addDynamicCandidate")}
      searchPlaceholder={t("agents:searchDynamicCandidates")}
      emptyMessage={t("agents:noDynamicCandidatesFound")}
      ariaLabel={t("agents:addDynamicCandidate")}
      triggerClassName={settingsControlClassName("w-full sm:w-auto")}
    />
  );
}

export function DynamicAgentCandidateList({
  candidates,
  selectionStrategy,
  concreteProfiles,
  availableProfileOptions,
  enabledLabel,
  preferredTags,
  avoidedTags,
  addCandidate,
  moveCandidate,
  removeCandidate,
  updateCandidate,
  updateCandidatePolicy,
}: DynamicAgentCandidateListProps) {
  const { t } = useTranslation();
  const hasPreferences = preferredTags.length > 0 || avoidedTags.length > 0;
  const { items, loading } = useAgentProfileUtilization(
    candidates.map((candidate) => candidate.executionProfileId),
    candidates.length > 0,
  );

  return (
    <div className="space-y-3" data-testid="dynamic-profile-candidates">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-medium">{t("agents:dynamicCandidates")}</h3>
          <p className="text-xs text-muted-foreground">
            {t("agents:dynamicCandidatesDescription")}
          </p>
        </div>
        <CandidatePicker profiles={availableProfileOptions} onAdd={addCandidate} />
      </div>

      {candidates.length === 0 ? (
        <p className="rounded-md border border-dashed p-4 text-sm text-muted-foreground">
          {t("agents:noDynamicCandidates")}
        </p>
      ) : (
        <ol className="grid gap-4">
          {candidates.map((candidate, index) => {
            const tags = candidateTags(candidate, concreteProfiles);
            const preferenceClass = candidatePreferenceClass(tags, preferredTags, avoidedTags);
            const label = preferenceLabel(preferenceClass, hasPreferences, t);
            const quota = quotaLabel(items[candidate.executionProfileId], loading, t);
            return (
              <li
                key={candidate.executionProfileId}
                className="min-w-0 space-y-4 rounded-md border p-3"
              >
                <CandidateHeader
                  candidate={candidate}
                  index={index}
                  count={candidates.length}
                  enabledLabel={enabledLabel}
                  profiles={concreteProfiles}
                  onMove={moveCandidate}
                  onRemove={removeCandidate}
                  onUpdate={updateCandidate}
                />
                <CandidateStatus
                  candidateID={candidate.executionProfileId}
                  tags={tags}
                  quota={quota}
                  preferenceClass={preferenceClass}
                  label={label}
                />
                {selectionStrategy === "weighted" ? (
                  <CandidateWeight
                    candidate={candidate}
                    index={index}
                    profiles={concreteProfiles}
                    onChange={updateCandidate}
                  />
                ) : null}
                <div className="grid min-w-0 gap-4 md:grid-cols-2">
                  <DynamicPolicyEditor
                    errorClass="transient"
                    policy={candidate.policies.transient}
                    onChange={(patch) => updateCandidatePolicy(index, "transient", patch)}
                  />
                  <DynamicPolicyEditor
                    errorClass="hard"
                    policy={candidate.policies.hard}
                    onChange={(patch) => updateCandidatePolicy(index, "hard", patch)}
                  />
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}
