package protocol

import "strings"

// Approval subjects supported by request_approval_kandev. A subject names
// what the user is being asked to approve.
const (
	ApprovalSubjectTaskPlan                     = "task_plan"
	ApprovalSubjectDocument                     = "document"
	ApprovalSubjectTaskCompletionCriterion      = "task_completion_criterion"
	ApprovalSubjectTaskCompletionCriteriaChange = "task_completion_criteria_change"
)

// Approval decisions. These are the stable option IDs of the fixed approval
// question, so older clients that render the bundle as a normal single
// question still produce a valid outcome.
const (
	ApprovalDecisionApprove = "approve"
	ApprovalDecisionRevise  = "revise"
	ApprovalDecisionReject  = "reject"
)

// DelegableApprovalSubjects is the closed set of subjects a human owner may
// delegate. It is deliberately narrower than the supported approval subjects:
// document approval and session resume stay human-only, and the completion
// gate's direct write path keeps its own human guard. The grant tool, the
// repository guard, and the request side all read this one list so they cannot
// drift.
var DelegableApprovalSubjects = []string{
	ApprovalSubjectTaskPlan,
	ApprovalSubjectTaskCompletionCriteriaChange,
	ApprovalSubjectTaskCompletionCriterion,
}

// IsDelegableApprovalSubject reports whether subject is in the closed set.
func IsDelegableApprovalSubject(subject string) bool {
	for _, allowed := range DelegableApprovalSubjects {
		if allowed == subject {
			return true
		}
	}
	return false
}

// ApprovalQuestionID is the fixed question id of an approval bundle.
const ApprovalQuestionID = "approval"

// ApprovalMeta is the request-side metadata that marks a clarification bundle
// as an approval request. It is persisted alongside the bundle's questions so
// the resolver can render the subject's pending comments before claiming.
type ApprovalMeta struct {
	Subject          string                                `json:"subject"`
	DocumentKey      string                                `json:"document_key,omitempty"`
	Title            string                                `json:"title"`
	VersionAtRequest string                                `json:"version_at_request,omitempty"`
	PlanRevisionID   string                                `json:"plan_revision_id,omitempty"`
	CriterionID      string                                `json:"criterion_id,omitempty"`
	CriteriaChange   *TaskCompletionCriteriaChangeApproval `json:"criteria_change,omitempty"`
	// ProposedBySessionID and ProposedByProfileID record who proposed a
	// completion-criteria change. They are stamped server-side from the
	// bundle's own session at request time; a caller cannot supply them.
	ProposedBySessionID string `json:"proposed_by_session_id,omitempty"`
	ProposedByProfileID string `json:"proposed_by_profile_id,omitempty"`
}

// TaskCompletionCriteriaChangeApproval binds a human decision to the exact
// gate and approved plan snapshot shown in the inbox.
type TaskCompletionCriteriaChangeApproval struct {
	ExpectedRevision int64                 `json:"expected_revision"`
	PlanRevisionID   string                `json:"plan_revision_id"`
	PlanWriteVersion string                `json:"plan_write_version"`
	OldCriteria      []CompletionCriterion `json:"old_criteria"`
	ProposedCriteria []CompletionCriterion `json:"proposed_criteria"`
	FullRemoval      bool                  `json:"full_removal,omitempty"`
	Rationale        string                `json:"rationale"`
}

type CompletionCriterion struct {
	ID              string                    `json:"id"`
	Description     string                    `json:"description"`
	EvidenceSubject CompletionEvidenceSubject `json:"evidence_subject"`
}

type CompletionEvidenceSubject struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// ApprovalQuestion returns the fixed single question of an approval bundle.
// The option IDs are the stable decisions the resolver records.
func ApprovalQuestion(title string) Question {
	label := strings.TrimSpace(title)
	if label == "" {
		label = "Approval"
	}
	return Question{
		ID:     ApprovalQuestionID,
		Title:  truncateRunes(label, 12),
		Prompt: label,
		Options: []Option{
			{ID: ApprovalDecisionApprove, Label: "Approve", Description: "Accept the subject as-is."},
			{ID: ApprovalDecisionRevise, Label: "Revise", Description: "Send feedback or plan comments for another revision."},
			{ID: ApprovalDecisionReject, Label: "Reject", Description: "Stop without accepting the subject."},
		},
	}
}

func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
