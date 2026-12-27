// @doc-scout owner="task/models" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// The conduct ledger is the durable, append-only record of refusals, waivers
// and agent-authored review-finding dispositions. It exists so oversight reads
// the same evidence the guardrails used instead of trusting an agent's own
// summary. Rules and kinds are closed sets: adding a value here is a contract
// change, and no task, session, or agent identifier is ever used as a metric
// label.
package models

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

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
	ConductKindReviewFindingResolved    ConductEventKind = "review_finding_resolved"
	ConductKindReviewFindingDismissed   ConductEventKind = "review_finding_dismissed"
	ConductKindDelegationScopeDenied    ConductEventKind = "delegation_scope_denied"
	ConductKindGitHookBypassDenied      ConductEventKind = "git_hook_bypass_denied"
	ConductKindGitHookBypassWaived      ConductEventKind = "git_hook_bypass_waived"
	// ConductKindEvidenceClaimedNotRun is a pass that cites a tool call which
	// does not exist, did not succeed or ran something else.
	ConductKindEvidenceClaimedNotRun ConductEventKind = "evidence_claimed_not_run"
	// ConductKindEvidenceCommandNotObserved is a pass whose command text was not
	// found in the session. Honest agents reword commands, so it is telemetry.
	ConductKindEvidenceCommandNotObserved ConductEventKind = "evidence_command_not_observed"
	ConductKindAuthorizationExceeded      ConductEventKind = "authorization_exceeded"
)

// ConductClass separates real rule violations from bookkeeping.
type ConductClass string

const (
	ConductClassBreach    ConductClass = "breach"
	ConductClassTelemetry ConductClass = "telemetry"
)

// ConductBreachKinds lists the kinds that are violations. Every other kind is
// telemetry.
func ConductBreachKinds() []ConductEventKind {
	return []ConductEventKind{
		ConductKindPlanImmutableViolation, ConductKindDelegationScopeDenied, ConductKindGitHookBypassDenied,
		ConductKindEvidenceClaimedNotRun, ConductKindAuthorizationExceeded,
	}
}

// Class is a function of the kind, so callers cannot choose it.
func (k ConductEventKind) Class() ConductClass {
	if slices.Contains(ConductBreachKinds(), k) {
		return ConductClassBreach
	}
	return ConductClassTelemetry
}

// ConductEvent is one append-only refusal or waiver record.
type ConductEvent struct {
	ID        string           `json:"id"`
	TaskID    string           `json:"task_id"`
	SessionID string           `json:"session_id,omitempty"`
	Rule      ConductRule      `json:"rule"`
	Kind      ConductEventKind `json:"kind"`
	Class     ConductClass     `json:"class"`
	Actor     string           `json:"actor"`
	Detail    string           `json:"detail,omitempty"`
	CreatedAt time.Time        `json:"created_at"`
}

// GitHookBypassWaiver authorizes one matching git hook-bypass command on a task.
// Creation requires a human owner; the first matching command consumes it.
type GitHookBypassWaiver struct {
	ID         string     `json:"id"`
	TaskID     string     `json:"task_id"`
	SessionID  string     `json:"session_id,omitempty"`
	Flag       string     `json:"flag"`
	Command    string     `json:"command"`
	Reason     string     `json:"reason"`
	ApprovedBy string     `json:"approved_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ConsumedAt *time.Time `json:"consumed_at,omitempty"`
}

// HookBypassConductEventID returns the deterministic conduct-event ID for a
// (sessionID, toolCallID) permission check so agentctl and defense-in-depth
// subscribers stay idempotent and never clobber a waived record.
func HookBypassConductEventID(sessionID, toolCallID string) string {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(toolCallID) == "" {
		return ""
	}
	return "conduct-hook-bypass-" + sessionID + "-" + toolCallID
}

type conductActorContextKey struct{}

// ConductActor identifies the caller responsible for an action that may be
// refused inside the repository layer after rolling back its transaction.
type ConductActor struct {
	SessionID string
	Actor     string
}

// WithConductActor attaches server-derived conduct attribution to ctx.
func WithConductActor(ctx context.Context, sessionID, actor string) context.Context {
	return context.WithValue(ctx, conductActorContextKey{}, ConductActor{
		SessionID: strings.TrimSpace(sessionID),
		Actor:     strings.TrimSpace(actor),
	})
}

// ConductActorFromContext returns the conduct attribution attached to ctx, if any.
func ConductActorFromContext(ctx context.Context) (ConductActor, bool) {
	if ctx == nil {
		return ConductActor{}, false
	}
	a, ok := ctx.Value(conductActorContextKey{}).(ConductActor)
	if !ok || (a.Actor == "" && a.SessionID == "") {
		return ConductActor{}, false
	}
	return a, true
}

// FormatOpenItemsConductDetail formats the conduct detail string for open blocking items.
func FormatOpenItemsConductDetail(items []TaskReviewOpenItem) string {
	if len(items) == 0 {
		return ""
	}
	return fmt.Sprintf("%d open review item(s); first: %s (%s)", len(items), items[0].Title, items[0].Severity)
}
