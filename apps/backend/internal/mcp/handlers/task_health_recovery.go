// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: show open session recovery blocks in task health, and describe the
// recovery_required refusal of a handoff.
//
// Connections: used by task_health.go; data from
// service.ListSessionRecoveryHealth.
//
// Caveats: only a block with blocks_handoff=true needs action before a handoff.

package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	"go.uber.org/zap"
)

const recoveryRequiredCode = "recovery_required"

type taskHealthRecoveryBlock struct {
	ID         string `json:"id"`
	Reason     string `json:"reason"`
	AgeSeconds int64  `json:"age_seconds"`
	// BlocksHandoff is false for a block left by an earlier conversation.
	BlocksHandoff bool `json:"blocks_handoff"`
	// Stale means a turn completed after the block was opened.
	Stale      bool   `json:"stale"`
	NextAction string `json:"next_action"`
}

// addRecoveryBlocks fills the session's open recovery blocks. A failed lookup is
// marked on the view instead of failing the whole health response.
func (h *Handlers) addRecoveryBlocks(ctx context.Context, session *models.TaskSession, view *taskHealthSession) {
	blocks, err := h.taskSvc.ListSessionRecoveryHealth(ctx, session)
	if err != nil {
		h.logger.Warn("task health: failed to list recovery blocks",
			zap.String("session_id", session.ID), zap.Error(err))
		view.RecoveryBlocksUnknown = true
		return
	}
	for _, item := range blocks {
		nextAction := "none: left by an earlier conversation, it does not block work"
		if item.Current {
			nextAction = recoveryNextAction(item.Block.Reason)
		}
		view.RecoveryBlocks = append(view.RecoveryBlocks, taskHealthRecoveryBlock{
			ID:            item.Block.ID,
			Reason:        item.Block.Reason,
			AgeSeconds:    int64(time.Since(item.Block.CreatedAt).Seconds()),
			BlocksHandoff: item.Current,
			Stale:         item.Stale,
			NextAction:    nextAction,
		})
	}
}

func recoveryNextAction(reason string) string {
	switch reason {
	case "unknown_prompt_outcome":
		return "check whether the interrupted prompt's work happened, then resume or start fresh from the session's recovery panel"
	case "unresolved_durable_work":
		return "reconcile the unfinished delivery from the session's recovery panel"
	default:
		return "recover the session from its recovery panel"
	}
}

// recoveryRequiredDetails describes a refused handoff to the calling agent.
func recoveryRequiredDetails(err error) map[string]interface{} {
	details := map[string]interface{}{"error_code": recoveryRequiredCode}
	var block interface {
		RecoveryBlockID() string
		RecoveryReason() string
	}
	if errors.As(err, &block) {
		details["block_id"] = block.RecoveryBlockID()
		details["reason"] = block.RecoveryReason()
		details["next_action"] = recoveryNextAction(block.RecoveryReason())
	}
	return details
}
