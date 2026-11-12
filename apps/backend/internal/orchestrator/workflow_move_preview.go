package orchestrator

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/agent/agents"
	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	taskservice "github.com/kandev/kandev/internal/task/service"
	"github.com/kandev/kandev/internal/workflow/entryroute"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
)

// WorkflowMovePreviewRequest identifies the same destination and one-shot
// options that a manual workflow move will use. It intentionally has no
// source session field: the server resolves the current session exactly as
// the move path does.
type WorkflowMovePreviewRequest struct {
	TaskID                     string
	WorkflowID                 string
	WorkflowStepID             string
	EntryOptions               *workflowmove.EntryOptions
	WorkflowChange             *models.WorkflowChangeRequest
	CandidateWorkflowOverrides *models.WorkflowAgentOverrides
}

type WorkflowMovePreviewOutcome string

const (
	WorkflowMovePreviewOutcomeReuseCurrent WorkflowMovePreviewOutcome = "reuse_current"
	WorkflowMovePreviewOutcomeReuseOther   WorkflowMovePreviewOutcome = "reuse_other"
	WorkflowMovePreviewOutcomeCreateNew    WorkflowMovePreviewOutcome = "create_new"
	WorkflowMovePreviewOutcomeNoSession    WorkflowMovePreviewOutcome = "no_session"
	WorkflowMovePreviewOutcomeUnknown      WorkflowMovePreviewOutcome = "unknown"
)

const (
	previewSettingMode            = "mode"
	previewSettingStepPrompt      = "step_prompt"
	previewSettingReasoningEffort = "reasoning_effort"
	previewSettingVerbosity       = "verbosity"
	previewSourceOverride         = "override"
)

type WorkflowMovePreviewSourceDisposition string

const (
	WorkflowMovePreviewSourceDispositionKeep     WorkflowMovePreviewSourceDisposition = "keep"
	WorkflowMovePreviewSourceDispositionPark     WorkflowMovePreviewSourceDisposition = "park"
	WorkflowMovePreviewSourceDispositionComplete WorkflowMovePreviewSourceDisposition = "complete"
	WorkflowMovePreviewSourceDispositionUnknown  WorkflowMovePreviewSourceDisposition = "unknown"
)

type WorkflowMovePreviewApplicability string

const (
	WorkflowMovePreviewPlanned   WorkflowMovePreviewApplicability = "planned"
	WorkflowMovePreviewUnchanged WorkflowMovePreviewApplicability = "unchanged"
	WorkflowMovePreviewSkipped   WorkflowMovePreviewApplicability = "skipped"
	WorkflowMovePreviewUnknown   WorkflowMovePreviewApplicability = "unknown"
)

type WorkflowMovePreviewDispatch string

const (
	WorkflowMovePreviewDispatchPrompt    WorkflowMovePreviewDispatch = "prompt"
	WorkflowMovePreviewDispatchNoPrompt  WorkflowMovePreviewDispatch = "no_prompt"
	WorkflowMovePreviewDispatchNoSession WorkflowMovePreviewDispatch = "no_session"
	WorkflowMovePreviewDispatchDeferred  WorkflowMovePreviewDispatch = "deferred"
	WorkflowMovePreviewDispatchUnknown   WorkflowMovePreviewDispatch = "unknown"
)

// WorkflowMovePreview is a read-only prediction of the recipient and
// destination settings. It contains display-safe values only; prompts and
// one-shot instruction text never leave the request boundary.
type WorkflowMovePreview struct {
	TaskID            string                               `json:"task_id"`
	WorkflowStepID    string                               `json:"workflow_step_id"`
	SourceSessionID   string                               `json:"source_session_id,omitempty"`
	EvaluatedAt       time.Time                            `json:"evaluated_at"`
	Outcome           WorkflowMovePreviewOutcome           `json:"outcome"`
	Recipient         *WorkflowMovePreviewRecipient        `json:"recipient,omitempty"`
	Model             WorkflowMovePreviewModel             `json:"model"`
	Changes           []WorkflowMovePreviewChange          `json:"changes,omitempty"`
	ContextReset      bool                                 `json:"context_reset"`
	ContextResetState WorkflowMovePreviewApplicability     `json:"context_reset_state"`
	SourceDisposition WorkflowMovePreviewSourceDisposition `json:"source_disposition"`
	Dispatch          WorkflowMovePreviewDispatch          `json:"dispatch"`
	Notices           []WorkflowMovePreviewNotice          `json:"notices,omitempty"`
}

