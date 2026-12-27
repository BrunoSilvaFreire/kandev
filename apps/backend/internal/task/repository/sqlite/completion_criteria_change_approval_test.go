package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

func TestCriteriaChangeApprovalAppliesAtomicallyWithoutVerifyingReplacement(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-criteria-change-approval")
	seedApprovedPlanRevision(t, ctx, repo, task.ID, "rev-criteria-change-approval")
	criteria := []models.TaskCompletionCriterion{
		{ID: "I1", Description: "Keep I1", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I1"}},
		{ID: "I2", Description: "Keep I2", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I2"}},
		{ID: "I3", Description: "Old I3", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I3"}},
	}
	gate, err := repo.SetTaskCompletionCriteria(ctx, models.TaskCompletionCriteriaChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: 0,
		PlanRevisionID: "rev-criteria-change-approval", ActorKind: "agent", ActorID: "architect", Criteria: criteria,
	})
	if err != nil {
		t.Fatalf("set criteria: %v", err)
	}
	for _, id := range []string{"I1", "I2"} {
		change := humanAttestationChange(task.ID, task.WorkspaceID, gate.Revision, completionGateActorHuman)
		change.CriterionID = id
		change.Evidence.Subject.ID = id
		change.Evidence.Summary = "Verified " + id
		if _, err := repo.VerifyTaskCompletionCriterion(ctx, change); err != nil {
			t.Fatalf("verify %s: %v", id, err)
		}
	}
	gate, err = repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("get gate: %v", err)
	}
	old := make([]protocol.CompletionCriterion, len(gate.Criteria))
	for i, c := range gate.Criteria {
		old[i] = protocol.CompletionCriterion{ID: c.ID, Description: c.Description,
			EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: c.EvidenceSubject.Kind, ID: c.EvidenceSubject.ID}}
	}
	proposed := []protocol.CompletionCriterion{
		old[0], old[1],
		{ID: "I3", Description: "Replacement I3", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}},
	}
	meta := protocol.ApprovalMeta{Subject: protocol.ApprovalSubjectTaskCompletionCriteriaChange, CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
		ExpectedRevision: gate.Revision, PlanRevisionID: "rev-criteria-change-approval", PlanWriteVersion: "wv-rev-criteria-change-approval",
		OldCriteria: old, ProposedCriteria: proposed, Rationale: "The approved plan replaces I3.",
	}}
	approval, _ := json.Marshal(meta)
	response := map[string]interface{}{
		"answer":   map[string]interface{}{"custom_text": "Approved because the new plan is authoritative."},
		"approval": map[string]interface{}{"decision": "approve", "feedback": "Approved because the new plan is authoritative."},
	}
	decisionCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
	tx, err := repo.db.BeginTxx(decisionCtx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := repo.persistCriteriaChangeApprovalTx(decisionCtx, tx, task.ID, json.RawMessage(approval), response, "approve", "human", "human-42", ""); err != nil {
		_ = tx.Rollback()
		t.Fatalf("apply approval: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	updated, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read updated gate: %v", err)
	}
	if updated.PlanRevisionID != "rev-criteria-change-approval" || updated.PlanStale {
		t.Fatalf("plan binding after approval: %+v", updated)
	}
	for _, c := range updated.Criteria {
		switch c.ID {
		case "I1", "I2":
			if c.VerifiedRevision != c.CriterionRevision {
				t.Fatalf("unchanged proof lost for %s: %+v", c.ID, c)
			}
		case "I3":
			if c.Description != "Replacement I3" || c.VerifiedRevision != 0 || c.Evidence != nil {
				t.Fatalf("replacement must remain unverified: %+v", c)
			}
		}
	}
	history, err := repo.ListTaskCompletionGateHistory(ctx, task.ID)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	var audit *models.TaskCompletionGateHistory
	for _, entry := range history {
		if entry.Action == "criteria_set" && entry.Revision == updated.Revision {
			audit = entry
		}
	}
	if audit == nil || audit.ActorKind != "human" || audit.ActorID != "human-42" || audit.Reason == "" {
		t.Fatalf("criteria approval audit missing actor/reason: %+v", audit)
	}
	var details map[string]interface{}
	if err := json.Unmarshal([]byte(audit.Details), &details); err != nil || details["old_criteria"] == nil || details["new_criteria"] == nil {
		t.Fatalf("criteria approval audit missing old/new scope: %s (%v)", audit.Details, err)
	}
}

