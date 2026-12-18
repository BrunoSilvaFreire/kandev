package handlers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/orchestrator/messagequeue"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	workflowmodels "github.com/kandev/kandev/internal/workflow/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

func seedNextStep(t *testing.T, f *sameStepMoveFixture) {
	t.Helper()
	now := time.Now().UTC()
	require.NoError(t, f.workflowRepo.CreateStep(context.Background(), &workflowmodels.WorkflowStep{
		ID: "step-next", WorkflowID: f.workflowID, Name: "Review", Position: 1, CreatedAt: now, UpdatedAt: now,
	}))
}

func seedNamedTransition(t *testing.T, f *sameStepMoveFixture) {
	t.Helper()
	step, err := f.workflowRepo.GetStep(context.Background(), f.stepID)
	require.NoError(t, err)
	step.Events.Transitions = []workflowmodels.StepTransition{{
		Name: "review", Direction: "forward", ToStepID: "step-next",
	}}
	require.NoError(t, f.workflowRepo.UpdateStep(context.Background(), step))
}

func decodeDryRunResponse(t *testing.T, response *ws.Message) moveDryRunResponse {
	t.Helper()
	require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
	var result moveDryRunResponse
	require.NoError(t, json.Unmarshal(response.Payload, &result))
	return result
}

// @covers AC-TASKS-MCPOPS-002.2
func TestHandleMoveTask_DryRunDispositions(t *testing.T) {
	t.Run("same step is no_op", func(t *testing.T) {
		fixture := newSameStepMoveFixture(t)
		response, err := fixture.handler(t, nil).handleMoveTask(context.Background(), fixture.message(t, map[string]interface{}{
			"dry_run": true,
		}))
		require.NoError(t, err)
		result := decodeDryRunResponse(t, response)
		assert.Equal(t, moveDispositionNoOp, result.Disposition)
		assert.True(t, result.DryRun)
	})

	t.Run("idle session would_apply", func(t *testing.T) {
		fixture := newSameStepMoveFixture(t, sameStepMoveSession{id: "session-idle", state: models.TaskSessionStateIdle, primary: true})
		seedNextStep(t, fixture)
		response, err := fixture.handler(t, nil).handleMoveTask(context.Background(), fixture.message(t, map[string]interface{}{
			"workflow_step_id": "step-next", "dry_run": true,
		}))
		require.NoError(t, err)
		result := decodeDryRunResponse(t, response)
		assert.Equal(t, moveDispositionWouldApply, result.Disposition)
	})

	t.Run("running session would_defer", func(t *testing.T) {
		fixture := newSameStepMoveFixture(t, sameStepMoveSession{id: "session-running", state: models.TaskSessionStateRunning, primary: true})
		seedNextStep(t, fixture)
		response, err := fixture.handler(t, nil).handleMoveTask(context.Background(), fixture.message(t, map[string]interface{}{
			"workflow_step_id": "step-next", "dry_run": true,
		}))
		require.NoError(t, err)
		result := decodeDryRunResponse(t, response)
		assert.Equal(t, moveDispositionWouldDefer, result.Disposition)
	})

	t.Run("named transition resolves and reports destination", func(t *testing.T) {
		fixture := newSameStepMoveFixture(t)
		seedNextStep(t, fixture)
		seedNamedTransition(t, fixture)
		response, err := fixture.handler(t, nil).handleMoveTask(context.Background(), fixture.message(t, map[string]interface{}{
			"transition": "review", "workflow_id": nil, "workflow_step_id": nil, "dry_run": true,
		}))
		require.NoError(t, err)
		result := decodeDryRunResponse(t, response)
		assert.Equal(t, moveDispositionWouldApply, result.Disposition)
		assert.Equal(t, "step-next", result.WorkflowStepID)
		require.Len(t, result.AvailableTransitions, 1)
		assert.Equal(t, "review", result.AvailableTransitions[0]["name"])
		assert.Equal(t, "Review", result.AvailableTransitions[0]["to_step_name"])
	})
}

// @covers AC-TASKS-MCPOPS-002.2
func TestHandleMoveTask_DryRunWritesNothing(t *testing.T) {
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-running", state: models.TaskSessionStateRunning, primary: true,
	})
	seedNextStep(t, fixture)
	ctx := context.Background()
	queue := &pendingMoveRecordingQueuer{
		recordingMessageQueuer: recordingMessageQueuer{calls: []messagequeue.QueuedMessage{{
			ID: "existing-prompt", SessionID: "session-running", TaskID: fixture.taskID, Content: "keep this prompt",
		}}},
		pendingSessionID: "session-running",
		pendingMoves: []messagequeue.PendingMove{{
			MoveID: "existing-move", TaskID: fixture.taskID, WorkflowID: fixture.workflowID,
			WorkflowStepID: "step-next", Position: 4,
		}},
	}
	beforeMessages := append([]messagequeue.QueuedMessage(nil), queue.calls...)
	beforeMoves := append([]messagequeue.PendingMove(nil), queue.pendingMoves...)
	beforeTask, err := fixture.svc.GetTask(ctx, fixture.taskID)
	require.NoError(t, err)
	beforeSession, err := fixture.repo.GetTaskSession(ctx, "session-running")
	require.NoError(t, err)
	beforeTransitions := transitionCount(t, fixture.db, fixture.taskID)
	eventCount := 0
	subscription, err := fixture.eventBus.Subscribe(">", func(context.Context, *bus.Event) error {
		eventCount++
		return nil
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = subscription.Unsubscribe() })

	response, err := fixture.handler(t, queue).handleMoveTask(ctx, fixture.message(t, map[string]interface{}{
		"workflow_step_id": "step-next", "dry_run": true,
	}))
	require.NoError(t, err)
	result := decodeDryRunResponse(t, response)
	assert.Equal(t, moveDispositionWouldDefer, result.Disposition)

	afterTask, err := fixture.svc.GetTask(ctx, fixture.taskID)
	require.NoError(t, err)
	afterSession, err := fixture.repo.GetTaskSession(ctx, "session-running")
	require.NoError(t, err)
	assert.Equal(t, beforeTask, afterTask)
	assert.Equal(t, beforeSession, afterSession)
	assert.Equal(t, beforeMessages, queue.calls)
	assert.Equal(t, beforeMoves, queue.pendingMoves)
	assert.Equal(t, beforeTransitions, transitionCount(t, fixture.db, fixture.taskID))
	assert.Zero(t, eventCount)
}

