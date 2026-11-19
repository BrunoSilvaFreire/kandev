// @doc-scout
// Delegated approval coalescing coverage.
//
// Purpose: prove the producing identity is part of the plan-revision coalesce
// key, so a delegate session editing the subject plan cannot fold its edit into
// the producer's revision and then approve that content as its own.
//
// @doc-scout date=2026-11-16 agent=opencode session=delegated-approval-authority
// issue=delegated-approval-authority plan=docs/plans/delegated-approval-authority
package service

import (
	"context"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/delegation"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/task/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

// TestDelegateCannotApprovePlanRevisionItWroteWithinTheCoalesceWindow covers
// the self-approval bypass: a delegate session on another task edits the
// subject plan inside the coalesce window. The write must append its own
// revision carrying the delegate's identity, and answering that revision's
// approval must be refused as self-approval.
func TestDelegateCannotApprovePlanRevisionItWroteWithinTheCoalesceWindow(t *testing.T) {
	svc, _, repo := createTestPlanService(t)
	svc.coalesceWindow = time.Minute
	ctx := context.Background()
	seedTask(t, ctx, repo, "task-subject")
	now := time.Now().UTC()
	if err := repo.CreateTask(ctx, &models.Task{
		ID: "task-delegate", WorkspaceID: "ws-plan", WorkflowID: "wf-plan", Title: "Delegate",
		State: v1.TaskStateCreated, Priority: "medium", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create delegate task: %v", err)
	}
	for _, session := range []*models.TaskSession{
		{ID: "session-producer", TaskID: "task-subject", AgentProfileID: "prof-producer"},
		{ID: "session-delegate", TaskID: "task-delegate", AgentProfileID: "prof-delegate"},
	} {
		if err := repo.CreateTaskSession(ctx, session); err != nil {
			t.Fatalf("create session %s: %v", session.ID, err)
		}
	}
	writerCtx := func(taskID, sessionID string) context.Context {
		return mcpscope.WithPrincipal(ctx, mcpscope.Principal{
			CallerTaskID: taskID, CallerSessionID: sessionID, Surface: "kanban-task",
		})
	}
	if _, err := svc.CreatePlan(writerCtx("task-subject", "session-producer"), CreatePlanRequest{
		TaskID: "task-subject", Title: "Plan", Content: "Producer plan", CreatedBy: "agent",
	}); err != nil {
		t.Fatalf("producer plan: %v", err)
	}
	// The delegate edits the subject task's plan from its own task, inside the
	// coalesce window.
	if _, err := svc.UpdatePlan(writerCtx("task-delegate", "session-delegate"), UpdatePlanRequest{
		TaskID: "task-subject", Content: "Delegate edit", CreatedBy: "agent", Mode: PlanWriteModeReplace,
	}); err != nil {
		t.Fatalf("delegate plan edit: %v", err)
	}
	latest, err := repo.GetLatestTaskPlanRevision(ctx, "task-subject")
	if err != nil || latest == nil {
		t.Fatalf("latest revision: %v %v", latest, err)
	}
	if latest.AuthorSessionID != "session-delegate" || latest.AuthorProfileID != "prof-delegate" {
		t.Fatalf("revision authorship = %q/%q, want the delegate's session/profile",
			latest.AuthorSessionID, latest.AuthorProfileID)
	}

	if err := repo.CreateTurn(ctx, &models.Turn{
		ID: "turn-producer", TaskSessionID: "session-producer", TaskID: "task-subject",
		StartedAt: now, CreatedAt: now,
	}); err != nil {
		t.Fatalf("create turn: %v", err)
	}
	if err := repo.CreateMessage(ctx, &models.Message{
		ID: "message-coalesce", TaskSessionID: "session-producer", TaskID: "task-subject",
		TurnID: "turn-producer", AuthorType: models.MessageAuthorAgent, Content: "Approve the plan?",
		RequestsInput: true, Type: models.MessageTypeClarificationRequest, CreatedAt: now,
		Metadata: map[string]interface{}{
			"pending_id": "pending-coalesce",
			"status":     "pending",
			"approval": protocol.ApprovalMeta{
				Subject: protocol.ApprovalSubjectTaskPlan, Title: "Approve the plan",
				VersionAtRequest: latest.WriteVersion, PlanRevisionID: latest.ID,
			},
		},
	}); err != nil {
		t.Fatalf("insert approval message: %v", err)
	}
	grant := &delegation.Grant{
		ID: "grant-coalesce", DelegatorUserID: "user-owner", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: "ws-plan", DelegateProfileID: "prof-delegate", DelegateTaskID: "task-delegate",
		Subjects: []string{protocol.ApprovalSubjectTaskPlan}, Mode: delegation.ModeActive,
		Policy: delegation.Policy{
			RequireReasonMinChars: 10, MaxAppliedDecisions: 50, MaxAppliedDecisionsPerDay: 20,
			AllowedDecisions: []string{"approve", "revise", "reject"},
		},
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}
	grant.PolicyVersion = delegation.PolicyVersion(grant)
	if err := repo.CreateDelegationGrant(ctx, grant); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	const reason = "Reviewed the plan and it satisfies the requirements."
	_, claimed, err := repo.CompleteActiveClarificationBundleWithActor(
		ctx, "pending-coalesce", "answered",
		map[string]interface{}{
			protocol.ApprovalQuestionID: map[string]interface{}{
				"question_id":      protocol.ApprovalQuestionID,
				"selected_options": []string{"approve"},
				"custom_text":      reason,
				"approval":         map[string]interface{}{"decision": "approve", "subject_edited": false},
			},
		},
		protocol.AnswerActor{
			Kind: protocol.AnswerActorDelegate, GrantID: grant.ID, SessionID: "session-delegate",
			Decision: "approve", Reason: reason, DecisionID: "dec-coalesce",
		},
	)
	refusal, ok := delegation.AsRefusal(err)
	if !ok || refusal.Code != delegation.CodeSelfApprovalRefused || claimed {
		t.Fatalf("delegate answer = claimed %v err %v, want self-approval refusal", claimed, err)
	}
	messages, err := repo.FindMessagesByPendingID(ctx, "pending-coalesce")
	if err != nil || len(messages) == 0 {
		t.Fatalf("read bundle: %v", err)
	}
	if status, _ := messages[0].Metadata["status"].(string); status != "pending" {
		t.Fatalf("bundle status = %q, want pending", status)
	}
}
