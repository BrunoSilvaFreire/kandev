package handlers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/clarification"
	clarificationprotocol "github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	workflowmodels "github.com/kandev/kandev/internal/workflow/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleGetTaskCompletionGate(t *testing.T) {
	svc, repo, wfCtrl, _ := newTestTaskServiceWithWorkflow(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-cg1", "wf-cg1", "task-cg1", "sess-cg1", "step-1")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// 1. Missing task_id
	msg := makeWSMessage(t, ws.ActionMCPGetTaskCompletionGate, map[string]interface{}{})
	resp, err := h.handleGetTaskCompletionGate(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// 2. Non-existent task
	msg = makeWSMessage(t, ws.ActionMCPGetTaskCompletionGate, map[string]interface{}{"task_id": "nonexistent"})
	resp, err = h.handleGetTaskCompletionGate(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeNotFound)

	// 3. Valid task without criteria
	msg = makeWSMessage(t, ws.ActionMCPGetTaskCompletionGate, map[string]interface{}{"task_id": "task-cg1"})
	resp, err = h.handleGetTaskCompletionGate(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	var snapshot models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(resp.Payload, &snapshot))
	assert.False(t, snapshot.Blocked)
	assert.Empty(t, snapshot.Criteria)
}

func seedApprovedPlanRevisionForTask(t *testing.T, ctx context.Context, db *sqlx.DB, taskID, revID string) {
	t.Helper()
	now := time.Now().UTC()
	writeVersion := "wv-" + revID
	_, err := db.ExecContext(ctx, `
		INSERT INTO task_plans (id, task_id, title, content, created_by, created_at, updated_at, write_version)
		VALUES (?, ?, 'Plan', 'Plan content', 'agent', ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET write_version = excluded.write_version
	`, "plan-"+taskID, taskID, now, now, writeVersion)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO task_plan_revisions (id, task_id, revision_number, title, content, author_kind, author_name, workflow_step_id, created_at, updated_at, write_version)
		VALUES (?, ?, 1, 'Plan', 'Plan content', 'agent', 'architect', 'step-plan', ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET write_version = excluded.write_version
	`, revID, taskID, now, now, writeVersion)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO task_plan_approval_receipts (id, task_id, plan_revision_id, write_version, decision, subject_edited, created_at)
		VALUES (?, ?, ?, ?, 'approve', 0, ?)
		ON CONFLICT(id) DO NOTHING
	`, "receipt-"+revID, taskID, revID, writeVersion, now)
	require.NoError(t, err)
}

func TestHandleRecordPlanMinorApprovalValidationAndBaseline(t *testing.T) {
	svc, repo, wfCtrl, _, _ := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-minor-h", "wf-minor-h", "task-minor-h", "sess-minor-h", "step-arch")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// Missing summary/attestation is a validation error.
	missingSummary := makeWSMessage(t, ws.ActionMCPRecordPlanMinorApproval, map[string]interface{}{
		"task_id": "task-minor-h", "expected_revision": 0, "attestation": "attest",
		"increments":        []map[string]interface{}{{"id": "I1", "description": "Increment 1"}},
		"sender_session_id": "sess-minor-h",
	})
	resp, err := h.handleRecordPlanMinorApproval(ctx, missingSummary)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// No human baseline exists, so the mapping must surface the stable code.
	noBaseline := makeWSMessage(t, ws.ActionMCPRecordPlanMinorApproval, map[string]interface{}{
		"task_id": "task-minor-h", "expected_revision": 0, "summary": "clarify", "attestation": "attest",
		"increments":        []map[string]interface{}{{"id": "I1", "description": "Increment 1"}},
		"sender_session_id": "sess-minor-h",
	})
	resp, err = h.handleRecordPlanMinorApproval(ctx, noBaseline)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeConflict)
	assert.Contains(t, string(resp.Payload), "minor_approval_no_human_baseline")
}

func TestCriteriaChangeApprovalRecoversArchitectHandoff(t *testing.T) {
	svc, repo, wfCtrl, wfRepo, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	const taskID = "task-criteria-change-recovery"
	const sessionID = "session-criteria-change-recovery"
	const pendingID = "pending-criteria-change-recovery"
	const planRevisionID = "rev-criteria-change-recovery"
	seedRunningTask(t, repo, "ws-criteria-change-recovery", "wf-criteria-change-recovery", taskID, sessionID, "step-architect")
	seedApprovedPlanRevisionForTask(t, ctx, db, taskID, planRevisionID)

	now := time.Now().UTC()
	architect := &workflowmodels.WorkflowStep{
		ID: "step-architect", WorkflowID: "wf-criteria-change-recovery", Name: "Architect", Position: 0,
		CreatedAt: now, UpdatedAt: now,
		Events: workflowmodels.StepEvents{Transitions: []workflowmodels.StepTransition{{
			Name: "implement", Direction: workflowmodels.TransitionDirectionForward, ToStepID: "step-implement",
		}}},
	}
	require.NoError(t, wfRepo.CreateStep(ctx, architect))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-implement", WorkflowID: "wf-criteria-change-recovery", Name: "Implement", Position: 1,
		CreatedAt: now, UpdatedAt: now,
	}))

	criteria, err := svc.SetTaskCompletionCriteria(ctx, taskID, service.SetTaskCompletionCriteriaRequest{
		PlanRevisionID: planRevisionID,
		Criteria: []models.TaskCompletionCriterion{
			{ID: "I1", Description: "Approval request is durable", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I1"}},
			{ID: "I2", Description: "Human decision is atomic", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I2"}},
			{ID: "I3", Description: "Old architect increment", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I3"}},
		},
	})
	require.NoError(t, err)
	for _, id := range []string{"I1", "I2"} {
		_, err := svc.VerifyTaskCompletionCriterion(ctx, taskID, service.VerifyTaskCompletionCriterionRequest{
			ExpectedRevision: criteria.Revision,
			CriterionID:      id,
			Evidence: models.TaskCompletionEvidence{
				Subject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: id},
				Summary: "Verified before the criteria replacement.",
				Command: "go test ./...", Outcome: models.EvidenceOutcomePass,
			},
		})
		require.NoError(t, err)
	}

	// A plan-bound gate can become stale when the approved revision advances.
	// The fixture uses the current approved receipt but an old binding to model
	// the gate blocker that the human approval is intended to repair.
	_, err = db.ExecContext(ctx, `UPDATE task_completion_sets SET plan_write_version = ? WHERE task_id = ?`, "wv-previous-architect", taskID)
	require.NoError(t, err)
	staleGate, err := svc.GetTaskCompletionGate(ctx, taskID)
	require.NoError(t, err)
	require.True(t, staleGate.PlanStale)

	question := clarification.ApprovalQuestion("Replace completion criteria")
	change := &clarificationprotocol.TaskCompletionCriteriaChangeApproval{
		ExpectedRevision: staleGate.Revision,
		PlanRevisionID:   planRevisionID,
		PlanWriteVersion: "wv-" + planRevisionID,
		OldCriteria: []clarificationprotocol.CompletionCriterion{
			{ID: "I1", Description: "Approval request is durable", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
			{ID: "I2", Description: "Human decision is atomic", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I2"}},
			{ID: "I3", Description: "Old architect increment", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}},
		},
		ProposedCriteria: []clarificationprotocol.CompletionCriterion{
			{ID: "I1", Description: "Approval request is durable", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
			{ID: "I2", Description: "Human decision is atomic", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I2"}},
			{ID: "I3", Description: "Implement the approved replacement", EvidenceSubject: clarificationprotocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}},
		},
		Rationale: "The newly approved plan replaces the old I3 scope.",
	}
	meta := clarificationprotocol.ApprovalMeta{Subject: clarificationprotocol.ApprovalSubjectTaskCompletionCriteriaChange, Title: "Replace completion criteria", CriteriaChange: change}
	questionData, err := json.Marshal(question)
	require.NoError(t, err)
	var questionMeta map[string]interface{}
	require.NoError(t, json.Unmarshal(questionData, &questionMeta))
	metaData, err := json.Marshal(meta)
	require.NoError(t, err)
	var approvalMeta map[string]interface{}
	require.NoError(t, json.Unmarshal(metaData, &approvalMeta))
	turnID := "turn-criteria-change-recovery"
	require.NoError(t, repo.CreateTurn(ctx, &models.Turn{
		ID: turnID, TaskSessionID: sessionID, TaskID: taskID, StartedAt: now, CreatedAt: now,
	}))
	require.NoError(t, repo.CreateMessage(ctx, &models.Message{
		ID: "message-" + pendingID, TaskSessionID: sessionID, TaskID: taskID, TurnID: turnID,
		AuthorType: models.MessageAuthorAgent, Type: models.MessageTypeClarificationRequest,
		Metadata: map[string]interface{}{
			"pending_id": pendingID, "question_id": clarification.ApprovalQuestionID,
			"question": questionMeta, "status": "pending", "approval": approvalMeta,
		},
		CreatedAt: now,
	}))

	inbox, err := repo.ListPendingInteractions(ctx, models.PendingInteractionFilter{SessionIDs: []string{sessionID}})
	require.NoError(t, err)
	require.Len(t, inbox, 1)
	assert.Equal(t, pendingID, inbox[0].Metadata["pending_id"], "approval request should be in the durable Needs-you projection")

	store := clarification.NewStore(time.Minute)
	store.CreateRequest(&clarification.Request{
		PendingID: pendingID, SessionID: sessionID, TaskID: taskID,
		Questions: []clarification.Question{question}, Approval: &meta,
	})
	waitEntered := make(chan struct{}, 1)
	store.SetOnWaitEntered(func(string) { waitEntered <- struct{}{} })
	waitDone := make(chan error, 1)
	go func() {
		_, waitErr := store.WaitForResponse(ctx, pendingID)
		waitDone <- waitErr
	}()
	select {
	case <-waitEntered:
	case <-time.After(time.Second):
		t.Fatal("approval waiter did not start")
	}
	resolver := clarification.NewResolver(
		store, repo, criteriaChangeResolverMessageCreator{repo: repo}, allowCriteriaChangeTaskAccess{},
		nil, nil, nil, testLogger(t),
	)
	answerCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-reviewer", Role: authn.RoleAdmin, Synthetic: false})
	resolution, claimed, err := resolver.ResolveBundle(answerCtx, pendingID, clarification.Outcome{Answers: []clarification.Answer{{
		QuestionID:      clarification.ApprovalQuestionID,
		SelectedOptions: []string{clarificationprotocol.ApprovalDecisionApprove},
		CustomText:      "Approved the revised scope from the current plan.",
	}}})
	require.NoError(t, err)
	require.True(t, claimed)
	require.Equal(t, "answered", resolution.Status)
	require.NoError(t, <-waitDone, "active agent waiter should receive the committed approval")

	updated, err := svc.GetTaskCompletionGate(ctx, taskID)
	require.NoError(t, err)
	assert.False(t, updated.PlanStale, "approval should clear the plan_revision_stale blocker")
	assert.Equal(t, planRevisionID, updated.PlanRevisionID)
	assert.True(t, updated.Criteria[0].VerifiedRevision > 0, "unchanged I1 evidence should survive")
	assert.True(t, updated.Criteria[1].VerifiedRevision > 0, "unchanged I2 evidence should survive")
	assert.Equal(t, int64(0), updated.Criteria[2].VerifiedRevision, "replacement I3 must stay unverified")
	assert.True(t, updated.Blocked, "unverified replacement work must continue to block completion")

	move := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}
	moveMessage := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{
		"task_id": taskID, "transition": "implement", "dry_run": true,
	})
	moveResponse, err := move.handleMoveTask(ctx, moveMessage)
	require.NoError(t, err)
	if moveResponse.Type == ws.MessageTypeError {
		t.Fatalf("Implement handoff dry-run remained blocked after approval: %s", moveResponse.Payload)
	}
	var moveResult moveDryRunResponse
	require.NoError(t, json.Unmarshal(moveResponse.Payload, &moveResult))
	assert.Equal(t, "step-implement", moveResult.WorkflowStepID)
	assert.Equal(t, "would_defer", moveResult.Disposition, "active Architect turn should defer the handoff until turn end")
	assert.NotNil(t, moveResult.GateAdvisory)
	assert.Equal(t, false, moveResult.GateAdvisory["plan_stale"])
}

type allowCriteriaChangeTaskAccess struct{}

func (allowCriteriaChangeTaskAccess) AuthorizeTaskAccess(context.Context, string) error { return nil }

type criteriaChangeResolverMessageCreator struct {
	repo interface {
		CompleteActiveClarificationBundle(context.Context, string, string, map[string]interface{}) ([]*models.Message, bool, error)
		FinalizeClarificationResponseDelivery(context.Context, string, string, []*models.Message) ([]*models.Message, bool, error)
		RestoreActiveClarificationBundle(context.Context, string, string, []*models.Message) ([]*models.Message, bool, error)
	}
}

func (c criteriaChangeResolverMessageCreator) CreateClarificationRequestMessages(ctx context.Context, taskID, sessionID, pendingID string, questions []clarification.Question, clarificationContext string, approval *clarification.ApprovalMeta) ([]string, error) {
	return nil, nil
}

func (c criteriaChangeResolverMessageCreator) UpdateClarificationMessage(ctx context.Context, sessionID, pendingID, questionID, status string, answer *clarification.Answer) error {
	return nil
}

func (c criteriaChangeResolverMessageCreator) CompleteActiveClarificationBundle(ctx context.Context, pendingID, status string, responses map[string]interface{}) ([]*models.Message, bool, error) {
	return c.repo.CompleteActiveClarificationBundle(ctx, pendingID, status, responses)
}

func (c criteriaChangeResolverMessageCreator) FinalizeClarificationResponseDelivery(ctx context.Context, pendingID, status string, claimed []*models.Message) ([]*models.Message, bool, error) {
	return c.repo.FinalizeClarificationResponseDelivery(ctx, pendingID, status, claimed)
}

func (c criteriaChangeResolverMessageCreator) RestoreActiveClarificationBundle(ctx context.Context, pendingID, status string, claimed []*models.Message) ([]*models.Message, bool, error) {
	return c.repo.RestoreActiveClarificationBundle(ctx, pendingID, status, claimed)
}

func (c criteriaChangeResolverMessageCreator) PublishClarificationBundleUpdates(context.Context, []*models.Message) error {
	return nil
}

func TestHandleSetTaskCompletionCriteria(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-cg2", "wf-cg2", "task-cg2", "sess-cg2", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-cg2", "rev-1")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// 1. Empty criteria rejected
	msg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-cg2",
		"expected_revision": 0,
		"criteria":          []models.TaskCompletionCriterion{},
	})
	resp, err := h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// 2. Set valid criteria
	msg = makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-cg2",
		"expected_revision": 0,
		"plan_revision_id":  "rev-1",
		"sender_session_id": "sess-cg2",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
			{ID: "inc-2", Description: "Implement increment 2"},
		},
	})
	resp, err = h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	var snapshot models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(resp.Payload, &snapshot))
	assert.True(t, snapshot.Blocked)
	assert.Equal(t, int64(1), snapshot.Revision)
	assert.Equal(t, "rev-1", snapshot.PlanRevisionID)
	require.Len(t, snapshot.Criteria, 2)
	assert.Equal(t, "plan_increment", snapshot.Criteria[0].EvidenceSubject.Kind)
	assert.Equal(t, "inc-1", snapshot.Criteria[0].EvidenceSubject.ID)

	// 3. Stale expected_revision fails with CONFLICT
	msg = makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-cg2",
		"expected_revision": 0, // Current is 1
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Updated increment 1"},
		},
	})
	resp, err = h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeConflict)

	// 4. Agent attempting to weaken/remove unmet criteria without human confirmation fails with CONFLICT
	msg = makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-cg2",
		"expected_revision": 1,
		"sender_session_id": "sess-cg2",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
			// inc-2 removed!
		},
	})
	resp, err = h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeConflict)
}

