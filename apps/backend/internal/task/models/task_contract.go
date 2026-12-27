// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: the task contract, meaning what the user asked for, quoted from
// their own messages, plus what the agents may do.
// Connections: stored by repository/sqlite/task_contract.go, rendered by
// task/contractview, changed through task/service/contract_service.go.

package models

import (
	"errors"
	"fmt"
	"time"
)

// TaskContractDocumentKey is the managed document the contract is read through.
const TaskContractDocumentKey = "task-contract"

// DocumentTypeHandoff marks documents that carry plan and contract stamps.
const DocumentTypeHandoff = "handoff"

// ConstraintOrigin says how well a constraint's source is known.
type ConstraintOrigin string

const (
	ConstraintOriginVerified   ConstraintOrigin = "verified"
	ConstraintOriginConfirmed  ConstraintOrigin = "confirmed_by_user"
	ConstraintOriginUnverified ConstraintOrigin = "origin_unverified"
)

// Contract authorization kinds, in rendering order. A kind without a row is
// not authorized.
var ContractAuthorizationKinds = []string{"commit", "push", "production", "heavy_tests", "network"}

const (
	ContractDecisionAllowed = "allowed"
	ContractDecisionDenied  = "denied"
)

// TaskContract is the stored head. Revision 0 means no row exists yet and the
// objective was derived from the task.
type TaskContract struct {
	TaskID               string    `json:"task_id"`
	Revision             int       `json:"revision"`
	Objective            string    `json:"objective"`
	ObjectiveMessageID   string    `json:"objective_message_id,omitempty"`
	ResumePoint          string    `json:"resume_point,omitempty"`
	ResumePointSessionID string    `json:"resume_point_session_id,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// TaskContractConstraint is one instruction, kept in the user's own words when
// its origin is verified.
type TaskContractConstraint struct {
	ID            string           `json:"id"`
	TaskID        string           `json:"task_id"`
	Text          string           `json:"text"`
	OriginState   ConstraintOrigin `json:"origin_state"`
	MessageID     string           `json:"message_id,omitempty"`
	MessageAt     *time.Time       `json:"message_at,omitempty"`
	ClaimedSource string           `json:"claimed_source,omitempty"`
	RetiredAt     *time.Time       `json:"retired_at,omitempty"`
	CreatedAt     time.Time        `json:"created_at"`
}

// TaskContractAuthorization records one allowed or denied kind of action.
type TaskContractAuthorization struct {
	TaskID    string    `json:"task_id"`
	Kind      string    `json:"kind"`
	Decision  string    `json:"decision"`
	Scope     string    `json:"scope,omitempty"`
	SourceID  string    `json:"source_id"`
	CreatedAt time.Time `json:"created_at"`
}

// TaskContractLive is read at rendering time and never stored, so it cannot
// go stale.
type TaskContractLive struct {
	PlanRevision    int                 `json:"plan_revision"`
	PlanHash        string              `json:"plan_hash,omitempty"`
	NextIncrement   string              `json:"next_increment,omitempty"`
	IncrementsDone  int                 `json:"increments_done"`
	IncrementsTotal int                 `json:"increments_total"`
	OpenFindings    []TaskContractIssue `json:"open_findings"`
	CurrentHandoff  *HandoffStamp       `json:"current_handoff,omitempty"`
}

// TaskContractIssue is one open review finding.
type TaskContractIssue struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

// TaskContractView is everything needed to render a contract.
type TaskContractView struct {
	TaskContract
	Constraints    []TaskContractConstraint    `json:"constraints"`
	Authorizations []TaskContractAuthorization `json:"authorizations"`
	Live           TaskContractLive            `json:"live"`
}

// HandoffStamp is the metadata that says which plan a handoff was written for.
type HandoffStamp struct {
	Key                    string     `json:"key"`
	PlanRevision           *int       `json:"plan_revision,omitempty"`
	ReconciledPlanRevision *int       `json:"reconciled_plan_revision,omitempty"`
	ContractRevision       *int       `json:"contract_revision,omitempty"`
	SupersededBy           string     `json:"superseded_by,omitempty"`
	SupersededAt           *time.Time `json:"superseded_at,omitempty"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// EffectivePlanRevision is the plan revision the handoff can be trusted for:
// the reconciled one if present, else the one it was written against, else 0.
func (h *HandoffStamp) EffectivePlanRevision() int {
	switch {
	case h == nil:
		return 0
	case h.ReconciledPlanRevision != nil:
		return *h.ReconciledPlanRevision
	case h.PlanRevision != nil:
		return *h.PlanRevision
	}
	return 0
}

// StaleFor reports whether the plan moved on after the handoff. A task without
// a plan has nothing to be stale against.
func (h *HandoffStamp) StaleFor(planRevision int) bool {
	return h != nil && planRevision > 0 && h.EffectivePlanRevision() < planRevision
}

// ErrContractConstraintNotFound means no constraint is in the state the change needs.
var ErrContractConstraintNotFound = errors.New("constraint_not_found: no matching constraint can be changed")

// ContractConflictError reports the revision a rejected change should have expected.
type ContractConflictError struct{ Current int }

func (e *ContractConflictError) Error() string {
	return fmt.Sprintf("contract_conflict: current=%d", e.Current)
}

// PlanRevisionNotLatestError reports the plan revision a reconciliation must name.
type PlanRevisionNotLatestError struct{ Latest int }

func (e *PlanRevisionNotLatestError) Error() string {
	return fmt.Sprintf("plan_revision_not_latest: latest=%d", e.Latest)
}
