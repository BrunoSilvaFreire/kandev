import type { UsageTotals } from "@/lib/api/domains/usage-api";
import { parseStrictRfc3339Timestamp } from "@/lib/utils/strict-timestamp";

/**
 * Estimated prompt-cache lifetime. Providers do not expose a TTL, and observed
 * lifetimes range from minutes to an hour, so this is a heuristic, not a fact.
 * Shared with the resume-with-handoff offer so both use one definition.
 */
export const CACHE_EXPIRY_MS = 60 * 60 * 1000;

/** How often cache status is recomputed while a surface stays mounted. */
export const CACHE_RECHECK_MS = 60_000;

/**
 * How long before the estimated cache expiry the handoff control starts warning.
 * Reuses the shared cache heuristic; providers expose no TTL, so this only
 * promotes a control visually.
 */
export const HANDOFF_WARNING_LEAD_MS = 10 * 60 * 1000;

/** Below this hit ratio (once enough prompts have run) the cache is under-used. */
export const LOW_HIT_RATIO_THRESHOLD = 0.5;

/** Minimum usage events before a low hit ratio is worth flagging. */
export const LOW_HIT_RATIO_MIN_EVENTS = 3;

/** Session cost (subcents) at or above which a session is flagged as high ($5). */
export const HIGH_COST_SUBCENTS_THRESHOLD = 50_000;

export type CacheStatus = "warm" | "likely_expired" | "unknown";

export type CacheStatusInput = {
  lastUsageEventAt: number | null;
  eventCount: number;
  now: number;
};

/** Epoch milliseconds for a wire timestamp, or null when missing/invalid. */
export function epochMillisFromWire(value: string | null | undefined): number | null {
  if (!value) return null;
  const parsed = parseStrictRfc3339Timestamp(value);
  return parsed === null ? null : Number(parsed / BigInt(1_000_000));
}

/**
 * Prompt-cache hit ratio: cached reads over all input tokens (uncached input
 * plus cache reads and writes). Null when no caching is reported at all, so the
 * UI can say "not reported" instead of showing a misleading zero.
 */
export function hitRatio(totals: UsageTotals): number | null {
  const cacheTokens = totals.tokens_cached_read + totals.tokens_cached_write;
  if (cacheTokens === 0) return null;
  const denominator = totals.tokens_in + cacheTokens;
  if (denominator === 0) return null;
  return totals.tokens_cached_read / denominator;
}

/** Cache state from the shared expiry heuristic. */
export function cacheStatus(input: CacheStatusInput): CacheStatus {
  if (input.eventCount <= 0 || input.lastUsageEventAt === null) return "unknown";
  return input.now - input.lastUsageEventAt < CACHE_EXPIRY_MS ? "warm" : "likely_expired";
}

export type UsageFlags = {
  lowHitRatio: boolean;
  highCost: boolean;
  cacheLikelyExpired: boolean;
};

export function usageFlags(input: { totals: UsageTotals; cacheStatus: CacheStatus }): UsageFlags {
  const ratio = hitRatio(input.totals);
  return {
    lowHitRatio:
      ratio !== null &&
      ratio < LOW_HIT_RATIO_THRESHOLD &&
      input.totals.event_count >= LOW_HIT_RATIO_MIN_EVENTS,
    highCost: input.totals.cost_subcents >= HIGH_COST_SUBCENTS_THRESHOLD,
    cacheLikelyExpired: input.cacheStatus === "likely_expired",
  };
}

/** Estimated instant the prompt cache expires for the newest usage event. */
export function estimatedExpiryAt(lastUsageEventAt: number | null): number | null {
  return lastUsageEventAt === null ? null : lastUsageEventAt + CACHE_EXPIRY_MS;
}

/**
 * Cache-warning band for the handoff control: "cold" once the shared expiry
 * window has passed, "near" within HANDOFF_WARNING_LEAD_MS of it, else "none".
 * Unknown (no usage events) is never a warning.
 */
export type HandoffCacheWarning = "none" | "near" | "cold";

export function handoffCacheWarning(input: CacheStatusInput): HandoffCacheWarning {
  if (input.eventCount <= 0 || input.lastUsageEventAt === null) return "none";
  const age = input.now - input.lastUsageEventAt;
  if (age >= CACHE_EXPIRY_MS) return "cold";
  if (age >= CACHE_EXPIRY_MS - HANDOFF_WARNING_LEAD_MS) return "near";
  return "none";
}