func TestHandleVerifyTaskCompletionCriterion(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-cg3", "wf-cg3", "task-cg3", "sess-cg3", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-cg3", "rev-cg3-1")
	seedGoTestRun(t, repo, "task-cg3", "sess-cg3")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// Register 1 criterion
	msg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-cg3",
		"expected_revision": 0,
		"plan_revision_id":  "rev-cg3-1",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
		},
	})
	resp, err := h.handleSetTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	// Missing summary fails
	msg = makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-cg3",
		"expected_revision": 1,
		"criterion_id":      "inc-1",
		"evidence":          models.TaskCompletionEvidence{Summary: ""},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// Verify criterion with sender_session_id attribution
	msg = makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-cg3",
		"expected_revision": 1,
		"criterion_id":      "inc-1",
		"sender_session_id": "sess-verifier-1",
		"evidence": models.TaskCompletionEvidence{
			Summary: "Unit and integration tests pass", Command: "go test ./...", Outcome: models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleVerifyTaskCompletionCriterion(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	var snapshot models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(resp.Payload, &snapshot))
	assert.False(t, snapshot.Blocked, "gate should unblock after all criteria are verified")
	assert.Equal(t, int64(1), snapshot.Revision)
	require.Len(t, snapshot.Criteria, 1)
	assert.Equal(t, int64(1), snapshot.Criteria[0].VerifiedRevision)
	require.NotNil(t, snapshot.Criteria[0].Evidence)
	assert.Equal(t, "sess-verifier-1", snapshot.Criteria[0].VerifierID)
	assert.Equal(t, "agent", snapshot.Criteria[0].VerifierKind)
}

