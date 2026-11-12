package orchestrator

import (
	"context"
	"testing"

	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedRecipientOverridePreview(t *testing.T) (*Service, context.Context) {
	t.Helper()
	ctx := context.Background()
	repo := setupTestRepo(t)
	seedTaskAndSession(t, repo, "task-ov", "s-src", models.TaskSessionStateWaitingForInput)
	seedSecondarySession(t, repo, "task-ov", "s-dst", models.TaskSessionStateWaitingForInput)

	src, err := repo.GetTaskSession(ctx, "s-src")
	require.NoError(t, err)
	src.IsPrimary = true
	require.NoError(t, repo.UpdateTaskSession(ctx, src))
	dst, err := repo.GetTaskSession(ctx, "s-dst")
	require.NoError(t, err)
	dst.AgentProfileID = "profile-dst"
	require.NoError(t, repo.UpdateTaskSession(ctx, dst))

	steps := newMockStepGetter()
	steps.steps["step-source"] = &wfmodels.WorkflowStep{ID: "step-source", WorkflowID: "wf1"}
	steps.steps["step-dest"] = &wfmodels.WorkflowStep{
		ID: "step-dest", WorkflowID: "wf1", AgentProfileID: "profile-default",
		Events: wfmodels.StepEvents{OnEnter: []wfmodels.OnEnterAction{{Type: wfmodels.OnEnterAutoStartAgent}}},
	}
	svc := createTestServiceWithAgent(repo, steps, newMockTaskRepo(), &mockAgentManager{
		resolveProfileInfo: &executor.AgentProfileInfo{ProfileID: "profile-default", ProfileName: "Default", Model: "model-a"},
	})
	return svc, ctx
}

func TestPreviewWorkflowMoveHonorsEntryRecipientOverride(t *testing.T) {
	svc, ctx := seedRecipientOverridePreview(t)
	preview, err := svc.PreviewWorkflowMove(ctx, WorkflowMovePreviewRequest{
		TaskID: "task-ov", WorkflowID: "wf1", WorkflowStepID: "step-dest",
		EntryOptions: &workflowmove.EntryOptions{SessionID: "s-dst"},
	})
	require.NoError(t, err)
	assert.Equal(t, WorkflowMovePreviewOutcomeReuseOther, preview.Outcome)
	require.NotNil(t, preview.Recipient)
	assert.Equal(t, "s-dst", preview.Recipient.SessionID)
}

func TestPreviewWorkflowMoveHonorsNewSessionOverride(t *testing.T) {
	svc, ctx := seedRecipientOverridePreview(t)
	preview, err := svc.PreviewWorkflowMove(ctx, WorkflowMovePreviewRequest{
		TaskID: "task-ov", WorkflowID: "wf1", WorkflowStepID: "step-dest",
		EntryOptions: &workflowmove.EntryOptions{NewSession: true},
	})
	require.NoError(t, err)
	assert.Equal(t, WorkflowMovePreviewOutcomeCreateNew, preview.Outcome)
}