type WorkflowMovePreviewRecipient struct {
	SessionID   string `json:"session_id,omitempty"`
	SessionName string `json:"session_name,omitempty"`
	ProfileID   string `json:"profile_id,omitempty"`
	ProfileName string `json:"profile_name,omitempty"`
	AgentFamily string `json:"agent_family,omitempty"`
}

type WorkflowMovePreviewModel struct {
	Before       WorkflowMovePreviewModelValue `json:"before"`
	After        WorkflowMovePreviewModelValue `json:"after"`
	BeforeSource string                        `json:"before_source,omitempty"`
	AfterSource  string                        `json:"after_source,omitempty"`
}

type WorkflowMovePreviewModelValue struct {
	ID            string            `json:"id,omitempty"`
	Label         string            `json:"label,omitempty"`
	Known         bool              `json:"known"`
	Mode          string            `json:"mode,omitempty"`
	ConfigOptions map[string]string `json:"config_options,omitempty"`
}

type WorkflowMovePreviewChange struct {
	Key           string                           `json:"key"`
	Label         string                           `json:"label"`
	Before        string                           `json:"before,omitempty"`
	After         string                           `json:"after,omitempty"`
	Applicability WorkflowMovePreviewApplicability `json:"applicability"`
}

type WorkflowMovePreviewNotice struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

type workflowMovePreviewInput struct {
	TaskID                   string
	WorkflowStepID           string
	SourceSession            *models.TaskSession
	Sessions                 []*models.TaskSession
	Destination              *wfmodels.WorkflowStep
	Source                   *wfmodels.WorkflowStep
	TargetSession            *models.TaskSession
	TargetProfileID          string
	ProfileName              string
	ProfileInfo              *executor.AgentProfileInfo
	DynamicProfile           bool
	TargetPassthrough        bool
	ExplicitTarget           bool
	NoStepChange             bool
	OriginalSession          *models.TaskSession
	StartPolicy              models.WorkflowProfileSessionStartPolicy
	SourceEndPolicy          models.WorkflowProfileSessionEndPolicy
	SessionlessLaunchAllowed bool
	AgentResolver            AgentFamilyResolver
	EntryOptions             *workflowmove.EntryOptions
	Notices                  []WorkflowMovePreviewNotice
	ReuseHint                reuseHint
}

type reuseHint struct {
	DestinationStepID       string
	StepOwnerSessionID      string
	AllowCompletionFollowUp bool
	Exhausted               func(*models.TaskSession) bool
	// DesignatedSessionID is the user-designated step primary (D7). It outranks
	// profile matching, the exit author and freshness when selecting a reuse
	// candidate.
	DesignatedSessionID string
}

// PreviewWorkflowMove resolves a manual move without reserving a route,
// launching a provider, changing a session, or writing metadata. The actual
// move still repeats its atomic validation after this advisory response.
func (s *Service) PreviewWorkflowMove(ctx context.Context, request WorkflowMovePreviewRequest) (*WorkflowMovePreview, error) {
	if strings.TrimSpace(request.TaskID) == "" {
		return nil, fmt.Errorf("task id is required")
	}
	if strings.TrimSpace(request.WorkflowID) == "" || strings.TrimSpace(request.WorkflowStepID) == "" {
		return nil, fmt.Errorf("workflow id and workflow step id are required")
	}
	if err := s.authorizeTask(ctx, request.TaskID); err != nil {
		return nil, err
	}
	if s.repo == nil || s.workflowStepGetter == nil {
		return nil, fmt.Errorf("workflow move preview is unavailable")
	}

	task, err := s.repo.GetTask(ctx, request.TaskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, fmt.Errorf("task %s not found", request.TaskID)
	}
	if task.ArchivedAt != nil {
		return nil, fmt.Errorf("archived tasks cannot be moved")
	}
	if request.WorkflowChange != nil {
		if task.WorkflowID != request.WorkflowChange.ExpectedWorkflowID ||
			task.WorkflowStepID != request.WorkflowChange.ExpectedStepID ||
			!task.UpdatedAt.Equal(request.WorkflowChange.ExpectedUpdatedAt) {
			return nil, repoerrors.ErrWorkflowChangeConflict
		}
		if request.CandidateWorkflowOverrides != nil && request.CandidateWorkflowOverrides.WorkflowID != request.WorkflowID {
			return nil, &taskservice.WorkflowChangeValidationError{Code: taskservice.WorkflowChangeErrorInvalid}
		}
	}

	destination, err := s.workflowStepGetter.GetStep(ctx, request.WorkflowStepID)
	if err != nil {
		return nil, fmt.Errorf("failed to get target workflow step: %w", err)
	}
	if destination == nil {
		return nil, fmt.Errorf("target workflow step %s not found", request.WorkflowStepID)
	}
	if destination.WorkflowID != request.WorkflowID {
		return nil, fmt.Errorf("target workflow step does not belong to target workflow")
	}

	input, err := s.resolveWorkflowMovePreviewInput(ctx, request, task, destination)
	if err != nil {
		return nil, err
	}
	return buildWorkflowMovePreview(input), nil
}