func TestHandleManageTaskCompletionCriteria(t *testing.T) {
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-cg4", "wf-cg4", "task-cg4", "sess-cg4", "step-1")
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-cg4", "rev-cg4-1")
	seedGoTestRun(t, repo, "task-cg4", "sess-cg4")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// Invalid operation
	msg := makeWSMessage(t, ws.ActionMCPManageTaskCompletionCriteria, map[string]interface{}{
		"operation": "unknown",
		"task_id":   "task-cg4",
	})
	resp, err := h.handleManageTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	assertWSError(t, resp, ws.ErrorCodeValidation)

	// Set via manage
	msg = makeWSMessage(t, ws.ActionMCPManageTaskCompletionCriteria, map[string]interface{}{
		"operation":         "set",
		"task_id":           "task-cg4",
		"expected_revision": 0,
		"plan_revision_id":  "rev-cg4-1",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
		},
	})
	resp, err = h.handleManageTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	// Get via manage
	msg = makeWSMessage(t, ws.ActionMCPManageTaskCompletionCriteria, map[string]interface{}{
		"operation": "get",
		"task_id":   "task-cg4",
	})
	resp, err = h.handleManageTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)

	// Verify via manage
	msg = makeWSMessage(t, ws.ActionMCPManageTaskCompletionCriteria, map[string]interface{}{
		"operation":         "verify",
		"task_id":           "task-cg4",
		"expected_revision": 1,
		"criterion_id":      "inc-1",
		"evidence": &models.TaskCompletionEvidence{
			Summary: "Verified through manage", Command: "go test ./...", Outcome: models.EvidenceOutcomePass,
		},
	})
	resp, err = h.handleManageTaskCompletionCriteria(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, resp.Type)
}

