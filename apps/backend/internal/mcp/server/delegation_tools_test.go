package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestDelegationToolsAreAbsentWithoutTheCapability(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	off := NewWithProfile(backend, "s", "t", 10005, log, "", false, mcpprofile.New(mcpprofile.SurfaceKanbanTask, []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}, nil))
	for name := range off.mcpServer.ListTools() {
		require.NotContains(t, name, "delegation", "delegation tool registered while disabled: %s", name)
	}
	externalOff := NewWithProfile(backend, "", "", 10005, log, "", false, mcpprofile.New(mcpprofile.SurfaceExternal, nil, nil))
	for name := range externalOff.mcpServer.ListTools() {
		require.NotContains(t, name, "delegation", "external delegation tool registered while disabled: %s", name)
	}
}

func TestDelegationToolsRegisterOnIntendedSurfaces(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	cases := []struct {
		name    string
		profile mcpprofile.Context
		want    []string
		absent  []string
	}{
		{
			name: "external",
			profile: mcpprofile.New(mcpprofile.SurfaceExternal, []mcpprofile.Capability{
				mcpprofile.CapabilityDelegatedApprovals,
			}, nil),
			want: []string{
				"grant_delegation_kandev", "revoke_delegation_kandev", "list_delegations_kandev",
				"get_delegation_kandev", "list_delegated_decisions_kandev", "reverse_delegated_decision_kandev",
			},
			absent: []string{"answer_approval_as_delegate_kandev", "list_my_delegations_kandev"},
		},
		{
			name: "kanban",
			profile: mcpprofile.New(mcpprofile.SurfaceKanbanTask, []mcpprofile.Capability{
				mcpprofile.CapabilityUserQuestion, mcpprofile.CapabilityDelegatedApprovals,
			}, nil),
			want:   []string{"answer_approval_as_delegate_kandev", "list_my_delegations_kandev"},
			absent: []string{"grant_delegation_kandev", "reverse_delegated_decision_kandev"},
		},
		{
			name: "automation",
			profile: mcpprofile.NewAutomation().WithCapability(
				mcpprofile.CapabilityDelegatedApprovals,
			),
			want:   []string{"answer_approval_as_delegate_kandev", "list_my_delegations_kandev"},
			absent: []string{"grant_delegation_kandev"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewWithProfile(backend, "s", "t", 10005, log, "", false, tc.profile)
			tools := s.mcpServer.ListTools()
			for _, name := range tc.want {
				require.Contains(t, tools, name)
			}
			for _, name := range tc.absent {
				require.NotContains(t, tools, name)
			}
		})
	}
}

func TestDelegationToolErrorRendersStableCode(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code string
	}{
		{"grant refusal", &BackendError{Code: "delegation_grant_requires_human", Message: "human only"}, "delegation_grant_requires_human"},
		{"self approval", &BackendError{Code: "delegation_self_approval_refused", Message: "no"}, "delegation_self_approval_refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := delegationToolError(tc.err)
			require.NotNil(t, result)
			require.True(t, result.IsError)
			var payload struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			text := toolResultText(t, result)
			require.NoError(t, json.Unmarshal([]byte(text), &payload))
			require.Equal(t, tc.code, payload.Error.Code)
			require.NotEmpty(t, payload.Error.Message)
		})
	}
}

func toolResultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	for _, content := range result.Content {
		if text, ok := content.(mcp.TextContent); ok {
			return strings.TrimSpace(text.Text)
		}
	}
	t.Fatal("tool result has no text content")
	return ""
}

func TestDelegationToolsSurviveBuiltinPackageAssembly(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	profile := mcpprofile.New(mcpprofile.SurfaceKanbanTask, []mcpprofile.Capability{
		mcpprofile.CapabilityUserQuestion, mcpprofile.CapabilityDelegatedApprovals,
	}, nil)
	profile.BuiltinPackages = &mcpprofile.BuiltinManifest{
		Version:        1,
		CatalogVersion: 1,
		WorkspaceID:    "workspace",
		TaskID:         "t",
		Surface:        mcpprofile.SurfaceKanbanTask,
		Packages:       []mcpprofile.PackageID{mcpprofile.PackageCore},
		Origins:        map[mcpprofile.PackageID]string{mcpprofile.PackageCore: "required"},
	}
	s := NewWithProfile(backend, "s", "t", 10005, log, "", false, profile)
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	tools := s.mcpServer.ListTools()
	require.Contains(t, tools, "answer_approval_as_delegate_kandev")
	require.Contains(t, tools, "list_my_delegations_kandev")
}
