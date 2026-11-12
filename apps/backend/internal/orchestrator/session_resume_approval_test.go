package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedSessionResumeTask(t *testing.T, repo interface {
	GetWorkspace(context.Context, string) (*models.Workspace, error)
	CreateWorkspace(context.Context, *models.Workspace) error
	CreateWorkflow(context.Context, *models.Workflow) error
	CreateTask(context.Context, *models.Task) error
	CreateTaskSession(context.Context, *models.TaskSession) error
}, workspaceID, taskID, sessionID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	if existing, err := repo.GetWorkspace(ctx, workspaceID); err != nil || existing == nil {
		require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: workspaceID, Name: workspaceID, CreatedAt: now, UpdatedAt: now}))
	}
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-" + taskID, WorkspaceID: workspaceID, Name: "WF", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, repo.CreateTask(ctx, &models.Task{
		ID: taskID, WorkspaceID: workspaceID, WorkflowID: "wf-" + taskID,
		Title: taskID, State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: sessionID, TaskID: taskID, State: models.TaskSessionStateWaitingForInput,
		IsPrimary: true, StartedAt: now, UpdatedAt: now,
	}))
}

func newSessionResumeFixture(t *testing.T) (*Service, *mockMessageCreator) {
	t.Helper()
	repo := setupTestRepo(t)
	seedSessionResumeTask(t, repo, "ws-caller", "task-caller", "session-caller")
	seedSessionResumeTask(t, repo, "ws-caller", "task-target", "session-target")
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	messages := &mockMessageCreator{}
	svc.messageCreator = messages
	return svc, messages
}

func TestRequestSessionResumeApprovalDeduplicatesAndCreatesBundle(t *testing.T) {
	svc, messages := newSessionResumeFixture(t)
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	req := HandoffRequest{Instructions: "recover the target", Discovery: "task"}

	first, err := svc.RequestSessionResumeApproval(ctx, "task-caller", "session-caller", "session-target", req)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusPending, first.Status)
	assert.Equal(t, "task-target", first.TargetTaskID)
	assert.Equal(t, "requester", first.RequesterUserID)
	assert.True(t, first.ExpiresAt.After(first.RequestedAt))
	require.Len(t, messages.sessionMessages, 1)
	bundle := messages.sessionMessages[0]
	assert.Equal(t, "task-target", bundle.taskID)
	assert.Equal(t, "session-target", bundle.sessionID)
	assert.Equal(t, "clarification_request", bundle.messageType)
	meta, ok := bundle.metadata["session_resume"].(*clarification.SessionResumeMeta)
	require.True(t, ok)
	assert.Equal(t, first.ApprovalID, meta.ApprovalID)
	assert.Equal(t, "task-caller", meta.CallerTaskID)
	assert.Equal(t, "session-target", meta.TargetSessionID)
	assert.Equal(t, "recover the target", meta.InstructionsPreview)

	second, err := svc.RequestSessionResumeApproval(ctx, "task-caller", "session-caller", "session-target", req)
	require.NoError(t, err)
	assert.Equal(t, first.ApprovalID, second.ApprovalID)
	assert.Len(t, messages.sessionMessages, 1, "duplicate retry must not create a second bundle")
}

func TestResolveSessionResumeApprovalExecutesOnceWithOriginalPayload(t *testing.T) {
	svc, messages := newSessionResumeFixture(t)
	requestCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	req := HandoffRequest{Instructions: "exact instructions", AttachedSessionIDs: nil, Discovery: "related"}
	record, err := svc.RequestSessionResumeApproval(requestCtx, "task-caller", "session-caller", "session-target", req)
	require.NoError(t, err)

	var calls int
	var got HandoffRequest
	svc.sessionResumeEligibility = func(context.Context, *models.TaskSession) error { return nil }
	svc.sessionResumeExecutor = func(_ context.Context, sessionID string, req HandoffRequest) (ResumeHandoffResult, error) {
		calls++
		got = req
		return ResumeHandoffResult{Sent: true}, nil
	}
	approverCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "approver"})
	require.NoError(t, svc.ResolveSessionResumeApproval(approverCtx, "task-caller", record.ApprovalID, clarification.SessionResumeDecisionApprove))
	require.Equal(t, 1, calls)
	assert.Equal(t, "exact instructions", got.Instructions)
	assert.Equal(t, "related", got.Discovery)

	stored, err := svc.GetSessionResumeApproval(requestCtx, "task-caller", record.ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusExecuted, stored.Status)
	assert.Equal(t, "approver", stored.ApproverUserID)
	assert.Equal(t, "executed", stored.Outcome)
	assert.False(t, stored.ResolvedAt.IsZero())

	// A repeated delivery of the same decision must not resume twice.
	require.NoError(t, svc.ResolveSessionResumeApproval(approverCtx, "task-caller", record.ApprovalID, clarification.SessionResumeDecisionApprove))
	assert.Equal(t, 1, calls)
	assert.NotEmpty(t, messages.sessionMessages, "requester receives a terminal notice")
}

