// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: prove that an open recovery block stops every handoff path before
// the agent's context is reset, including a block that opens during extraction.

package orchestrator

import (
	"context"
	"testing"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	"github.com/kandev/kandev/internal/workflow/engine"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type precheckFixture struct {
	svc         *Service
	repo        *sqliterepo.Repository
	agent       *mockAgentManager
	session     *models.TaskSession
	extractions int
	// onExtract runs inside the extraction call.
	onExtract func()
}

func newPrecheckFixture(t *testing.T) *precheckFixture {
	t.Helper()
	ctx := context.Background()
	repo := setupTestRepo(t)
	agent := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agent)
	svc.executor = executor.NewExecutor(agent, repo, testLogger(), executor.ExecutorConfig{})
	svc.messageCreator = &mockMessageCreator{}
	seedTaskAndSession(t, repo, "task1", "session1", models.TaskSessionStateWaitingForInput)
	session, err := repo.GetTaskSession(ctx, "session1")
	require.NoError(t, err)
	session.AgentExecutionID = "exec1"
	require.NoError(t, repo.UpdateTaskSession(ctx, session))
	seedExecutorRunning(t, repo, session.ID, session.TaskID, "exec1")
	seedHandoffMessage(t, repo, "task1", "session1", "turn1", "seed", models.MessageAuthorUser)

	f := &precheckFixture{svc: svc, repo: repo, agent: agent, session: session}
	svc.SetSessionlessUtilityRunner(func(context.Context, string, string) (string, error) {
		f.extractions++
		if f.onExtract != nil {
			f.onExtract()
		}
		return "handoff facts", nil
	})
	return f
}

func (f *precheckFixture) openBlock(t *testing.T, generationOffset int64) {
	t.Helper()
	ctx := context.Background()
	incarnation, generation, err := f.svc.recoverySessionIdentity(ctx, f.session.ID)
	require.NoError(t, err)
	require.NoError(t, f.repo.UpsertSessionRecoveryBlock(ctx, &models.SessionRecoveryBlock{
		ID: "block1", SessionID: f.session.ID, IncarnationID: incarnation,
		ExpectedGeneration: generation + generationOffset,
		Reason:             "unknown_prompt_outcome", State: models.RecoveryBlockOpen,
		ConsumerReference: "agent_delivery",
	}))
}

func (f *precheckFixture) assertPaused(t *testing.T, wantCase, wantHandoff string) {
	t.Helper()
	assert.Empty(t, f.agent.restartProcessCalls, "the context must not be reset")
	task, err := f.repo.GetTask(context.Background(), "task1")
	require.NoError(t, err)
	record := models.PendingContinuationRecord(task.Metadata)
	require.NotNil(t, record)
	assert.Equal(t, wantCase, record.Case)
	assert.Equal(t, models.PendingContinuationReasonRecoveryRequired, record.Reason)
	assert.Equal(t, wantHandoff, record.ExtractedHandoff)
	block, err := f.repo.GetSessionRecoveryBlock(context.Background(), "block1")
	require.NoError(t, err)
	assert.Equal(t, models.RecoveryBlockOpen, block.State, "a handoff must not resolve the block")
}

func handoffMoveStep() *wfmodels.WorkflowStep {
	return &wfmodels.WorkflowStep{
		ID: "step-1", Name: "Step",
		EntryRouting: &wfmodels.StepEntryRouting{SourceSessionID: "session1", Handoff: &workflowmove.HandoffOptions{}},
	}
}

func TestHandoffRefusedBeforeReset(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name            string
		duringExtract   bool
		wantExtractions int
		wantHandoff     string
	}{
		{name: "open before the handoff"},
		{name: "opened during extraction", duringExtract: true, wantExtractions: 1, wantHandoff: "handoff facts"},
	} {
		setup := func(t *testing.T) *precheckFixture {
			f := newPrecheckFixture(t)
			if tc.duringExtract {
				f.onExtract = func() { f.openBlock(t, 0) }
			} else {
				f.openBlock(t, 0)
			}
			return f
		}
		t.Run("manual/"+tc.name, func(t *testing.T) {
			f := setup(t)
			_, err := f.svc.ResumeWithHandoff(ctx, "session1", HandoffRequest{})
			require.ErrorIs(t, err, ErrSessionRecoveryRequired)
			assert.Empty(t, f.agent.restartProcessCalls, "the context must not be reset")
			assert.Equal(t, tc.wantExtractions, f.extractions)
		})
		t.Run("automatic/"+tc.name, func(t *testing.T) {
			f := setup(t)
			outcome, _ := f.svc.applyAutoResumeHandoff(ctx, "task1", f.session,
				&wfmodels.WorkflowStep{ID: "step-1", Name: "Step"}, "entry prompt")
			assert.Equal(t, autoResumePaused, outcome)
			assert.Equal(t, tc.wantExtractions, f.extractions)
			f.assertPaused(t, models.PendingContinuationCaseCold, tc.wantHandoff)
		})
		t.Run("move/"+tc.name, func(t *testing.T) {
			f := setup(t)
			outcome, _ := f.svc.applyMoveEntryHandoff(ctx, "task1", f.session, handoffMoveStep(), "entry prompt")
			assert.Equal(t, moveHandoffPaused, outcome)
			assert.Equal(t, tc.wantExtractions, f.extractions)
			f.assertPaused(t, models.PendingContinuationCaseManual, tc.wantHandoff)
		})
		t.Run("retry/"+tc.name, func(t *testing.T) {
			f := setup(t)
			require.NoError(t, f.repo.SetTaskMetadataKey(ctx, "task1", models.MetaKeyPendingContinuation, &models.PendingContinuation{
				Stamp: "stamp-1", Case: models.PendingContinuationCaseCold,
				Reason: models.PendingContinuationReasonExtractionFailed, EntryPrompt: "entry", SourceSessionID: "session1",
			}))
			require.NoError(t, f.svc.ResolveContinuationRecovery(ctx, "task1", "stamp-1",
				clarification.ContinuationRecoveryDecisionRetry))
			assert.Equal(t, tc.wantExtractions, f.extractions)
			f.assertPaused(t, models.PendingContinuationCaseCold, tc.wantHandoff)
		})
	}
}

