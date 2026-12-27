package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/steptelemetry"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

const (
	completionGateActorSystem = "system"
	completionGateActorHuman  = "human"
)

// TaskCompletionHumanConfirmation authorizes one revision-bound weakening or
// removal of currently unmet criteria from the native task UI.
type TaskCompletionHumanConfirmation struct {
	ExpectedRevision int64  `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// SetTaskCompletionCriteriaRequest replaces the criterion set under an
// observed revision. Plugins cannot provide HumanConfirmation because exact
// Host adapters use the plugin actor identity and reject that field.
type SetTaskCompletionCriteriaRequest struct {
	ExpectedRevision  int64                            `json:"expected_revision"`
	ReplacementIntent bool                             `json:"replacement_intent,omitempty"`
	PlanRevisionID    string                           `json:"plan_revision_id,omitempty"`
	Criteria          []models.TaskCompletionCriterion `json:"criteria"`
	HumanConfirmation *TaskCompletionHumanConfirmation `json:"human_confirmation,omitempty"`
}

// VerifyTaskCompletionCriterionRequest submits typed evidence for one current
// criterion under its observed set revision.
type VerifyTaskCompletionCriterionRequest struct {
	ExpectedRevision int64                         `json:"expected_revision"`
	CriterionID      string                        `json:"criterion_id"`
	Evidence         models.TaskCompletionEvidence `json:"evidence"`
	// RevisionMissing and CriterionRevision let a caller without the gate
	// revision name the criterion revision it read.
	RevisionMissing   bool  `json:"-"`
	CriterionRevision int64 `json:"criterion_revision,omitempty"`
	// WaivedByMessageID is the user message that waives the criterion.
	WaivedByMessageID string `json:"-"`
}

// TaskCompletionMoveOverrideRequest confirms one intended move in the native
// task UI. The authenticated identity, source, target, and set revision are
// bound by MoveTaskWithOptions before repository admission.
type TaskCompletionMoveOverrideRequest struct {
	ExpectedRevision int64  `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// ExactTaskCompletionCriteriaRequest is the task-service command surface used
// only by the authorized plugin Host adapter.
type ExactTaskCompletionCriteriaRequest struct {
	WorkspaceID                 string
	ExpectedTaskResourceVersion string
	ExpectedRevision            int64
	OperationID                 string
	PayloadDigest               string
	ClaimFence                  repository.TaskManagementClaimFence
	ActorID                     string
	Criteria                    []models.TaskCompletionCriterion
}

// ExactTaskCompletionEvidenceRequest is the task-service command surface used
// only by the authorized plugin Host adapter.
type ExactTaskCompletionEvidenceRequest struct {
	WorkspaceID                 string
	ExpectedTaskResourceVersion string
	ExpectedRevision            int64
	OperationID                 string
	PayloadDigest               string
	ClaimFence                  repository.TaskManagementClaimFence
	ActorID                     string
	CriterionID                 string
	Evidence                    models.TaskCompletionEvidence
}

// ExactTaskCompletionGateResult includes the domain receipt replay marker.
type ExactTaskCompletionGateResult struct {
	Snapshot       *models.TaskCompletionGateSnapshot
	AlreadyApplied bool
}

// GetTaskCompletionGate returns the canonical gate and current blocker list.
func (s *Service) GetTaskCompletionGate(ctx context.Context, taskID string) (*models.TaskCompletionGateSnapshot, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeWorkspaceRead); err != nil {
		return nil, err
	}
	if _, err := s.tasks.GetTask(ctx, taskID); err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.TaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	return repo.GetTaskCompletionGate(ctx, taskID)
}

