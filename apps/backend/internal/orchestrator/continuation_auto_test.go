package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSessionCacheCold(t *testing.T) {
	ctx := context.Background()
	svc := createTestService(setupTestRepo(t), newMockStepGetter(), newMockTaskRepo())
	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) { return nil, errors.New("boom") }
	assert.False(t, svc.sessionCacheCold(ctx, "s1"), "a provider error is unknown, not cold")

	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) {
		return &models.TaskUsageTotals{}, nil
	}
	assert.False(t, svc.sessionCacheCold(ctx, "s1"), "no usage events is unknown, not cold")

	recent := time.Now().Add(-10 * time.Minute)
	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) {
		return &models.TaskUsageTotals{EventCount: 1, LastEventAt: &recent}, nil
	}
	assert.False(t, svc.sessionCacheCold(ctx, "s1"), "a recent usage event is warm")

	old := time.Now().Add(-2 * time.Hour)
	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) {
		return &models.TaskUsageTotals{EventCount: 1, LastEventAt: &old}, nil
	}
	assert.True(t, svc.sessionCacheCold(ctx, "s1"), "usage older than the TTL is cold")
}

func TestSessionCacheCold_NilProviderIsUnknown(t *testing.T) {
	svc := createTestService(setupTestRepo(t), newMockStepGetter(), newMockTaskRepo())
	assert.False(t, svc.sessionCacheCold(context.Background(), "s1"))
}

func TestShouldAutoResumeWithHandoff_Gates(t *testing.T) {
	ctx := context.Background()
	svc := createTestService(setupTestRepo(t), newMockStepGetter(), newMockTaskRepo())
	svc.config.ColdCacheAutoHandoff = true
	svc.sessionlessRunner = func(context.Context, string, string) (string, error) { return "handoff", nil }
	old := time.Now().Add(-2 * time.Hour)
	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) {
		return &models.TaskUsageTotals{EventCount: 1, LastEventAt: &old}, nil
	}
	waiting := &models.TaskSession{ID: "s1", State: models.TaskSessionStateWaitingForInput}
	plainStep := &wfmodels.WorkflowStep{ID: "step-1", Name: "Step"}

	require.True(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, plainStep, false))

	svc.config.ColdCacheAutoHandoff = false
	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, plainStep, false), "flag off")
	svc.config.ColdCacheAutoHandoff = true

	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, plainStep, true), "passthrough session")

	resetStep := &wfmodels.WorkflowStep{
		ID: "step-reset", Name: "Reset",
		Events: wfmodels.StepEvents{OnEnter: []wfmodels.OnEnterAction{{Type: wfmodels.OnEnterResetAgentContext}}},
	}
	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, resetStep, false), "step declares reset_agent_context")

	running := &models.TaskSession{ID: "s2", State: models.TaskSessionStateRunning}
	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, running, plainStep, false), "a running turn must not be reset")

	svc.sessionlessRunner = nil
	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, plainStep, false), "no extraction runner")
}

// TestColdCacheAutoHandoff_FlagOffStepEntryUnchanged pins the I0 acceptance:
// with features.coldCacheAutoHandoff off, step entry keeps today's behavior —
// the automatic extraction is never selected, so an eligible cold session is
// prompted as-is.
func TestColdCacheAutoHandoff_FlagOffStepEntryUnchanged(t *testing.T) {
	ctx := context.Background()
	svc := createTestService(setupTestRepo(t), newMockStepGetter(), newMockTaskRepo())
	svc.config.ColdCacheAutoHandoff = false
	runnerCalls := 0
	svc.sessionlessRunner = func(context.Context, string, string) (string, error) {
		runnerCalls++
		return "handoff", nil
	}
	old := time.Now().Add(-2 * time.Hour)
	svc.sessionUsageTotals = func(context.Context, string) (*models.TaskUsageTotals, error) {
		return &models.TaskUsageTotals{EventCount: 1, LastEventAt: &old}, nil
	}
	waiting := &models.TaskSession{ID: "s1", State: models.TaskSessionStateWaitingForInput}
	step := &wfmodels.WorkflowStep{ID: "step-1", Name: "Step"}

	assert.False(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, step, false),
		"flag off must not select the automatic cold-cache continuation")
	assert.Equal(t, 0, runnerCalls, "flag off must not run the extraction runner")

	// Sanity: the same inputs select the continuation once the flag is on.
	svc.config.ColdCacheAutoHandoff = true
	assert.True(t, svc.shouldAutoResumeWithHandoff(ctx, waiting, step, false))
}

