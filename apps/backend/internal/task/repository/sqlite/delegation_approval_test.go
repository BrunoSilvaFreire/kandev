package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

type delegationFixture struct {
	repo              *Repository
	ctx               context.Context
	workspaceID       string
	producerTaskID    string
	producerSessionID string
	producerProfileID string
	delegateTaskID    string
	delegateSessionID string
	delegateProfileID string
	planRevisionID    string
	planWriteVersion  string
	pendingID         string
	grantID           string
	turnID            string
}

func newDelegationFixture(t *testing.T, subject string) *delegationFixture {
	t.Helper()
	return newDelegationFixtureWithRepo(t, subject, newRepoForEntityTests(t))
}

func newDelegationFixtureWithRepo(t *testing.T, subject string, repo *Repository) *delegationFixture {
	t.Helper()
	ctx := context.Background()
	workspaceID := "ws-delegation"
	if err := repo.CreateWorkspace(ctx, &models.Workspace{ID: workspaceID, Name: "Delegation"}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	f := &delegationFixture{
		repo: repo, ctx: ctx, workspaceID: workspaceID,
		producerTaskID:    "task-producer",
		producerProfileID: "prof-producer",
		delegateTaskID:    "task-delegate",
		delegateProfileID: "prof-delegate",
		planRevisionID:    "rev-1",
		planWriteVersion:  "wv-1",
		pendingID:         "pending-1",
		grantID:           "grant-1",
		turnID:            "turn-1",
	}
	f.producerSessionID = "session-producer"
	f.delegateSessionID = "session-delegate"
	now := time.Now().UTC()
	for _, task := range []*models.Task{
		{ID: f.producerTaskID, WorkspaceID: workspaceID, Title: "Producer"},
		{ID: f.delegateTaskID, WorkspaceID: workspaceID, Title: "Delegate"},
	} {
		if err := repo.CreateTask(ctx, task); err != nil {
			t.Fatalf("create task %s: %v", task.ID, err)
		}
	}
	for _, session := range []*models.TaskSession{
		{ID: f.producerSessionID, TaskID: f.producerTaskID, AgentProfileID: f.producerProfileID, State: models.TaskSessionStateWaitingForInput},
		{ID: f.delegateSessionID, TaskID: f.delegateTaskID, AgentProfileID: f.delegateProfileID, State: models.TaskSessionStateRunning},
	} {
		if err := repo.CreateTaskSession(ctx, session); err != nil {
			t.Fatalf("create session %s: %v", session.ID, err)
		}
	}
	if err := repo.CreateTurn(ctx, &models.Turn{ID: f.turnID, TaskSessionID: f.producerSessionID, TaskID: f.producerTaskID, StartedAt: now, CreatedAt: now}); err != nil {
		t.Fatalf("create turn: %v", err)
	}
	// Plan head + revision carry the producing identity the guard compares.
	if _, err := repo.db.ExecContext(ctx, repo.db.Rebind(`
		INSERT INTO task_plans (id, task_id, title, content, created_by, created_at, updated_at, write_version)
		VALUES (?, ?, 'Plan', 'Plan content', 'agent', ?, ?, ?)
	`), "plan-producer", f.producerTaskID, now, now, f.planWriteVersion); err != nil {
		t.Fatalf("insert plan: %v", err)
	}
	if _, err := repo.db.ExecContext(ctx, repo.db.Rebind(`
		INSERT INTO task_plan_revisions
			(id, task_id, revision_number, title, content, author_kind, author_name,
			 author_session_id, author_profile_id, created_at, updated_at, write_version)
		VALUES (?, ?, 1, 'Plan', 'Plan content', 'agent', 'Architect', ?, ?, ?, ?, ?)
	`), f.planRevisionID, f.producerTaskID, f.producerSessionID, f.producerProfileID, now, now, f.planWriteVersion); err != nil {
		t.Fatalf("insert plan revision: %v", err)
	}
	// A human receipt for the seeded head lets the initial agent enrollment
	// bind its criteria; the delegated plan approval writes a second receipt.
	if _, err := repo.db.ExecContext(ctx, repo.db.Rebind(`
		INSERT INTO task_plan_approval_receipts
			(id, task_id, plan_revision_id, write_version, decision, subject_edited, created_at)
		VALUES (?, ?, ?, ?, 'approve', 0, ?)
	`), "receipt-seed", f.producerTaskID, f.planRevisionID, f.planWriteVersion, now); err != nil {
		t.Fatalf("seed plan receipt: %v", err)
	}
	meta := protocol.ApprovalMeta{
		Subject:          subject,
		Title:            "Approve the plan",
		VersionAtRequest: f.planWriteVersion,
		PlanRevisionID:   f.planRevisionID,
	}
	if subject == protocol.ApprovalSubjectTaskCompletionCriteriaChange {
		meta.CriteriaChange = &protocol.TaskCompletionCriteriaChangeApproval{
			ExpectedRevision: 0,
			PlanRevisionID:   f.planRevisionID,
			PlanWriteVersion: f.planWriteVersion,
			OldCriteria:      []protocol.CompletionCriterion{{ID: "I1", Description: "old", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}}},
			ProposedCriteria: []protocol.CompletionCriterion{{ID: "I1", Description: "new", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}}},
			Rationale:        "Plan changed.",
		}
		meta.ProposedBySessionID = f.producerSessionID
		meta.ProposedByProfileID = f.producerProfileID
	}
	f.insertApprovalMessage(t, meta, "pending")
	f.insertGrant(t, subject, now.Add(time.Hour))
	return f
}

