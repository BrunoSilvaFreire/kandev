package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

func seedSingleCriterion(t *testing.T, ctx context.Context, repo *Repository, taskID string) *models.TaskCompletionGateSnapshot {
	t.Helper()
	snapshot, err := repo.SetTaskCompletionCriteria(ctx, models.TaskCompletionCriteriaChange{
		TaskID:           taskID,
		WorkspaceID:      "ws-1",
		ExpectedRevision: 0,
		ActorKind:        "human",
		ActorID:          "owner-1",
		Criteria: []models.TaskCompletionCriterion{
			{
				ID:          "I1",
				Description: "Increment 1",
				EvidenceSubject: models.TaskCompletionEvidenceSubject{
					Kind: models.TaskCompletionEvidencePlanIncrement,
					ID:   "I1",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("set completion criteria: %v", err)
	}
	return snapshot
}

func humanAttestationChange(taskID, workspaceID string, revision int64, actorKind string) models.TaskCompletionEvidenceChange {
	return models.TaskCompletionEvidenceChange{
		TaskID:           taskID,
		WorkspaceID:      workspaceID,
		ExpectedRevision: revision,
		CriterionID:      "I1",
		ActorKind:        actorKind,
		ActorID:          "user-1",
		Evidence: models.TaskCompletionEvidence{
			Subject: models.TaskCompletionEvidenceSubject{
				Kind: models.TaskCompletionEvidenceHumanAttestation,
				ID:   "I1",
			},
			Summary: "Human confirmed increment 1 is complete",
		},
	}
}

func TestHumanAttestationVerifiesPlanIncrementCriterion(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-human-attestation")
	snapshot := seedSingleCriterion(t, ctx, repo, task.ID)

	result, err := repo.VerifyTaskCompletionCriterion(ctx, humanAttestationChange(task.ID, task.WorkspaceID, snapshot.Revision, completionGateActorHuman))
	if err != nil {
		t.Fatalf("verify human attestation: %v", err)
	}
	if result.Blocked {
		t.Fatalf("gate still blocked after human attestation: %+v", result.Blockers)
	}
	var criterion *models.TaskCompletionCriterion
	for i := range result.Criteria {
		if result.Criteria[i].ID == "I1" {
			criterion = &result.Criteria[i]
			break
		}
	}
	if criterion == nil {
		t.Fatal("criterion I1 missing from snapshot")
	}
	if criterion.VerifiedRevision != criterion.CriterionRevision || criterion.Evidence == nil {
		t.Fatalf("criterion I1 not verified: %+v", criterion)
	}
	if criterion.VerifierKind != completionGateActorHuman || criterion.VerifierID != "user-1" {
		t.Fatalf("verifier = %q/%q, want human/user-1", criterion.VerifierKind, criterion.VerifierID)
	}
}

func TestHumanAttestationRejectsNonHumanActor(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-human-attestation-agent")
	snapshot := seedSingleCriterion(t, ctx, repo, task.ID)

	change := humanAttestationChange(task.ID, task.WorkspaceID, snapshot.Revision, "agent")
	change.ActorID = "agent-session"
	_, err := repo.VerifyTaskCompletionCriterion(ctx, change)
	if !errors.Is(err, repoerrors.ErrTaskCompletionEvidenceChanged) {
		t.Fatalf("verify human attestation by agent = %v, want ErrTaskCompletionEvidenceChanged", err)
	}
}

func TestHumanAttestationRequiresReason(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-human-attestation-noreason")
	snapshot := seedSingleCriterion(t, ctx, repo, task.ID)

	change := humanAttestationChange(task.ID, task.WorkspaceID, snapshot.Revision, completionGateActorHuman)
	change.Evidence.Summary = "   "
	_, err := repo.VerifyTaskCompletionCriterion(ctx, change)
	if !errors.Is(err, repoerrors.ErrTaskCompletionEvidenceChanged) {
		t.Fatalf("verify human attestation without reason = %v, want ErrTaskCompletionEvidenceChanged", err)
	}
}

func TestApplyHumanAttestationTxMarksCriterionMet(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-human-attestation-tx")
	seedSingleCriterion(t, ctx, repo, task.ID)

	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if err := repo.applyHumanAttestationTx(ctx, tx, task.ID, "I1", "user-1", "Human confirmed"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("apply human attestation: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	gate, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("get gate: %v", err)
	}
	for _, c := range gate.Criteria {
		if c.ID == "I1" {
			if c.VerifiedRevision != c.CriterionRevision || c.VerifierKind != completionGateActorHuman || c.VerifierID != "user-1" {
				t.Fatalf("criterion I1 not human-verified: %+v", c)
			}
			return
		}
	}
	t.Fatal("criterion I1 missing from gate")
}

func TestTransactionAwareCriteriaSetPreservesUnchangedProofAndResetsChangedProof(t *testing.T) {
	repo := newRepoForCompletionGateTests(t)
	ctx := context.Background()
	task := createTestTaskForGate(t, ctx, repo, "task-criteria-tx")
	seedApprovedPlanRevision(t, ctx, repo, task.ID, "rev-criteria-tx")
	criteria := []models.TaskCompletionCriterion{
		{ID: "I1", Description: "Keep this work", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I1"}},
		{ID: "I2", Description: "Old work", EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidencePlanIncrement, ID: "I2"}},
	}
	initial, err := repo.SetTaskCompletionCriteria(ctx, models.TaskCompletionCriteriaChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: 0, PlanRevisionID: "rev-criteria-tx",
		ActorKind: "agent", ActorID: "architect", Criteria: criteria,
	})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	for _, id := range []string{"I1", "I2"} {
		change := humanAttestationChange(task.ID, task.WorkspaceID, initial.Revision, completionGateActorHuman)
		change.CriterionID = id
		change.Evidence.Subject.ID = id
		change.Evidence.Summary = "Human confirmed " + id
		if _, err := repo.VerifyTaskCompletionCriterion(ctx, change); err != nil {
			t.Fatalf("verify %s: %v", id, err)
		}
	}
	current, err := repo.GetTaskCompletionGate(ctx, task.ID)
	if err != nil {
		t.Fatalf("read gate: %v", err)
	}
	criteria[1].Description = "Replacement work"
	tx, err := repo.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	updated, _, err := repo.setTaskCompletionCriteriaTx(ctx, tx, models.TaskCompletionCriteriaChange{
		TaskID: task.ID, WorkspaceID: task.WorkspaceID, ExpectedRevision: current.Revision,
		ReplacementIntent: true, PlanRevisionID: "rev-criteria-tx", PlanWriteVersion: "wv-rev-criteria-tx",
		ActorKind: completionGateActorHuman, ActorID: "user-1", HumanConfirmationRevision: current.Revision,
		HumanConfirmationReason: "The approved plan changes I2.", Criteria: criteria,
	}, false)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("transaction-aware set: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if updated.Revision != current.Revision+1 {
		t.Fatalf("revision = %d", updated.Revision)
	}
	for _, criterion := range updated.Criteria {
		if criterion.ID == "I1" && criterion.VerifiedRevision != criterion.CriterionRevision {
			t.Fatalf("unchanged proof was lost: %+v", criterion)
		}
		if criterion.ID == "I2" && (criterion.VerifiedRevision != 0 || criterion.Evidence != nil) {
			t.Fatalf("changed criterion retained proof: %+v", criterion)
		}
	}
}
