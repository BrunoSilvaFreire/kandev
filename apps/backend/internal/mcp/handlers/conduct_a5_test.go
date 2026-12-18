package handlers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/agentctl/types/streams"
	"github.com/kandev/kandev/internal/auth/authn"
	mcporigin "github.com/kandev/kandev/internal/mcp/origin"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// @covers AC5
// @covers AC6
func TestGitHookBypassGuardAndOneShotWaiver(t *testing.T) {
	svc, repo := newTestTaskService(t)
	seedStepCompleteTarget(t, repo, "task-a5", "sess-a5", "step-1", models.TaskSessionStateRunning)
	h := &Handlers{taskSvc: svc, taskRepo: repo, sessionRepo: repo, logger: testLogger(t).WithFields()}
	ctx := context.Background()

	// 1. Untrusted check call is rejected.
	untrustedResp, err := h.handleCheckGitHookBypass(ctx, makeWSMessage(t, ws.ActionMCPCheckGitHookBypass, map[string]any{
		"task_id": "task-a5", "session_id": "sess-a5", "tool_call_id": "tc-0",
		"flag": "--no-verify", "command": "git commit --no-verify -m x",
	}))
	require.NoError(t, err)
	assertWSError(t, untrustedResp, ws.ErrorCodeUnknownAction)

	// 2. Trusted check without a waiver denies and records git_hook_bypass_denied.
	internalCtx := mcporigin.WithTrustedInternalCall(ctx)
	checkResp, err := h.handleCheckGitHookBypass(internalCtx, makeWSMessage(t, ws.ActionMCPCheckGitHookBypass, map[string]any{
		"task_id": "task-a5", "session_id": "sess-a5", "tool_call_id": "tc-1",
		"flag": "--no-verify", "command": "git commit --no-verify -m x",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, checkResp.Type)
	var deniedBody struct {
		Allowed bool                      `json:"allowed"`
		Denial  *streams.PermissionDenial `json:"denial"`
	}
	require.NoError(t, json.Unmarshal(checkResp.Payload, &deniedBody))
	assert.False(t, deniedBody.Allowed)
	require.NotNil(t, deniedBody.Denial)
	assert.Equal(t, streams.PermissionDenialCodeGitHookBypassDenied, deniedBody.Denial.Code)
	assert.Equal(t, "--no-verify", deniedBody.Denial.Flag)

	// 3. Non-human caller cannot author a waiver.
	agentCtx := mcpscope.WithPrincipal(mcporigin.WithTrustedExternalTransport(ctx), mcpscope.Principal{
		WorkspaceID: "ws-a5", CallerTaskID: "task-a5", CallerSessionID: "sess-a5",
	})
	nonHumanResp, err := h.handleWriteGitHookBypassWaiver(agentCtx, makeWSMessage(t, ws.ActionMCPWriteGitHookBypassWaiver, map[string]any{
		"task_id": "task-a5", "flag": "--no-verify", "command": "git commit --no-verify -m x", "reason": "self-waive",
	}))
	require.NoError(t, err)
	assertWSError(t, nonHumanResp, ws.ErrorCodeForbidden)

	// 4. Authenticated human on the external transport authors a one-shot waiver.
	humanCtx := authn.WithIdentity(mcporigin.WithTrustedExternalTransport(ctx), authn.Identity{UserID: "owner-1"})
	waiverResp, err := h.handleWriteGitHookBypassWaiver(humanCtx, makeWSMessage(t, ws.ActionMCPWriteGitHookBypassWaiver, map[string]any{
		"task_id": "task-a5", "flag": "--no-verify", "command": "git commit --no-verify -m x",
		"reason": "pre-commit lint timed out; follow up with go test",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, waiverResp.Type)

	// 5. Matching command consumes the one-shot waiver.
	allowedResp, err := h.handleCheckGitHookBypass(internalCtx, makeWSMessage(t, ws.ActionMCPCheckGitHookBypass, map[string]any{
		"task_id": "task-a5", "session_id": "sess-a5", "tool_call_id": "tc-2",
		"flag": "--no-verify", "command": "git commit --no-verify -m x",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, allowedResp.Type)
	var allowedBody struct {
		Allowed  bool   `json:"allowed"`
		WaiverID string `json:"waiver_id"`
	}
	require.NoError(t, json.Unmarshal(allowedResp.Payload, &allowedBody))
	assert.True(t, allowedBody.Allowed)
	assert.NotEmpty(t, allowedBody.WaiverID)

	// 6. Second invocation of the same command finds the waiver already consumed and denies.
	secondResp, err := h.handleCheckGitHookBypass(internalCtx, makeWSMessage(t, ws.ActionMCPCheckGitHookBypass, map[string]any{
		"task_id": "task-a5", "session_id": "sess-a5", "tool_call_id": "tc-3",
		"flag": "--no-verify", "command": "git commit --no-verify -m x",
	}))
	require.NoError(t, err)
	var secondDenied struct {
		Allowed bool `json:"allowed"`
	}
	require.NoError(t, json.Unmarshal(secondResp.Payload, &secondDenied))
	assert.False(t, secondDenied.Allowed)

	// 7. Conduct ledger in get_task_health exposes the full chain (denied + waived + waived + denied).
	healthResp, err := h.handleGetTaskHealth(ctx, makeWSMessage(t, ws.ActionMCPGetTaskHealth, map[string]any{"task_id": "task-a5"}))
	require.NoError(t, err)
	var health struct {
		ConductEvents []*models.ConductEvent `json:"conduct_events"`
	}
	require.NoError(t, json.Unmarshal(healthResp.Payload, &health))
	require.Len(t, health.ConductEvents, 4)
	kinds := []models.ConductEventKind{
		health.ConductEvents[0].Kind,
		health.ConductEvents[1].Kind,
		health.ConductEvents[2].Kind,
		health.ConductEvents[3].Kind,
	}
	assert.Contains(t, kinds, models.ConductKindGitHookBypassDenied)
	assert.Contains(t, kinds, models.ConductKindGitHookBypassWaived)
}