func (f *delegationFixture) insertApprovalMessage(t *testing.T, meta protocol.ApprovalMeta, status string) {
	t.Helper()
	encoded := f.encodeApprovalMetadata(t, meta, status)
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`
		INSERT INTO task_session_messages
			(id, task_session_id, task_id, turn_id, author_type, author_id, content, requests_input, type, metadata, created_at)
		VALUES (?, ?, ?, ?, 'agent', '', 'approve?', 1, 'clarification_request', ?, ?)
	`), "message-"+f.pendingID, f.producerSessionID, f.producerTaskID, f.turnID, encoded, time.Now().UTC()); err != nil {
		t.Fatalf("insert approval message: %v", err)
	}
}

// updateApprovalMetadata rewrites the request-side approval metadata so a test
// can point the pending bundle at the exact subject revision it is exercising.
func (f *delegationFixture) updateApprovalMetadata(t *testing.T, meta protocol.ApprovalMeta) {
	t.Helper()
	encoded := f.encodeApprovalMetadata(t, meta, "pending")
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`
		UPDATE task_session_messages SET metadata = ? WHERE id = ?
	`), encoded, "message-"+f.pendingID); err != nil {
		t.Fatalf("update approval metadata: %v", err)
	}
}

func (f *delegationFixture) encodeApprovalMetadata(t *testing.T, meta protocol.ApprovalMeta, status string) string {
	t.Helper()
	metadata := map[string]interface{}{
		"pending_id":     f.pendingID,
		"question_id":    protocol.ApprovalQuestionID,
		"question_index": 0,
		"question_total": 1,
		"status":         status,
		"approval":       meta,
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	return string(encoded)
}

func (f *delegationFixture) insertGrant(t *testing.T, subject string, expiresAt time.Time) {
	t.Helper()
	policy := delegation.Policy{
		RequireReasonMinChars:     10,
		MaxAppliedDecisions:       50,
		MaxAppliedDecisionsPerDay: 20,
		AllowedDecisions:          []string{"approve", "revise", "reject"},
	}
	grant := &delegation.Grant{
		ID: f.grantID, DelegatorUserID: "user-owner", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: f.workspaceID, DelegateProfileID: f.delegateProfileID, DelegateTaskID: f.delegateTaskID,
		Subjects: []string{subject}, Mode: delegation.ModeActive, Policy: policy,
		ExpiresAt: expiresAt, CreatedAt: time.Now().UTC(),
	}
	grant.PolicyVersion = delegation.PolicyVersion(grant)
	if err := f.repo.CreateDelegationGrant(f.ctx, grant); err != nil {
		t.Fatalf("create grant: %v", err)
	}
}

func (f *delegationFixture) actor(decision, reason string) protocol.AnswerActor {
	return protocol.AnswerActor{
		Kind: protocol.AnswerActorDelegate, GrantID: f.grantID, SessionID: f.delegateSessionID,
		Decision: decision, Reason: reason, DecisionID: "dec-1",
	}
}

func (f *delegationFixture) approveResponses(reason string) map[string]interface{} {
	return map[string]interface{}{
		protocol.ApprovalQuestionID: map[string]interface{}{
			"question_id":      protocol.ApprovalQuestionID,
			"selected_options": []string{"approve"},
			"custom_text":      reason,
			"approval":         map[string]interface{}{"decision": "approve", "subject_edited": false},
		},
	}
}

func TestDelegatedPlanApprovalWritesDecisionAndReceipt(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
	const reason = "Reviewed the plan and it satisfies the requirements."
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(reason), f.actor("approve", reason),
	)
	if err != nil {
		t.Fatalf("delegated approve: %v", err)
	}
	if !claimed {
		t.Fatal("delegated approve did not claim the bundle")
	}
	item, err := f.repo.GetDelegationDecision(f.ctx, "dec-1")
	if err != nil || item == nil {
		t.Fatalf("read decision: %v %v", item, err)
	}
	if item.Decision.GrantID != f.grantID || item.Decision.SubjectKind != protocol.ApprovalSubjectTaskPlan ||
		item.Decision.Outcome != delegation.OutcomeApplied || item.Decision.Decision != "approve" {
		t.Fatalf("unexpected decision: %+v", item.Decision)
	}
	var actorKind, decisionID string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT actor_kind, delegation_decision_id FROM task_plan_approval_receipts WHERE task_id = ? AND delegation_decision_id <> ''
	`), f.producerTaskID).Scan(&actorKind, &decisionID); err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if actorKind != "delegate" || decisionID != "dec-1" {
		t.Fatalf("receipt attribution = %q/%q, want delegate/dec-1", actorKind, decisionID)
	}
	// Remove the artificial seed receipt so only the delegated approval can
	// authorize the head.
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`
		DELETE FROM task_plan_approval_receipts WHERE id = 'receipt-seed'
	`)); err != nil {
		t.Fatalf("delete seed receipt: %v", err)
	}
	approved, err := f.repo.HasApprovedTaskPlanRevision(f.ctx, f.producerTaskID, f.planRevisionID, f.planWriteVersion)
	if err != nil || !approved {
		t.Fatalf("delegated receipt does not authorize enrollment: %v %v", approved, err)
	}
	reversed, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-1", "user-owner", "I disagree with this approval.", time.Now().UTC())
	if err != nil || !reversed {
		t.Fatalf("reverse decision: %v %v", reversed, err)
	}
	approved, err = f.repo.HasApprovedTaskPlanRevision(f.ctx, f.producerTaskID, f.planRevisionID, f.planWriteVersion)
	if err != nil {
		t.Fatalf("read reversed receipt: %v", err)
	}
	if approved {
		t.Fatal("a reversed delegated receipt still authorizes enrollment")
	}
}

func TestDelegatedAnswerRefusals(t *testing.T) {
	cases := []struct {
		name string
		// mutate adjusts the fixture before the answer.
		mutate func(t *testing.T, f *delegationFixture) protocol.AnswerActor
		want   string
	}{
		{
			name: "self session",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				return protocol.AnswerActor{Kind: protocol.AnswerActorDelegate, GrantID: f.grantID,
					SessionID: f.producerSessionID, Decision: "approve", Reason: "Reviewed the plan carefully.", DecisionID: "dec-self"}
			},
			want: delegation.CodeSelfApprovalRefused,
		},
		{
			name: "producer task",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				// Remove the task binding so the same-task rule is what refuses
				// this sibling session, not the binding check.
				if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE delegation_grants SET delegate_task_id = '' WHERE id = ?`), f.grantID); err != nil {
					t.Fatalf("clear task binding: %v", err)
				}
				// A second session on the producer task, running the delegate
				// profile, still cannot approve the subject task's plan.
				if err := f.repo.CreateTaskSession(f.ctx, &models.TaskSession{ID: "session-sibling", TaskID: f.producerTaskID, AgentProfileID: f.delegateProfileID, State: models.TaskSessionStateRunning}); err != nil {
					t.Fatalf("create sibling session: %v", err)
				}
				return protocol.AnswerActor{Kind: protocol.AnswerActorDelegate, GrantID: f.grantID,
					SessionID: "session-sibling", Decision: "approve", Reason: "Reviewed the plan carefully.", DecisionID: "dec-task"}
			},
			want: delegation.CodeSelfApprovalRefused,
		},
		{
			name: "producing profile",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE task_plan_revisions SET author_profile_id = ? WHERE id = ?`), f.delegateProfileID, f.planRevisionID); err != nil {
					t.Fatalf("update author profile: %v", err)
				}
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodeSelfApprovalRefused,
		},
		{
			name: "missing authorship",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE task_plan_revisions SET author_session_id = '', author_profile_id = '' WHERE id = ?`), f.planRevisionID); err != nil {
					t.Fatalf("clear authorship: %v", err)
				}
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodeSubjectAuthorshipUnavailable,
		},
		{
			name: "revoked grant",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				if _, err := f.repo.RevokeDelegationGrant(f.ctx, f.grantID, "user-owner", time.Now().UTC()); err != nil {
					t.Fatalf("revoke: %v", err)
				}
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodeRevoked,
		},
		{
			name: "expired grant",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				// Create a second grant that is already expired, and point the
				// actor at it. The repository re-checks expiry in the transaction.
				f.insertGrantWithExpiry(t, "grant-expired", time.Now().UTC().Add(-time.Minute))
				actor := f.actor("approve", "Reviewed the plan carefully.")
				actor.GrantID = "grant-expired"
				return actor
			},
			want: delegation.CodeExpired,
		},
		{
			name: "task binding",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE delegation_grants SET delegate_task_id = ? WHERE id = ?`), "task-other", f.grantID); err != nil {
					t.Fatalf("rebind grant: %v", err)
				}
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodeDelegateTaskMismatch,
		},
		{
			name: "reason below policy",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				return f.actor("approve", "ok")
			},
			want: delegation.CodePolicyRefused,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
			actor := tc.mutate(t, f)
			_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
				f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(actor.Reason), actor,
			)
			refusal, ok := delegation.AsRefusal(err)
			if !ok || refusal.Code != tc.want || claimed {
				t.Fatalf("answer = claimed %v err %v, want refusal %s", claimed, err, tc.want)
			}
			var decisions int
			if scanErr := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`SELECT COUNT(*) FROM delegation_decisions`)).Scan(&decisions); scanErr != nil {
				t.Fatalf("count decisions: %v", scanErr)
			}
			if decisions != 0 {
				t.Fatalf("refused answer wrote %d decision rows", decisions)
			}
			// The bundle must stay pending and answerable.
			f.requireBundlePending(t)
		})
	}
}

func (f *delegationFixture) insertGrantWithExpiry(t *testing.T, grantID string, expiresAt time.Time) {
	t.Helper()
	policy := delegation.Policy{
		RequireReasonMinChars: 10, MaxAppliedDecisions: 50, MaxAppliedDecisionsPerDay: 20,
		AllowedDecisions: []string{"approve", "revise", "reject"},
	}
	grant := &delegation.Grant{
		ID: grantID, DelegatorUserID: "user-owner", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: f.workspaceID, DelegateProfileID: f.delegateProfileID, DelegateTaskID: f.delegateTaskID,
		Subjects: []string{protocol.ApprovalSubjectTaskPlan}, Mode: delegation.ModeActive, Policy: policy,
		ExpiresAt: expiresAt, CreatedAt: time.Now().UTC(),
	}
	grant.PolicyVersion = delegation.PolicyVersion(grant)
	if err := f.repo.CreateDelegationGrant(f.ctx, grant); err != nil {
		t.Fatalf("create grant %s: %v", grantID, err)
	}
}

func TestShadowDelegatedDecisionClaimsNothing(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE delegation_grants SET mode = 'shadow' WHERE id = ?`), f.grantID); err != nil {
		t.Fatalf("switch grant to shadow: %v", err)
	}
	actor := f.actor("approve", "Reviewed the plan and would approve it.")
	decision, err := f.repo.RecordShadowDelegatedDecision(f.ctx, f.mustMessages(t), actor)
	if err != nil {
		t.Fatalf("record shadow decision: %v", err)
	}
	if decision.Outcome != delegation.OutcomeShadow {
		t.Fatalf("shadow outcome = %q", decision.Outcome)
	}
	f.requireBundlePending(t)
	// The owner can still answer the same bundle.
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses("Owner reviewed and approved the plan."),
		protocol.AnswerActor{Kind: protocol.AnswerActorHuman, UserID: "user-owner"},
	)
	if err != nil || !claimed {
		t.Fatalf("owner answer after shadow = claimed %v err %v", claimed, err)
	}
}