func TestHandleMoveTask_ImmediateTerminalBlockedByGate(t *testing.T) {
	svc, repo, wfCtrl, wfRepo, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	// Create workspace, workflow, steps (review position 2, done position 3)
	require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-term", Name: "ws-term", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-term", WorkspaceID: "ws-term", Name: "wf-term", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-review", WorkflowID: "wf-term", Name: "Review", Position: 2, CreatedAt: now, UpdatedAt: now,
		Events: workflowmodels.StepEvents{Transitions: []workflowmodels.StepTransition{{
			Name: "pass", Direction: workflowmodels.TransitionDirectionForward, ToStepID: "step-done",
		}}},
	}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-done", WorkflowID: "wf-term", Name: "Done", Position: 3, CreatedAt: now, UpdatedAt: now,
		CompleteTaskOnEnter: true,
	}))

	// Create task in Review step, with an IDLE/completed session so it takes the immediate move path
	require.NoError(t, repo.CreateTask(ctx, &models.Task{
		ID: "task-term", WorkspaceID: "ws-term", WorkflowID: "wf-term", WorkflowStepID: "step-review",
		Title: "Test terminal completion gate", State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "sess-term-idle", TaskID: "task-term", State: models.TaskSessionStateCompleted,
		IsPrimary: true, StartedAt: now, UpdatedAt: now,
	}))
	seedGoTestRun(t, repo, "task-term", "sess-term-idle")

	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, logger: testLogger(t).WithFields()}

	// Agent enrollment binds typed increments to an approved plan revision, so
	// the fixture must carry the approved plan receipt the contract requires.
	seedApprovedPlanRevisionForTask(t, ctx, db, "task-term", "rev-term-1")

	// 1. Set completion criteria (unverified)
	setMsg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-term",
		"expected_revision": 0,
		"plan_revision_id":  "rev-term-1",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
		},
	})
	setResp, err := h.handleSetTaskCompletionCriteria(ctx, setMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, setResp.Type)

	// 2. Attempt to move to Done via step_id -> should fail with TASK_COMPLETION_GATE_BLOCKED
	moveMsg := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{
		"task_id":          "task-term",
		"workflow_id":      "wf-term",
		"workflow_step_id": "step-done",
	})
	resp, err := h.handleMoveTask(ctx, moveMsg)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, ws.MessageTypeError, resp.Type)

	var ep ws.ErrorPayload
	require.NoError(t, json.Unmarshal(resp.Payload, &ep))
	assert.Equal(t, ws.ErrorCodeTaskCompletionGateBlocked, ep.Code)

	// Check structured details
	details := ep.Details
	require.NotNil(t, details, "error payload details must be a map of structured details")
	assert.Equal(t, ws.ErrorCodeTaskCompletionGateBlocked, details["code"])
	assert.NotEmpty(t, details["human_override_route"])
	assert.Equal(t, "step-review", details["current_step_id"])
	assert.Equal(t, "Review", details["current_step"])
	assert.NotEmpty(t, details["blockers"])
	assert.NotEmpty(t, details["unverified_criteria"])
	assert.NotEmpty(t, details["available_transitions"])
	// The shared transition-failure envelope rides the same details.
	reasons, ok := details["reasons"].([]interface{})
	require.True(t, ok, "reasons must list every unmet criterion")
	require.NotEmpty(t, reasons)
	firstReason := reasons[0].(map[string]interface{})
	assert.NotEmpty(t, firstReason["rule"])
	assert.NotEmpty(t, firstReason["criterion_id"])
	assert.NotEmpty(t, firstReason["action"])
	assert.Equal(t, "user", details["actionability"])
	assert.NotEmpty(t, details["remediation"])
	gate, ok := details["gate"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, details["gate_revision"], gate["gate_revision"])

	// 3. Now verify the criterion
	verifyMsg := makeWSMessage(t, ws.ActionMCPVerifyTaskCompletionCriterion, map[string]interface{}{
		"task_id":           "task-term",
		"expected_revision": 1,
		"criterion_id":      "inc-1",
		"evidence":          models.TaskCompletionEvidence{Summary: "All increment 1 tests pass", Command: "go test ./...", Outcome: models.EvidenceOutcomePass},
	})
	verifyResp, err := h.handleVerifyTaskCompletionCriterion(ctx, verifyMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, verifyResp.Type)

	// 4. Move to Done should now succeed
	resp, err = h.handleMoveTask(ctx, moveMsg)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, ws.MessageTypeResponse, resp.Type)

	// Verify task state is completed
	task, err := svc.GetTask(ctx, "task-term")
	require.NoError(t, err)
	assert.Equal(t, "step-done", task.WorkflowStepID)
	assert.Equal(t, v1.TaskStateCompleted, task.State)
}