func (s *Service) resolveWorkflowMovePreviewInput(
	ctx context.Context,
	request WorkflowMovePreviewRequest,
	task *models.Task,
	destination *wfmodels.WorkflowStep,
) (workflowMovePreviewInput, error) {
	sessions, err := s.repo.ListTaskSessions(ctx, request.TaskID)
	if err != nil {
		return workflowMovePreviewInput{}, fmt.Errorf("failed to list task sessions: %w", err)
	}
	current := previewCurrentSession(sessions)
	var source *wfmodels.WorkflowStep
	if task.WorkflowStepID != "" {
		source, err = s.workflowStepGetter.GetStep(ctx, task.WorkflowStepID)
		if err != nil {
			return workflowMovePreviewInput{}, fmt.Errorf("failed to get current workflow step: %w", err)
		}
	}

	destStepID := ""
	if destination != nil {
		destStepID = destination.ID
	}
	// Preview requests represent explicit manual moves, even without options.
	// Carry that identity on a transient copy so reuse eligibility matches live
	// routing while the durable step remains available for draft resolution.
	overlaidDestination := workflowmove.OverlayStep(destination, request.EntryOptions)
	input := workflowMovePreviewInput{
		TaskID:                   request.TaskID,
		WorkflowStepID:           request.WorkflowStepID,
		NoStepChange:             task.WorkflowID == request.WorkflowID && task.WorkflowStepID == request.WorkflowStepID,
		SourceSession:            current,
		Sessions:                 sessions,
		Destination:              overlaidDestination,
		Source:                   source,
		StartPolicy:              models.NormalizeWorkflowProfileSessionStartPolicy(string(destination.ProfileSessionStartPolicy)),
		SourceEndPolicy:          models.WorkflowProfileSessionEndPolicyPark,
		SessionlessLaunchAllowed: workflowmove.ShouldAutoStartAgent(destination, request.EntryOptions),
		AgentResolver:            s.agentFamilyResolver,
		EntryOptions:             request.EntryOptions,
		ReuseHint:                moveReuseHint(s.buildReuseHint(ctx, request.TaskID, destStepID), overlaidDestination),
	}
	if source != nil {
		input.SourceEndPolicy = s.resolveStepProfileSessionEndPolicy(source)
	}
	if _, ok := configureSessionAction(destination); ok {
		input.OriginalSession = previewOriginalTaskSessionFromTask(task, sessions)
	}

	profileTask := task
	if request.WorkflowChange != nil {
		candidate := *task
		candidate.WorkflowID = request.WorkflowID
		candidate.WorkflowStepID = request.WorkflowStepID
		candidate.WorkflowAgentOverrides = request.CandidateWorkflowOverrides
		profileTask = &candidate
	}
	// Resolve the candidate workflow's profile against the durable step first;
	// only then overlay one-shot move options and identity onto the step copy.
	// Overlaying before profile resolution can hide draft-bound profile data.
	input.StartPolicy = models.NormalizeWorkflowProfileSessionStartPolicy(string(overlaidDestination.ProfileSessionStartPolicy))
	s.resolveWorkflowMovePreviewRecipient(ctx, request.TaskID, profileTask, overlaidDestination, &input)
	return input, nil
}