func (f *delegationFixture) requireBundlePending(t *testing.T) {
	t.Helper()
	messages := f.mustMessages(t)
	status, _ := messages[0].Metadata["status"].(string)
	if status != "pending" {
		t.Fatalf("bundle status = %q, want pending", status)
	}
}

func (f *delegationFixture) mustMessages(t *testing.T) []*models.Message {
	t.Helper()
	messages, err := f.repo.FindMessagesByPendingID(f.ctx, f.pendingID)
	if err != nil || len(messages) == 0 {
		t.Fatalf("read bundle messages: %v", err)
	}
	return messages
}

// A delegated criteria change is only accepted through a validated bundle, and
// it may never weaken or remove unmet criteria. A weakening answer is refused
// exactly like an agent: the claim rolls back and the bundle stays pending for
// the owner (design "Preserved human guard").
func TestDelegatedCriteriaWeakeningIsRefusedLikeAnAgent(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskCompletionCriteriaChange)
	initial := []models.TaskCompletionCriterion{{
		ID: "I1", Description: "old",
		EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I1"},
	}}
	snapshot, err := f.repo.SetTaskCompletionCriteria(f.ctx, models.TaskCompletionCriteriaChange{
		TaskID: f.producerTaskID, WorkspaceID: f.workspaceID, ActorKind: "agent", ActorID: f.producerSessionID,
		PlanRevisionID: f.planRevisionID, Criteria: initial,
	})
	if err != nil {
		t.Fatalf("seed criteria: %v", err)
	}
	// The bundle proposes replacing the unmet criterion, which is a weakening.
	f.updateApprovalMetadata(t, protocol.ApprovalMeta{
		Subject: protocol.ApprovalSubjectTaskCompletionCriteriaChange, Title: "Approve the criteria change",
		VersionAtRequest: f.planWriteVersion, PlanRevisionID: f.planRevisionID,
		ProposedBySessionID: f.producerSessionID, ProposedByProfileID: f.producerProfileID,
		CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
			ExpectedRevision: snapshot.Revision,
			PlanRevisionID:   f.planRevisionID,
			PlanWriteVersion: snapshot.PlanWriteVersion,
			OldCriteria: []protocol.CompletionCriterion{
				{ID: "I1", Description: "old", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
			},
			ProposedCriteria: []protocol.CompletionCriterion{
				{ID: "I1", Description: "new", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
			},
			Rationale: "Plan changed.",
		},
	})
	const reason = "Reviewed the proposed replacement criteria."
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(reason), f.actor("approve", reason),
	)
	if !errors.Is(err, repoerrors.ErrTaskCompletionHumanConfirmationRequired) {
		t.Fatalf("delegated weakening = claimed %v err %v, want human confirmation refusal", claimed, err)
	}
	if claimed {
		t.Fatal("delegated weakening claimed the bundle")
	}
	var decisions int
	if scanErr := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`SELECT COUNT(*) FROM delegation_decisions`)).Scan(&decisions); scanErr != nil {
		t.Fatalf("count decisions: %v", scanErr)
	}
	if decisions != 0 {
		t.Fatalf("refused weakening wrote %d decision rows", decisions)
	}
	gate, err := f.repo.GetTaskCompletionGate(f.ctx, f.producerTaskID)
	if err != nil {
		t.Fatalf("read gate: %v", err)
	}
	if gate.Revision != snapshot.Revision || len(gate.Criteria) != 1 || gate.Criteria[0].Description != "old" {
		t.Fatalf("refused weakening mutated the gate: revision %d criteria %+v", gate.Revision, gate.Criteria)
	}
	// The owner can still answer the same bundle.
	f.requireBundlePending(t)
}