func TestHandleMoveTask_DeferredTerminalBlockedByGate(t *testing.T) {
	svc, repo, wfCtrl, wfRepo, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	now := time.Now().UTC()

	require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-term2", Name: "ws-term2", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-term2", WorkspaceID: "ws-term2", Name: "wf-term2", CreatedAt: now, UpdatedAt: now}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-review", WorkflowID: "wf-term2", Name: "Review", Position: 2, CreatedAt: now, UpdatedAt: now,
		Events: workflowmodels.StepEvents{Transitions: []workflowmodels.StepTransition{{
			Name: "pass", Direction: workflowmodels.TransitionDirectionForward, ToStepID: "step-done",
		}}},
	}))
	require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "step-done", WorkflowID: "wf-term2", Name: "Done", Position: 3, CreatedAt: now, UpdatedAt: now,
		CompleteTaskOnEnter: true,
	}))

	// RUNNING session -> will hit deferMoveTask
	require.NoError(t, repo.CreateTask(ctx, &models.Task{
		ID: "task-term2", WorkspaceID: "ws-term2", WorkflowID: "wf-term2", WorkflowStepID: "step-review",
		Title: "Test deferred terminal completion gate", State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "sess-term2-running", TaskID: "task-term2", State: models.TaskSessionStateRunning,
		IsPrimary: true, StartedAt: now, UpdatedAt: now,
	}))

	queue := &pendingMoveRecordingQueuer{}
	h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, messageQueue: queue, logger: testLogger(t).WithFields()}

	seedApprovedPlanRevisionForTask(t, ctx, db, "task-term2", "rev-term-2")

	// Set completion criteria (unverified)
	setMsg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
		"task_id":           "task-term2",
		"expected_revision": 0,
		"plan_revision_id":  "rev-term-2",
		"criteria": []models.TaskCompletionCriterion{
			{ID: "inc-1", Description: "Implement increment 1"},
		},
	})
	setResp, err := h.handleSetTaskCompletionCriteria(ctx, setMsg)
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, setResp.Type)

	// Move via transition "pass" targeting Done
	moveMsg := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{
		"task_id":    "task-term2",
		"transition": "pass",
	})
	resp, err := h.handleMoveTask(ctx, moveMsg)
	require.NoError(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, ws.MessageTypeError, resp.Type)

	var ep ws.ErrorPayload
	require.NoError(t, json.Unmarshal(resp.Payload, &ep))
	assert.Equal(t, ws.ErrorCodeTaskCompletionGateBlocked, ep.Code)

	// Crucial: preflight must prevent queueing a pending move
	assert.Empty(t, queue.pendingMoves, "blocked completion gate must not enqueue a pending move")
}

