// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Connections: ContinuationRecoveryMeta reasons mirror
// task/models/pending_continuation.go and the web type in http-agents.ts.

// Package clarification provides types and services for agent clarification requests.
// This allows agents to ask structured questions to users and wait for responses.
package clarification

import (
	"sync"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
	taskmodels "github.com/kandev/kandev/internal/task/models"
)

// Approval wire helpers are owned by the dependency-free protocol package so
// that lightweight clients (agentctl's MCP server) can build approval requests
// without importing this package's task-service coupling.
const (
	ApprovalSubjectTaskPlan                     = protocol.ApprovalSubjectTaskPlan
	ApprovalSubjectDocument                     = protocol.ApprovalSubjectDocument
	ApprovalSubjectTaskCompletionCriterion      = protocol.ApprovalSubjectTaskCompletionCriterion
	ApprovalSubjectTaskCompletionCriteriaChange = protocol.ApprovalSubjectTaskCompletionCriteriaChange
)

// Approval decisions are the stable option IDs of the fixed approval question,
// so older clients that render the bundle as a normal single question still
// produce a valid outcome.
const (
	ApprovalDecisionApprove = protocol.ApprovalDecisionApprove
	ApprovalDecisionRevise  = protocol.ApprovalDecisionRevise
	ApprovalDecisionReject  = protocol.ApprovalDecisionReject
)

// ApprovalQuestionID is the fixed question id of an approval bundle.
const ApprovalQuestionID = protocol.ApprovalQuestionID

// ContinuationRecoveryQuestionID is the fixed question id of a
// continuation-recovery bundle.
const ContinuationRecoveryQuestionID = "continuation_recovery"

// Continuation-recovery decisions. These are the stable option IDs of the
// fixed recovery question.
const (
	ContinuationRecoveryDecisionRetry    = "retry"
	ContinuationRecoveryDecisionContinue = "continue"
)

// SessionResumeQuestionID is the fixed question id of a cross-task session
// resume approval bundle.
const SessionResumeQuestionID = "session_resume_approval"

// Cross-task resume approval decisions. These are the stable option IDs of the
// fixed approval question.
const (
	SessionResumeDecisionApprove = "approve"
	SessionResumeDecisionReject  = "reject"
)

// Cross-task resume approval statuses. The status is persisted separately from
// the clarification message status because execution happens after approval.
const (
	SessionResumeStatusPending  = "pending"
	SessionResumeStatusApproved = "approved"
	SessionResumeStatusRejected = "rejected"
	SessionResumeStatusExpired  = "expired"
	SessionResumeStatusExecuted = "executed"
	SessionResumeStatusFailed   = "failed"
)

// SessionResumeApprovalExpiry is the bounded lifetime of one cross-task resume
// approval request.
const SessionResumeApprovalExpiry = 24 * time.Hour

// SessionResumeMeta is the request-side metadata that marks a clarification
// bundle as a cross-task session-resume approval request. The full
// instructions live only in the caller task's server-owned approval record;
// this metadata carries a bounded preview for the inbox card.
type SessionResumeMeta struct {
	ApprovalID          string   `json:"approval_id"`
	CallerTaskID        string   `json:"caller_task_id"`
	CallerSessionID     string   `json:"caller_session_id"`
	CallerTaskTitle     string   `json:"caller_task_title,omitempty"`
	TargetTaskID        string   `json:"target_task_id"`
	TargetSessionID     string   `json:"target_session_id"`
	TargetSessionName   string   `json:"target_session_name,omitempty"`
	InstructionsPreview string   `json:"instructions_preview,omitempty"`
	AttachedSessionIDs  []string `json:"attached_session_ids,omitempty"`
	Discovery           string   `json:"discovery,omitempty"`
	RequestedAt         string   `json:"requested_at"`
	ExpiresAt           string   `json:"expires_at"`
}

