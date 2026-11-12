"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { agentProfileId as toAgentProfileId } from "@/lib/types/ids";
import type { AgentProfile } from "@/lib/types/http";
import type {
  DynamicAgentCandidate,
  DynamicAgentPolicy,
  DynamicAgentProfile,
  DynamicErrorClass,
  DynamicErrorPolicy,
  DynamicSelectionStrategy,
} from "@/lib/types/agent-profile";
import {
  isProfileRevisionNewer,
  reconcileAgentProfileSnapshot,
  sameEditableProfile,
} from "@/components/settings/agent-profile-reconciliation";

type DynamicAgentProfileEditorDraftProps = {
  profile: AgentProfile;
  onDraftChange?: (patch: Pick<AgentProfile, "name" | "dynamic" | "enabled">) => void;
};

export type DynamicAgentProfileEditorDraft = {
  name: string;
  selectionStrategy?: DynamicSelectionStrategy;
  candidates: DynamicAgentCandidate[];
  preferredTags: string[];
  avoidedTags: string[];
  profileEnabled: boolean;
  dynamicVersion: number;
  currentProfile: AgentProfile;
  savedProfile: AgentProfile;
  hasExternalConflict: boolean;
  updateName: (name: string) => void;
  updateProfileEnabled: (enabled: boolean) => void;
  updatePreferredTags: (tags: string[]) => void;
  updateAvoidedTags: (tags: string[]) => void;
  updateSelectionStrategy: (strategy: DynamicSelectionStrategy) => void;
  addCandidate: (executionProfileId: string) => void;
  moveCandidate: (index: number, direction: -1 | 1) => void;
  removeCandidate: (index: number) => void;
  updateCandidate: (index: number, patch: Partial<DynamicAgentCandidate>) => void;
  updateCandidatePolicy: (
    index: number,
    errorClass: DynamicErrorClass,
    patch: Partial<DynamicErrorPolicy>,
  ) => void;
  applyProfile: (profile: AgentProfile) => void;
  markProfileSubmitted: (profile: AgentProfile | null) => void;
  acceptProfileSaveResponse: (profile: AgentProfile, submitted: AgentProfile) => void;
  reset: () => void;
};

const defaultDynamicErrorPolicy = (): DynamicErrorPolicy => ({
  retry: { enabled: false, maxRetries: 0, initialIntervalSeconds: 0 },
  waitForReset: { enabled: false, maxWaitSeconds: 0 },
  onExhausted: "skip",
});

const defaultDynamicPolicy = (): DynamicAgentPolicy => ({
  version: 1,
  transient: defaultDynamicErrorPolicy(),
  hard: defaultDynamicErrorPolicy(),
  unclassified: { enabled: false, consecutiveFailureThreshold: 0 },
});

export function buildDynamicDraftDocument(
  version: number,
  preferredTags: string[],
  avoidedTags: string[],
  candidates: DynamicAgentCandidate[],
  selectionStrategy?: DynamicSelectionStrategy,
): DynamicAgentProfile {
  return { version, selectionStrategy, preferredTags, avoidedTags, candidates };
}

export function dynamicDraftRevision({
  name,
  preferredTags,
  avoidedTags,
  candidates,
  enabled,
  selectionStrategy,
}: {
  name: string;
  preferredTags: string[];
  avoidedTags: string[];
  candidates: DynamicAgentCandidate[];
  enabled: boolean;
  selectionStrategy?: DynamicSelectionStrategy;
}): string {
  return JSON.stringify({
    name,
    preferredTags,
    avoidedTags,
    candidates,
    enabled,
    selectionStrategy,
  });
}