func (s *Service) resolveWorkflowMovePreviewRecipient(
	ctx context.Context,
	taskID string,
	profileTask *models.Task,
	destination *wfmodels.WorkflowStep,
	input *workflowMovePreviewInput,
) {
	if s.previewEntryOverrideRecipient(taskID, destination, input) {
		return
	}
	if destination.SessionTarget != nil {
		input.ExplicitTarget = true
		target, profileID, err := s.resolvePreviewWorkflowSessionTarget(ctx, taskID, profileTask, destination)
		if err != nil {
			input.Notices = append(input.Notices, workflowMovePreviewNotice("target_unavailable", nil))
		} else {
			input.TargetSession = target
			input.TargetProfileID = profileID
		}
	} else {
		profileID, err := s.previewStepAgentProfile(ctx, destination, profileTask, input.SourceSession == nil)
		input.TargetProfileID = profileID
		if err != nil {
			code := "profile_unavailable"
			if len(destination.AllowedTags) > 0 {
				// Tagged steps fail closed: no-match or exhausted-without-safe
				// -fallback surfaces the selector error instead of a fallback.
				code = "tag_profile_unavailable"
			}
			input.Notices = append(input.Notices, workflowMovePreviewNotice(code, nil))
		}
		if len(destination.AllowedTags) > 0 && input.TargetProfileID != "" {
			// Advisory only: the committed move selects and freezes its own
			// profile, which may differ if quota changed since this preview.
			input.Notices = append(input.Notices, workflowMovePreviewNotice("tag_quota_advisory", nil))
		}
	}
	if input.TargetProfileID == "" {
		return
	}
	if s.agentManager == nil {
		input.Notices = append(input.Notices, workflowMovePreviewNotice("profile_unavailable", nil))
		return
	}
	profile, err := s.agentManager.ResolveAgentProfile(ctx, input.TargetProfileID)
	if err != nil || profile == nil {
		input.Notices = append(input.Notices, workflowMovePreviewNotice("profile_unavailable", nil))
		return
	}
	input.ProfileInfo = profile
	input.ProfileName = profile.ProfileName
	input.TargetPassthrough = profile.CLIPassthrough
	input.DynamicProfile = profile.AgentID == agents.DynamicAgentID ||
		strings.EqualFold(profile.AgentName, agents.DynamicAgentID)
}

// previewEntryOverrideRecipient honors a one-shot recipient session chosen on a
// move entry. It sets the same fields the explicit-target route uses so the
// previewed recipient is the pinned session. Terminal, completion-follow-up, or
// missing recipients fall through to normal preview routing (the committed move
// would reject them).
func (s *Service) previewEntryOverrideRecipient(
	taskID string, destination *wfmodels.WorkflowStep, input *workflowMovePreviewInput,
) bool {
	if destination == nil || destination.EntryRouting == nil || destination.EntryRouting.SessionID == "" {
		return false
	}
	recipient := previewSessionByID(input.Sessions, destination.EntryRouting.SessionID)
	if recipient == nil || recipient.TaskID != taskID ||
		isTerminalSessionState(recipient.State) || models.IsCompletionFollowUpSession(recipient.Metadata) {
		return false
	}
	input.ExplicitTarget = true
	input.TargetSession = recipient
	input.TargetProfileID = recipient.AgentProfileID
	input.StartPolicy = models.WorkflowProfileSessionStartPolicyReuse
	return true
}

func previewSessionByID(sessions []*models.TaskSession, id string) *models.TaskSession {
	for _, session := range sessions {
		if session != nil && session.ID == id {
			return session
		}
	}
	return nil
}

func (s *Service) previewStepAgentProfile(ctx context.Context, step *wfmodels.WorkflowStep, task *models.Task, sessionless bool) (string, error) {
	if step == nil || step.SessionTarget != nil {
		return "", nil
	}
	if task != nil && task.WorkflowID == step.WorkflowID {
		if replacement, ok := task.WorkflowAgentOverrides.ReplacementFor(task.WorkflowID, step.ID); ok {
			return replacement, nil
		}
	}
	// A tag-configured step previews its current best candidate. The selection
	// is read-only: it never creates an entry or reserves a route. A no-match
	// or exhausted/no-safe-fallback outcome surfaces the selector's typed error
	// instead of falling through to a profile the actual move would reject.
	if len(step.AllowedTags) > 0 {
		if s.workflowEntryProfileSelector == nil {
			return "", entryroute.ErrNoFrozenProfile
		}
		executor, executorProfile := s.selectionExecutor(ctx, task, "")
		return s.workflowEntryProfileSelector.SelectEntryProfile(ctx, step.ID, step.AllowedTags, step.AgentProfileID, executor, executorProfile)
	}
	if profileID := strings.TrimSpace(step.AgentProfileID); profileID != "" {
		return profileID, nil
	}
	if step.WorkflowID == "" || s.workflowStepGetter == nil {
		if task != nil && sessionless {
			return strings.TrimSpace(models.StringFromAny(task.Metadata[models.MetaKeyAgentProfileID])), nil
		}
		return "", nil
	}
	meta, err := s.getWorkflowMeta(ctx, step.WorkflowID)
	profileID := strings.TrimSpace(meta.AgentProfileID)
	if profileID == "" && task != nil && sessionless {
		profileID = strings.TrimSpace(models.StringFromAny(task.Metadata[models.MetaKeyAgentProfileID]))
	}
	if profileID != "" {
		return profileID, nil
	}
	return "", err
}

