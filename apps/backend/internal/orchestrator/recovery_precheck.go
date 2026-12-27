// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: refuse a handoff on a session with an open recovery block before the
// agent's context is reset. A reset cannot be undone, and the prompt that
// follows it can be refused because of the block, which loses the conversation
// without delivering the handoff.
//
// Connections: called by ResumeWithHandoff, applyAutoResumeHandoff,
// applyMoveEntryHandoff, retryContinuationRecovery and the two places that run
// a step's reset_agent_context action. Paused step resets: step_reset_pause.go.
//
// Caveats: do not move this check into resetAgentContextWithError. Recovery
// itself resets blocked sessions and must stay able to.

package orchestrator

import (
	"context"
	"errors"

	"github.com/kandev/kandev/internal/task/models"
)

// requireNoOpenRecoveryBlock returns an error matching ErrSessionRecoveryRequired
// when the session's current conversation has an open recovery block. A failed
// lookup is returned too: callers must not reset on an unknown state. It never
// resolves a block.
func (s *Service) requireNoOpenRecoveryBlock(ctx context.Context, sessionID string) error {
	block, err := s.GetOpenSessionRecoveryBlock(ctx, sessionID)
	if err != nil {
		return err
	}
	if block != nil {
		return &sessionRecoveryRequiredError{Block: block}
	}
	return nil
}

// continuationReasonForPrecheck names why a paused entry did not reset. A failed
// lookup reports a failed reset, because the user's choices are the same.
func continuationReasonForPrecheck(err error) string {
	if errors.Is(err, ErrSessionRecoveryRequired) {
		return models.PendingContinuationReasonRecoveryRequired
	}
	return models.PendingContinuationReasonResetFailed
}
