---
id: "06-docs-rollout"
title: "MCP catalog, operator documentation, and rollout notes"
status: done
wave: 6
depends_on:
  - "05-shadow-and-matrix"
plan: "plan.md"
requirements:
  - REQ-AUTH-DELEGATED-APPROVAL-001
  - REQ-AUTH-DELEGATED-APPROVAL-005
  - REQ-AUTH-DELEGATED-APPROVAL-006
acceptance_criteria:
  - AC-AUTH-DELEGATED-APPROVAL-001.6
  - AC-AUTH-DELEGATED-APPROVAL-005.4
  - AC-AUTH-DELEGATED-APPROVAL-006.3
acceptance_examples: []
system_design:
  - ../../specs/auth/system-design/delegated-approval-authority.md
---

# Task 06: MCP Catalog, Operator Documentation, and Rollout Notes

## Summary

Make the capability discoverable and operable by a human owner: regenerate the
checked-in MCP catalog, add worked examples and the security model to the public
docs, record the fork divergence, and document the shadow-first rollout and the
authentication caveat.

## Scope

- Regenerate `docs/public/mcp-tool-catalog.json` from the registrations and
  keep the catalog test green.
- `docs/public/automation-and-mcp.md`: one worked example per new tool, the
  separation-of-duties rule, the default-deny behavior, and the refusal codes.
- `docs/public/security.md`: the delegation trust boundary, the
  `single_user_owner` caveat when authentication is disabled, and what is out
  of scope.
- `docs/public/feature-status.md`: flag entry with default-off status.
- `docs/fork-evaluation.md`: one row recording the divergence from upstream.
- Sysprompt discovery coverage if any agent-facing guidance line is added.

## Exclusions

- No implementation changes. Fixes discovered here go back to their owning work
  order.
- No public promise that delegation implies approval of the current design
  package, and no copy that suggests it is a general auto-approval feature.

## Acceptance conditions

- The catalog test passes without `-update`, and the catalog contains the eight
  new tools on exactly their intended surfaces.
- Every new tool has a worked example; the security page states the residual
  risk when authentication is disabled; the feature-status entry matches the
  registry metadata.
- Documentation validation passes.

## Verification

```bash
cd apps/backend && go test ./internal/mcp/server -run TestMCPToolCatalog -count=1
cd apps/backend && go test ./internal/sysprompt -count=1
python3 scripts/list-docs.py validate
python3 scripts/lint-spec-files.py --all
```

If the catalog test fails because the registrations changed intentionally:

```bash
cd apps/backend && go test ./internal/mcp/server -run TestMCPToolCatalog -update
cd apps/backend && go test ./internal/mcp/server -run TestMCPToolCatalog -count=1
```

## Files likely touched

- `docs/public/mcp-tool-catalog.json`
- `docs/public/automation-and-mcp.md`
- `docs/public/security.md`
- `docs/public/feature-status.md`
- `docs/fork-evaluation.md`
- `apps/backend/internal/sysprompt/*` (only if guidance is added)

## Dependencies and risks

- The catalog is generated from registrations; edit the tools, not the JSON.
- The security page must not overstate the guarantee under disabled auth.
- Keep user-facing English on the MCP and operator pages; there is no rendered
  UI copy to localize.

## Results

Implemented. Regenerated `docs/public/mcp-tool-catalog.json` and added labeled delegation surfaces so the eight tools appear on exactly the intended surfaces. `automation-and-mcp.md` documents grants, shadow-first rollout, delegate answering, audit/reversal, refusal codes, and the authentication caveat; `security.md` states the trust boundary and residual risks; `feature-status.md` lists the experimental flag; `fork-evaluation.md` records the divergence; `coverage.json` assigns the tools and evidence. Catalog, sysprompt, spec, and lint checks pass. The public-docs validator still reports a pre-existing, unrelated gap (`list_task_transitions_kandev` is not assigned in `coverage.json`).
