import { describe, expect, it } from "vitest";
import {
  handoffAvailability,
  handoffUnavailableReason,
  type HandoffAvailabilityInput,
} from "./use-handoff-availability";
import { CACHE_EXPIRY_MS } from "@/lib/usage/efficiency";

const base: HandoffAvailabilityInput = {
  state: "WAITING_FOR_INPUT",
  isAgentBusy: false,
  hasLiveExecution: true,
  hasAgentMessage: true,
  lastUsageEventAt: 0,
  eventCount: 1,
  now: 1_000,
  isUtilityConfigured: true,
};

describe("handoffUnavailableReason", () => {
  it("is null when every precondition holds", () => {
    expect(handoffUnavailableReason(base)).toBeNull();
  });

  it("reports the first unmet precondition", () => {
    expect(handoffUnavailableReason({ ...base, isUtilityConfigured: false })).toBe("no_utility");
    expect(handoffUnavailableReason({ ...base, state: "RUNNING" })).toBe("not_waiting");
    expect(handoffUnavailableReason({ ...base, isAgentBusy: true })).toBe("agent_busy");
    expect(handoffUnavailableReason({ ...base, hasLiveExecution: false })).toBe(
      "no_live_execution",
    );
    expect(handoffUnavailableReason({ ...base, hasAgentMessage: false })).toBe("no_agent_message");
  });
});

describe("handoffAvailability", () => {
  it("is eligible with no warning for a fresh cache", () => {
    expect(handoffAvailability(base)).toEqual({ eligible: true, reason: null, warning: "none" });
  });

  it("warns near expiry without needing a new message", () => {
    const now = 100_000_000;
    const result = handoffAvailability({
      ...base,
      now,
      lastUsageEventAt: now - (CACHE_EXPIRY_MS - 5 * 60 * 1000),
    });
    expect(result.warning).toBe("near");
    expect(result.eligible).toBe(true);
  });

  it("reports cold after expiry", () => {
    const now = 100_000_000;
    const result = handoffAvailability({
      ...base,
      now,
      lastUsageEventAt: now - CACHE_EXPIRY_MS - 1,
    });
    expect(result.warning).toBe("cold");
  });

  it("never warns when the cache estimate is unknown", () => {
    const result = handoffAvailability({ ...base, eventCount: 0, lastUsageEventAt: null });
    expect(result.warning).toBe("none");
  });

  it("stays ineligible but still computes a warning band", () => {
    const now = 100_000_000;
    const result = handoffAvailability({
      ...base,
      now,
      isAgentBusy: true,
      lastUsageEventAt: now - CACHE_EXPIRY_MS,
    });
    expect(result.eligible).toBe(false);
    expect(result.reason).toBe("agent_busy");
    expect(result.warning).toBe("cold");
  });
});
