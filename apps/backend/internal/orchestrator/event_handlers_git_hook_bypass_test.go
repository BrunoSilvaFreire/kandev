package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/orchestrator/watcher"
	"github.com/kandev/kandev/internal/task/models"
)

func TestRecordObservedGitHookBypassIsIdempotentAndPreservesWaiver(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	seedSession(t, repo, "task-a5-orch", "sess-a5-orch", "")
	svc := createTestServiceWithScheduler(repo, newMockStepGetter(), newMockTaskRepo(), nil)

	data := watcher.PermissionRequestData{
		TaskID:        "task-a5-orch",
		TaskSessionID: "sess-a5-orch",
		ToolCallID:    "tc-1",
		ActionType:    "execute",
		Title:         "Run git commit --no-verify -m x",
		ActionDetails: map[string]any{
			"raw_input": map[string]any{"command": "git commit --no-verify -m x"},
		},
	}

	svc.recordObservedGitHookBypass(ctx, data)
	svc.recordObservedGitHookBypass(ctx, data)

	events, err := repo.ListConductEvents(ctx, "task-a5-orch", 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, models.ConductKindGitHookBypassDenied, events[0].Kind)

	// If a waived record already exists for (session_id, tool_call_id), a
	// subsequent PermissionRequestReceived observation must not overwrite it.
	waivedData := data
	waivedData.ToolCallID = "tc-waived"
	inserted, err := repo.AppendConductEventIfAbsent(ctx, &models.ConductEvent{
		ID:        models.HookBypassConductEventID("sess-a5-orch", "tc-waived"),
		TaskID:    "task-a5-orch",
		SessionID: "sess-a5-orch",
		Rule:      models.ConductRuleHookBypass,
		Kind:      models.ConductKindGitHookBypassWaived,
		Actor:     "sess-a5-orch",
		Detail:    "waived",
	})
	require.NoError(t, err)
	require.True(t, inserted)

	svc.recordObservedGitHookBypass(ctx, waivedData)

	events, err = repo.ListConductEvents(ctx, "task-a5-orch", 10)
	require.NoError(t, err)
	require.Len(t, events, 2)
	assert.Equal(t, models.ConductKindGitHookBypassWaived, events[0].Kind)
}
