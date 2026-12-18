package service

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/delegation"
	taskmodels "github.com/kandev/kandev/internal/task/models"
	"go.uber.org/zap"
)

// BundleReader reads a pending bundle's durable messages by pending id.
type BundleReader interface {
	FindMessagesByPendingID(ctx context.Context, pendingID string) ([]*taskmodels.Message, error)
}

// SetBundleReader wires the bundle read the delegated answer preview and
// shadow evaluation need.
func (s *Service) SetBundleReader(reader BundleReader) { s.bundles = reader }

// AnswerApprovalRequest is the delegate-facing tool input. Grant, session, and
// profile are never fields: the server derives them.
type AnswerApprovalRequest struct {
	PendingID string
	Decision  string
	Reason    string
	Feedback  string
}

// AnswerAttribution names the decision that was committed.
type AnswerAttribution struct {
	ActorKind         string `json:"actor_kind"`
	DelegateProfileID string `json:"delegate_profile_id,omitempty"`
	DelegationID      string `json:"delegation_id,omitempty"`
	DelegatorUserID   string `json:"delegator_user_id,omitempty"`
	DecisionID        string `json:"decision_id,omitempty"`
}

// AnswerApprovalResult is the tool result. Shadow mode returns WouldDecide and
// Outcome=shadow; active mode returns Claimed, Decision, and Attribution.
type AnswerApprovalResult struct {
	Claimed     bool               `json:"claimed"`
	Decision    string             `json:"decision,omitempty"`
	WouldDecide string             `json:"would_decide,omitempty"`
	Outcome     string             `json:"outcome,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	Attribution *AnswerAttribution `json:"attribution,omitempty"`
}

// AnswerApproval answers one allowlisted approval bundle as the delegate. The
// pre-check is advisory speed; the repository re-derives every guard fact in
// the claim transaction.
func (s *Service) AnswerApproval(ctx context.Context, request AnswerApprovalRequest) (*AnswerApprovalResult, error) {
	session, workspaceID, err := s.delegatePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateDecisionArgument(request.Decision); err != nil {
		return nil, err
	}
	if s.bundles == nil || s.approvals == nil {
		return nil, delegation.NewRefusal(delegation.CodeDisabled, "delegated answering is unavailable")
	}
	messages, err := s.bundles.FindMessagesByPendingID(ctx, request.PendingID)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, delegation.NewRefusal(delegation.CodeNotFound, "clarification request not found")
	}
	meta := clarification.ApprovalMetaOf(messages)
	subjectTaskID := approvalBundleTaskID(messages, session.TaskID)
	if meta == nil {
		refErr := delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
		s.recordAnswerAuthorizationRefusal(ctx, session, subjectTaskID, refErr)
		return nil, refErr
	}
	grant, reason, err := s.answerAuthority(ctx, session, workspaceID, meta, request)
	if err != nil {
		s.recordAnswerAuthorizationRefusal(ctx, session, subjectTaskID, err)
		return nil, err
	}
	actor := protocol.AnswerActor{
		Kind:              protocol.AnswerActorDelegate,
		GrantID:           grant.ID,
		SessionID:         session.ID,
		DelegateProfileID: session.AgentProfileID,
		DelegatorUserID:   grant.DelegatorUserID,
		Decision:          request.Decision,
		Reason:            reason,
		DecisionID:        "dec_" + uuid.NewString(),
	}
	if grant.Mode == delegation.ModeShadow {
		res, shadowErr := s.shadowAnswer(ctx, messages, actor, request.Decision, reason)
		if shadowErr != nil {
			s.recordAnswerAuthorizationRefusal(ctx, session, subjectTaskID, shadowErr)
			return nil, shadowErr
		}
		return res, nil
	}
	scopeResult, err := s.CheckDelegationScope(ctx, CheckDelegationScopeRequest{
		ActorKind:   "agent_profile",
		ActorID:     session.AgentProfileID,
		Subject:     meta.Subject,
		Action:      "approve",
		TaskID:      session.TaskID,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		return nil, err
	}
	if !scopeResult.Allowed {
		refErr := delegation.NewRefusal(delegation.CodeMissing, "no active delegation grant")
		if subjectTaskID != session.TaskID {
			s.recordAnswerAuthorizationRefusal(ctx, session, subjectTaskID, refErr)
		}
		return nil, refErr
	}
	outcome := delegatedOutcome(request, reason)
	resolution, claimed, err := s.approvals.ResolveBundleWithActor(ctx, request.PendingID, outcome, actor)
	if err != nil {
		mappedErr := mapApprovalError(err)
		s.recordAnswerAuthorizationRefusal(ctx, session, subjectTaskID, mappedErr)
		return nil, mappedErr
	}
	result := &AnswerApprovalResult{Claimed: claimed, Decision: request.Decision}
	if claimed {
		result.Outcome = delegation.OutcomeApplied
	}
	if resolution != nil && resolution.Response != nil && resolution.Response.Approval != nil {
		approval := resolution.Response.Approval
		result.Decision = approval.Decision
		result.Attribution = &AnswerAttribution{
			ActorKind:         approval.ActorKind,
			DelegateProfileID: approval.DecidedByProfileID,
			DelegationID:      approval.DelegationID,
			DelegatorUserID:   approval.DelegatorUserID,
			DecisionID:        approval.DecisionID,
		}
	}
	return result, nil
}

// answerAuthority resolves the grant that covers this bundle and validates the
// decision against its policy. The repository repeats every check inside the
// claim transaction; this pass exists to fail fast with a precise code.
func (s *Service) answerAuthority(
	ctx context.Context,
	session *taskmodels.TaskSession,
	workspaceID string,
	meta *clarification.ApprovalMeta,
	request AnswerApprovalRequest,
) (*delegation.Grant, string, error) {
	if !protocol.IsDelegableApprovalSubject(meta.Subject) {
		return nil, "", delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
	}
	grant, err := s.repo.ActiveDelegationGrant(
		ctx, workspaceID, session.AgentProfileID, session.TaskID, meta.Subject, s.now(),
	)
	if err != nil {
		return nil, "", err
	}
	if grant == nil {
		return nil, "", delegation.NewRefusal(delegation.CodeMissing, "no active delegation grant")
	}
	if !grant.AllowsSubject(meta.Subject) {
		return nil, "", delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
	}
	reason := strings.TrimSpace(request.Reason)
	if err := delegation.ValidateReason(grant.Policy, request.Decision, reason); err != nil {
		return nil, "", err
	}
	return grant, reason, nil
}

// shadowAnswer records the decision a shadow grant would take and returns it
// without claiming the bundle or changing any subject.
func (s *Service) shadowAnswer(
	ctx context.Context,
	messages []*taskmodels.Message,
	actor protocol.AnswerActor,
	decision, reason string,
) (*AnswerApprovalResult, error) {
	recorded, err := s.repo.RecordShadowDelegatedDecision(ctx, messages, actor)
	if err != nil {
		return nil, err
	}
	s.log.Info("delegation.decision.shadow",
		zap.String("decision_id", recorded.ID),
		zap.String("grant_id", recorded.GrantID),
		zap.String("subject", recorded.SubjectKind))
	return &AnswerApprovalResult{
		WouldDecide: decision,
		Outcome:     delegation.OutcomeShadow,
		Reason:      reason,
		Attribution: attributionFor(recorded),
	}, nil
}

func validateDecisionArgument(decision string) error {
	switch decision {
	case delegation.DecisionApprove, delegation.DecisionRevise, delegation.DecisionReject:
		return nil
	default:
		return delegation.NewRefusal(delegation.CodeInvalidRequest,
			"decision must be approve, revise, or reject")
	}
}

func delegatedOutcome(request AnswerApprovalRequest, reason string) clarification.Outcome {
	if request.Decision == delegation.DecisionReject {
		rejectReason := reason
		if extra := strings.TrimSpace(request.Feedback); extra != "" {
			rejectReason = rejectReason + "\n\n" + extra
		}
		return clarification.Outcome{Rejected: true, RejectReason: rejectReason}
	}
	text := reason
	if extra := strings.TrimSpace(request.Feedback); extra != "" {
		text = text + "\n\n" + extra
	}
	return clarification.Outcome{Answers: []clarification.Answer{{
		QuestionID:      protocol.ApprovalQuestionID,
		SelectedOptions: []string{request.Decision},
		CustomText:      text,
	}}}
}

func mapApprovalError(err error) error {
	if _, ok := delegation.AsRefusal(err); ok {
		return err
	}
	switch {
	case errors.Is(err, clarification.ErrDelegatedBundleNotApproval):
		return delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
	case errors.Is(err, clarification.ErrBundleNotFound):
		return delegation.NewRefusal(delegation.CodeNotFound, "clarification request not found")
	case clarification.IsValidationError(err):
		return delegation.NewRefusal(delegation.CodeInvalidRequest, "%s", err.Error())
	default:
		return err
	}
}

func attributionFor(decision *delegation.Decision) *AnswerAttribution {
	return &AnswerAttribution{
		ActorKind:         protocol.AnswerActorDelegate,
		DelegateProfileID: decision.DelegateProfileID,
		DelegationID:      decision.GrantID,
		DelegatorUserID:   decision.DelegatorUserID,
		DecisionID:        decision.ID,
	}
}

// ListDecisions returns the audit ledger for one workspace.
func (s *Service) ListDecisions(
	ctx context.Context, filter delegation.DecisionFilter,
) ([]*delegation.ReversedDecision, error) {
	if _, _, err := s.humanCaller(ctx); err != nil {
		return nil, err
	}
	if err := s.authorizeWorkspace(ctx, filter.WorkspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListDelegationDecisions(ctx, filter)
}

// ReverseDecision appends a reversal. Only the delegating owner may reverse,
// and a repeated reverse is an idempotent no-op.
func (s *Service) ReverseDecision(ctx context.Context, decisionID, reason string) (bool, error) {
	userID, _, err := s.humanCaller(ctx)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(reason) == "" {
		return false, delegation.NewRefusal(delegation.CodeInvalidRequest, "a reason is required")
	}
	item, err := s.repo.GetDelegationDecision(ctx, decisionID)
	if err != nil {
		return false, err
	}
	if item == nil {
		return false, delegation.NewRefusal(delegation.CodeNotFound, "delegation decision not found")
	}
	if err := s.authorizeWorkspace(ctx, item.Decision.WorkspaceID); err != nil {
		return false, err
	}
	if item.Decision.DelegatorUserID != userID {
		return false, delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"only the delegating owner may reverse this decision")
	}
	reversed, err := s.repo.ReverseDelegationDecision(ctx, decisionID, userID, strings.TrimSpace(reason), s.now())
	if err != nil {
		return false, err
	}
	if reversed {
		s.log.Info("delegation.decision.reversed",
			zap.String("decision_id", decisionID), zap.String("reversed_by", userID))
	}
	return reversed, nil
}

func approvalBundleTaskID(messages []*taskmodels.Message, fallback string) string {
	for _, msg := range messages {
		if msg != nil && strings.TrimSpace(msg.TaskID) != "" {
			return strings.TrimSpace(msg.TaskID)
		}
	}
	return strings.TrimSpace(fallback)
}

func isAuthorizationRefusal(err error) (*delegation.Refusal, bool) {
	ref, ok := delegation.AsRefusal(err)
	if !ok {
		return nil, false
	}
	switch ref.Code {
	case delegation.CodeMissing,
		delegation.CodeRevoked,
		delegation.CodeExpired,
		delegation.CodeSubjectNotAllowed,
		delegation.CodePolicyRefused,
		delegation.CodeSelfApprovalRefused,
		delegation.CodeSubjectAuthorshipUnavailable,
		delegation.CodeDelegateTaskMismatch,
		delegation.CodeBundleNotApproval,
		delegation.CodeGrantRequiresHuman:
		return ref, true
	default:
		return nil, false
	}
}

func (s *Service) recordAnswerAuthorizationRefusal(
	ctx context.Context,
	session *taskmodels.TaskSession,
	taskID string,
	err error,
) {
	ref, ok := isAuthorizationRefusal(err)
	if !ok || taskID == "" {
		return
	}
	recorder, ok := s.repo.(interface {
		AppendConductEvent(ctx context.Context, event *taskmodels.ConductEvent) error
	})
	if !ok {
		return
	}
	sessionID := ""
	profileID := ""
	if session != nil {
		sessionID = strings.TrimSpace(session.ID)
		profileID = strings.TrimSpace(session.AgentProfileID)
	}
	actor := sessionID
	if actor == "" {
		actor = profileID
	}
	detail := ref.Error()
	if profileID != "" {
		detail = detail + " (profile=" + profileID + ")"
	}
	if appendErr := recorder.AppendConductEvent(ctx, &taskmodels.ConductEvent{
		TaskID:    taskID,
		SessionID: sessionID,
		Rule:      taskmodels.ConductRuleDelegationScope,
		Kind:      taskmodels.ConductKindDelegationScopeDenied,
		Actor:     actor,
		Detail:    detail,
	}); appendErr != nil && s.log != nil {
		s.log.Warn("failed to record delegated answer authorization refusal",
			zap.String("task_id", taskID), zap.String("code", ref.Code), zap.Error(appendErr))
	}
}
