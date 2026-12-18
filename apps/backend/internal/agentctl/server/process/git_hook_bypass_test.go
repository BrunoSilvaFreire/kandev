package process

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/agentctl/server/adapter"
	"github.com/kandev/kandev/internal/agentctl/server/config"
	"github.com/kandev/kandev/internal/agentctl/types/streams"
	"github.com/stretchr/testify/require"
)

func newBypassGuardTestManager(t *testing.T, autoApprove bool) *Manager {
	t.Helper()
	return &Manager{
		cfg: &config.InstanceConfig{
			TaskID:                 "task-a5",
			SessionID:              "sess-a5",
			AutoApprovePermissions: autoApprove,
		},
		logger:             newTestLogger(t),
		updatesCh:          make(chan adapter.AgentEvent, 4),
		pendingPermissions: make(map[string]*PendingPermission),
	}
}

func bypassPermissionReq(command string) *adapter.PermissionRequest {
	return &adapter.PermissionRequest{
		SessionID:  "sess-a5",
		ToolCallID: "tc-a5",
		PendingID:  "pending-a5",
		Title:      "Run command",
		ActionType: string(streams.ActionTypeCommand),
		ActionDetails: map[string]any{
			"command": command,
		},
		Options: []adapter.PermissionOption{
			{OptionID: "allow-once", Name: "Allow once", Kind: streams.PermissionOptionKindAllowOnce},
			{OptionID: "reject-once", Name: "Reject", Kind: streams.PermissionOptionKindRejectOnce},
		},
	}
}

func runAutoApprovePermission(t *testing.T, m *Manager, req *adapter.PermissionRequest) *adapter.PermissionResponse {
	t.Helper()
	type result struct {
		resp *adapter.PermissionResponse
		err  error
	}
	done := make(chan result, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		resp, err := m.handlePermissionRequest(ctx, req)
		done <- result{resp, err}
	}()

	select {
	case event := <-m.updatesCh:
		require.Equal(t, adapter.EventTypePermissionRequest, event.Type)
		_, err := m.ResolvePermission(event.RequestID, event.PendingID, "allow-once")
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto-approval permission event")
	}

	select {
	case res := <-done:
		require.NoError(t, res.err)
		return res.resp
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for permission response")
		return nil
	}
}

func TestHandlePermissionRequest_DeniesGitHookBypassBeforeAutoApprove(t *testing.T) {
	m := newBypassGuardTestManager(t, true)
	var called atomic.Int32
	m.SetGitHookBypassChecker(func(_ context.Context, req GitHookBypassCheckRequest) (GitHookBypassCheckResponse, error) {
		called.Add(1)
		require.Equal(t, "task-a5", req.TaskID)
		require.Equal(t, "sess-a5", req.SessionID)
		require.Equal(t, "--no-verify", req.Flag)
		return GitHookBypassCheckResponse{
			Allowed: false,
			Denial:  &streams.PermissionDenial{Code: streams.PermissionDenialCodeGitHookBypassDenied, Flag: "--no-verify"},
		}, nil
	})

	resp, err := m.handlePermissionRequest(t.Context(), bypassPermissionReq("git commit --no-verify -m x"))
	require.NoError(t, err)
	require.Equal(t, int32(1), called.Load())
	require.True(t, resp.Cancelled)
	require.Empty(t, resp.OptionID)
	require.NotNil(t, resp.Denial)
	require.Equal(t, streams.PermissionDenialCodeGitHookBypassDenied, resp.Denial.Code)
	require.Equal(t, "--no-verify", resp.Denial.Flag)
	require.Empty(t, m.updatesCh, "refused bypass must not enter auto-approve or pending notification flow")
}

func TestHandlePermissionRequest_FailsClosedWhenBypassCheckerUnset(t *testing.T) {
	m := newBypassGuardTestManager(t, true)

	resp, err := m.handlePermissionRequest(t.Context(), bypassPermissionReq("git commit --no-gpg-sign -m x"))
	require.NoError(t, err)
	require.True(t, resp.Cancelled)
	require.NotNil(t, resp.Denial)
	require.Equal(t, streams.PermissionDenialCodeGitHookBypassDenied, resp.Denial.Code)
	require.Equal(t, "--no-gpg-sign", resp.Denial.Flag)
}

func TestHandlePermissionRequest_PermitsGitHookBypassWithWaiver(t *testing.T) {
	m := newBypassGuardTestManager(t, true)
	m.SetGitHookBypassChecker(func(_ context.Context, req GitHookBypassCheckRequest) (GitHookBypassCheckResponse, error) {
		require.Equal(t, "--no-verify", req.Flag)
		return GitHookBypassCheckResponse{Allowed: true, WaiverID: "waiver-1"}, nil
	})

	resp := runAutoApprovePermission(t, m, bypassPermissionReq("git commit --no-verify -m x"))
	require.False(t, resp.Cancelled)
	require.Nil(t, resp.Denial)
	require.Equal(t, "allow-once", resp.OptionID)
}

func TestHandlePermissionRequest_NormalGitCommitUnaffected(t *testing.T) {
	m := newBypassGuardTestManager(t, true)
	var called atomic.Int32
	m.SetGitHookBypassChecker(func(_ context.Context, _ GitHookBypassCheckRequest) (GitHookBypassCheckResponse, error) {
		called.Add(1)
		return GitHookBypassCheckResponse{}, nil
	})

	resp := runAutoApprovePermission(t, m, bypassPermissionReq("git commit -m 'normal'"))
	require.Zero(t, called.Load())
	require.False(t, resp.Cancelled)
	require.Nil(t, resp.Denial)
	require.Equal(t, "allow-once", resp.OptionID)
}
