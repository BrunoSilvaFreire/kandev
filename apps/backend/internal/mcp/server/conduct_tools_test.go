package mcp

import (
	"testing"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/stretchr/testify/require"
)

func TestGitHookBypassWaiverToolOnlyOnExternalSurface(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	external := NewWithProfile(backend, "", "", 10005, log, "", false, mcpprofile.New(mcpprofile.SurfaceExternal, nil, nil))
	require.Contains(t, external.mcpServer.ListTools(), "write_git_hook_bypass_waiver_kandev")

	for _, surface := range []mcpprofile.Context{
		mcpprofile.New(mcpprofile.SurfaceKanbanTask, []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}, nil),
		mcpprofile.New(mcpprofile.SurfaceOfficeTask, []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}, nil),
		mcpprofile.NewAutomation(),
		mcpprofile.NewCoordinator(),
	} {
		srv := NewWithProfile(backend, "s", "t", 10005, log, "", false, surface)
		require.NotContains(t, srv.mcpServer.ListTools(), "write_git_hook_bypass_waiver_kandev")
	}
}