// SessionResumeApprovalRecord is the caller-task-owned durable record of one
// cross-task resume request. Instructions are stored here and nowhere public.
type SessionResumeApprovalRecord struct {
	ApprovalID         string    `json:"approval_id"`
	CallerTaskID       string    `json:"caller_task_id"`
	CallerSessionID    string    `json:"caller_session_id"`
	TargetTaskID       string    `json:"target_task_id"`
	TargetSessionID    string    `json:"target_session_id"`
	Instructions       string    `json:"instructions"`
	AttachedSessionIDs []string  `json:"attached_session_ids,omitempty"`
	Discovery          string    `json:"discovery,omitempty"`
	Status             string    `json:"status"`
	RequestedAt        time.Time `json:"requested_at"`
	ExpiresAt          time.Time `json:"expires_at"`
	RequesterUserID    string    `json:"requester_user_id,omitempty"`
	ApproverUserID     string    `json:"approver_user_id,omitempty"`
	ResolvedAt         time.Time `json:"resolved_at,omitempty"`
	Outcome            string    `json:"outcome,omitempty"`
	Error              string    `json:"error,omitempty"`
}

// ContinuationRecoveryMeta is the request-side metadata that marks a
// clarification bundle as a continuation-recovery request. It is persisted
// alongside the bundle's question so the resolver can hand the decision to the
// orchestrator instead of delivering text to an agent.
type ContinuationRecoveryMeta struct {
	// Stamp is the CAS key of the pending_continuation record this bundle asks
	// about. A resolution whose stamp no longer matches is a no-op.
	Stamp string `json:"stamp"`
	// Case names the paused continuation path (cold | unavailable |
	// quota_pressure | manual | step_reset).
	Case string `json:"case"`
	// Reason names why it paused (extraction_failed | reset_failed |
	// no_available_profile | recovery_required).
	Reason string `json:"reason"`
}

// ApprovalMeta is the request-side metadata that marks a clarification bundle
// as an approval request. It is persisted alongside the bundle's questions so
// the resolver can render the subject's pending comments before claiming.
type ApprovalMeta = protocol.ApprovalMeta

// ApprovalOutcome is the response-side payload filled by the resolver when it
// resolves an approval bundle. It carries the decision, the user's free-text
// feedback, the rendered pending plan comments, the ids of the comments that
// were consumed, whether the user edited the subject since the request, and
// the subject's current version.
type ApprovalOutcome struct {
	Subject        string   `json:"subject,omitempty"`
	Decision       string   `json:"decision"` // ApprovalDecisionApprove | Revise | Reject
	Feedback       string   `json:"feedback,omitempty"`
	PlanComments   string   `json:"plan_comments,omitempty"`
	CommentIDs     []string `json:"comment_ids,omitempty"`
	SubjectEdited  bool     `json:"subject_edited"`
	CurrentVersion string   `json:"current_version,omitempty"`
	// ActorKind, DecisionID, DecidedByProfileID, DelegationID, and
	// DelegatorUserID are present only when a delegate decided. They let the
	// producing agent and the delivered fallback text distinguish a delegated
	// decision from the owner's personal answer.
	ActorKind          string `json:"actor_kind,omitempty"`
	DecisionID         string `json:"decision_id,omitempty"`
	DecidedByProfileID string `json:"decided_by_profile_id,omitempty"`
	DelegationID       string `json:"delegation_id,omitempty"`
	DelegatorUserID    string `json:"delegator_user_id,omitempty"`
}

// Option represents a single choice option for a question.
type Option = protocol.Option

// Question represents a single question with multiple choice options.
type Question = protocol.Question

