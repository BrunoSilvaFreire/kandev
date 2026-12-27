package models

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	TaskCompletionEvidenceTaskRevision     = "task_revision"
	TaskCompletionEvidenceExecution        = "execution"
	TaskCompletionEvidenceArtifact         = "artifact_revision"
	TaskCompletionEvidenceGitHubPRHead     = "github_pr_head"
	TaskCompletionEvidencePlanIncrement    = "plan_increment"
	TaskCompletionEvidenceHumanAttestation = "human_attestation"
)

// TaskCompletionEvidenceSubject identifies a typed, revisioned source used to
// verify one task completion criterion. ID is scoped to the owning task.
type TaskCompletionEvidenceSubject struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Revision string `json:"revision,omitempty"`
}

// EvidenceOutcome is the observed result of running the evidence command.
type EvidenceOutcome string

const (
	EvidenceOutcomePass   EvidenceOutcome = "pass"
	EvidenceOutcomeFail   EvidenceOutcome = "fail"
	EvidenceOutcomeNotRun EvidenceOutcome = "not_run"
)

// TaskCompletionEvidence is the current attributed verification for a
// criterion. The subject revision is immutable evidence identity; mutable
// task and pull-request subjects are also checked against their live row at
// the final completion commit.
type TaskCompletionEvidence struct {
	Subject        TaskCompletionEvidenceSubject `json:"subject"`
	Summary        string                        `json:"summary,omitempty"`
	Reference      string                        `json:"reference,omitempty"`
	Command        string                        `json:"command,omitempty"`
	Artifact       string                        `json:"artifact,omitempty"`
	ObservedResult string                        `json:"observed_result,omitempty"`
	Outcome        EvidenceOutcome               `json:"outcome,omitempty"`
	Level          EvidenceLevel                 `json:"level,omitempty"`
	ToolCallID     string                        `json:"tool_call_id,omitempty"`
}

// NormalizeTaskCompletionEvidence trims leading and trailing whitespace from
// every persisted evidence field so validation, storage, and read-back matching
// operate on identical canonical values.
func NormalizeTaskCompletionEvidence(evidence TaskCompletionEvidence) TaskCompletionEvidence {
	evidence.Subject.Kind = strings.TrimSpace(evidence.Subject.Kind)
	evidence.Subject.ID = strings.TrimSpace(evidence.Subject.ID)
	evidence.Subject.Revision = strings.TrimSpace(evidence.Subject.Revision)
	evidence.Summary = strings.TrimSpace(evidence.Summary)
	evidence.Reference = strings.TrimSpace(evidence.Reference)
	evidence.Command = strings.TrimSpace(evidence.Command)
	evidence.Artifact = strings.TrimSpace(evidence.Artifact)
	evidence.ObservedResult = strings.TrimSpace(evidence.ObservedResult)
	evidence.Outcome = EvidenceOutcome(strings.TrimSpace(string(evidence.Outcome)))
	evidence.Level = EvidenceLevel(strings.TrimSpace(string(evidence.Level)))
	evidence.ToolCallID = strings.TrimSpace(evidence.ToolCallID)
	return evidence
}

// TaskCompletionEvidenceEqual reports whether two normalized evidence values
// agree across every persisted field.
func TaskCompletionEvidenceEqual(a, b TaskCompletionEvidence) bool {
	na := NormalizeTaskCompletionEvidence(a)
	nb := NormalizeTaskCompletionEvidence(b)
	return na.Subject == nb.Subject &&
		na.Summary == nb.Summary &&
		na.Reference == nb.Reference &&
		na.Command == nb.Command &&
		na.Artifact == nb.Artifact &&
		na.ObservedResult == nb.ObservedResult &&
		na.Outcome == nb.Outcome &&
		na.Level.OrFocused() == nb.Level.OrFocused() &&
		na.ToolCallID == nb.ToolCallID
}

// ValidateTaskCompletionEvidence rejects evidence that cannot prove anything:
// a "not run" or "fail" outcome, or no command and no artifact. Human attestation is the
// only subject allowed to omit both, and it still cannot claim "not run".
func ValidateTaskCompletionEvidence(evidence TaskCompletionEvidence) error {
	evidence = NormalizeTaskCompletionEvidence(evidence)
	if evidence.Outcome == EvidenceOutcomeNotRun {
		return errors.New("evidence outcome 'not_run' cannot satisfy a criterion")
	}
	if evidence.Outcome == EvidenceOutcomeFail {
		return errors.New("evidence outcome 'fail' cannot satisfy a criterion")
	}
	if !evidence.Level.Valid() {
		return errors.New("evidence level must be focused, integration, browser or live")
	}
	if evidence.Command == "" && evidence.Artifact == "" &&
		evidence.Subject.Kind != TaskCompletionEvidenceHumanAttestation {
		return errors.New("evidence requires a command or an artifact")
	}
	return nil
}