func TestHandoffAllowedWithBlockFromEarlierConversation(t *testing.T) {
	f := newPrecheckFixture(t)
	f.openBlock(t, 1) // any generation other than the current one
	outcome, handoff := f.svc.applyMoveEntryHandoff(context.Background(), "task1", f.session, handoffMoveStep(), "entry prompt")
	assert.Equal(t, moveHandoffApplied, outcome)
	assert.Equal(t, "handoff facts", handoff)
	assert.Contains(t, f.agent.restartProcessCalls, "exec1")
}

func TestHandoffStopsWhenBlockLookupFails(t *testing.T) {
	f := newPrecheckFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Error(t, f.svc.requireNoOpenRecoveryBlock(ctx, "session1"),
		"an unknown state must not be read as unblocked")
}

func TestStepResetPausesOnBlockedSession(t *testing.T) {
	ctx := context.Background()
	const taskID, sessionID, stepID = "t-step-reset", "s1", "step-1"
	setup := func(t *testing.T) (*Service, *sqliterepo.Repository, *mockAgentManager, *models.PendingContinuation) {
		svc, repo, agent := newContinuationDispatchService(t, taskID, sessionID, stepID)
		step, err := svc.workflowStepGetter.GetStep(ctx, stepID)
		require.NoError(t, err)
		step.Prompt = "STEP ENTRY"
		step.Events = wfmodels.StepEvents{OnEnter: []wfmodels.OnEnterAction{
			{Type: wfmodels.OnEnterResetAgentContext}, {Type: wfmodels.OnEnterAutoStartAgent},
		}}
		incarnation, generation, err := svc.recoverySessionIdentity(ctx, sessionID)
		require.NoError(t, err)
		require.NoError(t, repo.UpsertSessionRecoveryBlock(ctx, &models.SessionRecoveryBlock{
			ID: "block1", SessionID: sessionID, IncarnationID: incarnation, ExpectedGeneration: generation,
			Reason: "unknown_prompt_outcome", State: models.RecoveryBlockOpen, ConsumerReference: "agent_delivery",
		}))
		session, err := repo.GetTaskSession(ctx, sessionID)
		require.NoError(t, err)

		svc.processOnEnter(ctx, taskID, session, step, "description", 0, nil)

		assert.Empty(t, agent.restartProcessCalls, "the context must not be reset")
		assert.Empty(t, agent.capturedPrompts, "a paused step must not prompt")
		record := stepResetRecord(t, repo, taskID)
		require.NotNil(t, record)
		assert.Equal(t, models.PendingContinuationCaseStepReset, record.Case)
		assert.Equal(t, models.PendingContinuationReasonRecoveryRequired, record.Reason)
		assert.Contains(t, record.EntryPrompt, "STEP ENTRY")
		return svc, repo, agent, record
	}

	for _, decision := range []string{
		clarification.ContinuationRecoveryDecisionRetry, clarification.ContinuationRecoveryDecisionContinue,
	} {
		t.Run(decision+" while blocked asks again", func(t *testing.T) {
			svc, repo, agent, record := setup(t)
			require.NoError(t, svc.ResolveContinuationRecovery(ctx, taskID, record.Stamp, decision))
			assert.Empty(t, agent.restartProcessCalls)
			assert.Empty(t, agent.capturedPrompts)
			again := stepResetRecord(t, repo, taskID)
			require.NotNil(t, again)
			assert.NotEqual(t, record.Stamp, again.Stamp)
			assert.Equal(t, record.EntryPrompt, again.EntryPrompt)
		})
		t.Run(decision+" after recovery enters the step", func(t *testing.T) {
			svc, repo, agent, record := setup(t)
			block, err := repo.GetSessionRecoveryBlock(ctx, "block1")
			require.NoError(t, err)
			block.State = models.RecoveryBlockResolved
			require.NoError(t, repo.UpsertSessionRecoveryBlock(ctx, block))
			require.NoError(t, svc.ResolveContinuationRecovery(ctx, taskID, record.Stamp, decision))
			wantResets := 0
			if decision == clarification.ContinuationRecoveryDecisionRetry {
				wantResets = 1
			}
			assert.Len(t, agent.restartProcessCalls, wantResets)
			require.Len(t, agent.capturedPrompts, 1)
			assert.Contains(t, agent.capturedPrompts[0], "STEP ENTRY")
			assert.Nil(t, stepResetRecord(t, repo, taskID))
		})
	}
}

