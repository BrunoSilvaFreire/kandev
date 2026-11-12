import type { AgentProfileOption } from "@/lib/state/slices";
import type { HandoffPreset } from "./handoff-types";

export function agentProfileDisplayLabel(profile: AgentProfileOption): string {
  const parts = profile.label.split(" \u2022 ");
  return parts.length > 1 ? parts.slice(1).join(" \u2022 ") : (parts[0] ?? profile.label);
}

export function handoffProfileLabel(
  agentProfiles: AgentProfileOption[],
  handoff: HandoffPreset | undefined,
): string | null {
  const profile = agentProfiles.find((candidate) => candidate.id === handoff?.targetProfileId);
  return profile ? agentProfileDisplayLabel(profile) : null;
}