// A delegated answer that does not weaken unmet criteria is still a supported
// path: the bundle applies and the decision is cited on the criteria set.
func TestDelegatedCriteriaChangeThroughBundleAppliesNonWeakeningChange(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskCompletionCriteriaChange)
	initial := []models.TaskCompletionCriterion{{
		ID: "I1", Description: "old",
		EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I1"},
	}}
	snapshot, err := f.repo.SetTaskCompletionCriteria(f.ctx, models.TaskCompletionCriteriaChange{
		TaskID: f.producerTaskID, WorkspaceID: f.workspaceID, ActorKind: "agent", ActorID: f.producerSessionID,
		PlanRevisionID: f.planRevisionID, Criteria: initial,
	})
	if err != nil {
		t.Fatalf("seed criteria: %v", err)
	}
	// Adding a criterion leaves the existing unmet one in place, so the change
	// is not a weakening.
	f.updateApprovalMetadata(t, protocol.ApprovalMeta{
		Subject: protocol.ApprovalSubjectTaskCompletionCriteriaChange, Title: "Add a criterion",
		VersionAtRequest: f.planWriteVersion, PlanRevisionID: f.planRevisionID,
		ProposedBySessionID: f.producerSessionID, ProposedByProfileID: f.producerProfileID,
		CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
			ExpectedRevision: snapshot.Revision,
			PlanRevisionID:   f.planRevisionID,
			PlanWriteVersion: snapshot.PlanWriteVersion,
			OldCriteria: []protocol.CompletionCriterion{
				{ID: "I1", Description: "old", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
			},
			ProposedCriteria: []protocol.CompletionCriterion{
				{ID: "I1", Description: "old", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}},
				{ID: "I2", Description: "Implement the increment", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I2"}},
			},
			Rationale: "The plan adds an increment.",
		},
	})
	const reason = "Reviewed the added criterion against the plan."
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(reason), f.actor("approve", reason),
	)
	if err != nil || !claimed {
		t.Fatalf("delegated criteria change = claimed %v err %v", claimed, err)
	}
	gate, err := f.repo.GetTaskCompletionGate(f.ctx, f.producerTaskID)
	if err != nil {
		t.Fatalf("read gate: %v", err)
	}
	if len(gate.Criteria) != 2 {
		t.Fatalf("criteria = %+v", gate.Criteria)
	}
	var decisionID string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT delegation_decision_id FROM task_completion_sets WHERE task_id = ?
	`), f.producerTaskID).Scan(&decisionID); err != nil {
		t.Fatalf("read criteria set: %v", err)
	}
	if decisionID != "dec-1" {
		t.Fatalf("criteria set decision = %q, want dec-1", decisionID)
	}
}

func TestDelegatedReviseAndRejectWriteDecisionOnly(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    string
		decision  string
		responses map[string]interface{}
	}{
		{
			name: "revise", status: clarificationStatusAnswered, decision: "revise",
			responses: map[string]interface{}{
				protocol.ApprovalQuestionID: map[string]interface{}{
					"question_id": protocol.ApprovalQuestionID, "selected_options": []string{"revise"},
					"custom_text": "Add a rollback step.",
					"approval":    map[string]interface{}{"decision": "revise"},
				},
			},
		},
		{name: "reject", status: clarificationStatusRejected, decision: "reject", responses: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
			_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
				f.ctx, f.pendingID, tc.status, tc.responses, f.actor(tc.decision, "The plan needs more work before I can accept it."),
			)
			if err != nil || !claimed {
				t.Fatalf("delegated %s = claimed %v err %v", tc.decision, claimed, err)
			}
			item, err := f.repo.GetDelegationDecision(f.ctx, "dec-1")
			if err != nil || item == nil || item.Decision.Decision != tc.decision {
				t.Fatalf("decision row = %+v err %v", item, err)
			}
			var receipts int
			if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
				SELECT COUNT(*) FROM task_plan_approval_receipts WHERE delegation_decision_id = 'dec-1'
			`)).Scan(&receipts); err != nil {
				t.Fatalf("count delegated receipts: %v", err)
			}
			if receipts != 0 {
				t.Fatalf("%s wrote %d plan receipts", tc.decision, receipts)
			}
		})
	}
}