func (s *Service) resolvePreviewWorkflowSessionTarget(
	ctx context.Context,
	taskID string,
	task *models.Task,
	step *wfmodels.WorkflowStep,
) (*models.TaskSession, string, error) {
	if step == nil || step.SessionTarget == nil {
		return nil, "", fmt.Errorf("workflow session target is required")
	}
	if err := wfmodels.ValidateWorkflowSessionTarget(step.SessionTarget); err != nil {
		return nil, "", err
	}
	if step.SessionTarget.Kind == wfmodels.WorkflowSessionTargetInitial {
		return s.resolvePreviewInitialWorkflowSession(ctx, taskID)
	}
	sourceStep, err := s.loadWorkflowStepForLifecycle(ctx, step.SessionTarget.StepID, "session target source")
	if err != nil {
		return nil, "", err
	}
	if err := validateWorkflowSessionTargetSource(step, sourceStep); err != nil {
		return nil, "", err
	}
	profileID, err := s.previewStepAgentProfile(ctx, sourceStep, task, true)
	if err != nil {
		return nil, "", err
	}
	session, err := s.resolveBoundSourceWorkflowSessionWithProfile(
		ctx, taskID, step.WorkflowID, sourceStep, profileID,
	)
	if err != nil {
		return nil, "", err
	}
	return session, profileID, nil
}

// resolvePreviewInitialWorkflowSession is the read-only sibling of
// resolveInitialWorkflowSession. In particular, it never backfills the
// legacy initial-session marker while calculating a disclosure.
func (s *Service) resolvePreviewInitialWorkflowSession(
	ctx context.Context,
	taskID string,
) (*models.TaskSession, string, error) {
	task, err := s.repo.GetTask(ctx, taskID)
	if err != nil {
		return nil, "", fmt.Errorf("load task for initial session target: %w", err)
	}
	if task == nil {
		return nil, "", fmt.Errorf("task %s not found for initial session target", taskID)
	}
	sessions, err := s.repo.ListTaskSessions(ctx, taskID)
	if err != nil {
		return nil, "", fmt.Errorf("list sessions for initial session target: %w", err)
	}
	initial := previewOriginalTaskSessionFromTask(task, sessions)
	profileID := ""
	if snapshot, ok := models.LoadWorkflowInitialSessionSnapshot(task.Metadata); ok {
		profileID = strings.TrimSpace(snapshot.AgentProfileID)
	}
	if profileID == "" && initial != nil {
		profileID = strings.TrimSpace(initial.AgentProfileID)
	}
	if profileID == "" && len(sessions) == 0 {
		profileID = models.StringFromAny(task.Metadata[models.MetaKeyAgentProfileID])
	}
	if profileID == "" {
		return nil, "", fmt.Errorf("initial session provenance is unavailable for task %s", taskID)
	}
	return initial, profileID, nil
}

func previewOriginalTaskSessionFromTask(task *models.Task, sessions []*models.TaskSession) *models.TaskSession {
	if task != nil {
		if snapshot, ok := models.LoadWorkflowInitialSessionSnapshot(task.Metadata); ok {
			for _, candidate := range sessions {
				if candidate != nil && candidate.ID == snapshot.SessionID {
					return candidate
				}
			}
			return nil
		}
	}
	if original, resolved := markedOriginalTaskSession(sessions); resolved {
		return original
	}
	return legacyOriginalTaskSession(sessions)
}