func TestCriteriaChangeApprovalAcceptsSyntheticAuthDisabledIdentity(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task, _, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-change-synthetic")
	decisionCtx := authn.WithIdentity(ctx, authn.Identity{
		UserID: "default-user", Role: authn.RoleAdmin, Synthetic: true,
	})
	_, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered,
		criteriaChangeAnswer(protocol.ApprovalDecisionApprove, "Approved from the local operator UI."))
	if err != nil || !claimed {
		t.Fatalf("synthetic auth-disabled approval = claimed %v, err %v; want accepted", claimed, err)
	}
	updated, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read updated gate: %v", err)
	}
	if updated.Criteria[0].Description != "Replacement I3" || updated.Criteria[0].VerifiedRevision != 0 {
		t.Fatalf("synthetic approval did not apply the replacement criterion: %+v", updated.Criteria[0])
	}
	history, err := repo.ListTaskCompletionGateHistory(ctx, task.ID)
	if err != nil {
		t.Fatalf("read history: %v", err)
	}
	var audit *models.TaskCompletionGateHistory
	for _, entry := range history {
		if entry.Action == "criteria_set" && entry.Revision == updated.Revision {
			audit = entry
		}
	}
	if audit == nil || audit.ActorKind != "human" || audit.ActorID != "default-user" {
		t.Fatalf("synthetic approval audit = %+v, want human/default-user", audit)
	}
}

func TestCriteriaChangeApprovalRejectAndReviseLeaveGateUnchanged(t *testing.T) {
	for _, decision := range []string{protocol.ApprovalDecisionReject, protocol.ApprovalDecisionRevise} {
		t.Run(decision, func(t *testing.T) {
			repo := newRepoForCompletionGateTests(t)
			ctx := context.Background()
			task, gate, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-change-"+decision)
			decisionCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
			_, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered,
				criteriaChangeAnswer(decision, "Change denied after review."))
			if err != nil || !claimed {
				t.Fatalf("CompleteActiveClarificationBundle = claimed %v, err %v", claimed, err)
			}
			updated, err := repo.GetTaskCompletionGate(ctx, task.ID)
			if err != nil {
				t.Fatalf("read gate: %v", err)
			}
			if updated.Revision != gate.Revision || updated.PlanRevisionID != gate.PlanRevisionID || updated.Criteria[0].Description != "Old I3" {
				t.Fatalf("%s mutated the completion gate: %+v", decision, updated)
			}
			history, err := repo.ListTaskCompletionGateHistory(ctx, task.ID)
			if err != nil {
				t.Fatalf("read history: %v", err)
			}
			if decision == protocol.ApprovalDecisionReject {
				found := false
				for _, entry := range history {
					if entry.Action == "criteria_change_rejected" {
						found = entry.ActorKind == "human" && entry.ActorID == "human-42" && entry.Reason == "Change denied after review."
					}
				}
				if !found {
					for _, entry := range history {
						t.Logf("history action=%q actor=%s/%s reason=%q details=%s", entry.Action, entry.ActorKind, entry.ActorID, entry.Reason, entry.Details)
					}
					t.Fatalf("reject decision was not audited")
				}
			}
		})
	}
}

