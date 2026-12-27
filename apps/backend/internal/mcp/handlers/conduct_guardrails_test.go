// @doc-scout owner="mcp/handlers" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package handlers

// Acceptance checks for the conduct guardrails: structured evidence, the open
// review-item gate, and the append-only ledger surfaced in task health.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/orchestrator/messagequeue"
	"github.com/kandev/kandev/internal/task/dto"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	workflowmodels "github.com/kandev/kandev/internal/workflow/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// @covers AC2
func TestVerifyEvidenceRejectsNotRun(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-conduct", "wf-conduct", "task-evidence", "sess-evidence", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-evidence", "rev-conduct-1")
	seedGoTestRun(t, repo, "task-evidence", "sess-evidence")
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

// @covers AC2
func TestVerifyEvidenceNormalizesWhitespaceAndRejectsEmptyProof(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-conduct-norm", "wf-conduct-norm", "task-evidence-norm", "sess-evidence-norm", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-evidence-norm", "rev-conduct-norm")
	seedGoTestRun(t, repo, "task-evidence-norm", "sess-evidence-norm")
	h := &Handlers{taskSvc: svc, taskRepo: repo, sessionRepo: repo, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	setMsg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-evidence-norm",
		"expected_revision": 0,
		"plan_revision_id":  "rev-conduct-norm",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "I5", Description: "Normalized evidence passes"},
		},
	})
	resp, err := h.handleSetTaskCompletionCriteria(ctx, setMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	// Missing both command and artifact must be refused before modifying gate.
	emptyProof := makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-evidence-norm",
		"expected_revision": 1,
		"criterion_id":      "I5",
		"sender_session_id": "sess-evidence-norm",
		"evidence": models.TaskCompletionEvidence{
			Summary: "claim without proof",
			Outcome: models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, emptyProof)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)
	gate, err := svc.GetTaskCompletionGate(ctx, "task-evidence-norm")
	require.NoError(t, err)
	assert.True(t, gate.Blocked)

	// Leading/trailing whitespace must normalize identically before write and read-back.
	padded := makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-evidence-norm",
		"expected_revision": 1,
		"criterion_id":      " I5 ",
		"sender_session_id": "sess-evidence-norm",
		"evidence": models.TaskCompletionEvidence{
			Summary:        "  suite green  ",
			Reference:      "  ref-1  ",
			Command:        "  go test ./internal/mcp/...  ",
			Artifact:       "  /tmp/out.log  ",
			ObservedResult: "  ok  ",
			Outcome:        models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, padded)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type, "padded evidence must succeed without conflict: %s", resp.Payload)

	var snapshot models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(resp.Payload, &snapshot))
	require.Len(t, snapshot.Criteria, 1)
	require.NotNil(t, snapshot.Criteria[0].Evidence)
	assert.Equal(t, "suite green", snapshot.Criteria[0].Evidence.Summary)
	assert.Equal(t, "go test ./internal/mcp/...", snapshot.Criteria[0].Evidence.Command)
	assert.Equal(t, "/tmp/out.log", snapshot.Criteria[0].Evidence.Artifact)
	assert.Equal(t, "ok", snapshot.Criteria[0].Evidence.ObservedResult)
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

	gateMsg := makeWSMessage(t, ws.ActionMCPGetTaskCompletionGate, map[string]interface{}{"task_id": "task-open-item"})
	gateResp, err := h.handleGetTaskCompletionGate(ctx, gateMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, gateResp.Type)
	var gatePayload map[string]interface{}
	require.NoError(t, json.Unmarshal(gateResp.Payload, &gatePayload))
	require.Equal(t, true, gatePayload["blocked"])
	gateOpenItems, ok := gatePayload["open_items"].([]interface{})
	require.True(t, ok, "get_task_completion_gate must expose open_items")
	require.Len(t, gateOpenItems, 1)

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

	gateResp, err = h.handleGetTaskCompletionGate(ctx, gateMsg)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(gateResp.Payload, &gatePayload))
	require.Empty(t, gatePayload["open_items"])
}

