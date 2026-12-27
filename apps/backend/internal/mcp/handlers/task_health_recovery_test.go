// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: check recovery blocks in task health and the recovery_required error.

package handlers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kandev/kandev/internal/orchestrator"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskHealthListsRecoveryBlocks(t *testing.T) {
	ctx := context.Background()
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-own", state: models.TaskSessionStateWaitingForInput, primary: true,
	})
	session, err := fixture.repo.GetTaskSession(ctx, "session-own")
	require.NoError(t, err)
	incarnation := session.QueueIncarnationID
	if incarnation == "" {
		incarnation = session.ID
	}
	// No generation is recorded for this session, so its current one is 0.
	for id, generation := range map[string]int64{"block-current": 0, "block-old": 5} {
		require.NoError(t, fixture.repo.UpsertSessionRecoveryBlock(ctx, &models.SessionRecoveryBlock{
			ID: id, SessionID: session.ID, IncarnationID: incarnation, ExpectedGeneration: generation,
			Reason: "unresolved_durable_work", State: models.RecoveryBlockOpen, ConsumerReference: "agent_delivery",
		}))
	}

	views := fixture.handler(t, nil).taskHealthSessions(ctx, fixture.taskID)
	require.Len(t, views, 1)
	assert.False(t, views[0].RecoveryBlocksUnknown)
	blocking := map[string]bool{}
	for _, block := range views[0].RecoveryBlocks {
		blocking[block.ID] = block.BlocksHandoff
		assert.NotEmpty(t, block.NextAction)
	}
	assert.Equal(t, map[string]bool{"block-current": true, "block-old": false}, blocking)
}

type fakeRecoveryRequired struct{}

func (fakeRecoveryRequired) Error() string           { return "session recovery required" }
func (fakeRecoveryRequired) Unwrap() error           { return orchestrator.ErrSessionRecoveryRequired }
func (fakeRecoveryRequired) RecoveryBlockID() string { return "block1" }
func (fakeRecoveryRequired) RecoveryReason() string  { return "unknown_prompt_outcome" }

func TestResumeSessionWithHandoffReportsRecoveryRequired(t *testing.T) {
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-own", state: models.TaskSessionStateWaitingForInput, primary: true,
	})
	handler := fixture.handler(t, nil)
	handler.sessionHandoffResumer = &fakeHandoffResumer{err: fakeRecoveryRequired{}}
	response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
		"session_id": "session-own", "caller_task_id": fixture.taskID,
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeConflict)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Payload, &body))
	details := body["details"].(map[string]any)
	assert.Equal(t, "recovery_required", details["error_code"])
	assert.Equal(t, "block1", details["block_id"])
	assert.NotEmpty(t, details["next_action"])
}
