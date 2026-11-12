---
status: active
system: agents
created: 2026-10-22
owners:
  - kandev
---

# Dynamic Profile Selection Strategies Requirements

## Overview

Operators need deliberate distribution among a dynamic profile's explicit candidates. The agent system owns this contract because it owns candidate configuration, admission, and routing decisions; task and Office launches consume the result.

## Terminology

- **Selection:** A new route decision, including a fallback to another candidate. A healthy active route stays sticky.
- **Eligible candidate:** A configured candidate that passes the existing hard gates, including capacity and circuit admission.
- **Legacy selection:** The current quota and tag preference ranking, including sampling among positive-capacity peers. Profiles without a strategy continue to use it.

## Requirements

### REQ-AGENTS-DYNAMIC-SELECTION-001: Configurable selection

**Intent:** Make candidate distribution deliberate and explainable without changing existing profiles.

**User story:** As an operator, I want to select a routing strategy for a dynamic profile so that its providers receive work according to my intended policy.

#### Acceptance criteria

- **AC-AGENTS-DYNAMIC-SELECTION-001.1:** When a profile omits a strategy, the system shall preserve the existing quota and tag preference ranking and its fallback behavior across reads, saves, imports, and restarts. A newly created profile without an explicit strategy shall behave the same way.
- **AC-AGENTS-DYNAMIC-SELECTION-001.2:** When `ordered` is selected, the system shall try eligible candidates in configured position order for a new route, regardless of relative quota headroom or soft tag preference. Existing hard eligibility and circuit gates still apply.
- **AC-AGENTS-DYNAMIC-SELECTION-001.3:** When `round_robin` is selected, successful new route decisions shall cycle across eligible candidate identities over repeated selections, including across process restarts. Ineligible candidates shall be skipped, and candidate edits shall not make the cursor point to a wrong identity.
- **AC-AGENTS-DYNAMIC-SELECTION-001.4:** When `weighted` is selected, each candidate shall have a configurable positive base weight and recent successful selections shall lower its effective selection probability. Old usage shall cease affecting selection after the documented decay window. Zero or invalid configured weights shall be rejected; a temporarily zero effective weight shall still permit a route when all alternatives have zero effective weight.
- **AC-AGENTS-DYNAMIC-SELECTION-001.5:** When a candidate is unavailable, rate-limited, or fails before a route is committed, the system shall try the next eligible candidate according to the active strategy without charging usage or advancing rotation for the failed candidate. A committed route that later fails shall count once and retain existing policy-driven fallback and effect-safety behavior.
- **AC-AGENTS-DYNAMIC-SELECTION-001.6:** When a dynamic profile is edited on desktop or phone, the strategy and relevant candidate weights shall be visible and editable, with localized labels, descriptions, validation errors, and a clear indication that the unset strategy preserves legacy scheduling.
- **AC-AGENTS-DYNAMIC-SELECTION-001.7:** For every new route decision, diagnostics shall identify the applied strategy, selected concrete profile ID, and selection reason without exposing credentials or account identifiers.
- **AC-AGENTS-DYNAMIC-SELECTION-001.8:** Invalid strategy values or weight settings shall fail validation without modifying the stored profile or its selection state. Existing profiles and portable configurations lacking the new fields shall remain readable.

## Out of scope

- Mid-turn rebalance of a healthy route.
- Changing provider error classification, retry budgets, or continuation effect safety.
- A new candidate pool discovered from tags.