func TestCriteriaChangeApprovalStaleBundleCanBeRejectedOrRevised(t *testing.T) {
	for _, staleState := range []string{"gate revision", "plan head"} {
		for _, decision := range []string{protocol.ApprovalDecisionReject, protocol.ApprovalDecisionRevise} {
			t.Run(staleState+"/"+decision, func(t *testing.T) {
				repo := newRepoForCompletionGateTests(t)
				ctx := context.Background()
				task, gate, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-stale-dismiss-"+staleState+"-"+decision)
				if staleState == "gate revision" {
					if _, err := repo.db.ExecContext(ctx, `UPDATE task_completion_sets SET revision = revision + 1 WHERE task_id = ?`, task.ID); err != nil {
						t.Fatalf("advance gate revision: %v", err)
					}
				} else if _, err := repo.db.ExecContext(ctx, `UPDATE task_plans SET write_version = ? WHERE task_id = ?`, "edited-after-approval", task.ID); err != nil {
					t.Fatalf("edit plan head: %v", err)
				}

				decisionCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
				_, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered,
					criteriaChangeAnswer(decision, "I reviewed the stale proposal and chose this outcome."))
				if err != nil || !claimed {
					t.Fatalf("stale %s = claimed %v, err %v; want a successful claim", decision, claimed, err)
				}
				message, err := repo.GetMessage(ctx, "message-"+pendingID)
				if err != nil {
					t.Fatalf("read answered approval: %v", err)
				}
				if message.Metadata["status"] != "answered" {
					t.Fatalf("stale proposal status = %v, want answered", message.Metadata["status"])
				}
				updated, err := repo.GetTaskCompletionGate(ctx, task.ID)
				if err != nil {
					t.Fatalf("read gate after stale decision: %v", err)
				}
				if updated.Criteria[0].Description != "Old I3" || updated.PlanRevisionID != gate.PlanRevisionID {
					t.Fatalf("stale %s changed the criteria set: %+v", decision, updated)
				}

				history, err := repo.ListTaskCompletionGateHistory(ctx, task.ID)
				if err != nil {
					t.Fatalf("read history: %v", err)
				}
				var rejected *models.TaskCompletionGateHistory
				for _, entry := range history {
					if entry.Action == "criteria_change_rejected" {
						rejected = entry
					}
				}
				if decision == protocol.ApprovalDecisionReject {
					currentRevision := gate.Revision
					if staleState == "gate revision" {
						currentRevision++
					}
					if rejected == nil || rejected.Revision != currentRevision || rejected.ActorID != "human-42" || rejected.Reason != "I reviewed the stale proposal and chose this outcome." {
						t.Fatalf("stale reject audit = %+v, want current revision %d, actor and reason", rejected, currentRevision)
					}
				} else if rejected != nil {
					t.Fatalf("revise wrote a rejection audit: %+v", rejected)
				}
			})
		}
	}
}

func TestCriteriaChangeApprovalStaleAndMissingIdentityDoNotClaimBundle(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, *Repository, *models.Task, *models.TaskCompletionGateSnapshot)
		ctx    func(context.Context) context.Context
	}{
		{
			name: "gate revision changed",
			mutate: func(t *testing.T, repo *Repository, task *models.Task, gate *models.TaskCompletionGateSnapshot) {
				t.Helper()
				if _, err := repo.db.ExecContext(context.Background(), `UPDATE task_completion_sets SET revision = revision + 1 WHERE task_id = ?`, task.ID); err != nil {
					t.Fatalf("advance gate revision from %d: %v", gate.Revision, err)
				}
			},
			ctx: func(ctx context.Context) context.Context {
				return authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
			},
		},
		{
			name: "approved plan head changed",
			mutate: func(t *testing.T, repo *Repository, task *models.Task, _ *models.TaskCompletionGateSnapshot) {
				t.Helper()
				if _, err := repo.db.ExecContext(context.Background(), `UPDATE task_plans SET write_version = ? WHERE task_id = ?`, "edited-after-approval", task.ID); err != nil {
					t.Fatalf("edit plan head: %v", err)
				}
			},
			ctx: func(ctx context.Context) context.Context {
				return authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
			},
		},
		{
			name:   "missing authenticated identity",
			mutate: func(*testing.T, *Repository, *models.Task, *models.TaskCompletionGateSnapshot) {},
			ctx:    func(ctx context.Context) context.Context { return ctx },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepoForCompletionGateTests(t)
			ctx := context.Background()
			task, gate, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-change-stale-"+stringsToTestID(tt.name))
			tt.mutate(t, repo, task, gate)
			_, claimed, err := repo.CompleteActiveClarificationBundle(tt.ctx(ctx), pendingID, clarificationStatusAnswered,
				criteriaChangeAnswer(protocol.ApprovalDecisionApprove, "I reviewed and approve this plan-bound replacement."))
			if err == nil || claimed {
				t.Fatalf("stale or unauthenticated approval = claimed %v, err %v; want failure without claim", claimed, err)
			}
			if !errors.Is(err, repoerrors.ErrTaskCompletionCriteriaConflict) && tt.name != "missing authenticated identity" {
				t.Fatalf("error = %v, want criteria conflict", err)
			}
			message, err := repo.GetMessage(ctx, "message-"+pendingID)
			if err != nil {
				t.Fatalf("read approval message: %v", err)
			}
			if message.Metadata["status"] != "pending" {
				t.Fatalf("failed approval consumed bundle: %v", message.Metadata["status"])
			}
		})
	}
}