func TestHumanApprovalReceiptRecordsHumanActor(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses("Owner reviewed and approved the plan."),
		protocol.AnswerActor{Kind: protocol.AnswerActorHuman, UserID: "user-owner"},
	)
	if err != nil || !claimed {
		t.Fatalf("human approve = claimed %v err %v", claimed, err)
	}
	var actorKind, actorUser, decisionID string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT actor_kind, actor_user_id, delegation_decision_id FROM task_plan_approval_receipts
		 WHERE task_id = ? AND id <> 'receipt-seed'
	`), f.producerTaskID).Scan(&actorKind, &actorUser, &decisionID); err != nil {
		t.Fatalf("read human receipt: %v", err)
	}
	if actorKind != "human" || actorUser != "user-owner" || decisionID != "" {
		t.Fatalf("human receipt = %s/%s/%s", actorKind, actorUser, decisionID)
	}
}

func TestReversalIsIdempotentAndNeverRewritesTheDecision(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
	if _, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-missing", "user-owner", "reason", time.Now().UTC()); err == nil {
		t.Fatal("reversing an unknown decision must fail its foreign key, not create an orphan reversal")
	}
	f.insertDecision(t, "dec-reverse")
	first, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-reverse", "user-owner", "first reason", time.Now().UTC())
	if err != nil || !first {
		t.Fatalf("first reverse = %v %v", first, err)
	}
	second, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-reverse", "user-owner", "second reason", time.Now().UTC())
	if err != nil || second {
		t.Fatalf("second reverse = %v %v, want a no-op", second, err)
	}
	var storedReason string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT reason FROM delegation_decision_reversals WHERE decision_id = 'dec-reverse'
	`)).Scan(&storedReason); err != nil {
		t.Fatalf("read reversal: %v", err)
	}
	if storedReason != "first reason" {
		t.Fatalf("reversal reason = %q, want the first reason", storedReason)
	}
	item, err := f.repo.GetDelegationDecision(f.ctx, "dec-reverse")
	if err != nil || item == nil || item.Decision.Reason == "" || item.Reversal == nil {
		t.Fatalf("decision row changed or reversal missing: %+v %v", item, err)
	}
}

