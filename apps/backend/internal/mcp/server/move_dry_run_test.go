package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ws "github.com/kandev/kandev/pkg/websocket"
)

// TestMoveTaskHandler_ForwardsDryRun pins B1: a preview request must carry
// dry_run to the backend instead of performing the real move.
func TestMoveTaskHandler_ForwardsDryRun(t *testing.T) {
	backend := &testBackend{}
	s := newTaskModeServer(t, backend, "task-current")

	result := callTool(t, s, "move_task_kandev", map[string]interface{}{
		"task_id":          "task-current",
		"workflow_id":      "wf-1",
		"workflow_step_id": "step-2",
		"dry_run":          true,
	})
	require.False(t, result.IsError)
	assert.Equal(t, ws.ActionMCPMoveTask, backend.lastAction)
	payload, ok := backend.lastPayload.(map[string]interface{})
	require.True(t, ok, "move payload should be a map")
	assert.Equal(t, true, payload["dry_run"])
}

// TestMoveTaskHandler_OmitsDryRunWhenNotRequested keeps the payload unchanged
// for a real move.
func TestMoveTaskHandler_OmitsDryRunWhenNotRequested(t *testing.T) {
	backend := &testBackend{}
	s := newTaskModeServer(t, backend, "task-current")

	result := callTool(t, s, "move_task_kandev", map[string]interface{}{
		"task_id":          "task-current",
		"workflow_id":      "wf-1",
		"workflow_step_id": "step-2",
	})
	require.False(t, result.IsError)
	payload, ok := backend.lastPayload.(map[string]interface{})
	require.True(t, ok)
	_, present := payload["dry_run"]
	assert.False(t, present)
}