// SetTaskCompletionCriteria stores an exact, versioned criterion set. A human
// confirmation is checked against the same set revision and actor used by the
// repository transaction.
func (s *Service) SetTaskCompletionCriteria(ctx context.Context, taskID string, request SetTaskCompletionCriteriaRequest) (*models.TaskCompletionGateSnapshot, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeTaskWrite); err != nil {
		return nil, err
	}
	task, err := s.tasks.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.TaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	actorKind, actorID, human := taskCompletionActor(ctx)
	change := models.TaskCompletionCriteriaChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: request.ExpectedRevision,
		ReplacementIntent: request.ReplacementIntent,
		PlanRevisionID:    strings.TrimSpace(request.PlanRevisionID),
		Criteria:          sanitizeCompletionCriteria(request.Criteria), ActorKind: actorKind, ActorID: actorID,
	}
	if request.HumanConfirmation != nil {
		if !human || strings.TrimSpace(request.HumanConfirmation.Reason) == "" {
			return nil, repoerrors.ErrTaskCompletionHumanConfirmationRequired
		}
		change.HumanConfirmationRevision = request.HumanConfirmation.ExpectedRevision
		change.HumanConfirmationReason = strings.TrimSpace(request.HumanConfirmation.Reason)
	}
	snapshot, err := repo.SetTaskCompletionCriteria(ctx, change)
	if err != nil {
		return nil, err
	}
	s.publishCompletionGateTaskUpdate(ctx, task.ID)
	return snapshot, nil
}

// EnrollTaskPlanIncrements binds declared plan increments from an approved plan revision
// to task completion criteria.
func (s *Service) EnrollTaskPlanIncrements(ctx context.Context, taskID string, request models.EnrollTaskPlanIncrementsRequest) (*models.TaskCompletionGateSnapshot, error) {
	if strings.TrimSpace(request.PlanRevisionID) == "" {
		return nil, errors.New("plan_revision_id is required")
	}
	criteria := make([]models.TaskCompletionCriterion, len(request.Increments))
	for i, inc := range request.Increments {
		id := strings.TrimSpace(inc.ID)
		desc := strings.TrimSpace(inc.Description)
		criteria[i] = models.TaskCompletionCriterion{
			ID:            id,
			Description:   desc,
			RequiredLevel: inc.RequiredLevel,
			CriticalPath:  inc.CriticalPath,
			EvidenceSubject: models.TaskCompletionEvidenceSubject{
				Kind: models.TaskCompletionEvidencePlanIncrement,
				ID:   id,
			},
		}
	}
	return s.SetTaskCompletionCriteria(ctx, taskID, SetTaskCompletionCriteriaRequest{
		ExpectedRevision:  request.ExpectedRevision,
		ReplacementIntent: request.ReplacementIntent,
		PlanRevisionID:    request.PlanRevisionID,
		Criteria:          criteria,
	})
}

// RecordPlanMinorApproval records an audited, server-validated Architect
// minor-revision plan approval for the current plan head, then re-enrolls the
// unchanged increments against that exact head. The calling session must come
// from the MCP transport binding; no caller-supplied identity is accepted.
func (s *Service) RecordPlanMinorApproval(ctx context.Context, taskID string, request models.RecordPlanMinorApprovalRequest) (*models.TaskCompletionGateSnapshot, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeTaskWrite); err != nil {
		return nil, err
	}
	task, err := s.tasks.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.TaskPlanMinorApprovalRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	if strings.TrimSpace(request.Summary) == "" || strings.TrimSpace(request.Attestation) == "" || len(request.Increments) == 0 {
		return nil, repoerrors.ErrTaskPlanMinorApprovalNotBaselinePrefix
	}
	actorKind, actorID, human := taskCompletionActor(ctx)
	if human || actorKind != string(steptelemetry.ActorAgent) || strings.TrimSpace(actorID) == "" {
		return nil, repoerrors.ErrTaskPlanMinorApprovalActorNotPlanOwner
	}
	result, err := repo.RecordPlanMinorApproval(ctx, models.RecordPlanMinorApprovalCommand{
		TaskID: task.ID, ExpectedRevision: request.ExpectedRevision,
		ExpectedPlanRevisionID: strings.TrimSpace(request.ExpectedPlanRevisionID),
		ActorSessionID:         actorID, ActorKind: actorKind, ActorID: actorID,
		Summary: request.Summary, Attestation: request.Attestation, Increments: request.Increments,
	})
	if err != nil {
		return nil, err
	}
	s.publishCompletionGateTaskUpdate(ctx, taskID)
	return result.Gate, nil
}

