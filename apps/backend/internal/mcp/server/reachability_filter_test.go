package mcp

import (
	"testing"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListRepositoriesReachableOnTaskSurface pins AC-TASKS-MCPOPS-001.1: a task
// agent can list the repositories of its workspace, while configuration,
// external, and automation keep the tool they had before the move.
func TestListRepositoriesReachableOnTaskSurface(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	surfaces := map[string]mcpprofile.Context{
		"kanban":        mcpprofile.New(mcpprofile.SurfaceKanbanTask, nil, nil),
		"configuration": mcpprofile.New(mcpprofile.SurfaceConfiguration, nil, nil),
		"external":      mcpprofile.New(mcpprofile.SurfaceExternal, nil, nil),
		"automation":    mcpprofile.NewAutomation(),
	}
	for name, profile := range surfaces {
		t.Run(name, func(t *testing.T) {
			s := NewWithProfile(backend, "session", "task", 10005, log, "", false, profile)
			assert.Contains(t, getRegisteredToolNames(s), "list_repositories_kandev")
		})
	}
}

// TestListRepositoriesNotOnOfficeSurface guards the reachability change: the
// office surface never had the tool and must not gain it.
func TestListRepositoriesNotOnOfficeSurface(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	profile := mcpprofile.New(mcpprofile.SurfaceOfficeTask, []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}, nil)
	s := NewWithProfile(backend, "session", "task", 10005, log, "", false, profile)
	assert.NotContains(t, getRegisteredToolNames(s), "list_repositories_kandev")
}

func TestListTasksToolExposesStateAndStepFilters(t *testing.T) {
	s := newTaskModeServer(t, &testBackend{}, "task-current")
	props := toolInputProperties(t, s, "list_tasks_kandev")
	require.Contains(t, props, "state")
	require.Contains(t, props, "workflow_step_id")
}

func TestFilterTaskListResult_ByState(t *testing.T) {
	result := taskListResult(
		map[string]interface{}{"state": "in_progress", "workflow_step_id": "step-a"},
		map[string]interface{}{"state": "done", "workflow_step_id": "step-b"},
	)
	filterTaskListResult(result, "in_progress", "", "")
	tasks := result["tasks"].([]interface{})
	require.Len(t, tasks, 1)
	assert.Equal(t, 1, result["total"])
	assert.Equal(t, "in_progress", asString(tasks[0].(map[string]interface{})["state"]))
}

func TestFilterTaskListResult_ByWorkflowStep(t *testing.T) {
	result := taskListResult(
		map[string]interface{}{"state": "in_progress", "workflow_step_id": "step-a"},
		map[string]interface{}{"state": "in_progress", "workflow_step_id": "step-b"},
	)
	filterTaskListResult(result, "", "step-b", "")
	tasks := result["tasks"].([]interface{})
	require.Len(t, tasks, 1)
	assert.Equal(t, "step-b", asString(tasks[0].(map[string]interface{})["workflow_step_id"]))
}

func TestFilterTaskListResult_CombinedFilters(t *testing.T) {
	result := taskListResult(
		map[string]interface{}{"state": "done", "workflow_step_id": "step-a"},
		map[string]interface{}{"state": "in_progress", "workflow_step_id": "step-a"},
	)
	filterTaskListResult(result, "done", "step-a", "")
	assert.Len(t, result["tasks"].([]interface{}), 1)
}

func TestFilterTaskListResult_ByQuery(t *testing.T) {
	result := taskListResult(
		map[string]interface{}{"title": "Force human workflow moves past stale coordinators", "description": "fix coordinator conflict", "identifier": "KAN-1"},
		map[string]interface{}{"title": "Add Kandev sessions as an agents search source", "description": "harness recall parser", "identifier": "KAN-2"},
	)
	filterTaskListResult(result, "", "", "COORDINATOR")
	tasks := result["tasks"].([]interface{})
	require.Len(t, tasks, 1)
	assert.Equal(t, "KAN-1", asString(tasks[0].(map[string]interface{})["identifier"]))
}

func TestFilterTaskListResult_NoFilterKeepsEverything(t *testing.T) {
	result := taskListResult(map[string]interface{}{"state": "done"})
	filterTaskListResult(result, "", "", "")
	assert.Len(t, result["tasks"].([]interface{}), 1)
	assert.Equal(t, 1, result["total"])
}

func taskListResult(tasks ...map[string]interface{}) map[string]interface{} {
	entries := make([]interface{}, 0, len(tasks))
	for _, task := range tasks {
		entries = append(entries, task)
	}
	return map[string]interface{}{"tasks": entries, "total": len(entries)}
}
