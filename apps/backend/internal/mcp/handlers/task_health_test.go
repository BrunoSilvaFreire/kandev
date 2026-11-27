package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentusage "github.com/kandev/kandev/internal/agent/usage"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/orchestrator"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type fakeSessionResumeApprovals struct {
	record clarification.SessionResumeApprovalRecord
	err    error
	got    clarification.SessionResumeApprovalRecord
}

func (f *fakeSessionResumeApprovals) RequestSessionResumeApproval(
	_ context.Context, callerTaskID, callerSessionID, targetSessionID string, req orchestrator.HandoffRequest,
) (clarification.SessionResumeApprovalRecord, error) {
	f.got = clarification.SessionResumeApprovalRecord{
		CallerTaskID: callerTaskID, CallerSessionID: callerSessionID,
		TargetSessionID: targetSessionID, Instructions: req.Instructions,
	}
	if f.err != nil {
		return clarification.SessionResumeApprovalRecord{}, f.err
	}
	return f.record, nil
}

func (f *fakeSessionResumeApprovals) GetSessionResumeApproval(
	_ context.Context, callerTaskID, approvalID string,
) (clarification.SessionResumeApprovalRecord, error) {
	if f.err != nil {
		return clarification.SessionResumeApprovalRecord{}, f.err
	}
	return f.record, nil
}

type fakeHandoffResumer struct {
	result          orchestrator.ResumeHandoffResult
	err             error
	cache           orchestrator.SessionCacheEstimate
	gotSessionID    string
	gotInstructions string
}

func (f *fakeHandoffResumer) ResumeWithHandoff(_ context.Context, sessionID string, req orchestrator.HandoffRequest) (orchestrator.ResumeHandoffResult, error) {
	f.gotSessionID = sessionID
	f.gotInstructions = req.Instructions
	return f.result, f.err
}

func (f *fakeHandoffResumer) SessionCacheEstimate(context.Context, string) orchestrator.SessionCacheEstimate {
	return f.cache
}

type fakeUtilizationProvider struct {
	usage map[string]*agentusage.ProviderUsage
	errs  map[string]error
}

func (f *fakeUtilizationProvider) GetUsage(_ context.Context, profileID string) (*agentusage.ProviderUsage, error) {
	if err := f.errs[profileID]; err != nil {
		return nil, err
	}
	return f.usage[profileID], nil
}

func seedReachTaskWithSession(t *testing.T, f *sameStepMoveFixture, taskID, sessionID string, parentID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, f.repo.CreateTask(ctx, &models.Task{
		ID: taskID, WorkspaceID: f.workspaceID, WorkflowID: f.workflowID, WorkflowStepID: f.stepID,
		ParentID: parentID, Title: taskID, State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, f.repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: sessionID, TaskID: taskID, State: models.TaskSessionStateWaitingForInput, IsPrimary: true, StartedAt: now, UpdatedAt: now,
	}))
}

// @covers AC-TASKS-MCPOPS-004.1
func TestHandleResumeSessionWithHandoff_ReachAndDispatch(t *testing.T) {
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-own", state: models.TaskSessionStateWaitingForInput, primary: true,
	})
	seedReachTaskWithSession(t, fixture, "task-child", "session-child", fixture.taskID)
	seedReachTaskWithSession(t, fixture, "task-stranger", "session-stranger", "")

	resumer := &fakeHandoffResumer{result: orchestrator.ResumeHandoffResult{Handoff: "h", Prompt: "p", Sent: true}}
	handler := fixture.handler(t, nil)
	handler.sessionHandoffResumer = resumer

	t.Run("own task session is allowed", func(t *testing.T) {
		response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
			"session_id": "session-own", "caller_task_id": fixture.taskID,
		}))
		require.NoError(t, err)
		require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
		assert.Equal(t, "session-own", resumer.gotSessionID)
	})

	t.Run("direct child session is allowed", func(t *testing.T) {
		response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
			"session_id": "session-child", "caller_task_id": fixture.taskID, "instructions": "focus",
		}))
		require.NoError(t, err)
		require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
		assert.Equal(t, "focus", resumer.gotInstructions)
	})

	t.Run("session outside the caller's reach requires approval", func(t *testing.T) {
		approvals := &fakeSessionResumeApprovals{record: clarification.SessionResumeApprovalRecord{
			ApprovalID: "resume-1", CallerTaskID: fixture.taskID, CallerSessionID: "session-own",
			TargetTaskID: "task-stranger", TargetSessionID: "session-stranger",
			Status:    clarification.SessionResumeStatusPending,
			ExpiresAt: time.Now().Add(time.Hour),
		}}
		handler.sessionResumeApprovals = approvals
		resumer.gotSessionID = ""
		response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
			"session_id": "session-stranger", "caller_task_id": fixture.taskID,
			"caller_session_id": "session-own", "instructions": "focus",
		}))
		require.NoError(t, err)
		require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
		assert.Empty(t, resumer.gotSessionID, "cross-task resume must not dispatch before approval")
		assert.Equal(t, "session-stranger", approvals.got.TargetSessionID)
		var body map[string]interface{}
		require.NoError(t, json.Unmarshal(response.Payload, &body))
		assert.Equal(t, "approval_required", body["status"])
		assert.Equal(t, "resume-1", body["approval_id"])
	})

	t.Run("empty caller task is refused", func(t *testing.T) {
		response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
			"session_id": "session-own",
		}))
		require.NoError(t, err)
		assertWSError(t, response, ws.ErrorCodeValidation)
	})
}

