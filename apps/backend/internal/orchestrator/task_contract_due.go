package orchestrator

// A context reset starts a conversation that knows nothing about its task.
// Workflow entries and handoffs already put the task contract before their
// prompt; this file does the same for a plain chat message after a reset.
//
// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=CityscapeProjects/docs/plans/2026-12-23-agent-coordination-v3/README.md

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/task/models"
)

type sessionMetadataClearer interface {
	ClearSessionMetadataKeyIfStringValue(ctx context.Context, sessionID, key, expectedValue string) (bool, error)
}

func (s *Service) markTaskContractDue(ctx context.Context, sessionID string) {
	if err := s.repo.SetSessionMetadataKey(ctx, sessionID, models.SessionMetaKeyContractDue, uuid.NewString()); err != nil {
		s.logger.Warn("failed to mark the task contract as due after a context reset",
			zap.String("session_id", sessionID), zap.Error(err))
	}
}

// withDueTaskContract returns the prompt to send and the acceptance callback
// that clears the mark. The mark stays when the agent never accepts the prompt.
//
// Left alone, with the mark kept: a slash command, which must stay first in its
// prompt, and a queued message, whose stored payload hash a changed text would
// not match.
func (s *Service) withDueTaskContract(
	ctx context.Context, session *models.TaskSession, prompt string, options promptTaskOptions,
) (string, func(turnID string)) {
	accepted := options.onAccepted
	due, _ := session.Metadata[models.SessionMetaKeyContractDue].(string)
	if due == "" || options.internalContinuation || options.claimEntryID != "" ||
		options.deliveryPayloadHash != "" || strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		return prompt, accepted
	}
	sessionID := session.ID
	return s.withTaskContract(ctx, session.TaskID, prompt), func(turnID string) {
		if store, ok := s.repo.(sessionMetadataClearer); ok {
			clearCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, err := store.ClearSessionMetadataKeyIfStringValue(
				clearCtx, sessionID, models.SessionMetaKeyContractDue, due,
			); err != nil {
				s.logger.Warn("failed to clear the task contract mark",
					zap.String("session_id", sessionID), zap.Error(err))
			}
		}
		if accepted != nil {
			accepted(turnID)
		}
	}
}