// @covers AC-TASKS-MCPOPS-002.2
func TestHandleMoveTask_DryRunGateAdvisory(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	seedNextStep(t, fixture)
	ctx := context.Background()
	_, err := fixture.svc.SetTaskCompletionCriteria(ctx, fixture.taskID, service.SetTaskCompletionCriteriaRequest{
		ExpectedRevision: 0,
		Criteria: []models.TaskCompletionCriterion{{
			ID: "criterion-1", Description: "Required checks pass",
		}},
	})
	require.NoError(t, err)

	response, err := fixture.handler(t, nil).handleMoveTask(ctx, fixture.message(t, map[string]interface{}{
		"workflow_step_id": "step-next", "dry_run": true,
	}))
	require.NoError(t, err)
	result := decodeDryRunResponse(t, response)
	assert.Equal(t, moveDispositionWouldApply, result.Disposition)
	require.NotNil(t, result.GateAdvisory)
	assert.Equal(t, true, result.GateAdvisory["advisory"])
	assert.Equal(t, true, result.GateAdvisory["blocked"])
	assert.Contains(t, result.GateAdvisory, "note")
}

// @covers AC-TASKS-MCPOPS-002.1
func TestHandleListTaskTransitions(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	seedNextStep(t, fixture)
	seedNamedTransition(t, fixture)
	ctx := context.Background()
	_, err := fixture.svc.SetTaskCompletionCriteria(ctx, fixture.taskID, service.SetTaskCompletionCriteriaRequest{
		ExpectedRevision: 0,
		Criteria: []models.TaskCompletionCriterion{{
			ID: "criterion-1", Description: "Required checks pass",
		}},
	})
	require.NoError(t, err)

	response, err := fixture.handler(t, nil).handleListTaskTransitions(ctx, makeWSMessage(t, ws.ActionMCPListTaskTransitions, map[string]interface{}{
		"task_id": fixture.taskID,
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
	var result taskTransitionsResponse
	require.NoError(t, json.Unmarshal(response.Payload, &result))
	assert.Equal(t, fixture.stepID, result.CurrentStepID)
	assert.Equal(t, "Work", result.CurrentStep)
	require.Len(t, result.Transitions, 1)
	assert.Equal(t, "review", result.Transitions[0]["name"])
	assert.Equal(t, "forward", result.Transitions[0]["direction"])
	assert.Equal(t, "step-next", result.Transitions[0]["to_step_id"])
	assert.Equal(t, "Review", result.Transitions[0]["to_step_name"])
	require.NotNil(t, result.Gate)
	assert.Equal(t, true, result.Gate["blocked"])
	require.Len(t, result.Gate["blockers"].([]interface{}), 1)
}

// @covers AC-TASKS-MCPOPS-002.1
func TestHandleListTaskTransitions_RequiresTaskID(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	response, err := fixture.handler(t, nil).handleListTaskTransitions(context.Background(), makeWSMessage(t, ws.ActionMCPListTaskTransitions, map[string]interface{}{}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}

// A named transition to a manual step that carries its own instructions must
// still apply: the transition's options are the workflow's definition and do not
// apply to a manual target, so they are dropped rather than rejecting the move.
// Regression for the Role Pipeline "pass" transition (Review -> Done).
func TestHandleMoveTask_NamedTransitionToManualStepDropsOwnOptions(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	seedNextStep(t, fixture)
	ctx := context.Background()

	step, err := fixture.workflowRepo.GetStep(ctx, fixture.stepID)
	require.NoError(t, err)
	step.Events.Transitions = []workflowmodels.StepTransition{{
		Name: "review", Direction: "forward", ToStepID: "step-next",
		Instructions: "handoff to a manual step",
	}}
	require.NoError(t, fixture.workflowRepo.UpdateStep(ctx, step))

	response, err := fixture.handler(t, nil).handleMoveTask(ctx, fixture.message(t, map[string]interface{}{
		"transition": "review", "workflow_id": nil, "workflow_step_id": nil,
	}))
	require.NoError(t, err)
	result := decodeMoveTaskResponse(t, response)
	assert.Equal(t, moveDispositionApplied, result.Disposition)
	assert.Equal(t, "step-next", result.Task.WorkflowStepID)
}