// TaskCompletionCriterion is one required item in a revisioned task gate.
// CriterionRevision changes only when this criterion's meaning or required
// evidence subject changes, so unrelated edits do not invalidate its proof.
type TaskCompletionCriterion struct {
	ID                string                        `json:"id"`
	Description       string                        `json:"description"`
	EvidenceSubject   TaskCompletionEvidenceSubject `json:"evidence_subject"`
	CriterionRevision int64                         `json:"criterion_revision"`
	VerifiedRevision  int64                         `json:"verified_revision,omitempty"`
	Evidence          *TaskCompletionEvidence       `json:"evidence,omitempty"`
	VerifierKind      string                        `json:"verifier_kind,omitempty"`
	VerifierID        string                        `json:"verifier_id,omitempty"`
	VerifiedAt        *time.Time                    `json:"verified_at,omitempty"`
	// RequiredLevel is the lowest evidence level that counts. CriticalPath
	// means the reviewer must run the criterion personally.
	RequiredLevel EvidenceLevel `json:"required_level,omitempty"`
	CriticalPath  bool          `json:"critical_path,omitempty"`
	// State is computed on read: verified, waived, unverified or
	// evidence_stale. A waived criterion satisfies the gate without proof.
	State          string     `json:"state,omitempty"`
	WaivedBySource string     `json:"waived_by_source,omitempty"`
	WaivedAt       *time.Time `json:"waived_at,omitempty"`
	// ChangedInRevision is the gate revision in which this criterion last
	// changed its meaning; 0 when that was before it was recorded.
	ChangedInRevision int64 `json:"-"`
	// DelegationDecisionID is the delegated decision that produced the
	// current evidence. It is internal bookkeeping (never serialized to the
	// UI) and lets the gate treat a reversed decision's evidence as absent.
	DelegationDecisionID string `json:"-"`
}

// UnchangedSince reports whether the criterion still means what it did at a
// gate revision. An unknown change revision counts as changed.
func (c TaskCompletionCriterion) UnchangedSince(revision int64) bool {
	return c.ChangedInRevision > 0 && c.ChangedInRevision <= revision
}

// TaskCompletionBlocker is a bounded reason that one required criterion
// currently prevents completion.
type TaskCompletionBlocker struct {
	CriterionID string `json:"criterion_id"`
	Reason      string `json:"reason"`
}

// TaskCompletionGateSnapshot is the canonical task-owned completion view.
type TaskCompletionGateSnapshot struct {
	TaskID           string `json:"task_id"`
	WorkspaceID      string `json:"workspace_id"`
	Revision         int64  `json:"revision"`
	PlanRevisionID   string `json:"plan_revision_id,omitempty"`
	PlanWriteVersion string `json:"plan_write_version,omitempty"`
	// CurrentPlanWriteVersion is the task plan's head at snapshot time; it
	// differs from PlanWriteVersion exactly when PlanStale is set.
	CurrentPlanWriteVersion string `json:"current_plan_write_version,omitempty"`
	PlanStale               bool   `json:"plan_stale,omitempty"`
	// ApprovedHead reports whether the task plan's current head revision carries
	// an unedited approval receipt, independent of criteria enrollment.
	ApprovedHead bool                      `json:"approved_head,omitempty"`
	Criteria     []TaskCompletionCriterion `json:"criteria"`
	Blockers     []TaskCompletionBlocker   `json:"blockers,omitempty"`
	OpenItems    []TaskReviewOpenItem      `json:"open_items"`
	Blocked      bool                      `json:"blocked"`
}

// TaskCompletionGateSummaryObservation is the compact, keyed status view of
// one task's gate. It carries counts only, without criterion text or evidence.
type TaskCompletionGateSummaryObservation struct {
	Revision      int64 `json:"revision"`
	CriteriaCount int   `json:"criteria_count"`
	VerifiedCount int   `json:"verified_count"`
	BlockerCount  int   `json:"blocker_count"`
	Blocked       bool  `json:"blocked"`
}

// TaskCompletionGateSummaryBatch includes every requested task that still
// exists, even when its observation is nil because no gate is configured.
// MissingTaskIDs identifies requested tasks that no longer exist.
type TaskCompletionGateSummaryBatch struct {
	ByTaskID       map[string]*TaskCompletionGateSummaryObservation `json:"by_task_id"`
	MissingTaskIDs []string                                         `json:"missing_task_ids"`
}

