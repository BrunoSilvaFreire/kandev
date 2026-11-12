package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	ws "github.com/kandev/kandev/pkg/websocket"
)

func seedBulkTasks(t *testing.T, f *sameStepMoveFixture, ids ...string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, id := range ids {
		require.NoError(t, f.repo.CreateTask(ctx, &models.Task{
			ID: id, WorkspaceID: f.workspaceID, WorkflowID: f.workflowID, WorkflowStepID: f.stepID,
			Title: id, State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
		}))
	}
}

func decodeBulkResponse(t *testing.T, response *ws.Message) bulkTaskOperationResponse {
	t.Helper()
	require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
	var result bulkTaskOperationResponse
	require.NoError(t, json.Unmarshal(response.Payload, &result))
	return result
}

// @covers AC-TASKS-MCPOPS-003.1, AC-TASKS-MCPOPS-003.2
func TestHandleBulkTaskOperation_MixedSuccessAndRefusal(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	seedNextStep(t, fixture)
	seedBulkTasks(t, fixture, "task-b")
	require.NoError(t, fixture.repo.ArchiveTask(context.Background(), "task-b"))

	response, err := fixture.handler(t, nil).handleBulkTaskOperation(context.Background(), makeWSMessage(t, ws.ActionMCPBulkTaskOperation, map[string]interface{}{
		"operation":        "move",
		"task_ids":         []string{fixture.taskID, "task-b"},
		"workflow_id":      fixture.workflowID,
		"workflow_step_id": "step-next",
	}))
	require.NoError(t, err)
	result := decodeBulkResponse(t, response)
	require.Len(t, result.Results, 2)
	assert.True(t, result.Results[0].OK, "first task should move")
	assert.False(t, result.Results[1].OK, "archived task should be refused")
	assert.Equal(t, fixture.taskID, result.Results[0].TaskID)
	assert.Equal(t, "task-b", result.Results[1].TaskID)
	assert.NotEmpty(t, result.Results[0].Result, "successful task carries its single-call response")
	assert.NotEmpty(t, result.Results[1].Error, "refused task carries its single-call error envelope")
	assert.Equal(t, 1, result.Succeeded)
	assert.Equal(t, 1, result.Failed)

	moved, err := fixture.svc.GetTask(context.Background(), fixture.taskID)
	require.NoError(t, err)
	assert.Equal(t, "step-next", moved.WorkflowStepID)
}

// @covers AC-TASKS-MCPOPS-003.1
func TestHandleBulkTaskOperation_Archive(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	response, err := fixture.handler(t, nil).handleBulkTaskOperation(context.Background(), makeWSMessage(t, ws.ActionMCPBulkTaskOperation, map[string]interface{}{
		"operation": "archive",
		"task_ids":  []string{fixture.taskID},
	}))
	require.NoError(t, err)
	result := decodeBulkResponse(t, response)
	require.Len(t, result.Results, 1)
	assert.True(t, result.Results[0].OK)
	task, err := fixture.svc.GetTask(context.Background(), fixture.taskID)
	require.NoError(t, err)
	require.NotNil(t, task.ArchivedAt)
}

// @covers AC-TASKS-MCPOPS-003.1
func TestHandleBulkTaskOperation_RejectsOverLimit(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	ids := make([]string, 51)
	for index := range ids {
		ids[index] = fmt.Sprintf("task-%d", index)
	}
	response, err := fixture.handler(t, nil).handleBulkTaskOperation(context.Background(), makeWSMessage(t, ws.ActionMCPBulkTaskOperation, map[string]interface{}{
		"operation": "archive", "task_ids": ids,
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}

// @covers AC-TASKS-MCPOPS-003.1
func TestHandleBulkTaskOperation_RejectsDuplicates(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	response, err := fixture.handler(t, nil).handleBulkTaskOperation(context.Background(), makeWSMessage(t, ws.ActionMCPBulkTaskOperation, map[string]interface{}{
		"operation": "archive", "task_ids": []string{fixture.taskID, fixture.taskID},
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}

// @covers AC-TASKS-MCPOPS-003.1
func TestHandleBulkTaskOperation_RejectsUnknownOperation(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	response, err := fixture.handler(t, nil).handleBulkTaskOperation(context.Background(), makeWSMessage(t, ws.ActionMCPBulkTaskOperation, map[string]interface{}{
		"operation": "delete", "task_ids": []string{fixture.taskID},
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}
