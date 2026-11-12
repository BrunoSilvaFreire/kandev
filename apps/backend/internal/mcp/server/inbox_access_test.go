package mcp

import (
	"testing"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/stretchr/testify/assert"
)

// TestKanbanSurfaceHasListPendingQuestionsButNoInboxMutations pins
// AC-TASKS-MCPOPS-005.1: a task agent can list pending questions but cannot
// answer, dismiss, snooze, or restore them.
func TestKanbanSurfaceHasListPendingQuestionsButNoInboxMutations(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	profile := mcpprofile.New(mcpprofile.SurfaceKanbanTask, []mcpprofile.Capability{mcpprofile.CapabilityUserQuestion}, nil)
	s := NewWithProfile(backend, "session", "task", 10005, log, "", false, profile)
	tools := getRegisteredToolNames(s)

	assert.Contains(t, tools, "list_pending_questions_kandev")
	assert.NotContains(t, tools, "answer_question_kandev")
	assert.NotContains(t, tools, "manage_inbox_item_kandev")
}

// TestExternalSurfaceHasInboxMutations pins AC-TASKS-MCPOPS-005.2: external
// callers keep answer_question_kandev and gain manage_inbox_item_kandev.
func TestExternalSurfaceHasInboxMutations(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	t.Cleanup(backend.Close)

	profile := mcpprofile.New(mcpprofile.SurfaceExternal, nil, nil)
	s := NewWithProfile(backend, "session", "task", 10005, log, "", false, profile)
	tools := getRegisteredToolNames(s)

	assert.Contains(t, tools, "list_pending_questions_kandev")
	assert.Contains(t, tools, "answer_question_kandev")
	assert.Contains(t, tools, "manage_inbox_item_kandev")
}