// @covers AC-TASKS-MCPOPS-004.1
func TestHandleResumeSessionWithHandoff_ErrorMapping(t *testing.T) {
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-own", state: models.TaskSessionStateWaitingForInput, primary: true,
	})
	cases := []struct {
		name     string
		err      error
		wantCode string
	}{
		{name: "task completed", err: orchestrator.ErrTaskCompleted, wantCode: ws.ErrorCodeValidation},
		{name: "not eligible", err: orchestrator.ErrSessionNotEligible, wantCode: ws.ErrorCodeValidation},
		{name: "provider unavailable", err: orchestrator.ErrProviderUnavailable, wantCode: ws.ErrorCodeValidation},
		{name: "extraction failed", err: orchestrator.ErrExtractionFailed, wantCode: ws.ErrorCodeInternalError},
		{name: "context reset failed", err: fmt.Errorf("provider reset: %w", orchestrator.ErrContextResetFailed), wantCode: ws.ErrorCodeInternalError},
		{name: "prompt dispatch failed", err: fmt.Errorf("dispatch: %w", orchestrator.ErrPromptDispatchFailed), wantCode: ws.ErrorCodeInternalError},
		{name: "empty handoff", err: orchestrator.ErrResumeHandoffEmpty, wantCode: ws.ErrorCodeInternalError},
		{name: "forbidden", err: service.ErrForbidden, wantCode: ws.ErrorCodeForbidden},
		{name: "session not found", err: errors.New("session not found: x"), wantCode: ws.ErrorCodeNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := fixture.handler(t, nil)
			handler.sessionHandoffResumer = &fakeHandoffResumer{err: tc.err}
			response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
				"session_id": "session-own", "caller_task_id": fixture.taskID,
			}))
			require.NoError(t, err)
			assertWSError(t, response, tc.wantCode)
			if tc.name == "context reset failed" {
				var body map[string]any
				require.NoError(t, json.Unmarshal(response.Payload, &body))
				assert.Equal(t, "context_reset_failed", body["message"])
				assert.Equal(t, "context_reset_failed", body["details"].(map[string]any)["error_code"])
			}
		})
	}
	t.Run("unsent handoff without error is rejected", func(t *testing.T) {
		handler := fixture.handler(t, nil)
		handler.sessionHandoffResumer = &fakeHandoffResumer{
			result: orchestrator.ResumeHandoffResult{Handoff: "h", Prompt: "p", Sent: false},
		}
		response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
			"session_id": "session-own", "caller_task_id": fixture.taskID,
		}))
		require.NoError(t, err)
		assertWSError(t, response, ws.ErrorCodeInternalError)
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Payload, &body))
		assert.Equal(t, "prompt_dispatch_failed", body["message"])
	})
}