// SetTaskCompletionCriteriaExact applies an approved plugin command with
// resource-version and management-generation fencing in the repository.
func (s *Service) SetTaskCompletionCriteriaExact(ctx context.Context, taskID string, request ExactTaskCompletionCriteriaRequest) (*ExactTaskCompletionGateResult, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeTaskWrite); err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.ExactTaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	snapshot, alreadyApplied, err := repo.SetTaskCompletionCriteriaExact(ctx, models.TaskCompletionCriteriaChange{
		TaskID: taskID, WorkspaceID: request.WorkspaceID,
		ExpectedTaskResourceVersion: request.ExpectedTaskResourceVersion,
		ExpectedRevision:            request.ExpectedRevision, OperationID: request.OperationID,
		PayloadDigest: request.PayloadDigest, ClaimFence: request.ClaimFence,
		Criteria: sanitizeCompletionCriteria(request.Criteria), ActorKind: "plugin", ActorID: request.ActorID,
	})
	if err != nil {
		return nil, err
	}
	s.publishCompletionGateTaskUpdate(ctx, taskID)
	return &ExactTaskCompletionGateResult{Snapshot: snapshot, AlreadyApplied: alreadyApplied}, nil
}

func sanitizeCompletionCriteria(criteria []models.TaskCompletionCriterion) []models.TaskCompletionCriterion {
	clean := make([]models.TaskCompletionCriterion, len(criteria))
	for index, criterion := range criteria {
		criterion.CriterionRevision = 0
		criterion.VerifiedRevision = 0
		criterion.Evidence = nil
		criterion.VerifierKind = ""
		criterion.VerifierID = ""
		criterion.VerifiedAt = nil
		criterion.State = ""
		criterion.WaivedBySource = ""
		criterion.WaivedAt = nil
		criterion.EvidenceSubject.Revision = ""
		if strings.TrimSpace(criterion.EvidenceSubject.Kind) == "" {
			criterion.EvidenceSubject.Kind = models.TaskCompletionEvidencePlanIncrement
		}
		if strings.TrimSpace(criterion.EvidenceSubject.ID) == "" {
			criterion.EvidenceSubject.ID = strings.TrimSpace(criterion.ID)
		}
		clean[index] = criterion
	}
	return clean
}

// VerifyTaskCompletionCriterion records verifier identity and checks the
// subject revision before accepting evidence.
// ErrTaskCompletionEvidenceInvalid reports structured evidence that cannot
// prove a criterion. It is a caller error, never a storage failure.
var ErrTaskCompletionEvidenceInvalid = errors.New("task completion evidence is invalid")

func (s *Service) VerifyTaskCompletionCriterion(ctx context.Context, taskID string, request VerifyTaskCompletionCriterionRequest) (*models.TaskCompletionGateSnapshot, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeTaskWrite); err != nil {
		return nil, err
	}
	task, err := s.tasks.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.TaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	request.CriterionID = strings.TrimSpace(request.CriterionID)
	request.Evidence = models.NormalizeTaskCompletionEvidence(request.Evidence)
	if request.WaivedByMessageID != "" {
		quote, waiverErr := s.checkWaiverQuote(ctx, task.ID, request.WaivedByMessageID, request.Evidence.Summary)
		if waiverErr != nil {
			return nil, waiverErr
		}
		request.Evidence = models.TaskCompletionEvidence{Summary: quote, Subject: models.TaskCompletionEvidenceSubject{
			Kind: models.TaskCompletionEvidenceHumanAttestation, ID: request.WaivedByMessageID,
		}}
	}
	if request.Evidence.Subject.Kind == "" {
		request.Evidence.Subject.Kind = models.TaskCompletionEvidencePlanIncrement
	}
	if request.Evidence.Subject.ID == "" {
		request.Evidence.Subject.ID = request.CriterionID
	}
	if request.Evidence.Subject.Kind != models.TaskCompletionEvidenceHumanAttestation &&
		request.Evidence.Subject.Revision == "" {
		gate, readErr := repo.GetTaskCompletionGate(ctx, task.ID)
		if readErr == nil && gate != nil {
			for _, candidate := range gate.Criteria {
				if candidate.ID == request.CriterionID {
					request.Evidence.Subject.Revision = strconv.FormatInt(candidate.CriterionRevision, 10)
					break
				}
			}
		}
	}
	if err := models.ValidateTaskCompletionEvidence(request.Evidence); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskCompletionEvidenceInvalid, err)
	}
	actorKind, actorID, _ := taskCompletionActor(ctx)
	snapshot, err := repo.VerifyTaskCompletionCriterion(ctx, models.TaskCompletionEvidenceChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: request.ExpectedRevision,
		CriterionID: request.CriterionID, Evidence: request.Evidence, ActorKind: actorKind, ActorID: actorID,
		RevisionMissing: request.RevisionMissing, CriterionRevision: request.CriterionRevision,
		WaivedBySource: request.WaivedByMessageID,
	})
	if err != nil {
		return nil, err
	}
	s.publishCompletionGateTaskUpdate(ctx, task.ID)
	return snapshot, nil
}

