package orchestrator

import (
	"context"
	"errors"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	"go.uber.org/zap"
)

// resumeHandoffCacheExpiry mirrors apps/web/lib/usage/efficiency.ts
// CACHE_EXPIRY_MS (1h). Providers do not expose a prompt-cache TTL, so this is
// the shared heuristic; keep both in sync.
const resumeHandoffCacheExpiry = time.Hour

// resumeHandoffExtractionTimeout bounds the automatic extraction so a slow
// utility call cannot hold the step-entry path indefinitely.
const resumeHandoffExtractionTimeout = 3 * time.Minute

// autoResumeOutcome reports what the automatic continuation step did: it did
// not apply, it applied and returned a handoff, or it paused the entry (D10)
// and nothing must be sent.
type autoResumeOutcome int

const (
	autoResumeNotApplied autoResumeOutcome = iota
	autoResumeApplied
	autoResumePaused
)

// sessionCacheCold reports whether the session has recorded usage and its newest
// usage event is older than resumeHandoffCacheExpiry. Unknown (no provider or no
// events) is never cold, matching the web cacheStatus heuristic.
func (s *Service) sessionCacheCold(ctx context.Context, sessionID string) bool {
	return s.SessionCacheEstimate(ctx, sessionID).Status == SessionCacheStatusCold
}

// Prompt-cache status values shared with the web cacheStatus heuristic.
const (
	SessionCacheStatusWarm    = "warm"
	SessionCacheStatusCold    = "cold"
	SessionCacheStatusUnknown = "unknown"
)

// SessionCacheEstimate is the shared prompt-cache heuristic for one session.
// Providers do not expose a cache TTL, so the status is derived from the newest
// usage event and the shared one-hour expiry; Estimate is always true.
type SessionCacheEstimate struct {
	Status            string     `json:"status"`
	EstimatedExpiryAt *time.Time `json:"estimated_expiry_at,omitempty"`
	Estimate          bool       `json:"estimate"`
}

// SessionCacheEstimate reports the prompt-cache heuristic for one session. It is
// the single Go definition of the expiry rule; the web constant stays a mirror.
func (s *Service) SessionCacheEstimate(ctx context.Context, sessionID string) SessionCacheEstimate {
	estimate := SessionCacheEstimate{Status: SessionCacheStatusUnknown, Estimate: true}
	if s.sessionUsageTotals == nil || sessionID == "" {
		return estimate
	}
	totals, err := s.sessionUsageTotals(ctx, sessionID)
	if err != nil || totals == nil || totals.EventCount <= 0 || totals.LastEventAt == nil {
		return estimate
	}
	expiry := totals.LastEventAt.Add(resumeHandoffCacheExpiry)
	estimate.EstimatedExpiryAt = &expiry
	if time.Since(*totals.LastEventAt) >= resumeHandoffCacheExpiry {
		estimate.Status = SessionCacheStatusCold
	} else {
		estimate.Status = SessionCacheStatusWarm
	}
	return estimate
}

// shouldAutoResumeWithHandoff reports whether step entry should extract a
// handoff and reset the reused session's context before sending the entry
// prompt. It requires the feature flag, an idle ACP session, a live extraction
// runner, no explicit reset action, and a cold cache.
func (s *Service) shouldAutoResumeWithHandoff(
	ctx context.Context,
	session *models.TaskSession,
	step *wfmodels.WorkflowStep,
	isPassthrough bool,
) bool {
	if !s.config.ColdCacheAutoHandoff || s.sessionlessRunner == nil {
		return false
	}
	if session == nil || step == nil || isPassthrough {
		return false
	}
	if step.HasOnEnterAction(wfmodels.OnEnterResetAgentContext) {
		return false
	}
	// A cold session is idle by definition; a running turn must not be reset.
	if session.State != models.TaskSessionStateWaitingForInput {
		return false
	}
	return s.sessionCacheCold(ctx, session.ID)
}

// shouldCarryStepSwitchHandoff reports whether a step entry that switched to a
// fresh CREATED session should carry an extracted handoff from the prior step's
// session instead of launching cold with only the raw step/task prompt.
func (s *Service) shouldCarryStepSwitchHandoff(
	session *models.TaskSession,
	step *wfmodels.WorkflowStep,
	prevSessionID string,
	isPassthrough bool,
) bool {
	if !s.config.ColdCacheAutoHandoff || s.sessionlessRunner == nil {
		return false
	}
	if session == nil || step == nil || isPassthrough {
		return false
	}
	if prevSessionID == "" || prevSessionID == session.ID {
		return false
	}
	return session.State == models.TaskSessionStateCreated
}

