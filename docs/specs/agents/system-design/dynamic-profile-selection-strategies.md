---
status: current
system: agents
requirements:
  - REQ-AGENTS-DYNAMIC-SELECTION-001
---

# Dynamic Profile Selection Strategies System Design

## Purpose and compatibility

This design extends [dynamic profile scheduling](dynamic-profile-scheduling.md), which currently ranks by capacity, tag affinity, remaining quota, and configured position, with weighted sampling among positive-capacity peers. The current `ProfileExecutionResolver.rankDynamicCandidates` supplies `rand.Float64` to `selection.RankCandidates`; the engine chooses the first circuit-admitted candidate. Thus configured order is only a tie-break today. The existing scheduling requirement's statement that a strategy registry is out of scope is superseded for this capability; its hard eligibility, tag, and route-history contracts remain authoritative for legacy scheduling.

An omitted strategy means `legacy_ranked`, including on creation and import. The explicit values are `ordered`, `round_robin`, and `weighted`; an explicit `legacy_ranked` value may be accepted for round-trip clarity. `ordered` is configured-position order. This preserves old rows while making priority selection a named option.

## Requirement mapping

| Requirement | Design sections |
| --- | --- |
| `REQ-AGENTS-DYNAMIC-SELECTION-001` | [Resolver](#resolver), [State and persistence](#state-and-persistence), [Fallback](#fallback), [Configuration and editor](#configuration-and-editor), [Observability](#observability) |

## Resolver

Keep hard eligibility in `internal/agent/runtime/dynamic_resolver.go` and circuit admission in `internal/agent/runtime/dynamic`. Replace inline ranking dispatch with a strategy resolver in `internal/agent/selection` that receives the configured candidate IDs and positions, eligible candidates with bounded quota data, excluded IDs, and durable strategy state. It returns an ordered list with reasons; the engine retains its generation-fenced commit. `legacy_ranked` wraps `RankCandidates` exactly, including its existing random source and soft preferences. `ordered` sorts by configured position. `round_robin` starts just after the last committed candidate ID in configured circular order; if that ID was removed, it uses the saved former position as the insertion point. Disabled or ineligible IDs are skipped. `weighted` samples without replacement, so a failed candidate can be excluded and the next can be tried without reselecting the same ID. Existing hard gates always precede strategy ranking. No strategy reranks a healthy active route or overrides explicit same-candidate retry.

For weighted selection, add `base_weight` to each `dynamic_agent_routes` row, integer 1..100, default 1. Retain a fixed 24-hour rolling window of committed selections per dynamic profile and candidate. At selection time let `n` be that candidate's committed selections in the previous 24 hours and let effective weight be `base_weight / (1 + n)`. Sample using effective weights, with a cryptographically unnecessary but test-injectable random source in `[0,1)`. Ties use configured position; clamp random boundary values. Effective weights remain positive for finite counts. If arithmetic underflow produces all zero values, choose the first eligible candidate by configured position. This makes every eligible candidate possible while measurably penalizing recent use. A later route to the same candidate after a committed failure counts as a new selection only when it commits a new generation.

## State and persistence

Add a nullable `selection_strategy` column to `dynamic_agent_profiles`; NULL decodes to `legacy_ranked` without rewriting an old row. Add `base_weight INTEGER NOT NULL DEFAULT 1` to `dynamic_agent_routes`. Both need additive replayable SQLite migrations and changes to profile CRUD, DTOs, export/import, and optimistic version handling. Declare the migrations explicitly in the work order; do not hide schema changes in JSON. A strategy edit or candidate reorder increments the existing profile version.

Persist a round-robin state row keyed by dynamic profile ID, containing last committed execution-profile ID and its former position. It is global to that profile across workspaces and survives restart and profile edits. Profile deletion cascades the row. An edit does not reset the cursor; removing the last ID uses the saved position, and adding candidates exposes them in the next normal cycle. Store weighted usage as bounded decision timestamps keyed by dynamic profile and execution profile. Prune entries older than 24 hours transactionally on a selection-state update and by periodic bounded cleanup. Profile deletion cascades usage; disabling or removing a candidate stops future charges, and re-adding the same concrete ID within 24 hours retains recent usage. No session ID, account ID, or credential is a usage key.

The selection-state update must be atomic with the committed route-generation claim, or use a durable idempotent route-attempt identity with reconciliation so two concurrent selections cannot both consume the same cursor state. A rejected generation claim must not advance cursor or charge usage. State-store errors fail the new selection closed rather than silently using a process-local cursor. Keep the last committed route sticky on reload.

## Fallback

Preserve the existing conductor and policy path for launch and provider errors. For a candidate rejected before commit by hard eligibility, quota, or circuit admission, try the next candidate in the same strategy's ordered list; it consumes no rotation or usage. Once a route-generation claim commits, count that candidate once even if launch subsequently fails. A policy-permitted `try_next` selects from remaining eligible candidates using current durable state, excluding the failed ID for that decision; an explicit retry of the same candidate retains existing semantics. A rate-limit observation updates quota/circuit eligibility through existing mechanisms. Ambiguous effectful failures still stop under the existing safety policy.

## Configuration and editor

Expose strategy on the versioned dynamic document in `settings/dto`, `settings/models`, and the web `DynamicAgentProfile` type. Validate the enum and weights at controller/API and import boundaries. Default missing weights to 1. The editor uses the existing shared draft state. Show a strategy control above the candidate list, and show `base_weight` on candidate cards only for `weighted`; preserve weight values when switching strategies. On phone, keep the strategy control full-width and each weight input in its candidate card, with 44px touch targets and no horizontal overflow. All new copy goes through `t()` and all locale catalogs. Existing soft preference controls remain available for `legacy_ranked`; when another strategy is selected, explain that they do not affect its initial ranking.

## Observability

Persist strategy and closed selection reason with the existing route attempt and session route projection, extending the reason vocabulary for ordered, rotation, and weighted selection. Emit a structured route-decision log with logical profile ID, selected concrete profile ID, strategy, reason, and candidate count. Do not log raw quota payloads, credentials, account IDs, or prompts. Diagnostics must distinguish NULL legacy strategy from explicit `ordered` without treating NULL as corruption.

## Related decisions

- [Dynamic profile scheduling](dynamic-profile-scheduling.md)
- [Dynamic agent routing](dynamic-agent-routing-01.md)