// Request represents a clarification request from an agent. A request bundles
// one or more questions; the agent stays blocked until every question has been
// answered (or the bundle is rejected as a whole).
type Request struct {
	PendingID string     `json:"pending_id"`
	SessionID string     `json:"session_id"`
	TaskID    string     `json:"task_id"`
	Questions []Question `json:"questions"`         // 1-N questions, all required
	Context   string     `json:"context,omitempty"` // Optional shared context for all questions
	// Approval, when set, marks this bundle as a request_approval_kandev
	// approval request. The bundle still carries exactly one fixed question
	// so existing chat/inbox rendering treats it as a normal bundle.
	Approval *ApprovalMeta `json:"approval,omitempty"`
	// ContinuationRecovery, when set, marks this bundle as a system-authored
	// continuation-recovery request. It carries exactly one fixed question and
	// has no agent waiter; the resolver forwards the decision to the
	// orchestrator's recovery handler.
	ContinuationRecovery *ContinuationRecoveryMeta `json:"continuation_recovery,omitempty"`
	// SessionResume, when set, marks this bundle as a human approval request
	// for resuming a session outside the caller's task tree. It carries
	// exactly one fixed question and has no agent waiter.
	SessionResume *SessionResumeMeta `json:"session_resume,omitempty"`
	CreatedAt     time.Time          `json:"created_at"`
}

// Answer represents the user's answer to a single question.
type Answer struct {
	QuestionID      string   `json:"question_id"`
	SelectedOptions []string `json:"selected_options,omitempty"` // Option IDs (single-choice ⇒ at most one)
	CustomText      string   `json:"custom_text,omitempty"`      // Free-text input
	// PlanCommentRefs carries the exact pending plan comments the user
	// attached to an approval decision. Only valid on an approval bundle
	// whose subject is a task plan.
	PlanCommentRefs []taskmodels.TaskPlanCommentRef `json:"plan_comment_refs,omitempty"`
	// Attachments and Annotations carry file-backed and image-region answer
	// evidence introduced upstream.
	Attachments []AnswerAttachment `json:"attachments,omitempty"`
	Annotations []AnswerAnnotation `json:"annotations,omitempty"`
}

// AnswerAttachment is the wire type for one file attached to an answer.
type AnswerAttachment = protocol.AnswerAttachment

// AnswerAnnotation is the wire type for one marked region on a question image.
type AnswerAnnotation = protocol.AnswerAnnotation

// Response represents the user's response to a clarification request.
// On success, Answers has exactly one entry per question in the request.
// On rejection, Answers may be nil and Rejected/RejectReason describe the skip.
type Response struct {
	PendingID    string    `json:"pending_id"`
	Answers      []Answer  `json:"answers,omitempty"`
	Rejected     bool      `json:"rejected,omitempty"`
	RejectReason string    `json:"reject_reason,omitempty"` // If rejected
	RespondedAt  time.Time `json:"responded_at"`
	// Approval carries the resolver-filled outcome of an approval bundle.
	Approval *ApprovalOutcome `json:"approval,omitempty"`
}

// PendingClarification represents a clarification request waiting for a response.
type PendingClarification struct {
	Request   *Request
	done      chan struct{} // Closed when a response is submitted (broadcast to all waiters)
	resp      *Response
	mu        sync.Mutex
	resolved  bool
	cancelled bool
	// mu guards the deliveryConfirmation* and deliveryAbandoned fields except
	// deliveryConfirmationOnce. deliveryConfirmationDone exists only when a
	// callback was supplied; started and complete distinguish an in-flight
	// callback from its result.
	deliveryConfirmation         func() error
	deliveryConfirmationOnce     sync.Once
	deliveryConfirmationErr      error
	deliveryConfirmationDone     chan struct{}
	deliveryConfirmationStarted  bool
	deliveryConfirmationComplete bool
	deliveryAbandoned            bool
	CancelCh                     chan struct{} // Closed when session's turn completes (agent moved on)
	CreatedAt                    time.Time
}

// Status represents the status of a clarification request.
type Status string

const (
	StatusPending   Status = "pending"
	StatusAnswered  Status = "answered"
	StatusRejected  Status = "rejected"
	StatusExpired   Status = "expired"
	StatusCancelled Status = "cancelled"
)
