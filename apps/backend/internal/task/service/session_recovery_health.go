// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: report a session's open recovery blocks for task health, and say
// which of them stop work now. Read-only: it never resolves a block.
//
// Connections: read by the MCP task-health handler; the rows come from
// session_recovery_blocks.
//
// Caveats: a block belongs to one conversation (generation) of a session. After
// the conversation is replaced the block stays open but no longer refuses
// prompts, so an open block alone does not mean the session is blocked.

package service

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/kandev/kandev/internal/task/models"
)

// SessionRecoveryBlockHealth is one open recovery block with its current effect.
type SessionRecoveryBlockHealth struct {
	Block *models.SessionRecoveryBlock
	// Current is true when the block belongs to the session's current
	// conversation, so handoffs are refused until it is recovered.
	Current bool
	// Stale is true when a turn completed after the block was opened. It is a
	// hint for the reader; a stale current block still refuses work.
	Stale bool
}

type sessionRecoveryHealthReader interface {
	GetCurrentHarnessSessionGeneration(context.Context, string, string) (*models.HarnessSessionGeneration, error)
	ListOpenSessionRecoveryBlocksBySession(context.Context, string) ([]*models.SessionRecoveryBlock, error)
}

// ListSessionRecoveryHealth returns every open recovery block of a session,
// oldest first. A repository without recovery blocks reports none.
func (s *Service) ListSessionRecoveryHealth(
	ctx context.Context, session *models.TaskSession,
) ([]SessionRecoveryBlockHealth, error) {
	reader, ok := s.sessions.(sessionRecoveryHealthReader)
	if !ok || session == nil {
		return nil, nil
	}
	blocks, err := reader.ListOpenSessionRecoveryBlocksBySession(ctx, session.ID)
	if err != nil || len(blocks) == 0 {
		return nil, err
	}
	incarnationID := session.QueueIncarnationID
	if incarnationID == "" {
		incarnationID = session.ID
	}
	generation := int64(0)
	current, err := reader.GetCurrentHarnessSessionGeneration(ctx, session.ID, incarnationID)
	switch {
	case err == nil && current != nil:
		generation = current.Generation
	case err == nil, errors.Is(err, models.ErrTaskSessionNotFound), errors.Is(err, sql.ErrNoRows):
	default:
		return nil, err
	}
	turns, err := s.ListTurnsBySession(ctx, session.ID)
	if err != nil {
		return nil, err
	}
	var lastCompleted time.Time
	for _, turn := range turns {
		if turn.CompletedAt != nil && turn.CompletedAt.After(lastCompleted) {
			lastCompleted = *turn.CompletedAt
		}
	}
	health := make([]SessionRecoveryBlockHealth, 0, len(blocks))
	for _, block := range blocks {
		health = append(health, SessionRecoveryBlockHealth{
			Block:   block,
			Current: block.IncarnationID == incarnationID && block.ExpectedGeneration == generation,
			Stale:   block.CreatedAt.Before(lastCompleted),
		})
	}
	return health, nil
}
