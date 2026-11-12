package clarification

import (
	"testing"

	"github.com/kandev/kandev/internal/clarification/protocol"
	taskmodels "github.com/kandev/kandev/internal/task/models"
)

func TestValidateApprovalBundleCriterionSubject(t *testing.T) {
	q := ApprovalQuestion("Mark criterion I1 met")
	if err := validateApprovalBundle([]Question{q}, &ApprovalMeta{Subject: ApprovalSubjectTaskCompletionCriterion, CriterionID: "I1"}); err != nil {
		t.Fatalf("criterion approval rejected: %v", err)
	}
	if err := validateApprovalBundle([]Question{q}, &ApprovalMeta{Subject: ApprovalSubjectTaskCompletionCriterion}); err == nil {
		t.Fatalf("expected missing criterion_id to be rejected")
	}
}

func TestValidateCriteriaChangeApprovalRequiresBoundFullSet(t *testing.T) {
	q := ApprovalQuestion("Change completion criteria")
	criterion := protocol.CompletionCriterion{ID: "I1", Description: "Implement the change", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}}
	meta := &ApprovalMeta{Subject: ApprovalSubjectTaskCompletionCriteriaChange, CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
		ExpectedRevision: 4, PlanRevisionID: "plan-r4", PlanWriteVersion: "write-v4",
		OldCriteria: []protocol.CompletionCriterion{criterion}, ProposedCriteria: []protocol.CompletionCriterion{criterion}, Rationale: "Approved plan changes this increment.",
	}}
	if err := validateApprovalBundle([]Question{q}, meta); err != nil {
		t.Fatalf("valid criteria change rejected: %v", err)
	}
	meta.CriteriaChange.ProposedCriteria = nil
	if err := validateApprovalBundle([]Question{q}, meta); err == nil {
		t.Fatal("empty proposed set without full_removal was accepted")
	}
	meta.CriteriaChange.FullRemoval = true
	if err := validateApprovalBundle([]Question{q}, meta); err != nil {
		t.Fatalf("explicit full removal rejected: %v", err)
	}
}

func TestCriteriaChangeApprovalApproveAndRejectRequireHumanReason(t *testing.T) {
	criterion := protocol.CompletionCriterion{ID: "I1", Description: "Implement the change", EvidenceSubject: protocol.CompletionEvidenceSubject{Kind: "plan_increment", ID: "I1"}}
	meta := &ApprovalMeta{Subject: ApprovalSubjectTaskCompletionCriteriaChange, CriteriaChange: &protocol.TaskCompletionCriteriaChangeApproval{
		ExpectedRevision: 4, PlanRevisionID: "plan-r4", PlanWriteVersion: "write-v4",
		OldCriteria: []protocol.CompletionCriterion{criterion}, ProposedCriteria: []protocol.CompletionCriterion{criterion}, Rationale: "The approved plan changes this increment.",
	}}
	for _, decision := range []string{ApprovalDecisionApprove, ApprovalDecisionReject} {
		outcome := Outcome{Answers: []Answer{{QuestionID: ApprovalQuestionID, SelectedOptions: []string{decision}}}}
		if err := validateApprovalOutcome(meta, outcome, false); err == nil {
			t.Fatalf("%s without a reason was accepted", decision)
		}
		outcome.Answers[0].CustomText = "Reviewed the changed scope."
		if err := validateApprovalOutcome(meta, outcome, false); err != nil {
			t.Fatalf("%s with a reason was rejected: %v", decision, err)
		}
	}
}

func TestDecodeApprovalMetaCriterion(t *testing.T) {
	msgs := []*taskmodels.Message{{Metadata: map[string]any{
		"approval": map[string]any{"subject": "task_completion_criterion", "title": "Mark I1", "criterion_id": "I1"},
	}}}
	meta := approvalMetaFromMessages(msgs)
	if meta == nil || meta.Subject != ApprovalSubjectTaskCompletionCriterion || meta.CriterionID != "I1" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
}
