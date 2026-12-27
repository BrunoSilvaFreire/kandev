package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
)

// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=CityscapeProjects/docs/plans/2026-12-23-agent-coordination-v3/README.md

func TestTaskContractIsDueOnceAfterContextReset(t *testing.T) {
	ctx := context.Background()
	const taskID, sessionID = "t-contract-due", "s-contract-due"
	repo := setupTestRepo(t)
	seedSession(t, repo, taskID, sessionID, "step1")
	_, err := repo.AddContractConstraint(ctx, &models.TaskContractConstraint{
		TaskID: taskID, Text: "no heavy tests", OriginState: models.ConstraintOriginUnverified,
	}, 0)
	require.NoError(t, err)
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), &mockAgentManager{})
	load := func() *models.TaskSession {
		session, err := repo.GetTaskSession(ctx, sessionID)
		require.NoError(t, err)
		return session
	}
	prompt := func(text string, options promptTaskOptions) (string, func(string)) {
		return svc.withDueTaskContract(ctx, load(), text, options)
	}

	got, _ := prompt("continue", promptTaskOptions{})
	require.Equal(t, "continue", got, "no reset, no contract")

	svc.clearPersistedResetState(ctx, sessionID, load())
	for name, tc := range map[string]struct {
		text    string
		options promptTaskOptions
	}{
		"slash command": {"/compact", promptTaskOptions{}},
		"queue claim":   {"continue", promptTaskOptions{claimEntryID: "q1"}},
		"internal":      {"continue", promptTaskOptions{internalContinuation: true}},
	} {
		got, _ = prompt(tc.text, tc.options)
		require.Equal(t, tc.text, got, name)
	}

	got, _ = prompt("continue", promptTaskOptions{})
	require.Contains(t, got, "no heavy tests")
	got, accepted := prompt("continue", promptTaskOptions{})
	require.Contains(t, got, "no heavy tests", "a prompt that was not accepted keeps the mark")

	accepted("turn-1")
	got, _ = prompt("continue", promptTaskOptions{})
	require.Equal(t, "continue", got, "only the first accepted prompt carries the contract")
}