func buildWorkflowMovePreview(input workflowMovePreviewInput) *WorkflowMovePreview {
	preview := &WorkflowMovePreview{
		TaskID:            input.TaskID,
		WorkflowStepID:    input.WorkflowStepID,
		EvaluatedAt:       time.Now().UTC(),
		Outcome:           WorkflowMovePreviewOutcomeUnknown,
		SourceDisposition: WorkflowMovePreviewSourceDispositionUnknown,
		Dispatch:          WorkflowMovePreviewDispatchUnknown,
	}
	if input.SourceSession != nil {
		preview.SourceSessionID = input.SourceSession.ID
	}
	if input.NoStepChange {
		preview.Outcome = WorkflowMovePreviewOutcomeUnknown
		if input.SourceSession != nil {
			preview.Outcome = WorkflowMovePreviewOutcomeReuseCurrent
			preview.Recipient = previewRecipientDTO(input.SourceSession, workflowMovePreviewInput{})
			before, known := previewSessionRuntimeConfig(input.SourceSession)
			preview.Model = WorkflowMovePreviewModel{
				Before:       previewModelValue(before, known),
				After:        previewModelValue(before, known),
				BeforeSource: previewSessionModelSource(input.SourceSession),
				AfterSource:  previewSessionModelSource(input.SourceSession),
			}
			preview.SourceDisposition = WorkflowMovePreviewSourceDispositionKeep
		} else {
			preview.Model = WorkflowMovePreviewModel{
				Before: previewModelValue(models.SessionRuntimeConfig{}, false),
				After:  previewModelValue(models.SessionRuntimeConfig{}, false),
			}
		}
		preview.ContextResetState = WorkflowMovePreviewUnchanged
		preview.Dispatch = WorkflowMovePreviewDispatchNoPrompt
		preview.Notices = append([]WorkflowMovePreviewNotice(nil), input.Notices...)
		return preview
	}

	target, outcome := previewRecipient(input)
	input.TargetSession = target
	preview.Outcome = outcome
	if outcome != WorkflowMovePreviewOutcomeUnknown && outcome != WorkflowMovePreviewOutcomeNoSession {
		preview.Recipient = previewRecipientDTO(target, input)
	}

	beforeSession := target
	if beforeSession == nil && outcome == WorkflowMovePreviewOutcomeReuseCurrent {
		beforeSession = input.SourceSession
	}
	before, beforeKnown := previewSessionRuntimeConfig(beforeSession)
	beforeSource := previewSessionModelSource(beforeSession)
	after, afterKnown, afterSource := previewDestinationRuntimeConfig(target, outcome, input)
	if beforeSession == nil && outcome == WorkflowMovePreviewOutcomeCreateNew {
		before, beforeKnown, beforeSource = models.SessionRuntimeConfig{}, false, "unknown"
	}
	if outcome == WorkflowMovePreviewOutcomeUnknown {
		after, afterKnown, afterSource = models.SessionRuntimeConfig{}, false, "unknown"
	}
	if outcome == WorkflowMovePreviewOutcomeNoSession {
		after, afterKnown, afterSource = models.SessionRuntimeConfig{}, false, "unknown"
	}

	applyPreviewConfigureSession(&after, &afterKnown, &afterSource, target, outcome, &input)
	applyPreviewSessionMode(&after, &afterKnown, target, input)
	preview.Model = WorkflowMovePreviewModel{
		Before:       previewModelValue(before, beforeKnown),
		After:        previewModelValue(after, afterKnown),
		BeforeSource: beforeSource,
		AfterSource:  afterSource,
	}
	if beforeSource == previewSourceOverride && afterSource == previewSourceOverride {
		input.Notices = appendPreviewNoticeOnce(input.Notices, workflowMovePreviewNotice("retained_model_override", nil))
	}
	preview.Notices = append([]WorkflowMovePreviewNotice(nil), input.Notices...)
	preview.Changes = previewSettingChanges(before, beforeKnown, after, afterKnown)
	preview.ContextReset, preview.ContextResetState = previewContextReset(input, outcome)
	preview.Changes = append(preview.Changes, previewPromptChange(input, outcome)...)
	preview.SourceDisposition = previewSourceDisposition(input, outcome)
	preview.Dispatch = previewDispatch(input, outcome)
	return preview
}

func previewRecipient(input workflowMovePreviewInput) (*models.TaskSession, WorkflowMovePreviewOutcome) {
	if input.ExplicitTarget {
		return previewExplicitTargetRecipient(input)
	}
	return previewProfileRecipient(input)
}

func previewExplicitTargetRecipient(input workflowMovePreviewInput) (*models.TaskSession, WorkflowMovePreviewOutcome) {
	if input.StartPolicy == models.WorkflowProfileSessionStartPolicyReuse &&
		input.TargetSession != nil && !isTerminalSessionState(input.TargetSession.State) {
		if input.SourceSession != nil && input.TargetSession.ID == input.SourceSession.ID {
			return input.TargetSession, WorkflowMovePreviewOutcomeReuseCurrent
		}
		return input.TargetSession, WorkflowMovePreviewOutcomeReuseOther
	}
	if input.TargetProfileID == "" {
		return nil, WorkflowMovePreviewOutcomeUnknown
	}
	return previewSessionlessRecipient(input)
}

