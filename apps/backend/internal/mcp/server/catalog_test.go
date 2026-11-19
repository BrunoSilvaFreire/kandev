package mcp

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"testing"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/stretchr/testify/require"
)

// updateCatalog rewrites docs/public/mcp-tool-catalog.json from the current
// registrations: `go test ./internal/mcp/server -run TestMCPToolCatalog -update`.
var updateCatalog = flag.Bool("update", false, "rewrite the checked-in MCP tool catalog")

// catalogEntry is one tool on one surface. The catalog is generated from the
// registrations and guarded by TestMCPToolCatalog, so it cannot silently drift.
type catalogEntry struct {
	Surface     string          `json:"surface"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// catalogProfiles lists every surface the backend can serve, including the
// additive capability groups that expose extra tools on the kanban surface.
// The label is the surface identity recorded in the catalog.
func catalogProfiles() []struct {
	label   string
	profile mcpprofile.Context
} {
	userQuestion := []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}
	kanban := func(extra ...mcpprofile.Capability) mcpprofile.Context {
		return mcpprofile.New(mcpprofile.SurfaceKanbanTask, append(userQuestion, extra...), nil)
	}
	return []struct {
		label   string
		profile mcpprofile.Context
	}{
		{"kanban-task", kanban()},
		{"kanban-task+parent-question", kanban(mcpprofile.CapabilityParentQuestion)},
		{"kanban-task+task-title", kanban(mcpprofile.CapabilityTaskTitle)},
		{"kanban-task+canvas-authoring", kanban(mcpprofile.CapabilityCanvas)},
		{"kanban-task+delegated-approvals", kanban(mcpprofile.CapabilityDelegatedApprovals)},
		{"kanban-task+github", mcpprofile.New(mcpprofile.SurfaceKanbanTask, userQuestion, []string{"github"})},
		{"kanban-task+gitlab", mcpprofile.New(mcpprofile.SurfaceKanbanTask, userQuestion, []string{"gitlab"})},
		{"office-task", mcpprofile.New(mcpprofile.SurfaceOfficeTask, userQuestion, nil)},
		{"office-task+delegated-approvals", mcpprofile.New(mcpprofile.SurfaceOfficeTask, append(userQuestion, mcpprofile.CapabilityDelegatedApprovals), nil)},
		{"configuration", mcpprofile.New(mcpprofile.SurfaceConfiguration, userQuestion, nil)},
		{"external", mcpprofile.New(mcpprofile.SurfaceExternal, nil, nil)},
		{"external+delegated-approvals", mcpprofile.New(mcpprofile.SurfaceExternal, []mcpprofile.Capability{mcpprofile.CapabilityDelegatedApprovals}, nil)},
		{"automation", mcpprofile.NewAutomation()},
		{"automation+delegated-approvals", mcpprofile.NewAutomation().WithCapability(mcpprofile.CapabilityDelegatedApprovals)},
	}
}

func buildToolCatalog(t *testing.T) []catalogEntry {
	t.Helper()
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	entries := make([]catalogEntry, 0, 256)
	for _, candidate := range catalogProfiles() {
		s := NewWithProfile(backend, "catalog-session", "catalog-task", 10005, log, "", false, candidate.profile)
		for name, tool := range s.mcpServer.ListTools() {
			schema, err := json.Marshal(tool.Tool.InputSchema)
			require.NoError(t, err)
			entries = append(entries, catalogEntry{
				Surface:     candidate.label,
				Name:        name,
				Description: tool.Tool.Description,
				InputSchema: schema,
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Surface != entries[j].Surface {
			return entries[i].Surface < entries[j].Surface
		}
		return entries[i].Name < entries[j].Name
	})
	return entries
}

func catalogPath(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "apps", "backend", "go.mod")); statErr == nil {
			return filepath.Join(dir, "docs", "public", "mcp-tool-catalog.json")
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, dir, parent, "could not locate the repository root from the test working directory")
		dir = parent
	}
}

// TestMCPToolCatalog pins AC-TASKS-MCPOPS-001.3: the checked-in catalog matches
// the registered tools of every surface. Regenerate with -update.
func TestMCPToolCatalog(t *testing.T) {
	path := catalogPath(t)
	want, err := json.MarshalIndent(buildToolCatalog(t), "", "  ")
	require.NoError(t, err)
	want = append(want, '\n')

	if *updateCatalog {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, want, 0o644))
		return
	}

	got, err := os.ReadFile(path)
	require.NoError(t, err, "MCP tool catalog is missing; regenerate with: go test ./internal/mcp/server -run TestMCPToolCatalog -update")
	if !bytes.Equal(got, want) {
		t.Fatalf("MCP tool catalog is stale; regenerate with:\n  cd apps/backend && go test ./internal/mcp/server -run TestMCPToolCatalog -update")
	}
}
