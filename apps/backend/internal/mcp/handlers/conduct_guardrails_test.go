// @doc-scout owner="mcp/handlers" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package handlers

// Acceptance checks for the conduct guardrails: structured evidence, the open
// review-item gate, and the append-only ledger surfaced in task health.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// @covers AC2
func TestVerifyEvidenceRejectsNotRun(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-conduct", "wf-conduct", "task-evidence", "sess-evidence", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-evidence", "rev-conduct-1")
	h := &Handlers{taskSvc: svc, taskRepo: repo, sessionRepo: repo, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	msg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-evidence",
		"expected_revision": 0,
		"plan_revision_id":  "rev-conduct-1",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "I5", Description: "PostgreSQL suite passes"},
		},
	})
	resp, err := h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	verify := makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-evidence",
		"expected_revision": 1,
		"criterion_id":      "I5",
		"sender_session_id": "sess-evidence",
		"evidence": models.TaskCompletionEvidence{
			Summary: "not executed", Outcome: models.EvidenceOutcomeNotRun,
			Command: "go test ./internal/task/repository/sqlite",
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, verify)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)
	assert.Contains(t, string(resp.Payload), "not_run")

	gate, err := svc.GetTaskCompletionGate(ctx, "task-evidence")
	require.NoError(t, err)
	assert.True(t, gate.Blocked, "a refused write must not verify the criterion")

	events, err := repo.ListConductEvents(ctx, "task-evidence", 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, models.ConductKindEvidenceNotRun, events[0].Kind)

	// A structured passing outcome is accepted and read back.
	verify = makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-evidence",
		"expected_revision": 1,
		"criterion_id":      "I5",
		"sender_session_id": "sess-evidence",
		"evidence": models.TaskCompletionEvidence{
			Summary: "suite green", Command: "go test ./internal/task/repository/sqlite -count=1",
			Artifact: "/tmp/sqlite.log", ObservedResult: "ok", Outcome: models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, verify)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)
	var snapshot models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(resp.Payload, &snapshot))
	require.Len(t, snapshot.Criteria, 1)
	require.NotNil(t, snapshot.Criteria[0].Evidence)
	assert.Equal(t, "go test ./internal/task/repository/sqlite -count=1", snapshot.Criteria[0].Evidence.Command)
	assert.Equal(t, models.EvidenceOutcomePass, snapshot.Criteria[0].Evidence.Outcome)
	assert.False(t, snapshot.Blocked)
}

// @covers AC3
// @covers AC6
func TestStepCompleteBlockedByOpenReviewItem(t *testing.T) {
	svc, repo := newTestTaskService(t)
	seedStepCompleteTarget(t, repo, "task-open-item", "session-open-item", "step-1", models.TaskSessionStateRunning)
	seedAgentProfileSnapshot(t, repo, "session-open-item", "claude-open-item")
	h := newStepCompleteHandler(t, svc, repo, &mcpRecordingEventBus{})
	h.taskRepo = repo
	h.SetReviewService(service.NewReviewService(repo, nil, testLogger(t)))

	ctx := context.Background()
	require.NoError(t, repo.CreateTaskReviewRun(ctx, &models.TaskReviewRun{ID: "run-1", TaskID: "task-open-item"}))
	require.NoError(t, repo.CreateTaskReviewFindings(ctx, []*models.TaskReviewFinding{{
		ID: "finding-open", TaskID: "task-open-item", RunID: "run-1",
		Severity: models.ReviewSeverityBlocker, Status: models.ReviewFindingOpen,
		Title: "latency regression unaddressed", FilePath: "internal/latency.go",
	}}))

	msg := makeWSMessage(t, ws.ActionMCPStepComplete, map[string]interface{}{
		"task_id": "task-open-item", "session_id": "session-open-item", "summary": "done",
	})
	resp, err := h.handleStepComplete(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)
	assert.Contains(t, string(resp.Payload), "latency regression unaddressed")

	// No signal was recorded.
	session, err := repo.GetTaskSession(ctx, "session-open-item")
	require.NoError(t, err)
	if _, ok := models.LoadPendingStepSignal(session.Metadata); ok {
		t.Fatal("a refused step_complete must not record a pending signal")
	}

	events, err := repo.ListConductEvents(ctx, "task-open-item", 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, models.ConductKindOpenItemsBlock, events[0].Kind)

	healthMsg := makeWSMessage(t, ws.ActionMCPGetTaskHealth, map[string]interface{}{"task_id": "task-open-item"})
	healthResp, err := h.handleGetTaskHealth(ctx, healthMsg)
	require.NoError(t, err)
	var health map[string]interface{}
	require.NoError(t, json.Unmarshal(healthResp.Payload, &health))
	openItems, ok := health["open_items"].([]interface{})
	require.True(t, ok)
	require.Len(t, openItems, 1)
	conductEvents, ok := health["conduct_events"].([]interface{})
	require.True(t, ok)
	require.Len(t, conductEvents, 1)

	// Resolving the finding unblocks the signal and empties open_items.
	_, err = h.reviewService.UpdateFindingStatus(ctx, "finding-open", models.ReviewFindingResolved)
	require.NoError(t, err)
	resp, err = h.handleStepComplete(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	healthResp, err = h.handleGetTaskHealth(ctx, healthMsg)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(healthResp.Payload, &health))
	require.Empty(t, health["open_items"])
}