func TestCriteriaChangeApprovalDuplicateAnswerDoesNotReplayMutation(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task, _, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-change-duplicate")
	decisionCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
	answers := criteriaChangeAnswer(protocol.ApprovalDecisionApprove, "Approved after reviewing the proposed scope.")
	if _, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered, answers); err != nil || !claimed {
		t.Fatalf("first answer = claimed %v, err %v", claimed, err)
	}
	first, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read gate after first answer: %v", err)
	}
	if _, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered, answers); err != nil || claimed {
		t.Fatalf("duplicate answer = claimed %v, err %v; want not claimed and no error", claimed, err)
	}
	second, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read gate after duplicate: %v", err)
	}
	if second.Revision != first.Revision {
		t.Fatalf("duplicate answer replayed criteria mutation: first revision %d, second %d", first.Revision, second.Revision)
	}
}

func TestCriteriaChangeApprovalRebindsStaleGateToNewApprovedPlan(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task, _, pendingID := seedCriteriaChangeApprovalBundle(t, repo, "task-criteria-change-rebind")
	const newPlanRevisionID = "rev-criteria-change-rebind"
	seedApprovedPlanRevision(t, ctx, repo, task.ID, newPlanRevisionID)
	gate, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read stale gate: %v", err)
	}
	if !gate.PlanStale || gate.PlanRevisionID == newPlanRevisionID {
		t.Fatalf("test setup did not create a stale prior plan binding: %+v", gate)
	}
	message, err := repo.GetMessage(ctx, "message-"+pendingID)
	if err != nil {
		t.Fatalf("read approval message: %v", err)
	}
	message.Metadata["approval"] = protocol.ApprovalMeta{Subject: protocol.ApprovalSubjectTaskCompletionCriteriaChange,
		CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
			ExpectedRevision: gate.Revision, PlanRevisionID: newPlanRevisionID,
			PlanWriteVersion: "wv-" + newPlanRevisionID,
			OldCriteria:      []protocol.CompletionCriterion{{ID: "I3", Description: "Old I3", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}}},
			ProposedCriteria: []protocol.CompletionCriterion{{ID: "I3", Description: "Replacement I3", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}}},
			Rationale:        "The newly approved plan replaces I3.",
		},
	}
	if err := repo.UpdateMessage(ctx, message); err != nil {
		t.Fatalf("retarget approval to new plan: %v", err)
	}
	decisionCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "human-42", Synthetic: false})
	_, claimed, err := repo.CompleteActiveClarificationBundle(decisionCtx, pendingID, clarificationStatusAnswered,
		criteriaChangeAnswer(protocol.ApprovalDecisionApprove, "Approved against the new plan revision."))
	if err != nil || !claimed {
		t.Fatalf("CompleteActiveClarificationBundle = claimed %v, err %v", claimed, err)
	}
	updated, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read rebound gate: %v", err)
	}
	if updated.PlanStale || updated.PlanRevisionID != newPlanRevisionID || updated.PlanWriteVersion != "wv-"+newPlanRevisionID {
		t.Fatalf("approval did not bind current approved plan: %+v", updated)
	}
	if updated.Criteria[0].VerifiedRevision != 0 || updated.Criteria[0].Evidence != nil {
		t.Fatalf("replacement criterion was incorrectly verified: %+v", updated.Criteria[0])
	}
}