// eslint-disable-next-line max-lines-per-function -- coordinates one draft and its candidate mutations.
export function useDynamicAgentProfileEditorDraft({
  profile,
  onDraftChange,
}: DynamicAgentProfileEditorDraftProps): DynamicAgentProfileEditorDraft {
  const [name, setName] = useState(profile.name);
  const [selectionStrategy, setSelectionStrategy] = useState(profile.dynamic?.selectionStrategy);
  const [candidates, setCandidates] = useState<DynamicAgentCandidate[]>(
    profile.dynamic?.candidates ?? [],
  );
  const [preferredTags, setPreferredTags] = useState<string[]>(
    profile.dynamic?.preferredTags ?? [],
  );
  const [avoidedTags, setAvoidedTags] = useState<string[]>(profile.dynamic?.avoidedTags ?? []);
  const [profileEnabled, setProfileEnabled] = useState(profile.enabled !== false);
  const [dynamicVersion, setDynamicVersion] = useState(profile.dynamic?.version ?? 1);
  const [savedProfile, setSavedProfile] = useState(profile);
  const [hasExternalConflict, setHasExternalConflict] = useState(false);
  const previousProfileRef = useRef(profile);
  const submittedProfileRef = useRef<AgentProfile | null>(null);
  const savedProfileRef = useRef(savedProfile);
  const currentProfileRef = useRef(profile);

  const currentProfile = {
    ...profile,
    name,
    enabled: profileEnabled,
    dynamic: buildDynamicDraftDocument(
      dynamicVersion,
      preferredTags,
      avoidedTags,
      candidates,
      selectionStrategy,
    ),
  };
  savedProfileRef.current = savedProfile;
  currentProfileRef.current = currentProfile;

  const notifyDraft = (
    changes: {
      name?: string;
      candidates?: DynamicAgentCandidate[];
      enabled?: boolean;
      preferredTags?: string[];
      avoidedTags?: string[];
      selectionStrategy?: DynamicSelectionStrategy;
    } = {},
  ) => {
    const nextName = changes.name ?? name;
    const nextCandidates = changes.candidates ?? candidates;
    onDraftChange?.({
      name: nextName,
      enabled: changes.enabled ?? profileEnabled,
      dynamic: buildDynamicDraftDocument(
        dynamicVersion,
        changes.preferredTags ?? preferredTags,
        changes.avoidedTags ?? avoidedTags,
        nextCandidates,
        changes.selectionStrategy ?? selectionStrategy,
      ),
    });
  };

  const updateName = (nextName: string) => {
    setName(nextName);
    notifyDraft({ name: nextName });
  };

  const updateProfileEnabled = (enabled: boolean) => {
    setProfileEnabled(enabled);
    notifyDraft({ enabled });
  };

  const updatePreferredTags = (tags: string[]) => {
    setPreferredTags(tags);
    notifyDraft({ preferredTags: tags });
  };

  const updateAvoidedTags = (tags: string[]) => {
    setAvoidedTags(tags);
    notifyDraft({ avoidedTags: tags });
  };

  const updateSelectionStrategy = (strategy: DynamicSelectionStrategy) => {
    setSelectionStrategy(strategy);
    notifyDraft({ selectionStrategy: strategy });
  };

  const addCandidate = (executionProfileId: string) => {
    setCandidates((current) => {
      const next = [
        ...current,
        {
          position: current.length,
          executionProfileId: toAgentProfileId(executionProfileId),
          enabled: true,
          baseWeight: 1,
          policies: defaultDynamicPolicy(),
        },
      ];
      notifyDraft({ candidates: next });
      return next;
    });
  };

  const moveCandidate = (index: number, direction: -1 | 1) => {
    setCandidates((current) => {
      const target = index + direction;
      if (target < 0 || target >= current.length) return current;
      const next = [...current];
      [next[index], next[target]] = [next[target], next[index]];
      const reordered = next.map((candidate, position) => ({ ...candidate, position }));
      notifyDraft({ candidates: reordered });
      return reordered;
    });
  };

  const removeCandidate = (index: number) => {
    setCandidates((current) => {
      const next = current
        .filter((_, candidateIndex) => candidateIndex !== index)
        .map((candidate, position) => ({ ...candidate, position }));
      notifyDraft({ candidates: next });
      return next;
    });
  };

  const updateCandidate = (index: number, patch: Partial<DynamicAgentCandidate>) => {
    setCandidates((current) => {
      const next = current.map((candidate, candidateIndex) =>
        candidateIndex === index ? { ...candidate, ...patch } : candidate,
      );
      notifyDraft({ candidates: next });
      return next;
    });
  };

  const updateCandidatePolicy = (
    index: number,
    errorClass: DynamicErrorClass,
    patch: Partial<DynamicErrorPolicy>,
  ) => {
    setCandidates((current) => {
      const next = current.map((candidate, candidateIndex) =>
        candidateIndex === index
          ? {
              ...candidate,
              policies: {
                ...candidate.policies,
                [errorClass]: { ...candidate.policies[errorClass], ...patch },
              },
            }
          : candidate,
      );
      notifyDraft({ candidates: next });
      return next;
    });
  };

  const reset = () => {
    const nextProfile = savedProfileRef.current;
    setName(nextProfile.name);
    setProfileEnabled(nextProfile.enabled !== false);
    setCandidates(nextProfile.dynamic?.candidates ?? []);
    setPreferredTags(nextProfile.dynamic?.preferredTags ?? []);
    setAvoidedTags(nextProfile.dynamic?.avoidedTags ?? []);
    setSelectionStrategy(nextProfile.dynamic?.selectionStrategy);
    setDynamicVersion(nextProfile.dynamic?.version ?? 1);
    setHasExternalConflict(false);
    submittedProfileRef.current = null;
  };

  const applyProfile = useCallback((nextProfile: AgentProfile) => {
    setName(nextProfile.name);
    setProfileEnabled(nextProfile.enabled !== false);
    setCandidates(nextProfile.dynamic?.candidates ?? []);
    setPreferredTags(nextProfile.dynamic?.preferredTags ?? []);
    setAvoidedTags(nextProfile.dynamic?.avoidedTags ?? []);
    setSelectionStrategy(nextProfile.dynamic?.selectionStrategy);
    setDynamicVersion(nextProfile.dynamic?.version ?? 1);
  }, []);

  const markProfileSubmitted = useCallback((submitted: AgentProfile | null) => {
    submittedProfileRef.current = submitted;
  }, []);

  const acceptProfileSaveResponse = useCallback(
    (nextProfile: AgentProfile, submitted: AgentProfile) => {
      if (!isProfileRevisionNewer(nextProfile, savedProfileRef.current)) {
        submittedProfileRef.current = null;
        return;
      }
      setSavedProfile(nextProfile);
      if (sameEditableProfile(currentProfileRef.current, submitted)) applyProfile(nextProfile);
      setHasExternalConflict(false);
      submittedProfileRef.current = null;
    },
    [applyProfile],
  );

  useEffect(() => {
    const previous = previousProfileRef.current;
    previousProfileRef.current = profile;
    if (profile.id !== previous.id) {
      submittedProfileRef.current = null;
      setSavedProfile(profile);
      applyProfile(profile);
      setHasExternalConflict(false);
      return;
    }

    const result = reconcileAgentProfileSnapshot({
      previous,
      incoming: profile,
      draft: currentProfileRef.current,
      saved: savedProfileRef.current,
      submitted: submittedProfileRef.current,
      conflicted: hasExternalConflict,
    });
    if (result.kind === "ignored") return;
    setSavedProfile(result.saved);
    if (!sameEditableProfile(result.draft, currentProfileRef.current)) applyProfile(result.draft);
    setHasExternalConflict(result.conflicted);
    if (result.kind === "own-acknowledgement") submittedProfileRef.current = null;
  }, [applyProfile, hasExternalConflict, profile]);

  return {
    name,
    selectionStrategy,
    candidates,
    preferredTags,
    avoidedTags,
    profileEnabled,
    dynamicVersion,
    currentProfile,
    savedProfile,
    hasExternalConflict,
    updateName,
    updateProfileEnabled,
    updatePreferredTags,
    updateAvoidedTags,
    updateSelectionStrategy,
    addCandidate,
    moveCandidate,
    removeCandidate,
    updateCandidate,
    updateCandidatePolicy,
    applyProfile,
    markProfileSubmitted,
    acceptProfileSaveResponse,
    reset,
  };
}