// @covers AC6
func TestGateRevisionCorrectionsAreNotConductAndEvidenceRefusalsReachTheDigest(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := mcpscope.WithPrincipal(context.Background(), mcpscope.Principal{
		WorkspaceID:     "ws-conduct-a6",
		CallerTaskID:    "task-conduct-a6",
		CallerSessionID: "auth-session-a6",
		Surface:         mcpprofile.SurfaceKanbanTask,
	})
	seedRunningTask(t, repo, "ws-conduct-a6", "wf-conduct-a6", "task-conduct-a6", "auth-session-a6", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-conduct-a6", "rev-conduct-a6")
	seedGoTestRun(t, repo, "task-conduct-a6", "auth-session-a6")
	h := &Handlers{taskSvc: svc, taskRepo: repo, sessionRepo: repo, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// 1. A missing expected_revision is corrected, not recorded.
	missingRev := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":          "task-conduct-a6",
		"plan_revision_id": "rev-conduct-a6",
		"criteria":         []models.TaskCompletionCriterion{{ID: "I1", Description: "Criterion 1"}},
	})
	resp, err := h.handleSetTaskCompletionCriteria(ctx, missingRev)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// Valid write advances gate to revision 1.
	setMsg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-conduct-a6",
		"expected_revision": 0,
		"plan_revision_id":  "rev-conduct-a6",
		"criteria":          []models.TaskCompletionCriterion{{ID: "I1", Description: "Criterion 1"}},
	})
	resp, err = h.handleSetTaskCompletionCriteria(ctx, setMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	// 2. So is a stale one.
	staleMsg := makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-conduct-a6",
		"expected_revision": 0,
		"criterion_id":      "I1",
		"evidence": models.TaskCompletionEvidence{
			Summary: "stale attempt", Command: "go test ./...", Outcome: models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, staleMsg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeConflict)
	recorded, err := repo.ListConductEvents(ctx, "task-conduct-a6", 10)
	require.NoError(t, err)
	require.Empty(t, recorded)

	// 3. Unusable evidence records its kind with the authenticated actor.
	for _, evidence := range []models.TaskCompletionEvidence{
		{Summary: "skipped", Command: "go test ./...", Outcome: models.EvidenceOutcomeNotRun},
		{Summary: "nothing cited", Outcome: models.EvidenceOutcomePass},
	} {
		resp, err = h.handleVerifyTaskCompletionCriterion(ctx, makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
			"task_id": "task-conduct-a6", "expected_revision": 1, "criterion_id": "I1", "evidence": evidence,
		}))
		require.NoError(t, err)
		assertWSError(t, resp, ws.ErrorCodeValidation)
	}

	// Verify both events via get_task_health.
	healthMsg := makeWSMessage(t, ws.ActionMCPGetTaskHealth, map[string]interface{}{"task_id": "task-conduct-a6"})
	healthResp, err := h.handleGetTaskHealth(ctx, healthMsg)
	require.NoError(t, err)
	var health map[string]interface{}
	require.NoError(t, json.Unmarshal(healthResp.Payload, &health))
	events := health["conduct_events"].([]interface{})
	require.Len(t, events, 2)
	kinds := []string{
		events[0].(map[string]interface{})["kind"].(string),
		events[1].(map[string]interface{})["kind"].(string),
	}
	assert.Contains(t, kinds, string(models.ConductKindEvidenceNotRun))
	assert.Contains(t, kinds, string(models.ConductKindEvidenceConflict))
	assert.Equal(t, "auth-session-a6", events[0].(map[string]interface{})["actor"])
	assert.Equal(t, "auth-session-a6", events[1].(map[string]interface{})["actor"])

	// Verify producer digest (list_tasks) projects the same conduct_events ledger.
	listMsg := makeWSMessage(t, ws.ActionMCPListTasks, map[string]interface{}{"workflow_id": "wf-conduct-a6"})
	listResp, err := h.handleListTasks(context.Background(), listMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, listResp.Type)
	var listPayload dto.ListTasksResponse
	require.NoError(t, json.Unmarshal(listResp.Payload, &listPayload))
	require.Len(t, listPayload.Tasks, 1)
	require.Len(t, listPayload.Tasks[0].ConductEvents, 2)
}