func previewProfileRecipient(input workflowMovePreviewInput) (*models.TaskSession, WorkflowMovePreviewOutcome) {
	if input.TargetProfileID == "" {
		if input.SourceSession != nil {
			return input.SourceSession, WorkflowMovePreviewOutcomeReuseCurrent
		}
		return nil, WorkflowMovePreviewOutcomeUnknown
	}
	if designated := previewDesignatedSession(input); designated != nil {
		return designated, WorkflowMovePreviewOutcomeReuseOther
	}
	if input.SourceSession != nil && shouldKeepCurrentWorkflowStepSession(
		input.TargetProfileID,
		input.SourceSession.AgentProfileID,
		input.StartPolicy,
	) {
		return input.SourceSession, WorkflowMovePreviewOutcomeReuseCurrent
	}
	if input.StartPolicy == models.WorkflowProfileSessionStartPolicyReuse {
		hint := input.ReuseHint
		if hint.DestinationStepID == "" && input.Destination != nil {
			hint.DestinationStepID = input.Destination.ID
		}
		if reusable := previewReusableSession(input.Sessions, input.TargetProfileID, sessionID(input.SourceSession), hint); reusable != nil {
			return reusable, WorkflowMovePreviewOutcomeReuseOther
		}
	}
	return previewSessionlessRecipient(input)
}

func previewSessionlessRecipient(input workflowMovePreviewInput) (*models.TaskSession, WorkflowMovePreviewOutcome) {
	if input.SourceSession == nil && !input.SessionlessLaunchAllowed {
		return nil, WorkflowMovePreviewOutcomeNoSession
	}
	return nil, WorkflowMovePreviewOutcomeCreateNew
}

func previewReusableSession(sessions []*models.TaskSession, profileID, excludeID string, hint reuseHint) *models.TaskSession {
	return selectReusableWorkflowSession(sessions, profileID, excludeID, hint)
}

// previewDesignatedSession resolves the user-designated step primary that the
// live step entry would reuse. It returns nil when the designation is absent,
// equals the current session, or is excluded (terminal, completion follow-up,
// or an exhausted provider).
func previewDesignatedSession(input workflowMovePreviewInput) *models.TaskSession {
	if input.ReuseHint.DesignatedSessionID == "" {
		return nil
	}
	candidate := selectReusableWorkflowSession(input.Sessions, "", sessionID(input.SourceSession), input.ReuseHint)
	if candidate == nil || candidate.ID == sessionID(input.SourceSession) {
		return nil
	}
	return candidate
}

// selectReusableWorkflowSession is the pure candidate selector shared by the
// preview and the side-effecting workflow switch path. It excludes terminal,
// completion-follow-up, and exhausted sessions, and prioritizes the destination
// step's previous owner and creator before falling back to the most recently
// updated session.
func selectReusableWorkflowSession(
	sessions []*models.TaskSession,
	profileID, excludeID string,
	hint reuseHint,
) *models.TaskSession {
	if profileID == "" && hint.DesignatedSessionID == "" {
		return nil
	}
	var best *models.TaskSession
	for _, session := range sessions {
		if !isReusableCandidate(session, profileID, excludeID, hint) {
			continue
		}
		if isBetterReusableSession(session, best, hint) {
			best = session
		}
	}
	return best
}

func isReusableCandidate(session *models.TaskSession, profileID, excludeID string, hint reuseHint) bool {
	if session == nil || session.ID == excludeID {
		return false
	}
	// A user designation is honored regardless of the step's profile (D7).
	if hint.DesignatedSessionID == "" || session.ID != hint.DesignatedSessionID {
		if session.AgentProfileID != profileID {
			return false
		}
	}
	markedFollowUp := models.IsCompletionFollowUpSession(session.Metadata)
	designatedFollowUp := markedFollowUp && session.ID == hint.DesignatedSessionID
	if (markedFollowUp && (!hint.AllowCompletionFollowUp || designatedFollowUp)) || isTerminalSessionState(session.State) {
		return false
	}
	if hint.Exhausted != nil && hint.Exhausted(session) {
		return false
	}
	return true
}

func moveReuseHint(hint reuseHint, step *wfmodels.WorkflowStep) reuseHint {
	hint.AllowCompletionFollowUp = step != nil && step.EntryRouting != nil && step.EntryRouting.ExplicitMove
	return hint
}