// applyStepSwitchHandoff extracts a facts-only handoff from the prior step's
// session so a newly created session on the destination step receives current
// work context rather than rebuilding from scratch. No context reset is needed
// because the destination session is freshly created.
func (s *Service) applyStepSwitchHandoff(
	ctx context.Context,
	taskID string,
	session *models.TaskSession,
	step *wfmodels.WorkflowStep,
	prevSessionID string,
	entryPrompt string,
	entryIDs ...int64,
) (autoResumeOutcome, string) {
	extractCtx, cancel := context.WithTimeout(ctx, resumeHandoffExtractionTimeout)
	defer cancel()
	handoff, _, err := s.extractResumeHandoff(extractCtx, prevSessionID, HandoffRequest{})
	if err != nil {
		if errors.Is(err, ErrResumeHandoffEmpty) {
			return autoResumeNotApplied, ""
		}
		s.logger.Warn("continuation.auto: step-switch handoff extraction failed, pausing step entry",
			zap.String("outcome", "paused_extraction_failed"),
			zap.String("task_id", taskID),
			zap.String("session_id", session.ID),
			zap.String("source_session_id", prevSessionID),
			zap.String("step_id", step.ID),
			zap.Error(err))
		if !s.enterContinuationRecovery(ctx, taskID, session, step, entryPrompt, entryIDs,
			models.PendingContinuationCaseCold, models.PendingContinuationReasonExtractionFailed, "") {
			return autoResumeNotApplied, ""
		}
		return autoResumePaused, ""
	}
	s.logger.Info("continuation.auto",
		zap.String("outcome", "step_switch_handoff"),
		zap.String("task_id", taskID),
		zap.String("session_id", session.ID),
		zap.String("source_session_id", prevSessionID),
		zap.String("step_id", step.ID))
	return autoResumeApplied, handoff
}

// applyAutoResumeHandoff extracts a facts-only handoff, resets the live ACP
// context, and returns the handoff so the caller can compose it into the entry
// prompt. A successful extraction that fails to reset, or a failed/empty
// extraction, pauses the entry (D10) instead of falling back silently: the
// caller sends nothing and the user chooses retry or continue.
func (s *Service) applyAutoResumeHandoff(
	ctx context.Context,
	taskID string,
	session *models.TaskSession,
	step *wfmodels.WorkflowStep,
	entryPrompt string,
	entryIDs ...int64,
) (autoResumeOutcome, string) {
	return s.applyAutoResumeHandoffWithSource(ctx, taskID, session, step, "", entryPrompt, entryIDs...)
}

func (s *Service) applyAutoResumeHandoffWithSource(
	ctx context.Context,
	taskID string,
	session *models.TaskSession,
	step *wfmodels.WorkflowStep,
	prevSessionID string,
	entryPrompt string,
	entryIDs ...int64,
) (autoResumeOutcome, string) {
	req := HandoffRequest{}
	if prevSessionID != "" && prevSessionID != session.ID && s.repo != nil {
		if prevSession, err := s.repo.GetTaskSession(ctx, prevSessionID); err == nil && prevSession != nil && prevSession.TaskID == session.TaskID {
			req.AttachedSessionIDs = []string{prevSessionID}
		}
	}
	extractCtx, cancel := context.WithTimeout(ctx, resumeHandoffExtractionTimeout)
	defer cancel()
	handoff, _, err := s.extractResumeHandoff(extractCtx, session.ID, req)
	if err != nil {
		s.logger.Warn("continuation.auto: extraction failed, pausing step entry",
			zap.String("outcome", "paused_extraction_failed"),
			zap.String("task_id", taskID),
			zap.String("session_id", session.ID),
			zap.String("step_id", step.ID),
			zap.Error(err))
		if !s.enterContinuationRecovery(ctx, taskID, session, step, entryPrompt, entryIDs,
			models.PendingContinuationCaseCold, models.PendingContinuationReasonExtractionFailed, "") {
			// The pause could not be persisted, so there is no recovery record
			// for the user to answer. Fall back to sending the entry prompt
			// (today's behavior) rather than dropping it.
			return autoResumeNotApplied, ""
		}
		return autoResumePaused, ""
	}
	if _, err := s.resetAgentContextWithError(ctx, taskID, session, step.Name); err != nil {
		s.logger.Warn("continuation.auto: context reset failed, pausing step entry",
			zap.String("outcome", "paused_reset_failed"),
			zap.String("task_id", taskID),
			zap.String("session_id", session.ID),
			zap.String("step_id", step.ID),
			zap.Error(err))
		if !s.enterContinuationRecovery(ctx, taskID, session, step, entryPrompt, entryIDs,
			models.PendingContinuationCaseCold, models.PendingContinuationReasonResetFailed, handoff) {
			return autoResumeNotApplied, ""
		}
		return autoResumePaused, ""
	}
	s.markIdleAfterReset(ctx, taskID, session.ID, session, step, false)
	s.createContextResetMessage(ctx, taskID, session.ID)
	s.logger.Info("continuation.auto",
		zap.String("outcome", "resume_handoff"),
		zap.String("task_id", taskID),
		zap.String("session_id", session.ID),
		zap.String("step_id", step.ID))
	return autoResumeApplied, handoff
}
