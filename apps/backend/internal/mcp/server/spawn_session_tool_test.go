package mcp

import (
	"testing"

	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpawnSessionToolDescribesEffectiveAgentProfile(t *testing.T) {
	s := newTaskModeServer(t, &testBackend{}, "task-current")

	tool, ok := s.mcpServer.ListTools()["spawn_session_kandev"]
	require.True(t, ok, "spawn_session_kandev must be registered in task mode")

	description := tool.Tool.Description
	assert.Contains(t, description, "not a native subagent")
	assert.Contains(t, description, "only when the user explicitly requests another Kandev session")
	assert.Contains(t, description, "does not create a task")
	assert.NotContains(t, description, "pair of hands")
	assert.NotContains(t, description, "parallelizable piece")
	assert.Contains(t, description, "agent_profile_id")
	assert.Contains(t, description, "distinct session")
	assert.Contains(t, description, "resolved profile takes precedence over workflow session routing")
	assert.NotContains(t, description, "workflow step may override")
	assert.Contains(t, description, "Returns {task_id, session_id, state, agent_profile_id}")

	profileProperty, ok := toolInputProperties(t, s, "spawn_session_kandev")["agent_profile_id"].(map[string]interface{})
	require.True(t, ok, "agent_profile_id input must be described")
	assert.Contains(t, profileProperty["description"], "takes precedence over workflow profiles")
	assert.Contains(t, profileProperty["description"], "target task")
}

func TestCancelStepWorkerToolIsTaskModeOnly(t *testing.T) {
	backend := &testBackend{response: map[string]interface{}{"status": "stopped"}}
	taskServer := newTaskModeServer(t, backend, "task-current")
	tool, ok := taskServer.mcpServer.ListTools()["cancel_step_worker_kandev"]
	require.True(t, ok, "worker cancellation must be registered in task mode")
	assert.Contains(t, tool.Tool.Description, "current step visit")
	assert.Contains(t, toolInputProperties(t, taskServer, "cancel_step_worker_kandev"), "worker_session_id")
	callTool(t, taskServer, "cancel_step_worker_kandev", map[string]interface{}{
		"task_id": "task-current", "worker_session_id": "worker-1",
	})
	assert.Equal(t, ws.ActionMCPCancelStepWorker, backend.lastAction)
	payload, ok := backend.lastPayload.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "task-current", payload["sender_task_id"])
	assert.Equal(t, "test-session", payload["sender_session_id"])

	configBackend := NewChannelBackendClient(newTestLogger(t))
	defer configBackend.Close()
	configServer := New(configBackend, "test-session", "test-task", 10005, newTestLogger(t), "", false, ModeConfig)
	assert.NotContains(t, configServer.mcpServer.ListTools(), "cancel_step_worker_kandev")
}