// VerifyTaskCompletionCriterionExact records a plugin verifier through the
// same typed evidence check and task-claim fence as native verification.
func (s *Service) VerifyTaskCompletionCriterionExact(ctx context.Context, taskID string, request ExactTaskCompletionEvidenceRequest) (*ExactTaskCompletionGateResult, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeTaskWrite); err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.ExactTaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	request.CriterionID = strings.TrimSpace(request.CriterionID)
	request.Evidence = models.NormalizeTaskCompletionEvidence(request.Evidence)
	if err := models.ValidateTaskCompletionEvidence(request.Evidence); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTaskCompletionEvidenceInvalid, err)
	}
	snapshot, alreadyApplied, err := repo.VerifyTaskCompletionCriterionExact(ctx, models.TaskCompletionEvidenceChange{
		TaskID: taskID, WorkspaceID: request.WorkspaceID,
		ExpectedTaskResourceVersion: request.ExpectedTaskResourceVersion,
		ExpectedRevision:            request.ExpectedRevision, OperationID: request.OperationID,
		PayloadDigest: request.PayloadDigest, ClaimFence: request.ClaimFence,
		CriterionID: request.CriterionID, Evidence: request.Evidence,
		ActorKind: "plugin", ActorID: request.ActorID,
	})
	if err != nil {
		return nil, err
	}
	s.publishCompletionGateTaskUpdate(ctx, taskID)
	return &ExactTaskCompletionGateResult{Snapshot: snapshot, AlreadyApplied: alreadyApplied}, nil
}

// ListTaskCompletionGateHistory returns the append-only native audit trail.
func (s *Service) ListTaskCompletionGateHistory(ctx context.Context, taskID string) ([]*models.TaskCompletionGateHistory, error) {
	if err := s.authorizeTaskScope(ctx, taskID, authz.ScopeWorkspaceRead); err != nil {
		return nil, err
	}
	if _, err := s.tasks.GetTask(ctx, taskID); err != nil {
		return nil, err
	}
	repo, ok := s.tasks.(repository.TaskCompletionGateRepository)
	if !ok {
		return nil, repoerrors.ErrTaskCompletionGateBlocked
	}
	return repo.ListTaskCompletionGateHistory(ctx, taskID)
}

func taskCompletionActor(ctx context.Context) (kind, id string, human bool) {
	if attr := steptelemetry.FromContext(ctx); attr.ActorKind == steptelemetry.ActorAgent {
		actorID := attr.ActorID
		if actorID == "" {
			actorID = attr.SessionID
		}
		return string(steptelemetry.ActorAgent), actorID, false
	}
	identity, ok := authn.IdentityFromContext(ctx)
	if !ok || strings.TrimSpace(identity.UserID) == "" {
		return completionGateActorSystem, completionGateActorSystem, false
	}
	return completionGateActorHuman, identity.UserID, true
}

func (s *Service) publishCompletionGateTaskUpdate(ctx context.Context, taskID string) {
	task, err := s.tasks.GetTask(ctx, taskID)
	if err != nil {
		return
	}
	s.publishTaskEvent(ctx, events.TaskUpdated, task, nil)
}