func isBetterReusableSession(candidate, currentBest *models.TaskSession, hint reuseHint) bool {
	if currentBest == nil {
		return true
	}
	if hint.DesignatedSessionID != "" {
		isDesignatedCand := candidate.ID == hint.DesignatedSessionID
		isDesignatedBest := currentBest.ID == hint.DesignatedSessionID
		if isDesignatedCand != isDesignatedBest {
			return isDesignatedCand
		}
	}
	if hint.StepOwnerSessionID != "" {
		isOwnerCand := candidate.ID == hint.StepOwnerSessionID
		isOwnerBest := currentBest.ID == hint.StepOwnerSessionID
		if isOwnerCand != isOwnerBest {
			return isOwnerCand
		}
	}
	if hint.DestinationStepID != "" {
		isCreatedCand := candidate.WorkflowStepIDAtCreation == hint.DestinationStepID
		isCreatedBest := currentBest.WorkflowStepIDAtCreation == hint.DestinationStepID
		if isCreatedCand != isCreatedBest {
			return isCreatedCand
		}
	}
	return candidate.UpdatedAt.After(currentBest.UpdatedAt)
}

func previewCurrentSession(sessions []*models.TaskSession) *models.TaskSession {
	for _, session := range sessions {
		if session != nil && session.IsPrimary && isPreviewActiveSession(session.State) {
			return session
		}
	}
	var latest *models.TaskSession
	for _, session := range sessions {
		if session == nil || !isPreviewActiveSession(session.State) {
			continue
		}
		if latest == nil || session.StartedAt.After(latest.StartedAt) ||
			(session.StartedAt.Equal(latest.StartedAt) && session.ID > latest.ID) {
			latest = session
		}
	}
	return latest
}

func isPreviewActiveSession(state models.TaskSessionState) bool {
	switch state {
	case models.TaskSessionStateCreated, models.TaskSessionStateStarting,
		models.TaskSessionStateRunning, models.TaskSessionStateWaitingForInput:
		return true
	default:
		return false
	}
}

func sessionID(session *models.TaskSession) string {
	if session == nil {
		return ""
	}
	return session.ID
}

func previewRecipientDTO(session *models.TaskSession, input workflowMovePreviewInput) *WorkflowMovePreviewRecipient {
	recipient := &WorkflowMovePreviewRecipient{
		ProfileID:   input.TargetProfileID,
		ProfileName: input.ProfileName,
	}
	if session == nil {
		return recipient
	}
	recipient.SessionID = session.ID
	recipient.SessionName = session.Name
	if recipient.ProfileID == "" {
		recipient.ProfileID = session.AgentProfileID
	}
	if recipient.ProfileName == "" {
		recipient.ProfileName = previewSnapshotString(session, "name")
	}
	recipient.AgentFamily = previewSnapshotString(session, "agent_name")
	return recipient
}

func previewSessionRuntimeConfig(session *models.TaskSession) (models.SessionRuntimeConfig, bool) {
	if session == nil {
		return models.SessionRuntimeConfig{}, false
	}
	return models.LoadEffectiveSessionRuntimeConfig(session)
}

func previewDestinationRuntimeConfig(
	target *models.TaskSession,
	outcome WorkflowMovePreviewOutcome,
	input workflowMovePreviewInput,
) (models.SessionRuntimeConfig, bool, string) {
	if target != nil && (outcome == WorkflowMovePreviewOutcomeReuseCurrent || outcome == WorkflowMovePreviewOutcomeReuseOther) {
		config, known := previewSessionRuntimeConfig(target)
		return config, known, previewSessionModelSource(target)
	}
	if input.DynamicProfile {
		return models.SessionRuntimeConfig{}, false, "unknown"
	}
	if input.ProfileInfo == nil {
		return models.SessionRuntimeConfig{}, false, "unknown"
	}
	config := models.SessionRuntimeConfig{
		Model:         strings.TrimSpace(input.ProfileInfo.Model),
		Mode:          strings.TrimSpace(input.ProfileInfo.Mode),
		ConfigOptions: maps.Clone(input.ProfileInfo.ConfigOptions),
	}
	return config, !config.IsZero(), "profile"
}

func previewSessionModelSource(session *models.TaskSession) string {
	if session == nil {
		return "unknown"
	}
	if overrides, ok := models.LoadSessionRuntimeConfigOverrides(session.Metadata); ok && overrides.Model != "" {
		return previewSourceOverride
	}
	if runtime, ok := models.LoadSessionRuntimeConfig(session.Metadata); ok && runtime.Model != "" {
		return "runtime"
	}
	if previewSnapshotString(session, "model") != "" {
		return "profile"
	}
	return "unknown"
}

func previewModelValue(config models.SessionRuntimeConfig, known bool) WorkflowMovePreviewModelValue {
	return WorkflowMovePreviewModelValue{
		ID:            config.Model,
		Label:         config.Model,
		Known:         known && config.Model != "",
		Mode:          config.Mode,
		ConfigOptions: maps.Clone(config.ConfigOptions),
	}
}
