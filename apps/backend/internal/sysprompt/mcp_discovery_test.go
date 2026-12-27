package sysprompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	promptcfg "github.com/kandev/kandev/config/prompts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKandevContext_UsesConditionalMCPDiscoveryGuidance(t *testing.T) {
	context := FormatKandevContext("task", "session", false)

	assert.Contains(t, context, "This index is complete for task mode.")
	assert.Contains(t, context, "select it by exact name")
	assert.Contains(t, context, "An unlisted tool is not available in this session.")
}

func TestFormatKandevContext_CanvasGuidanceFollowsCapability(t *testing.T) {
	withoutCanvas := FormatKandevContextWithOptions("task", "session", KandevContextOptions{})
	assert.NotContains(t, withoutCanvas, "create_canvas_kandev")

	withCanvas := FormatKandevContextWithOptions("task", "session", KandevContextOptions{
		IncludeCanvasGuidance: true,
	})
	for _, tool := range []string{
		"create_canvas_kandev",
		"read_canvas_authoring_skill_kandev",
		"publish_canvas_kandev",
	} {
		assert.Contains(t, withCanvas, tool)
	}
	assert.Contains(t, withCanvas, "Use these tools only when the user explicitly asks for a Kandev canvas")
	assert.Contains(t, withCanvas, "Create it in Kandev before writing app files.")
	assert.Contains(t, withCanvas, "Report publication status, including failures.")
	assert.Contains(t, withCanvas, "Local files or a successful build do not publish a canvas.")
	assert.NotContains(t, withCanvas, "Create the draft in Kandev before writing application files.")
	assert.Contains(t, withCanvas, "discover schema/examples.")
	assert.NotContains(t, withCanvas, `"chart_type":"bar"`)
}

func TestFormatKandevContext_WorktreeAdoptionFollowsCapability(t *testing.T) {
	without := FormatKandevContextWithOptions("task", "session", KandevContextOptions{})
	assert.NotContains(t, without, "add_branch_to_task_kandev with worktree_path")

	with := FormatKandevContextWithOptions("task", "session", KandevContextOptions{IncludeWorktreeAdoption: true})
	assert.Contains(t, with, "create it inside the task workspace")
	assert.Contains(t, with, "add_branch_to_task_kandev with worktree_path")
	assert.Contains(t, with, "Kandev creates the worktree")
}

func TestKandevContextTemplate_IsCompactEnoughForEveryTask(t *testing.T) {
	template := promptcfg.Get("kandev-context")

	require.LessOrEqual(t, len([]byte(template)), 2800)
	assert.True(t, utf8.ValidString(template))
}

func TestKandevContext_RenderedSizesDeliverRecordedCompaction(t *testing.T) {
	ordinary := FormatKandevContext("task", "session", false)
	canvas := FormatKandevContextWithOptions("task", "session", KandevContextOptions{
		IncludeCoordinatorTaskControls: true,
		IncludeCanvasGuidance:          true,
	})

	const (
		// 4804 is the upstream recorded pre-compaction baseline; the fork adds a
		// 130-byte request_approval_kandev line to the user-question section, so
		// the fork baseline is raised by the same amount to keep the reduction
		// assertion measuring the rich-output compaction rather than the added line.
		// The fork also adds a 263-byte cancel_step_worker_kandev line to the
		// coordinator controls so task-mode coordinators can discover the scoped
		// worker cancellation tool; the baseline is raised by that amount too.
		// The contract tools, two review-finding tools and their two routing lines add
		// 410 bytes; the baseline is raised by that amount for the same reason.
		recordedOrdinaryPromptBytesBeforeCompaction = 8710
		minimumRenderedReductionBytes               = 400
	)
	// This baseline is a recorded rendered prompt from before rich-output
	// examples moved behind tool discovery. Keep the assertion on rendered
	// bytes, not the reusable raw template, so interpolation cannot hide prompt
	// growth or make a prompt-reduction claim from source-file size alone.
	require.LessOrEqual(t, len([]byte(ordinary)), recordedOrdinaryPromptBytesBeforeCompaction-minimumRenderedReductionBytes)
	assert.True(t, utf8.ValidString(ordinary))
	assert.True(t, utf8.ValidString(canvas))
	t.Logf("rendered prompt sizes: ordinary=%d bytes, canvas=%d bytes, baseline=%d bytes, reduction=%d bytes",
		len([]byte(ordinary)), len([]byte(canvas)), recordedOrdinaryPromptBytesBeforeCompaction,
		recordedOrdinaryPromptBytesBeforeCompaction-len([]byte(ordinary)))
}

// TestKandevContext_IndexesEveryTaskModeTool prevents the prompt from drifting
// back to a curated subset. Clients such as Claude resolve MCP tools by exact
// name, so a tool that is absent from the prompt is effectively undiscoverable.
// The generated catalog is the source of truth for the task surface.
func TestKandevContext_IndexesEveryTaskModeTool(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "docs", "public", "mcp-tool-catalog.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err, "generated MCP tool catalog is missing")
	var entries []struct {
		Surface string `json:"surface"`
		Name    string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(data, &entries))

	context := FormatKandevContextWithOptions("task", "session", KandevContextOptions{
		RequiresCompletionSignal:       true,
		IncludeCoordinatorTaskControls: true,
		IncludeTaskTitleTool:           true,
		IncludeUserQuestionTool:        true,
		IncludeCanvasGuidance:          true,
	})
	checked := 0
	for _, entry := range entries {
		if entry.Surface != "kanban-task" {
			continue
		}
		// These resolve IDs for create_task but are configuration-surface
		// concerns; TestKandevContext_DoesNotContainConfigTools keeps them out
		// of the task prompt on purpose.
		if entry.Name == "list_agents_kandev" || entry.Name == "list_executor_profiles_kandev" {
			continue
		}
		checked++
		assert.Contains(t, context, entry.Name, "task-mode prompt must name %s", entry.Name)
	}
	require.NotZero(t, checked, "catalog must contain the kanban-task surface")
}