// @covers AC3
// @covers AC6
func TestTerminalMoveBlockedByOpenReviewItemsAuditsImmediateAndDeferred(t *testing.T) {
	svc, repo, wfCtrl, wfRepo, _ := newTestTaskServiceWithWorkflowDB(t)
	queue := messagequeue.NewServiceMemory(testLogger(t))
	ctx := context.Background()
	now := time.Now().UTC()

	require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-move-audit", Name: "Move Audit", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-move-audit", WorkspaceID: "ws-move-audit", Name: "Move Audit WF", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-rev-audit", WorkflowID: "wf-move-audit", Name: "Review", Position: 1, CreatedAt: now, UpdatedAt: now,
		Events: workflowmodels.StepEvents{Transitions: []workflowmodels.StepTransition{{
			Name: "pass", Direction: workflowmodels.TransitionDirectionForward, ToStepID: "step-done-audit",
		}}},
	}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-done-audit", WorkflowID: "wf-move-audit", Name: "Done", Position: 2, CreatedAt: now, UpdatedAt: now,
		CompleteTaskOnEnter: true,
	}))

	require.NoError(t, repo.CreateTask(ctx, &models.Task{
		ID: "task-move-audit", WorkspaceID: "ws-move-audit", WorkflowID: "wf-move-audit", WorkflowStepID: "step-rev-audit",
		Title: "Terminal Move Audit", State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "sess-imm-audit", TaskID: "task-move-audit", State: models.TaskSessionStateCompleted, IsPrimary: true, StartedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskReviewRun(ctx, &models.TaskReviewRun{ID: "run-move-audit", TaskID: "task-move-audit"}))
	require.NoError(t, repo.CreateTaskReviewFindings(ctx, []*models.TaskReviewFinding{{
		ID: "finding-move-audit", TaskID: "task-move-audit", RunID: "run-move-audit",
		Severity: models.ReviewSeverityBlocker, Status: models.ReviewFindingOpen,
		Title: "Blocker before Done", FilePath: "internal/move.go",
	}}))

	h := &Handlers{
		taskSvc: svc, taskRepo: repo, sessionRepo: repo, workflowCtrl: wfCtrl,
		messageQueue: queue, logger: testLogger(t).WithFields(),
	}
	h.SetReviewService(service.NewReviewService(repo, nil, testLogger(t)))

	// 1. Immediate terminal move attempt (session IDLE/COMPLETED) is refused and audited once.
	immCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		WorkspaceID: "ws-move-audit", CallerTaskID: "task-move-audit", CallerSessionID: "sess-imm-audit", Surface: mcpprofile.SurfaceKanbanTask,
	})
	immMove := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{
		"task_id": "task-move-audit", "transition": "pass", "sender_session_id": "sess-imm-audit",
	})
	resp, err := h.handleMoveTask(immCtx, immMove)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeTaskCompletionGateBlocked)

	taskAfterImm, err := repo.GetTask(ctx, "task-move-audit")
	require.NoError(t, err)
	require.Equal(t, "step-rev-audit", taskAfterImm.WorkflowStepID)
	require.Equal(t, v1.TaskStateInProgress, taskAfterImm.State)

	// 2. Deferred terminal move attempt (session RUNNING) is refused and audited once.
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "sess-def-audit", TaskID: "task-move-audit", State: models.TaskSessionStateRunning, StartedAt: now, UpdatedAt: now,
	}))
	defCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		WorkspaceID: "ws-move-audit", CallerTaskID: "task-move-audit", CallerSessionID: "sess-def-audit", Surface: mcpprofile.SurfaceKanbanTask,
	})
	defMove := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{
		"task_id": "task-move-audit", "transition": "pass", "sender_session_id": "sess-def-audit",
	})
	resp, err = h.handleMoveTask(defCtx, defMove)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeTaskCompletionGateBlocked)

	taskAfterDef, err := repo.GetTask(ctx, "task-move-audit")
	require.NoError(t, err)
	require.Equal(t, "step-rev-audit", taskAfterDef.WorkflowStepID)
	require.Equal(t, v1.TaskStateInProgress, taskAfterDef.State)

	// Both refusals appear in get_task_health and producer digest list_tasks.
	healthResp, err := h.handleGetTaskHealth(ctx, makeWSMessage(t, ws.ActionMCPGetTaskHealth, map[string]interface{}{"task_id": "task-move-audit"}))
	require.NoError(t, err)
	var health map[string]interface{}
	require.NoError(t, json.Unmarshal(healthResp.Payload, &health))
	conductEvents := health["conduct_events"].([]interface{})
	require.Len(t, conductEvents, 2)
	actors := []string{
		conductEvents[0].(map[string]interface{})["actor"].(string),
		conductEvents[1].(map[string]interface{})["actor"].(string),
	}
	assert.Contains(t, actors, "sess-imm-audit")
	assert.Contains(t, actors, "sess-def-audit")
	assert.Equal(t, string(models.ConductKindOpenItemsBlock), conductEvents[0].(map[string]interface{})["kind"])
	assert.Equal(t, string(models.ConductKindOpenItemsBlock), conductEvents[1].(map[string]interface{})["kind"])

	listResp, err := h.handleListTasks(ctx, makeWSMessage(t, ws.ActionMCPListTasks, map[string]interface{}{"workflow_id": "wf-move-audit"}))
	require.NoError(t, err)
	var listPayload dto.ListTasksResponse
	require.NoError(t, json.Unmarshal(listResp.Payload, &listPayload))
	require.Len(t, listPayload.Tasks, 1)
	require.Len(t, listPayload.Tasks[0].ConductEvents, 2)
}