func TestStepSwitchHandoff_CarriesPriorSessionContextToNewSession(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	svc.config.ColdCacheAutoHandoff = true

	seedTaskAndSession(t, repo, "task1", "session-impl", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-impl", "turn1", "Implemented feature X", models.MessageAuthorAgent)
	seedSecondarySession(t, repo, "task1", "session-review", models.TaskSessionStateCreated)
	reviewSession, err := repo.GetTaskSession(ctx, "session-review")
	require.NoError(t, err)
	reviewStep := &wfmodels.WorkflowStep{ID: "step-review", Name: "Review"}

	var extractedInput string
	svc.SetSessionlessUtilityRunner(func(_ context.Context, _, input string) (string, error) {
		extractedInput = input
		return "Summary: Implement completed feature X.", nil
	})

	require.True(t, svc.shouldCarryStepSwitchHandoff(reviewSession, reviewStep, "session-impl", false))
	assert.False(t, svc.shouldCarryStepSwitchHandoff(reviewSession, reviewStep, "session-review", false), "same session does not use step-switch path")
	assert.False(t, svc.shouldCarryStepSwitchHandoff(reviewSession, reviewStep, "", false), "empty prev session does not use step-switch path")

	outcome, handoff := svc.applyStepSwitchHandoff(ctx, "task1", reviewSession, reviewStep, "session-impl", "ROLE: Reviewer.")
	assert.Equal(t, autoResumeApplied, outcome)
	assert.Equal(t, "Summary: Implement completed feature X.", handoff)
	assert.Contains(t, extractedInput, "Implemented feature X")
	assert.Empty(t, agentMgr.restartProcessCalls, "a brand-new CREATED session must not be reset")

	composed := composeResumeHandoffPrompt(handoff, "ROLE: Reviewer.")
	assert.Contains(t, composed, "ROLE: Reviewer.")
	assert.Contains(t, composed, "Summary: Implement completed feature X.")
}

func TestAutoResumeHandoffWithSource_AttachesPrevSessionToReusedSession(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	svc.config.ColdCacheAutoHandoff = true
	svc.messageCreator = &mockMessageCreator{}

	seedTaskAndSession(t, repo, "task1", "session-impl", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-impl", "turn-impl", "Latest implement diff details", models.MessageAuthorAgent)
	seedSecondarySession(t, repo, "task1", "session-review", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-review", "turn-rev", "Older review notes", models.MessageAuthorAgent)
	reviewSession, err := repo.GetTaskSession(ctx, "session-review")
	require.NoError(t, err)
	reviewSession.AgentExecutionID = "exec-review"
	require.NoError(t, repo.UpdateTaskSession(ctx, reviewSession))
	seedExecutorRunning(t, repo, reviewSession.ID, reviewSession.TaskID, "exec-review")

	var extractedInput string
	svc.SetSessionlessUtilityRunner(func(_ context.Context, _, input string) (string, error) {
		extractedInput = input
		return "Combined handoff", nil
	})

	reviewStep := &wfmodels.WorkflowStep{ID: "step-review", Name: "Review"}
	outcome, handoff := svc.applyAutoResumeHandoffWithSource(ctx, "task1", reviewSession, reviewStep, "session-impl", "ROLE: Reviewer.")
	assert.Equal(t, autoResumeApplied, outcome)
	assert.Equal(t, "Combined handoff", handoff)
	assert.Contains(t, extractedInput, "Older review notes")
	assert.Contains(t, extractedInput, "## Attached by user")
	assert.Contains(t, extractedInput, "Latest implement diff details")
}