func TestHandleMoveTask_DeferredArchitectHandoffEnrollmentPreflight(t *testing.T) {
	tests := []struct {
		name        string
		planState   string
		wantBlocked bool
	}{
		{name: "current enrollment allows unverified criteria", planState: "current"},
		{name: "unenrolled plan is blocked", planState: "none", wantBlocked: true},
		{name: "stale enrollment is blocked", planState: "stale", wantBlocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, wfCtrl, wfRepo, db := newTestTaskServiceWithWorkflowDB(t)
			ctx := context.Background()
			now := time.Now().UTC()
			const taskID = "task-deferred-handoff"
			const workflowID = "wf-deferred-handoff"
			require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-deferred-handoff", Name: "ws-deferred-handoff", CreatedAt: now, UpdatedAt: now}))
			require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: workflowID, WorkspaceID: "ws-deferred-handoff", Name: workflowID, CreatedAt: now, UpdatedAt: now}))
			require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
				ID: "step-architect", WorkflowID: workflowID, Name: "Architect", Position: 0, CreatedAt: now, UpdatedAt: now,
				Events: workflowmodels.StepEvents{Transitions: []workflowmodels.StepTransition{{Name: "handoff", Direction: workflowmodels.TransitionDirectionForward, ToStepID: "step-implement"}}},
			}))
			require.NoError(t, wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
				ID: "step-implement", WorkflowID: workflowID, Name: "Implement", Position: 1, CreatedAt: now, UpdatedAt: now,
			}))
			require.NoError(t, repo.CreateTask(ctx, &models.Task{
				ID: taskID, WorkspaceID: "ws-deferred-handoff", WorkflowID: workflowID, WorkflowStepID: "step-architect",
				Title: "Deferred role handoff", State: v1.TaskStateInProgress, CreatedAt: now, UpdatedAt: now,
			}))
			require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
				ID: "sess-deferred-handoff", TaskID: taskID, State: models.TaskSessionStateRunning,
				IsPrimary: true, StartedAt: now, UpdatedAt: now,
			}))

			if tt.planState != "none" {
				seedApprovedPlanRevisionForTask(t, ctx, db, taskID, "rev-deferred-handoff")
				setMsg := makeWSMessage(t, ws.ActionMCPSetTaskCompletionCriteria, map[string]interface{}{
					"task_id": taskID, "expected_revision": 0, "plan_revision_id": "rev-deferred-handoff",
					"criteria": []models.TaskCompletionCriterion{{ID: "inc-1", Description: "Complete increment 1"}},
				})
				setResp, err := (&Handlers{taskSvc: svc, logger: testLogger(t).WithFields()}).handleSetTaskCompletionCriteria(ctx, setMsg)
				require.NoError(t, err)
				assert.Equal(t, ws.MessageTypeResponse, setResp.Type)
			}
			if tt.planState == "stale" {
				_, err := db.ExecContext(ctx, `UPDATE task_plans SET write_version = ? WHERE task_id = ?`, "newer-write", taskID)
				require.NoError(t, err)
			}

			queue := &pendingMoveRecordingQueuer{}
			h := &Handlers{taskSvc: svc, workflowCtrl: wfCtrl, messageQueue: queue, logger: testLogger(t).WithFields()}
			moveMsg := makeWSMessage(t, ws.ActionMCPMoveTask, map[string]interface{}{"task_id": taskID, "transition": "handoff"})
			resp, err := h.handleMoveTask(ctx, moveMsg)
			require.NoError(t, err)
			if tt.wantBlocked {
				assertWSError(t, resp, ws.ErrorCodeTaskCompletionGateBlocked)
				assert.Empty(t, queue.pendingMoves)
				return
			}
			assert.NotEqual(t, ws.MessageTypeError, resp.Type)
			require.Len(t, queue.pendingMoves, 1)
			assert.Equal(t, "step-implement", queue.pendingMoves[0].WorkflowStepID)
		})
	}
}