func seedCriteriaChangeApprovalBundle(t *testing.T, repo *Repository, taskID string) (*models.Task, *models.TaskCompletionGateSnapshot, string) {
	t.Helper()
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, taskID)
	const planRevision = "rev-" + "criteria-change"
	seedApprovedPlanRevision(t, ctx, repo, task.ID, planRevision)
	gate, err := repo.SetTaskCompletionCriteria(ctx, models.TaskCompletionCriteriaChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: 0,
		PlanRevisionID: planRevision, ActorKind: "agent", ActorID: "architect",
		Criteria: []models.TaskCompletionCriterion{
			{ID: "I3", Description: "Old I3", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I3"}},
		},
	})
	if err != nil {
		t.Fatalf("seed criteria: %v", err)
	}
	const sessionID, turnID = "session-criteria-change", "turn-criteria-change"
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: sessionID, TaskID: task.ID, State: models.TaskSessionStateWaitingForInput}); err != nil {
		t.Fatalf("create task session: %v", err)
	}
	now := time.Now().UTC()
	if err := repo.CreateTurn(ctx, &models.Turn{ID: turnID, TaskSessionID: sessionID, TaskID: task.ID, StartedAt: now, CreatedAt: now}); err != nil {
		t.Fatalf("create turn: %v", err)
	}
	pendingID := "pending-" + taskID
	old := []protocol.CompletionCriterion{{ID: "I3", Description: "Old I3", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}}}
	meta := protocol.ApprovalMeta{Subject: protocol.ApprovalSubjectTaskCompletionCriteriaChange, CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
		ExpectedRevision: gate.Revision, PlanRevisionID: planRevision, PlanWriteVersion: "wv-" + planRevision,
		OldCriteria: old, ProposedCriteria: []protocol.CompletionCriterion{{ID: "I3", Description: "Replacement I3", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I3"}}},
		Rationale: "The approved plan changes the remaining increment.",
	}}
	if err := repo.CreateMessage(ctx, &models.Message{
		ID: "message-" + pendingID, TaskSessionID: sessionID, TaskID: task.ID, TurnID: turnID,
		AuthorType: models.MessageAuthorAgent, Type: models.MessageTypeClarificationRequest,
		Metadata:  map[string]interface{}{"pending_id": pendingID, "question_id": "approval", "status": "pending", "approval": meta},
		CreatedAt: now,
	}); err != nil {
		t.Fatalf("create approval message: %v", err)
	}
	pending, err := repo.ListPendingInteractions(ctx, models.PendingInteractionFilter{SessionIDs: []string{sessionID}})
	if err != nil {
		t.Fatalf("list pending inbox interactions: %v", err)
	}
	if len(pending) != 1 || pending[0].Metadata["pending_id"] != pendingID {
		t.Fatalf("approval request is not visible as a pending inbox interaction: %+v", pending)
	}
	approvalMeta, ok := pending[0].Metadata["approval"].(map[string]interface{})
	if !ok || approvalMeta["subject"] != protocol.ApprovalSubjectTaskCompletionCriteriaChange {
		t.Fatalf("pending inbox row lost criteria-change approval metadata: %+v", pending[0].Metadata["approval"])
	}
	return task, gate, pendingID
}

func criteriaChangeAnswer(decision, reason string) map[string]interface{} {
	return map[string]interface{}{"approval": map[string]interface{}{
		"approval": map[string]interface{}{"decision": decision},
		"answer":   map[string]interface{}{"custom_text": reason},
	}}
}

func stringsToTestID(value string) string {
	return strings.NewReplacer(" ", "-", "'", "").Replace(value)
}
