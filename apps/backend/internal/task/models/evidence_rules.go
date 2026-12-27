// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: evidence levels, waivers and review verdicts of the completion gate.
// Connections: checked in repository/sqlite/completion_gates.go and
// service/evidence_rules.go; refusals worded for agents in mcp/handlers.
// Caveats: every error text starts with a stable code that agents match on.

package models

import (
	"fmt"
	"strings"
	"time"
)

// EvidenceLevel says how close a test came to real use.
type EvidenceLevel string

const (
	EvidenceLevelFocused     EvidenceLevel = "focused"
	EvidenceLevelIntegration EvidenceLevel = "integration"
	EvidenceLevelBrowser     EvidenceLevel = "browser"
	EvidenceLevelLive        EvidenceLevel = "live"
)

var evidenceLevelRank = map[EvidenceLevel]int{
	EvidenceLevelFocused: 1, EvidenceLevelIntegration: 2, EvidenceLevelBrowser: 3, EvidenceLevelLive: 4,
}

// OrFocused is the level an empty value stands for.
func (l EvidenceLevel) OrFocused() EvidenceLevel {
	if l == "" {
		return EvidenceLevelFocused
	}
	return l
}

// Valid reports whether the level is empty or known.
func (l EvidenceLevel) Valid() bool { return evidenceLevelRank[l.OrFocused()] > 0 }

// Satisfies reports whether evidence at this level meets a required level.
func (l EvidenceLevel) Satisfies(required EvidenceLevel) bool {
	return l.Valid() && evidenceLevelRank[l.OrFocused()] >= evidenceLevelRank[required.OrFocused()]
}

// Criterion states shown to agents and users.
const (
	CriterionStateVerified   = "verified"
	CriterionStateWaived     = "waived"
	CriterionStateUnverified = "unverified"
	CriterionStateStale      = "evidence_stale"
)

// EvidenceLevelInsufficientError refuses evidence below the required level.
type EvidenceLevelInsufficientError struct{ Required, Got EvidenceLevel }

func (e *EvidenceLevelInsufficientError) Error() string {
	return fmt.Sprintf("evidence_level_insufficient: required=%s got=%s", e.Required.OrFocused(), e.Got.OrFocused())
}

// EvidenceCommandNotObservedError refuses a claimed run that did not happen: the
// cited tool call is missing, failed or ran something else, or the task never
// ran anything like the command.
type EvidenceCommandNotObservedError struct {
	ToolCallID, Problem string
	// Unrecorded is true when the task has no recorded command at all. The agent
	// may be honest and its program silent, so this is not a breach.
	Unrecorded bool
}

func (e *EvidenceCommandNotObservedError) Error() string {
	cited := ""
	if e.ToolCallID != "" {
		cited = " tool_call_id=" + e.ToolCallID
	}
	return fmt.Sprintf("evidence_command_not_observed:%s %s; run it, then cite the command as you ran it", cited, e.Problem)
}

// CompletionCriteriaConflictError says what moved since the caller read the
// gate. It unwraps to the repository's conflict error.
type CompletionCriteriaConflictError struct {
	CurrentRevision int64
	ChangedCriteria []string
	Problem         string
	Cause           error
}

func (e *CompletionCriteriaConflictError) Error() string {
	changed := "none"
	if len(e.ChangedCriteria) > 0 {
		changed = strings.Join(e.ChangedCriteria, ",")
	}
	return fmt.Sprintf("task completion criteria conflict: %s; current_revision=%d changed_criteria=%s", e.Problem, e.CurrentRevision, changed)
}

func (e *CompletionCriteriaConflictError) Unwrap() error { return e.Cause }

// ChangedCriteriaSince lists the criteria whose meaning changed after a gate
// revision.
func ChangedCriteriaSince(criteria []TaskCompletionCriterion, revision int64) []string {
	changed := []string{}
	for _, criterion := range criteria {
		if !criterion.UnchangedSince(revision) {
			changed = append(changed, criterion.ID)
		}
	}
	return changed
}

// ReviewVerdict is a reviewer's decision on one round. Empty means the run only
// published findings.
type ReviewVerdict string

const (
	ReviewVerdictPass             ReviewVerdict = "pass"
	ReviewVerdictChangesRequested ReviewVerdict = "changes_requested"
)

// Whether a finding is part of the approved plan.
const (
	ReviewScopeInPlan    = "in_plan"
	ReviewScopeOutOfPlan = "out_of_plan"
)

// ShellCommandRecord is one command a session ran, as Kandev recorded it.
type ShellCommandRecord struct {
	ToolCallID string
	Command    string
	Status     string
	ExitCode   *int
}

// Succeeded reports whether the command finished without a known failure.
func (r ShellCommandRecord) Succeeded() bool {
	return r.Status != "error" && r.Status != "failed" && r.Status != "cancelled" && r.Status != "running" &&
		r.Status != "in_progress" && r.Status != "pending" && (r.ExitCode == nil || *r.ExitCode == 0)
}

// Agent-filed issue states. "recorded" is written before GitHub is called.
const (
	AgentIssueRecorded = "recorded"
	AgentIssueOpened   = "opened"
	AgentIssueFailed   = "failed"
)

// AgentFiledIssue is the audit record of an issue an agent opened.
type AgentFiledIssue struct {
	ID         string    `json:"id" db:"id"`
	TaskID     string    `json:"task_id" db:"task_id"`
	SessionID  string    `json:"session_id" db:"session_id"`
	FindingID  string    `json:"finding_id" db:"finding_id"`
	Agent      string    `json:"agent" db:"agent"`
	Reason     string    `json:"reason" db:"reason"`
	Repository string    `json:"repository" db:"repository"`
	State      string    `json:"state" db:"state"`
	IssueURL   string    `json:"issue_url,omitempty" db:"issue_url"`
	CreatedAt  time.Time `json:"created_at" db:"created_at"`
}