func (f *delegationFixture) insertDecision(t *testing.T, id string) {
	t.Helper()
	now := time.Now().UTC()
	if err := f.repo.InsertDelegationDecision(f.ctx, &delegation.Decision{
		ID: id, GrantID: f.grantID, DelegatorUserID: "user-owner", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: f.workspaceID, DelegateProfileID: f.delegateProfileID, DelegateSessionID: f.delegateSessionID,
		DelegateTaskID: f.delegateTaskID, SubjectKind: protocol.ApprovalSubjectTaskPlan, SubjectID: f.planRevisionID,
		SubjectRevision: f.planWriteVersion, Decision: "approve", Reason: "Reviewed the plan carefully.",
		PolicyVersion: "sha256:test", GrantExpiresAt: now.Add(time.Hour), Mode: delegation.ModeActive,
		Outcome: delegation.OutcomeApplied, PendingID: f.pendingID, CreatedAt: now,
	}); err != nil {
		t.Fatalf("insert decision %s: %v", id, err)
	}
}

// A criteria set written under a delegated decision that was later reversed is
// a visible gate blocker, even when the set carries no criteria rows. Stored
// rows are never rewritten: the withdrawal is read-side.
func TestReversedDelegatedCriteriaSetBlocksAZeroCriteriaGate(t *testing.T) {
	f := newDelegationFixture(t, protocol.ApprovalSubjectTaskPlan)
	const taskID = "task-reversed-set"
	if err := f.repo.CreateTask(f.ctx, &models.Task{ID: taskID, WorkspaceID: f.workspaceID, Title: "Reversed set"}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	now := time.Now().UTC()
	decision := &delegation.Decision{
		ID: "dec-reversed-set", GrantID: f.grantID, DelegatorUserID: "user-owner",
		DelegatorKind: delegation.DelegatorKindUser, WorkspaceID: f.workspaceID,
		DelegateProfileID: f.delegateProfileID, DelegateSessionID: f.delegateSessionID,
		DelegateTaskID: f.delegateTaskID, SubjectKind: protocol.ApprovalSubjectTaskCompletionCriteriaChange,
		SubjectID: f.planRevisionID, SubjectRevision: "1", Decision: "approve",
		Reason: "Reviewed the criteria set.", PolicyVersion: "sha256:test",
		GrantExpiresAt: now.Add(time.Hour), Mode: delegation.ModeActive,
		Outcome: delegation.OutcomeApplied, PendingID: "pending-reversed-set", CreatedAt: now,
	}
	if err := f.repo.InsertDelegationDecision(f.ctx, decision); err != nil {
		t.Fatalf("insert decision: %v", err)
	}
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`
		INSERT INTO task_completion_sets
			(task_id, workspace_id, revision, plan_revision_id, plan_write_version, delegation_decision_id, updated_at)
		VALUES (?, ?, 1, '', '', ?, ?)
	`), taskID, f.workspaceID, decision.ID, now); err != nil {
		t.Fatalf("insert criteria set: %v", err)
	}
	if reversed, err := f.repo.ReverseDelegationDecision(f.ctx, decision.ID, "user-owner", "The set was wrong.", now); err != nil || !reversed {
		t.Fatalf("reverse decision: %v %v", reversed, err)
	}
	gate, err := f.repo.GetTaskCompletionGate(f.ctx, taskID)
	if err != nil {
		t.Fatalf("read gate: %v", err)
	}
	if len(gate.Criteria) != 0 {
		t.Fatalf("criteria = %+v", gate.Criteria)
	}
	if !gate.Blocked {
		t.Fatal("a reversed delegated criteria set with no criteria rows is not blocked")
	}
	found := false
	for _, blocker := range gate.Blockers {
		if strings.Contains(blocker.Reason, "delegation_decision_reversed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("blockers = %+v, want the reversed-decision blocker", gate.Blockers)
	}
}