func TestResolveSessionResumeApprovalRejectsWithoutExecution(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	requestCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	record, err := svc.RequestSessionResumeApproval(requestCtx, "task-caller", "session-caller", "session-target", HandoffRequest{Instructions: "x"})
	require.NoError(t, err)
	called := false
	svc.sessionResumeExecutor = func(context.Context, string, HandoffRequest) (ResumeHandoffResult, error) {
		called = true
		return ResumeHandoffResult{}, nil
	}
	approverCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "approver"})
	require.NoError(t, svc.ResolveSessionResumeApproval(approverCtx, "task-caller", record.ApprovalID, clarification.SessionResumeDecisionReject))
	assert.False(t, called)
	stored, err := svc.GetSessionResumeApproval(requestCtx, "task-caller", record.ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusRejected, stored.Status)
}

func TestResolveSessionResumeApprovalRequiresHumanIdentity(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	record, err := svc.RequestSessionResumeApproval(context.Background(), "task-caller", "session-caller", "session-target", HandoffRequest{Instructions: "x"})
	require.NoError(t, err)
	svc.sessionResumeExecutor = func(context.Context, string, HandoffRequest) (ResumeHandoffResult, error) {
		t.Fatal("resume must not run without a human identity")
		return ResumeHandoffResult{}, nil
	}
	err = svc.ResolveSessionResumeApproval(context.Background(), "task-caller", record.ApprovalID, clarification.SessionResumeDecisionApprove)
	require.Error(t, err)
}

func TestGetSessionResumeApprovalExpires(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	record, err := svc.RequestSessionResumeApproval(ctx, "task-caller", "session-caller", "session-target", HandoffRequest{Instructions: "x"})
	require.NoError(t, err)

	previousNow := sessionResumeApprovalNow
	sessionResumeApprovalNow = func() time.Time { return record.ExpiresAt.Add(time.Second) }
	t.Cleanup(func() { sessionResumeApprovalNow = previousNow })

	stored, err := svc.GetSessionResumeApproval(ctx, "task-caller", record.ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusExpired, stored.Status)
}

func TestResolveSessionResumeApprovalIneligibleTargetFailsWithoutExecution(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	record, err := svc.RequestSessionResumeApproval(ctx, "task-caller", "session-caller", "session-target", HandoffRequest{Instructions: "x"})
	require.NoError(t, err)
	svc.sessionResumeEligibility = func(context.Context, *models.TaskSession) error { return ErrSessionNotEligible }
	svc.sessionResumeExecutor = func(context.Context, string, HandoffRequest) (ResumeHandoffResult, error) {
		t.Fatal("ineligible target must not resume")
		return ResumeHandoffResult{}, nil
	}
	approverCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "approver"})
	require.NoError(t, svc.ResolveSessionResumeApproval(approverCtx, "task-caller", record.ApprovalID, clarification.SessionResumeDecisionApprove))
	stored, err := svc.GetSessionResumeApproval(ctx, "task-caller", record.ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusFailed, stored.Status)
	assert.Equal(t, "target session is no longer eligible", stored.Error)
}

func TestRequestSessionResumeApprovalRejectsCrossWorkspace(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	repo := svc.repo.(interface {
		GetWorkspace(context.Context, string) (*models.Workspace, error)
		CreateWorkspace(context.Context, *models.Workspace) error
		CreateWorkflow(context.Context, *models.Workflow) error
		CreateTask(context.Context, *models.Task) error
		CreateTaskSession(context.Context, *models.TaskSession) error
	})
	seedSessionResumeTask(t, repo, "ws-other", "task-other", "session-other")
	_, err := svc.RequestSessionResumeApproval(context.Background(), "task-caller", "session-caller", "session-other", HandoffRequest{Instructions: "x"})
	require.ErrorIs(t, err, ErrSessionResumeCrossWorkspace)
}

func TestResolveSessionResumeApprovalFailureIsTerminal(t *testing.T) {
	svc, _ := newSessionResumeFixture(t)
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "requester"})
	record, err := svc.RequestSessionResumeApproval(ctx, "task-caller", "session-caller", "session-target", HandoffRequest{Instructions: "x"})
	require.NoError(t, err)
	svc.sessionResumeEligibility = func(context.Context, *models.TaskSession) error { return nil }
	svc.sessionResumeExecutor = func(context.Context, string, HandoffRequest) (ResumeHandoffResult, error) {
		return ResumeHandoffResult{}, errors.New("provider exploded with secret text")
	}
	approverCtx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "approver"})
	require.NoError(t, svc.ResolveSessionResumeApproval(approverCtx, "task-caller", record.ApprovalID, clarification.SessionResumeDecisionApprove))
	stored, err := svc.GetSessionResumeApproval(ctx, "task-caller", record.ApprovalID)
	require.NoError(t, err)
	assert.Equal(t, clarification.SessionResumeStatusFailed, stored.Status)
	assert.Equal(t, "resume failed", stored.Error)
	assert.NotContains(t, stored.Error, "secret")
}
