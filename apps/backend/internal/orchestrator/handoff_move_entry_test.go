package orchestrator

import (
	"context"
	"errors"
	"testing"

	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resolveEntryOverride(t *testing.T, svc *Service, ctx context.Context, taskID, sessionID, currentID string) *models.TaskSession {
	t.Helper()
	current, err := svc.repo.GetTaskSession(ctx, currentID)
	require.NoError(t, err)
	got, ok := svc.entryOverrideWorkflowSessionForStep(ctx, taskID, sessionID, current)
	if !ok {
		return nil
	}
	return got
}

func TestEntryOverrideWorkflowSessionForStep(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	seedTaskAndSession(t, repo, "task1", "s1", models.TaskSessionStateWaitingForInput)
	seedSecondarySession(t, repo, "task1", "s2", models.TaskSessionStateWaitingForInput)
	seedSecondarySession(t, repo, "task1", "s3-terminal", models.TaskSessionStateCompleted)
	seedTaskAndSession(t, repo, "task2", "other", models.TaskSessionStateWaitingForInput)

	current := resolveEntryOverride(t, svc, ctx, "task1", "s1", "s1")
	require.NotNil(t, current, "the current session is a valid recipient")
	assert.Equal(t, "s1", current.ID)
	assert.Nil(t, resolveEntryOverride(t, svc, ctx, "task1", "s3-terminal", "s1"), "terminal sessions are rejected")
	assert.Nil(t, resolveEntryOverride(t, svc, ctx, "task1", "other", "s1"), "another task's session is rejected")
	assert.Nil(t, resolveEntryOverride(t, svc, ctx, "task1", "missing", "s1"), "missing sessions are rejected")

	got := resolveEntryOverride(t, svc, ctx, "task1", "s2", "s1")
	require.NotNil(t, got)
	assert.Equal(t, "s2", got.ID)
}

// TestPrepareWorkflowStepSession_SessionTargetRecordsHandoffSource proves the
// pre-move session is recorded as the handoff source even when the step's
// durable SessionTarget wins routing. A SessionTarget returns before the
// entry-routing override runs, so without an early recording a move handoff
// would fall back to extracting from the target session.
func TestPrepareWorkflowStepSession_SessionTargetRecordsHandoffSource(t *testing.T) {
	ctx := context.Background()
	fixture, target := explicitWorkflowTargetFixture(t, models.WorkflowProfileSessionStartPolicyNew)
	target.EntryRouting = &wfmodels.StepEntryRouting{Handoff: &workflowmove.HandoffOptions{}}

	_, switched, err := fixture.svc.prepareWorkflowStepSession(ctx, "t1", fixture.current, target,
		newProfileSwitchStep("step-a", 0, models.WorkflowProfileSessionStartPolicyNew))
	require.NoError(t, err)
	assert.True(t, switched)
	assert.Equal(t, fixture.current.ID, target.EntryRouting.SourceSessionID,
		"the SessionTarget switch must still record the pre-move session as the handoff source")
}

// TestApplyEntryRoutingOverride_CurrentSessionRecipientKept proves the current
// session can be the named recipient for an entry: the override keeps it and
// records the entry_override reason instead of falling through to the step's
// designation or start policy.
func TestApplyEntryRoutingOverride_CurrentSessionRecipientKept(t *testing.T) {
	ctx := context.Background()
	fixture := newProfileSwitchFixture(t, models.WorkflowProfileSessionStartPolicyReuse, models.WorkflowProfileSessionEndPolicyPark)
	target := newProfileSwitchStep("step-b", 1, models.WorkflowProfileSessionStartPolicyReuse)
	target.EntryRouting = &wfmodels.StepEntryRouting{SessionID: fixture.current.ID}

	outcome, handled := fixture.svc.applyEntryRoutingOverride(ctx, "t1", fixture.current, target,
		newProfileSwitchStep("step-a", 0, models.WorkflowProfileSessionStartPolicyReuse))
	require.True(t, handled)
	require.NoError(t, outcome.err)
	assert.Equal(t, fixture.current.ID, outcome.session.ID)
	assert.False(t, outcome.switched)
	assert.Equal(t, fixture.current.ID, target.EntryRouting.SourceSessionID)
}

// newMoveHandoffService builds a service with a live execution so a same-session
// handoff can reset the context.
func TestApplyMoveEntryHandoff_SameSessionResetsOnce(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	svc.executor = executor.NewExecutor(agentMgr, repo, testLogger(), executor.ExecutorConfig{})
	svc.messageCreator = &mockMessageCreator{}

	seedTaskAndSession(t, repo, "task1", "session-src", models.TaskSessionStateWaitingForInput)
	session, err := repo.GetTaskSession(ctx, "session-src")
	require.NoError(t, err)
	session.AgentExecutionID = "exec-handoff"
	require.NoError(t, repo.UpdateTaskSession(ctx, session))
	seedExecutorRunning(t, repo, session.ID, session.TaskID, "exec-handoff")
	seedHandoffMessage(t, repo, "task1", "session-src", "turn1", "seed", models.MessageAuthorUser)

	svc.SetSessionlessUtilityRunner(func(context.Context, string, string) (string, error) {
		return "handoff facts", nil
	})
	step := &wfmodels.WorkflowStep{
		ID: "step-1", Name: "Step",
		EntryRouting: &wfmodels.StepEntryRouting{SourceSessionID: "session-src", Handoff: &workflowmove.HandoffOptions{}},
	}

	outcome, handoff := svc.applyMoveEntryHandoff(ctx, "task1", session, step, "entry prompt")
	assert.Equal(t, moveHandoffApplied, outcome)
	assert.Equal(t, "handoff facts", handoff)
	assert.Contains(t, agentMgr.restartProcessCalls, "exec-handoff", "the recipient is the source, so its context resets once")
}

func TestApplyMoveEntryHandoff_OtherSessionDoesNotReset(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	svc.messageCreator = &mockMessageCreator{}

	seedTaskAndSession(t, repo, "task1", "session-src", models.TaskSessionStateWaitingForInput)
	seedSecondarySession(t, repo, "task1", "session-dst", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-src", "turn1", "seed", models.MessageAuthorUser)
	recipient, err := repo.GetTaskSession(ctx, "session-dst")
	require.NoError(t, err)

	svc.SetSessionlessUtilityRunner(func(context.Context, string, string) (string, error) {
		return "handoff facts", nil
	})
	step := &wfmodels.WorkflowStep{
		ID: "step-1", Name: "Step",
		EntryRouting: &wfmodels.StepEntryRouting{SourceSessionID: "session-src", Handoff: &workflowmove.HandoffOptions{}},
	}

	outcome, handoff := svc.applyMoveEntryHandoff(ctx, "task1", recipient, step, "entry prompt")
	assert.Equal(t, moveHandoffApplied, outcome)
	assert.Equal(t, "handoff facts", handoff)
	assert.Empty(t, agentMgr.restartProcessCalls, "a handoff to another session must not reset the recipient")
}

func TestApplyMoveEntryHandoff_ExtractionFailurePauses(t *testing.T) {
	ctx := context.Background()
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	svc.messageCreator = &mockMessageCreator{}

	seedTaskAndSession(t, repo, "task1", "session-src", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-src", "turn1", "seed", models.MessageAuthorUser)
	session, err := repo.GetTaskSession(ctx, "session-src")
	require.NoError(t, err)

	svc.SetSessionlessUtilityRunner(func(context.Context, string, string) (string, error) {
		return "", errors.New("extraction timeout")
	})
	step := &wfmodels.WorkflowStep{
		ID: "step-1", Name: "Step",
		EntryRouting: &wfmodels.StepEntryRouting{SourceSessionID: "session-src", Handoff: &workflowmove.HandoffOptions{}},
	}

	outcome, _ := svc.applyMoveEntryHandoff(ctx, "task1", session, step, "entry prompt")
	assert.Equal(t, moveHandoffPaused, outcome)
	assert.Empty(t, agentMgr.restartProcessCalls, "a failed handoff must not reset the context")

	task, err := repo.GetTask(ctx, "task1")
	require.NoError(t, err)
	record := models.PendingContinuationRecord(task.Metadata)
	require.NotNil(t, record, "a failed move handoff must pause into continuation recovery")
	assert.Equal(t, models.PendingContinuationCaseManual, record.Case)
	assert.Equal(t, models.PendingContinuationReasonExtractionFailed, record.Reason)
}
