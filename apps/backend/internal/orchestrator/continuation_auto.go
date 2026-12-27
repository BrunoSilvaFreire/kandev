// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: hand a session over to a fresh context automatically when a workflow
// step starts and its prompt cache is cold.
// Caveats: every failure pauses the entry and keeps its prompt. See
// continuation_recovery.go.

package orchestrator

import (
	"context"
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
	if err := s.requireNoOpenRecoveryBlock(ctx, session.ID); err != nil {
		return s.pauseAutoResumeForRecovery(ctx, taskID, session, step, entryPrompt, entryIDs, "", err), ""
	}
	extractCtx, cancel := context.WithTimeout(ctx, resumeHandoffExtractionTimeout)
	defer cancel()
	handoff, _, err := s.extractResumeHandoff(extractCtx, session.ID, HandoffRequest{})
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
	// Extraction can take minutes, so a block may have opened meanwhile.
	if err := s.requireNoOpenRecoveryBlock(ctx, session.ID); err != nil {
		return s.pauseAutoResumeForRecovery(ctx, taskID, session, step, entryPrompt, entryIDs, handoff, err), ""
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

// pauseAutoResumeForRecovery pauses a step entry whose session must be recovered
// before its context may be reset. If the pause cannot be persisted, the entry
// prompt is sent without a reset, as for the other failures: a blocked session
// then refuses it visibly instead of the entry being dropped.
func (s *Service) pauseAutoResumeForRecovery(
	ctx context.Context, taskID string, session *models.TaskSession,
	step *wfmodels.WorkflowStep, entryPrompt string, entryIDs []int64,
	handoff string, cause error,
) autoResumeOutcome {
	reason := continuationReasonForPrecheck(cause)
	s.logger.Warn("continuation.auto: context not reset, pausing step entry",
		zap.String("outcome", "paused_"+reason),
		zap.String("task_id", taskID),
		zap.String("session_id", session.ID),
		zap.String("step_id", step.ID),
		zap.Error(cause))
	if !s.enterContinuationRecovery(ctx, taskID, session, step, entryPrompt, entryIDs,
		models.PendingContinuationCaseCold, reason, handoff) {
		return autoResumeNotApplied
	}
	return autoResumePaused
}
