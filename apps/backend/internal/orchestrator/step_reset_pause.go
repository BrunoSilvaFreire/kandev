// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: pause a workflow step that resets the context on entry when its
// session has an open recovery block, and finish the entry once the user
// answers.
//
// Connections: called from processOnEnterWithCompletion, from
// resetAgentContextCallback on a workflow switch, and from
// ResolveContinuationRecovery; stored as a pending_continuation of case
// step_reset.
//
// Caveats: the prompt is built when pausing, because one-off move settings on
// the step are gone when the answer arrives.

package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"go.uber.org/zap"
)

// errStepEntryPaused stops the engine's remaining on_enter actions after the
// entry was paused. The switch_workflow dispatcher treats it as handled.
var errStepEntryPaused = errors.New("workflow step entry paused for session recovery")

// pauseStepResetForRecovery reports whether the step entry must stop because the
// session's context may not be reset now. The entry stops even when the pause
// cannot be stored: the context is worth more than the automatic start.
func (s *Service) pauseStepResetForRecovery(
	ctx context.Context, taskID string, session *models.TaskSession, step *wfmodels.WorkflowStep,
	taskDescription string, isPassthrough, sessionSwitched bool, entryIDs ...int64,
) bool {
	blockErr := s.requireNoOpenRecoveryBlock(ctx, session.ID)
	if blockErr == nil {
		return false
	}
	reason := continuationReasonForPrecheck(blockErr)
	s.logger.Warn("workflow step entry paused before its context reset",
		zap.String("outcome", "paused_"+reason),
		zap.String("task_id", taskID),
		zap.String("session_id", session.ID),
		zap.String("step_id", step.ID),
		zap.Error(blockErr))

	// Without an automatic start, only one-off move instructions are delivered.
	entryPrompt := workflowmove.ExtractInstructions(step.Prompt)
	if step.HasOnEnterAction(wfmodels.OnEnterAutoStartAgent) || (sessionSwitched && step.Prompt != "") {
		prompt, _, err := s.buildWorkflowEntryPrompt(
			ctx, taskDescription, step, taskID, session.ID, session.QueueIncarnationID, isPassthrough)
		if err != nil {
			s.handleWorkflowEntryPromptError(ctx, taskID, session, step, err)
			return true
		}
		entryPrompt = prompt
	}
	pauseCase := models.PendingContinuationCaseStepReset
	if step.EntryRouting != nil && step.EntryRouting.Handoff != nil {
		// The move also asked for a handoff, and that retry resets as well.
		pauseCase = models.PendingContinuationCaseManual
	}
	s.setSessionWaitingForInput(ctx, taskID, session.ID, session)
	s.enterContinuationRecovery(ctx, taskID, session, step, entryPrompt, entryIDs, pauseCase, reason, "")
	return true
}

// resolvePausedStepReset finishes a paused step entry. "retry" resets the
// context first; "continue" keeps it. While the session is still blocked, both
// ask again, because it could not accept the step's prompt either.
func (s *Service) resolvePausedStepReset(
	ctx context.Context, task *models.Task, session *models.TaskSession,
	record *models.PendingContinuation, decision string,
) error {
	reset := decision == clarification.ContinuationRecoveryDecisionRetry
	if !reset && decision != clarification.ContinuationRecoveryDecisionContinue {
		return nil
	}
	step := s.workflowStepForContinuation(ctx, record.StepID)
	if step == nil {
		return fmt.Errorf("continuation recovery: load step %s", record.StepID)
	}
	if err := s.requireNoOpenRecoveryBlock(ctx, session.ID); err != nil {
		return s.repauseStepReset(ctx, task.ID, session, step, record, continuationReasonForPrecheck(err))
	}
	isPassthrough := s.agentManager.IsPassthroughSession(ctx, session.ID)
	if reset {
		if _, err := s.resetAgentContextWithError(ctx, task.ID, session, step.Name); err != nil {
			return s.repauseStepReset(ctx, task.ID, session, step, record, models.PendingContinuationReasonResetFailed)
		}
		s.markIdleAfterReset(ctx, task.ID, session.ID, session, step, isPassthrough)
		s.createContextResetMessage(ctx, task.ID, session.ID)
	}
	s.applyWorkflowSessionConfigOnEnter(ctx, task.ID, session, step)
	s.dispatchOnEnterActions(ctx, task.ID, session, step, isPassthrough,
		s.resolveStepPlanMode(ctx, session, step, isPassthrough))
	if strings.TrimSpace(record.EntryPrompt) != "" {
		if err := s.dispatchContinuationPrompt(ctx, task.ID, session, record, record.EntryPrompt); err != nil {
			return err
		}
	} else {
		// As on a normal entry without an automatic start.
		s.drainQueuedMessageForPromptableSessionWithHandoff(
			ctx, task.ID, session.ID, step.ID, newStepHandoffOnce())
	}
	s.clearPendingContinuation(ctx, task.ID, record.Stamp)
	s.publishTaskUpdatedByID(ctx, task.ID)
	return nil
}

// repauseStepReset asks again. An error keeps the answered question open, so it
// can be answered once more.
func (s *Service) repauseStepReset(
	ctx context.Context, taskID string, session *models.TaskSession, step *wfmodels.WorkflowStep,
	record *models.PendingContinuation, reason string,
) error {
	if !s.repauseContinuationRecovery(ctx, taskID, session, step, record, reason, "") {
		return fmt.Errorf("continuation recovery: store the new pause for step %s", record.StepID)
	}
	return nil
}

// pauseSwitchedStepReset pauses an entry reached through switch_workflow, where
// the engine runs the on_enter actions. It returns false when there is no entry
// to pause, so that the caller reports the block as an error.
func (s *Service) pauseSwitchedStepReset(
	ctx context.Context, taskID string, session *models.TaskSession, stepID string, isPassthrough bool,
) bool {
	step := s.workflowStepForContinuation(ctx, stepID)
	task, err := s.repo.GetTask(ctx, taskID)
	if step == nil || err != nil || task == nil {
		return false
	}
	return s.pauseStepResetForRecovery(ctx, taskID, session, step, task.Description, isPassthrough, false)
}