// @covers AC-TASKS-MCPOPS-004.1
func TestHandleResumeSessionWithHandoff_RejectsOversizedInstructions(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	handler := fixture.handler(t, nil)
	handler.sessionHandoffResumer = &fakeHandoffResumer{}
	response, err := handler.handleResumeSessionWithHandoff(context.Background(), makeWSMessage(t, ws.ActionMCPResumeSessionWithHandoff, map[string]interface{}{
		"session_id": "session-own", "caller_task_id": fixture.taskID,
		"instructions": strings.Repeat("x", maxResumeHandoffInstructionsBytes+1),
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}

// @covers AC-TASKS-MCPOPS-004.2
func TestHandleGetTaskHealth(t *testing.T) {
	fixture := newSameStepMoveFixture(t, sameStepMoveSession{
		id: "session-running", state: models.TaskSessionStateRunning, primary: true,
	})
	_, err := fixture.svc.SetTaskCompletionCriteria(context.Background(), fixture.taskID, service.SetTaskCompletionCriteriaRequest{
		ExpectedRevision: 0,
		Criteria:         []models.TaskCompletionCriterion{{ID: "criterion-1", Description: "Required checks pass"}},
	})
	require.NoError(t, err)

	handler := fixture.handler(t, nil)
	handler.sessionHandoffResumer = &fakeHandoffResumer{cache: orchestrator.SessionCacheEstimate{
		Status: orchestrator.SessionCacheStatusWarm, Estimate: true,
	}}
	response, err := handler.handleGetTaskHealth(context.Background(), makeWSMessage(t, ws.ActionMCPGetTaskHealth, map[string]interface{}{
		"task_id": fixture.taskID,
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
	var result taskHealthResponse
	require.NoError(t, json.Unmarshal(response.Payload, &result))
	assert.Equal(t, fixture.taskID, result.TaskID)
	assert.Equal(t, "IN_PROGRESS", result.State)
	assert.Equal(t, "Work", result.CurrentStep)
	require.Len(t, result.Sessions, 1)
	assert.Equal(t, "session-running", result.Sessions[0].SessionID)
	require.NotNil(t, result.Sessions[0].Cache)
	assert.Equal(t, orchestrator.SessionCacheStatusWarm, result.Sessions[0].Cache.Status)
	require.NotNil(t, result.Gate)
	assert.Equal(t, true, result.Gate["blocked"])
	assert.Empty(t, result.PendingQuestions)
}

// @covers AC-TASKS-MCPOPS-004.3
func TestHandleGetAgentProfileUtilization(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	handler := fixture.handler(t, nil)
	handler.profileUsageProvider = &fakeUtilizationProvider{
		usage: map[string]*agentusage.ProviderUsage{
			"known": {Windows: []agentusage.UtilizationWindow{{UtilizationPct: 25}}},
		},
		errs: map[string]error{"unavailable": errors.New("boom")},
	}
	response, err := handler.handleGetAgentProfileUtilization(context.Background(), makeWSMessage(t, ws.ActionMCPGetAgentProfileUtilization, map[string]interface{}{
		"profile_ids": []string{"known", "unknown", "unavailable"},
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, response.Type, "payload: %s", string(response.Payload))
	var result struct {
		Profiles []agentusage.UtilizationItem `json:"profiles"`
	}
	require.NoError(t, json.Unmarshal(response.Payload, &result))
	require.Len(t, result.Profiles, 3)
	states := make(map[string]string, len(result.Profiles))
	for _, item := range result.Profiles {
		states[item.ProfileID] = item.State
	}
	assert.Equal(t, agentusage.UtilizationStateKnown, states["known"])
	assert.Equal(t, agentusage.UtilizationStateUnknown, states["unknown"])
	assert.Equal(t, agentusage.UtilizationStateUnavailable, states["unavailable"])
}

// @covers AC-TASKS-MCPOPS-004.3
func TestHandleGetAgentProfileUtilization_RejectsTooManyIDs(t *testing.T) {
	fixture := newSameStepMoveFixture(t)
	ids := make([]string, agentusage.MaxUtilizationProfileIDs+1)
	for index := range ids {
		ids[index] = strings.Repeat("p", 3) + string(rune('a'+index%26))
		ids[index] += string(rune('0' + index/26))
	}
	response, err := fixture.handler(t, nil).handleGetAgentProfileUtilization(context.Background(), makeWSMessage(t, ws.ActionMCPGetAgentProfileUtilization, map[string]interface{}{
		"profile_ids": ids,
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
}