func stepResetRecord(t *testing.T, repo *sqliterepo.Repository, taskID string) *models.PendingContinuation {
	t.Helper()
	task, err := repo.GetTask(context.Background(), taskID)
	require.NoError(t, err)
	return models.PendingContinuationRecord(task.Metadata)
}

func blockCurrentConversation(t *testing.T, svc *Service, repo *sqliterepo.Repository, sessionID string) {
	t.Helper()
	ctx := context.Background()
	incarnation, generation, err := svc.recoverySessionIdentity(ctx, sessionID)
	require.NoError(t, err)
	require.NoError(t, repo.UpsertSessionRecoveryBlock(ctx, &models.SessionRecoveryBlock{
		ID: "block1", SessionID: sessionID, IncarnationID: incarnation, ExpectedGeneration: generation,
		Reason: "unknown_prompt_outcome", State: models.RecoveryBlockOpen, ConsumerReference: "agent_delivery",
	}))
}

// One-off move instructions are not stored on the step, so a pause that dropped
// them would lose them.
func TestStepResetPauseKeepsMoveInstructionsWithoutAutoStart(t *testing.T) {
	ctx := context.Background()
	const taskID, sessionID, stepID = "t-step-instructions", "s1", "step-1"
	svc, repo, agent := newContinuationDispatchService(t, taskID, sessionID, stepID)
	blockCurrentConversation(t, svc, repo, sessionID)
	base, err := svc.workflowStepGetter.GetStep(ctx, stepID)
	require.NoError(t, err)
	base.Events = wfmodels.StepEvents{OnEnter: []wfmodels.OnEnterAction{{Type: wfmodels.OnEnterResetAgentContext}}}
	step := workflowmove.OverlayStep(base, &workflowmove.EntryOptions{Instructions: "ONLY FIX THE LABEL"})
	session, err := repo.GetTaskSession(ctx, sessionID)
	require.NoError(t, err)

	svc.processOnEnter(ctx, taskID, session, step, "description", 0, nil)

	record := stepResetRecord(t, repo, taskID)
	require.NotNil(t, record)
	assert.Contains(t, record.EntryPrompt, "ONLY FIX THE LABEL")
	block, err := repo.GetSessionRecoveryBlock(ctx, "block1")
	require.NoError(t, err)
	block.State = models.RecoveryBlockResolved
	require.NoError(t, repo.UpsertSessionRecoveryBlock(ctx, block))
	require.NoError(t, svc.ResolveContinuationRecovery(ctx, taskID, record.Stamp, clarification.ContinuationRecoveryDecisionRetry))
	require.Len(t, agent.capturedPrompts, 1)
	assert.Contains(t, agent.capturedPrompts[0], "ONLY FIX THE LABEL")
}

func TestSwitchedStepResetPausesOnBlockedSession(t *testing.T) {
	ctx := context.Background()
	const taskID, sessionID, stepID = "t-step-switch", "s1", "step-1"
	svc, repo, agent := newContinuationDispatchService(t, taskID, sessionID, stepID)
	blockCurrentConversation(t, svc, repo, sessionID)
	step, err := svc.workflowStepGetter.GetStep(ctx, stepID)
	require.NoError(t, err)
	step.Prompt = "STEP ENTRY"
	step.Events = wfmodels.StepEvents{OnEnter: []wfmodels.OnEnterAction{
		{Type: wfmodels.OnEnterResetAgentContext}, {Type: wfmodels.OnEnterAutoStartAgent},
	}}
	callback := &resetAgentContextCallback{svc: svc}

	_, err = callback.Execute(ctx, engine.ActionInput{
		Trigger: engine.TriggerOnEnter,
		State:   engine.MachineState{TaskID: taskID, SessionID: sessionID},
		Step:    engine.StepSpec{ID: stepID, Name: "Work"},
	})

	require.ErrorIs(t, err, errStepEntryPaused)
	assert.Empty(t, agent.restartProcessCalls, "the context must not be reset")
	record := stepResetRecord(t, repo, taskID)
	require.NotNil(t, record)
	assert.Contains(t, record.EntryPrompt, "STEP ENTRY")
}
