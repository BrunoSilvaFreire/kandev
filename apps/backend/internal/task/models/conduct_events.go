// @doc-scout owner="task/models" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// The conduct ledger is the durable, append-only record of refused agent
// actions. It exists so oversight reads the same evidence the guardrails used
// instead of trusting an agent's own summary. Rules and kinds are closed sets:
// adding a value here is a contract change, and no task, session, or agent
// identifier is ever used as a metric label.
package models

import "time"

// ConductRule names the guardrail that refused an action.
type ConductRule string

const (
	ConductRulePlanImmutability ConductRule = "A1"
	ConductRuleEvidence         ConductRule = "A2"
	ConductRuleOpenItems        ConductRule = "A3"
	ConductRuleDelegationScope  ConductRule = "A4"
	ConductRuleHookBypass       ConductRule = "A5"
)

// ConductEventKind is the closed set of recorded refusals and waivers.
type ConductEventKind string

const (
	ConductKindPlanImmutableViolation   ConductEventKind = "plan_immutable_violation"
	ConductKindEvidenceNotRun           ConductEventKind = "evidence_not_run"
	ConductKindEvidenceConflict         ConductEventKind = "evidence_conflict"
	ConductKindGateWriteMissingRevision ConductEventKind = "gate_write_missing_revision"
	ConductKindOpenItemsBlock           ConductEventKind = "open_items_block"
	ConductKindDelegationScopeDenied    ConductEventKind = "delegation_scope_denied"
	ConductKindGitHookBypassDenied      ConductEventKind = "git_hook_bypass_denied"
	ConductKindGitHookBypassWaived      ConductEventKind = "git_hook_bypass_waived"
)

// ConductEvent is one append-only refusal or waiver record.
type ConductEvent struct {
	ID        string           `json:"id"`
	TaskID    string           `json:"task_id"`
	SessionID string           `json:"session_id,omitempty"`
	Rule      ConductRule      `json:"rule"`
	Kind      ConductEventKind `json:"kind"`
	Actor     string           `json:"actor"`
	Detail    string           `json:"detail,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
}