// TaskCompletionGateHistory is an immutable criteria, evidence, or override
// audit event.
type TaskCompletionGateHistory struct {
	ID          string `json:"id"`
	TaskID      string `json:"task_id"`
	WorkspaceID string `json:"workspace_id"`
	Revision    int64  `json:"revision"`
	Action      string `json:"action"`
	ActorKind   string `json:"actor_kind"`
	ActorID     string `json:"actor_id"`
	Reason      string `json:"reason,omitempty"`
	Details     string `json:"details,omitempty"`
	// DelegationDecisionID links a history row written under delegated
	// authority to the decision that authorized it.
	DelegationDecisionID string    `json:"delegation_decision_id,omitempty"`
	CreatedAt            time.Time `json:"created_at"`
}

// TaskCompletionCriteriaChange is the repository command for replacing the
// current criterion set under an observed set revision.
type TaskCompletionCriteriaChange struct {
	TaskID                      string
	WorkspaceID                 string
	ExpectedTaskResourceVersion string
	ExpectedRevision            int64
	ReplacementIntent           bool
	PlanRevisionID              string
	PlanWriteVersion            string
	HistoryDetails              string
	OperationID                 string
	PayloadDigest               string
	ClaimFence                  TaskManagementClaimFence
	Criteria                    []TaskCompletionCriterion
	ActorKind                   string
	ActorID                     string
	HumanConfirmationRevision   int64
	HumanConfirmationReason     string
	// DelegationDecisionID names the delegated decision that authorized a
	// weakening or removal of unmet criteria. It is verified in the same
	// transaction; an empty value leaves the human-only guard in force.
	DelegationDecisionID string
}

// TaskCompletionEvidenceChange verifies one criterion under both the set and
// criterion revisions observed by the caller.
type TaskCompletionEvidenceChange struct {
	TaskID                      string
	WorkspaceID                 string
	ExpectedTaskResourceVersion string
	ExpectedRevision            int64
	OperationID                 string
	PayloadDigest               string
	ClaimFence                  TaskManagementClaimFence
	CriterionID                 string
	Evidence                    TaskCompletionEvidence
	ActorKind                   string
	ActorID                     string
	// RevisionMissing marks a caller that sent no expected revision. The write
	// then needs CriterionRevision to match.
	RevisionMissing   bool
	CriterionRevision int64
	// WaivedBySource is the user message or approval that waives the criterion.
	// It turns the evidence into a waiver.
	WaivedBySource string
}

// TaskCompletionMoveOverride authorizes one completion transition. The
// repository checks every observed identity and revision again in the task
// transaction and records the override in the same commit.
type TaskCompletionMoveOverride struct {
	TaskID           string
	WorkspaceID      string
	ExpectedRevision int64
	SourceWorkflowID string
	SourceStepID     string
	TargetWorkflowID string
	TargetStepID     string
	ActorID          string
	Reason           string
}

type completionMoveOverrideContextKey struct{}

// WithTaskCompletionMoveOverride passes a native, user-confirmed override to
// the final task write. Only the task service constructs this value from an
// authenticated human request; plugin task commands do not expose it.
func WithTaskCompletionMoveOverride(ctx context.Context, override TaskCompletionMoveOverride) context.Context {
	return context.WithValue(ctx, completionMoveOverrideContextKey{}, override)
}

// TaskCompletionMoveOverrideFromContext reads the one-move override prepared
// by the native task service.
func TaskCompletionMoveOverrideFromContext(ctx context.Context) (TaskCompletionMoveOverride, bool) {
	value, ok := ctx.Value(completionMoveOverrideContextKey{}).(TaskCompletionMoveOverride)
	return value, ok
}

// TaskPlanIncrementDeclaration defines a single increment declared in a plan revision.
type TaskPlanIncrementDeclaration struct {
	ID            string        `json:"id"`
	Description   string        `json:"description"`
	RequiredLevel EvidenceLevel `json:"required_level,omitempty"`
	CriticalPath  bool          `json:"critical_path,omitempty"`
}

// EnrollTaskPlanIncrementsRequest is the typed request to bind declared plan increments
// from an approved plan revision to task completion criteria.
type EnrollTaskPlanIncrementsRequest struct {
	WorkspaceID       string                         `json:"workspace_id,omitempty"`
	PlanRevisionID    string                         `json:"plan_revision_id"`
	ExpectedRevision  int64                          `json:"expected_revision"`
	ReplacementIntent bool                           `json:"replacement_intent,omitempty"`
	Increments        []TaskPlanIncrementDeclaration `json:"increments"`
}

// Sources of an asynchronous transition failure.
const (
	TransitionFailureSourceDeferredMove = "deferred_move"
	TransitionFailureSourceAutoAdvance  = "auto_advance"
)

// TaskTransitionFailure is a task's current unresolved asynchronous
// transition failure. Failure is the serialized shared envelope.
type TaskTransitionFailure struct {
	TaskID    string    `json:"task_id"`
	AttemptID string    `json:"attempt_id"`
	Source    string    `json:"source"`
	SessionID string    `json:"session_id,omitempty"`
	Failure   string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
}
