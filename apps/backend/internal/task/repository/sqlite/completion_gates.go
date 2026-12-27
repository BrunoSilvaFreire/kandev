package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kandev/kandev/internal/db/dialect"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"github.com/kandev/kandev/pkg/api/v1"
)

const (
	maxCompletionCriteria     = 64
	completionGateActorHuman  = "human"
	completionGateActorPlugin = "plugin"
	completionGateActorAgent  = "agent"
	// completionGateActorDelegate attributes a delegated criteria change or
	// attestation to the delegate principal. It is never authority to weaken
	// unmet criteria: the human-only guard rejects it exactly like agent.
	completionGateActorDelegate = "delegate"
	// waiverApprovalPrefix marks a waiver the user gave in the UI.
	waiverApprovalPrefix           = "approval:"
	completionGateTaskVersionQuery = `SELECT workspace_id, updated_at FROM tasks WHERE id = ?`
	// planReceiptAuthorityPredicate excludes a plan approval receipt whose
	// delegated decision was reversed. A human receipt has an empty decision id
	// and never matches a reversal. Every receipt lookup that grants authority
	// must include this predicate.
	planReceiptAuthorityPredicate = `NOT EXISTS (
		SELECT 1 FROM delegation_decision_reversals rv
		WHERE rv.decision_id = task_plan_approval_receipts.delegation_decision_id
	)`
)

func (r *Repository) SetTaskCompletionCriteria(ctx context.Context, change models.TaskCompletionCriteriaChange) (*models.TaskCompletionGateSnapshot, error) {
	snapshot, _, err := r.setTaskCompletionCriteria(ctx, change, false)
	return snapshot, err
}

func (r *Repository) SetTaskCompletionCriteriaExact(ctx context.Context, change models.TaskCompletionCriteriaChange) (*models.TaskCompletionGateSnapshot, bool, error) {
	return r.setTaskCompletionCriteria(ctx, change, true)
}

//nolint:cyclop,funlen,gocognit,nestif // The transaction replaces the task-owned criteria set with its revision and audit record.
func (r *Repository) setTaskCompletionCriteria(ctx context.Context, change models.TaskCompletionCriteriaChange, exact bool) (*models.TaskCompletionGateSnapshot, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	snapshot, replayed, err := r.setTaskCompletionCriteriaTx(ctx, tx, change, exact)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return snapshot, replayed, nil
}

// setTaskCompletionCriteriaTx applies the exact same validation and history
// semantics inside a caller-owned transaction.
//
//nolint:cyclop,funlen,gocognit,nestif
func (r *Repository) setTaskCompletionCriteriaTx(ctx context.Context, tx *sql.Tx, change models.TaskCompletionCriteriaChange, exact bool) (*models.TaskCompletionGateSnapshot, bool, error) {
	if err := validateCompletionCriteria(change.Criteria); err != nil {
		return nil, false, err
	}
	if exact && (!validCompletionGateOperation(change.OperationID, change.PayloadDigest, change.ExpectedTaskResourceVersion) ||
		!validExactCompletionGateActor(change.TaskID, change.WorkspaceID, change.ActorKind, change.ActorID, change.ClaimFence)) {
		return nil, false, errors.New("exact completion criteria operation identity is incomplete")
	}
	if exact {
		snapshot, found, err := r.replayCompletionGateOperationTx(ctx, tx, change.OperationID, change.WorkspaceID, change.TaskID, "set_criteria", change.PayloadDigest)
		if err != nil {
			return nil, false, err
		}
		if found {
			return snapshot, true, nil
		}
	}
	workspaceID, err := r.lockCompletionTaskForChange(ctx, tx, change.TaskID, change.WorkspaceID, change.ExpectedTaskResourceVersion, change.ClaimFence, exact)
	if err != nil {
		return nil, false, err
	}
	if workspaceID != change.WorkspaceID {
		return nil, false, repoerrors.ErrTaskVersionConflict
	}
	current, err := r.readTaskCompletionGateTx(ctx, tx, change.TaskID, false)
	if err != nil {
		return nil, false, err
	}
	if current.Revision != change.ExpectedRevision {
		return nil, false, gateConflict(current, change.ExpectedRevision, "expected_revision is stale")
	}
	if len(current.Criteria) > 0 && !change.ReplacementIntent {
		return nil, false, gateConflict(current, change.ExpectedRevision,
			"criteria already exist; set replacement_intent=true to replace them")
	}
	oldByID := make(map[string]models.TaskCompletionCriterion, len(current.Criteria))
	for _, criterion := range current.Criteria {
		oldByID[criterion.ID] = criterion
	}
	newByID := make(map[string]models.TaskCompletionCriterion, len(change.Criteria))
	for index, criterion := range change.Criteria {
		criterion = inheritCriterionRequirements(oldByID[strings.TrimSpace(criterion.ID)], criterion)
		change.Criteria[index] = criterion
		newByID[criterion.ID] = criterion
	}
	needsHumanConfirmation := false
	for _, previous := range current.Criteria {
		next, retained := newByID[previous.ID]
		if retained && (completionCriterionEquivalent(previous, next) || criterionOnlyStrengthened(previous, next)) {
			continue
		}
		blocked, err := r.completionCriterionBlockedTx(ctx, tx, change.TaskID, previous)
		if err != nil {
			return nil, false, err
		}
		needsHumanConfirmation = needsHumanConfirmation || blocked
	}
	if needsHumanConfirmation && (change.ActorKind != completionGateActorHuman ||
		change.HumanConfirmationRevision != current.Revision || strings.TrimSpace(change.HumanConfirmationReason) == "") {
		return nil, false, repoerrors.ErrTaskCompletionHumanConfirmationRequired
	}

	nextRevision := current.Revision + 1
	now := r.nowUTC()
	planRevisionID := strings.TrimSpace(change.PlanRevisionID)
	if planRevisionID == "" {
		planRevisionID = current.PlanRevisionID
	}
	var planWriteVersion string
	if change.ActorKind == completionGateActorAgent {
		if planRevisionID == "" {
			return nil, false, repoerrors.ErrTaskCompletionGateBlocked
		}
		var receiptWriteVersion string
		err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plan_approval_receipts
			WHERE task_id = ? AND plan_revision_id = ? AND decision = 'approve' AND subject_edited = 0
			  AND `+planReceiptAuthorityPredicate+`
			ORDER BY created_at DESC LIMIT 1
		`), change.TaskID, planRevisionID).Scan(&receiptWriteVersion)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, false, repoerrors.ErrTaskCompletionGateBlocked
			}
			return nil, false, err
		}
		var headWriteVersion string
		if err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plans WHERE task_id = ?
		`), change.TaskID).Scan(&headWriteVersion); err != nil {
			return nil, false, repoerrors.ErrTaskCompletionGateBlocked
		}
		if headWriteVersion != receiptWriteVersion {
			return nil, false, repoerrors.ErrTaskCompletionGateBlocked
		}
		var revWriteVersion string
		if err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plan_revisions WHERE id = ? AND task_id = ?
		`), planRevisionID, change.TaskID).Scan(&revWriteVersion); err != nil {
			return nil, false, repoerrors.ErrTaskCompletionGateBlocked
		}
		if revWriteVersion != receiptWriteVersion {
			return nil, false, repoerrors.ErrTaskCompletionGateBlocked
		}
		planWriteVersion = receiptWriteVersion
	} else {
		var headWriteVersion string
		if err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plans WHERE task_id = ?
		`), change.TaskID).Scan(&headWriteVersion); err == nil {
			planWriteVersion = headWriteVersion
		}
		if change.ActorKind == completionGateActorHuman && change.ReplacementIntent &&
			(change.PlanWriteVersion != "" || change.PlanRevisionID != "") {
			var receiptWriteVersion string
			err := tx.QueryRowContext(ctx, r.db.Rebind(`
				SELECT write_version FROM task_plan_approval_receipts
				WHERE task_id = ? AND plan_revision_id = ? AND decision = 'approve' AND subject_edited = 0
				  AND `+planReceiptAuthorityPredicate+`
				ORDER BY created_at DESC LIMIT 1
			`), change.TaskID, planRevisionID).Scan(&receiptWriteVersion)
			expectedVersion := change.PlanWriteVersion
			if expectedVersion == "" {
				expectedVersion = headWriteVersion
			}
			if err != nil || receiptWriteVersion != expectedVersion || headWriteVersion != expectedVersion {
				return nil, false, repoerrors.ErrTaskCompletionGateBlocked
			}
			var revisionWriteVersion string
			if err := tx.QueryRowContext(ctx, r.db.Rebind(`
				SELECT write_version FROM task_plan_revisions WHERE id = ? AND task_id = ?
			`), planRevisionID, change.TaskID).Scan(&revisionWriteVersion); err != nil || revisionWriteVersion != expectedVersion {
				return nil, false, repoerrors.ErrTaskCompletionGateBlocked
			}
			planWriteVersion = expectedVersion
		}
	}
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO task_completion_sets (task_id, workspace_id, revision, plan_revision_id, plan_write_version, delegation_decision_id, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET workspace_id = excluded.workspace_id, revision = excluded.revision,
			plan_revision_id = excluded.plan_revision_id, plan_write_version = excluded.plan_write_version,
			delegation_decision_id = excluded.delegation_decision_id, updated_at = excluded.updated_at
	`), change.TaskID, change.WorkspaceID, nextRevision, planRevisionID, planWriteVersion, change.DelegationDecisionID, now); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`DELETE FROM task_completion_criteria WHERE task_id = ?`), change.TaskID); err != nil {
		return nil, false, err
	}
	for _, criterion := range change.Criteria {
		criterion.ID = strings.TrimSpace(criterion.ID)
		criterion.Description = strings.TrimSpace(criterion.Description)
		criterion.EvidenceSubject.Kind = strings.TrimSpace(criterion.EvidenceSubject.Kind)
		criterion.EvidenceSubject.ID = strings.TrimSpace(criterion.EvidenceSubject.ID)
		criterionRevision := int64(1)
		criterion.ChangedInRevision = nextRevision
		if previous, exists := oldByID[criterion.ID]; exists {
			criterionRevision = previous.CriterionRevision
			if !completionCriterionEquivalent(previous, criterion) {
				criterionRevision++
				criterion.VerifiedRevision = 0
				criterion.Evidence = nil
				criterion.VerifierKind = ""
				criterion.VerifierID = ""
				criterion.DelegationDecisionID = ""
				criterion.VerifiedAt = nil
				criterion.WaivedBySource = ""
				criterion.WaivedAt = nil
			} else {
				// Re-enrolling an unchanged criterion preserves proof even when
				// the surrounding set receives a new revision.
				criterion = previous
			}
		}
		criterion.CriterionRevision = criterionRevision
		if _, err := tx.ExecContext(ctx, r.db.Rebind(`
			INSERT INTO task_completion_criteria (
				task_id, criterion_id, description, criterion_revision, subject_kind, subject_id,
				verified_revision, evidence_kind, evidence_id, evidence_revision, evidence_summary,
				evidence_reference, evidence_command, evidence_artifact, evidence_observed_result,
				evidence_outcome, verifier_kind, verifier_id, verified_at, delegation_decision_id,
				required_level, critical_path, evidence_level, evidence_tool_call_id,
				waived_by_source, waived_at, changed_in_revision
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`), change.TaskID, criterion.ID, criterion.Description, criterionRevision,
			criterion.EvidenceSubject.Kind, criterion.EvidenceSubject.ID, criterion.VerifiedRevision,
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Subject.Kind }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Subject.ID }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Subject.Revision }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Summary }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Reference }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Command }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.Artifact }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.ObservedResult }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return string(e.Outcome) }),
			criterion.VerifierKind, criterion.VerifierID, criterion.VerifiedAt, criterion.DelegationDecisionID,
			string(criterion.RequiredLevel.OrFocused()), dialect.BoolToInt(criterion.CriticalPath),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return string(e.Level) }),
			evidenceField(criterion.Evidence, func(e models.TaskCompletionEvidence) string { return e.ToolCallID }),
			criterion.WaivedBySource, criterion.WaivedAt, criterion.ChangedInRevision); err != nil {
			return nil, false, err
		}
	}
	details, _ := json.Marshal(change.Criteria)
	if strings.TrimSpace(change.HistoryDetails) != "" {
		details = []byte(change.HistoryDetails)
	}
	reason := strings.TrimSpace(change.HumanConfirmationReason)
	if !needsHumanConfirmation {
		reason = ""
	}
	if err := insertCompletionHistoryTx(ctx, tx, r.db.Rebind, models.TaskCompletionGateHistory{
		ID: uuid.NewString(), TaskID: change.TaskID, WorkspaceID: change.WorkspaceID,
		Revision: nextRevision, Action: "criteria_set", ActorKind: change.ActorKind,
		ActorID: change.ActorID, Reason: reason, Details: string(details),
		DelegationDecisionID: change.DelegationDecisionID, CreatedAt: now,
	}); err != nil {
		return nil, false, err
	}
	snapshot, err := r.readTaskCompletionGateTx(ctx, tx, change.TaskID, false)
	if err != nil {
		return nil, false, err
	}
	if exact {
		if err := r.recordCompletionGateOperationTx(ctx, tx, change.OperationID, change.WorkspaceID, change.TaskID, "set_criteria", change.PayloadDigest, snapshot, now); err != nil {
			return nil, false, err
		}
	}
	return snapshot, false, nil
}

func (r *Repository) VerifyTaskCompletionCriterion(ctx context.Context, change models.TaskCompletionEvidenceChange) (*models.TaskCompletionGateSnapshot, error) {
	snapshot, _, err := r.verifyTaskCompletionCriterion(ctx, change, false)
	return snapshot, err
}

func (r *Repository) VerifyTaskCompletionCriterionExact(ctx context.Context, change models.TaskCompletionEvidenceChange) (*models.TaskCompletionGateSnapshot, bool, error) {
	return r.verifyTaskCompletionCriterion(ctx, change, true)
}

//nolint:cyclop,funlen,gocognit // The transaction verifies one typed criterion and appends its evidence record.
func (r *Repository) verifyTaskCompletionCriterion(ctx context.Context, change models.TaskCompletionEvidenceChange, exact bool) (*models.TaskCompletionGateSnapshot, bool, error) {
	change.CriterionID = strings.TrimSpace(change.CriterionID)
	change.Evidence = models.NormalizeTaskCompletionEvidence(change.Evidence)
	if change.CriterionID == "" || !validEvidenceSubject(change.Evidence.Subject) {
		return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
	}
	if exact && (!validCompletionGateOperation(change.OperationID, change.PayloadDigest, change.ExpectedTaskResourceVersion) ||
		!validExactCompletionGateActor(change.TaskID, change.WorkspaceID, change.ActorKind, change.ActorID, change.ClaimFence)) {
		return nil, false, errors.New("exact completion evidence operation identity is incomplete")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if exact {
		replayed, found, err := r.replayCompletionGateOperationTx(ctx, tx, change.OperationID, change.WorkspaceID, change.TaskID, "verify_evidence", change.PayloadDigest)
		if err != nil {
			return nil, false, err
		}
		if found {
			if err := tx.Commit(); err != nil {
				return nil, false, err
			}
			return replayed, true, nil
		}
	}
	workspaceID, err := r.lockCompletionTaskForChange(ctx, tx, change.TaskID, change.WorkspaceID, change.ExpectedTaskResourceVersion, change.ClaimFence, exact)
	if err != nil {
		return nil, false, err
	}
	if workspaceID != change.WorkspaceID {
		return nil, false, repoerrors.ErrTaskVersionConflict
	}
	snapshot, err := r.readTaskCompletionGateTx(ctx, tx, change.TaskID, false)
	if err != nil {
		return nil, false, err
	}
	var criterion models.TaskCompletionCriterion
	for _, candidate := range snapshot.Criteria {
		if candidate.ID == change.CriterionID {
			criterion = candidate
			break
		}
	}
	if !evidenceRevisionAccepted(snapshot, criterion, change, exact) {
		problem := "expected_revision is stale"
		if change.RevisionMissing {
			problem = "expected_revision is missing; send it, or send the criterion_revision you read"
		}
		return nil, false, gateConflict(snapshot, change.ExpectedRevision, problem)
	}
	if criterion.ID == "" {
		return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
	}
	if change.Evidence.Subject.Kind == models.TaskCompletionEvidenceHumanAttestation {
		// A human attestation marks any criterion met without a matching
		// revisioned source. It requires a human actor and a reason, and is
		// otherwise immune to the criterion's declared subject kind.
		// An agent may only pass on a waiver the user wrote in a message, which
		// the service checked.
		if (change.ActorKind != completionGateActorHuman && change.WaivedBySource == "") ||
			strings.TrimSpace(change.ActorID) == "" || strings.TrimSpace(change.Evidence.Summary) == "" {
			return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
		}
		if change.WaivedBySource == "" {
			change.WaivedBySource = waiverApprovalPrefix + change.ActorID
		}
	} else if criterion.EvidenceSubject.Kind != change.Evidence.Subject.Kind ||
		criterion.EvidenceSubject.ID != change.Evidence.Subject.ID {
		return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
	} else if !change.Evidence.Level.Satisfies(criterion.RequiredLevel) {
		return nil, false, &models.EvidenceLevelInsufficientError{Required: criterion.RequiredLevel, Got: change.Evidence.Level}
	}
	current, err := r.evidenceSubjectCurrentTx(ctx, tx, change.TaskID, change.Evidence.Subject, false)
	if err != nil {
		return nil, false, err
	}
	if !current {
		return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
	}
	verifiedAt := r.nowUTC()
	action, waivedAt := "criterion_verified", sql.NullTime{}
	if change.WaivedBySource != "" {
		action, waivedAt = "criterion_waived", sql.NullTime{Time: verifiedAt, Valid: true}
	} else {
		change.Evidence.Level = change.Evidence.Level.OrFocused()
	}
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`
		UPDATE task_completion_criteria SET verified_revision = ?, evidence_kind = ?, evidence_id = ?,
			evidence_revision = ?, evidence_summary = ?, evidence_reference = ?, evidence_command = ?,
			evidence_artifact = ?, evidence_observed_result = ?, evidence_outcome = ?,
			evidence_level = ?, evidence_tool_call_id = ?, waived_by_source = ?, waived_at = ?,
			verifier_kind = ?, verifier_id = ?, verified_at = ?
		WHERE task_id = ? AND criterion_id = ? AND criterion_revision = ?
	`), criterion.CriterionRevision, change.Evidence.Subject.Kind, change.Evidence.Subject.ID,
		change.Evidence.Subject.Revision, strings.TrimSpace(change.Evidence.Summary),
		strings.TrimSpace(change.Evidence.Reference), strings.TrimSpace(change.Evidence.Command),
		strings.TrimSpace(change.Evidence.Artifact), strings.TrimSpace(change.Evidence.ObservedResult),
		string(change.Evidence.Outcome), string(change.Evidence.Level), change.Evidence.ToolCallID,
		change.WaivedBySource, waivedAt, change.ActorKind, change.ActorID,
		verifiedAt, change.TaskID, change.CriterionID, criterion.CriterionRevision); err != nil {
		return nil, false, err
	}
	details, _ := json.Marshal(change.Evidence)
	if err := insertCompletionHistoryTx(ctx, tx, r.db.Rebind, models.TaskCompletionGateHistory{
		ID: uuid.NewString(), TaskID: change.TaskID, WorkspaceID: change.WorkspaceID,
		Revision: snapshot.Revision, Action: action, ActorKind: change.ActorKind,
		ActorID: change.ActorID, Details: string(details), CreatedAt: verifiedAt,
	}); err != nil {
		return nil, false, err
	}
	result, err := r.readTaskCompletionGateTx(ctx, tx, change.TaskID, false)
	if err != nil {
		return nil, false, err
	}
	if !persistedEvidenceMatchesChange(result, change.CriterionID, change.Evidence) {
		return nil, false, repoerrors.ErrTaskCompletionEvidenceChanged
	}
	if exact {
		if err := r.recordCompletionGateOperationTx(ctx, tx, change.OperationID, change.WorkspaceID, change.TaskID, "verify_evidence", change.PayloadDigest, result, verifiedAt); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return result, false, nil
}

func persistedEvidenceMatchesChange(snapshot *models.TaskCompletionGateSnapshot, criterionID string, want models.TaskCompletionEvidence) bool {
	if snapshot == nil {
		return false
	}
	for _, criterion := range snapshot.Criteria {
		if criterion.ID != criterionID {
			continue
		}
		return criterion.Evidence != nil && models.TaskCompletionEvidenceEqual(*criterion.Evidence, want)
	}
	return false
}

// applyHumanAttestationTx marks one criterion met as a human attestation inside
// an already-open transaction. It is used by the clarification resolver to
// auto-apply an approved task_completion_criterion request; the human actor is
// supplied by the caller.
// applyHumanAttestationTx marks one criterion met as a human attestation
// inside its caller's transaction. It is the human-only wrapper around
// applyAttestationTx.
func (r *Repository) applyHumanAttestationTx(ctx context.Context, tx *sql.Tx, taskID, criterionID, actorID, reason string) error {
	return r.applyAttestationTx(ctx, tx, taskID, criterionID, completionGateActorHuman, actorID, reason, "", waiverApprovalPrefix+actorID)
}

// applyAttestationTx records one criterion attestation by the given principal.
// A delegated attestation cites its decision id on both the evidence row and
// the history row so a reversal withdraws it on read.
func (r *Repository) applyAttestationTx(
	ctx context.Context, tx *sql.Tx, taskID, criterionID, actorKind, actorID, reason, decisionID, waivedBySource string,
) error {
	if actorKind == "" {
		actorKind = completionGateActorHuman
	}
	snapshot, err := r.readTaskCompletionGateTx(ctx, tx, taskID, false)
	if err != nil {
		return err
	}
	var criterionRevision int64
	found := false
	for _, candidate := range snapshot.Criteria {
		if candidate.ID == criterionID {
			criterionRevision = candidate.CriterionRevision
			found = true
			break
		}
	}
	if !found {
		return repoerrors.ErrTaskCompletionEvidenceChanged
	}
	summary := strings.TrimSpace(reason)
	if summary == "" {
		if actorKind == completionGateActorDelegate {
			summary = "Delegated decision approved criterion " + criterionID
		} else {
			summary = "Human approved criterion " + criterionID
		}
	}
	verifiedAt := r.nowUTC()
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`
		UPDATE task_completion_criteria SET verified_revision = ?, evidence_kind = ?, evidence_id = ?,
			evidence_revision = ?, evidence_summary = ?, evidence_reference = ?, verifier_kind = ?, verifier_id = ?, verified_at = ?,
			delegation_decision_id = ?, waived_by_source = ?, waived_at = ?, evidence_level = '', evidence_tool_call_id = ''
		WHERE task_id = ? AND criterion_id = ? AND criterion_revision = ?
	`), criterionRevision, models.TaskCompletionEvidenceHumanAttestation, criterionID,
		"", summary, "", actorKind, actorID,
		verifiedAt, decisionID, waivedBySource, verifiedAt, taskID, criterionID, criterionRevision); err != nil {
		return err
	}
	evidence := models.TaskCompletionEvidence{
		Subject: models.TaskCompletionEvidenceSubject{Kind: models.TaskCompletionEvidenceHumanAttestation, ID: criterionID},
		Summary: summary,
	}
	details, _ := json.Marshal(evidence)
	if err := insertCompletionHistoryTx(ctx, tx, r.db.Rebind, models.TaskCompletionGateHistory{
		ID: uuid.NewString(), TaskID: taskID, WorkspaceID: snapshot.WorkspaceID,
		Revision: snapshot.Revision, Action: "criterion_waived", ActorKind: actorKind,
		ActorID: actorID, Details: string(details), DelegationDecisionID: decisionID, CreatedAt: verifiedAt,
	}); err != nil {
		return err
	}
	return nil
}

func (r *Repository) GetTaskCompletionGate(ctx context.Context, taskID string) (*models.TaskCompletionGateSnapshot, error) {
	tx, err := r.beginTaskCompletionGateRead(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	snapshot, err := r.readTaskCompletionGateTx(ctx, tx, taskID, false)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return snapshot, nil
}

// HasApprovedTaskPlanRevision reports whether the current plan head, revision,
// and unedited approval receipt all name the same write version.
func (r *Repository) HasApprovedTaskPlanRevision(ctx context.Context, taskID, revisionID, writeVersion string) (bool, error) {
	var receiptVersion, revisionVersion, headVersion string
	err := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT write_version FROM task_plan_approval_receipts
		WHERE task_id = ? AND plan_revision_id = ? AND decision = 'approve' AND subject_edited = 0
		  AND `+planReceiptAuthorityPredicate+`
		ORDER BY created_at DESC LIMIT 1
	`), taskID, revisionID).Scan(&receiptVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := r.db.QueryRowContext(ctx, r.db.Rebind(`SELECT write_version FROM task_plan_revisions WHERE id = ? AND task_id = ?`), revisionID, taskID).Scan(&revisionVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := r.db.QueryRowContext(ctx, r.db.Rebind(`SELECT write_version FROM task_plans WHERE task_id = ?`), taskID).Scan(&headVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return writeVersion != "" && receiptVersion == writeVersion && revisionVersion == writeVersion && headVersion == writeVersion, nil
}

// TODO: merge with HasApprovedTaskPlanRevision via a shared QueryRowContext interface; the two bodies are duplicated.
func (r *Repository) hasApprovedTaskPlanRevisionTx(ctx context.Context, tx *sql.Tx, taskID, revisionID, writeVersion string) (bool, error) {
	var receiptVersion, revisionVersion, headVersion string
	err := tx.QueryRowContext(ctx, r.db.Rebind(`
		SELECT write_version FROM task_plan_approval_receipts
		WHERE task_id = ? AND plan_revision_id = ? AND decision = 'approve' AND subject_edited = 0
		  AND `+planReceiptAuthorityPredicate+`
		ORDER BY created_at DESC LIMIT 1
	`), taskID, revisionID).Scan(&receiptVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := tx.QueryRowContext(ctx, r.db.Rebind(`SELECT write_version FROM task_plan_revisions WHERE id = ? AND task_id = ?`), revisionID, taskID).Scan(&revisionVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := tx.QueryRowContext(ctx, r.db.Rebind(`SELECT write_version FROM task_plans WHERE task_id = ?`), taskID).Scan(&headVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return writeVersion != "" && receiptVersion == writeVersion && revisionVersion == writeVersion && headVersion == writeVersion, nil
}

func (r *Repository) beginTaskCompletionGateRead(ctx context.Context) (*sql.Tx, error) {
	var options *sql.TxOptions
	if dialect.IsPostgres(r.ro.DriverName()) {
		options = &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	}
	return r.ro.BeginTx(ctx, options)
}

func (r *Repository) ListTaskCompletionGateHistory(ctx context.Context, taskID string) ([]*models.TaskCompletionGateHistory, error) {
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT id, task_id, workspace_id, revision, action, actor_kind, actor_id, reason, details, created_at
		FROM task_completion_gate_history WHERE task_id = ? ORDER BY created_at, id
	`), taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	history := make([]*models.TaskCompletionGateHistory, 0)
	for rows.Next() {
		item := new(models.TaskCompletionGateHistory)
		if err := rows.Scan(&item.ID, &item.TaskID, &item.WorkspaceID, &item.Revision,
			&item.Action, &item.ActorKind, &item.ActorID, &item.Reason, &item.Details, &item.CreatedAt); err != nil {
			return nil, err
		}
		history = append(history, item)
	}
	return history, rows.Err()
}

//nolint:cyclop,funlen,gocognit,nestif // The transaction checks completion gates before allowing terminal or Architect handoff transitions.
func (r *Repository) guardTaskCompletionTransitionTx(ctx context.Context, tx *sql.Tx, taskID string, currentState, nextState v1.TaskState, currentWorkflowID, currentStepID, targetWorkflowID, targetStepID string) error {
	if err := r.guardRequiredSubtaskAssignmentsTx(ctx, tx, taskID, currentState, nextState, targetWorkflowID, targetStepID); err != nil {
		return err
	}
	var isTerminal bool
	if nextState == v1.TaskStateCompleted && currentState != v1.TaskStateCompleted {
		isTerminal = true
	}
	var isArchitectHandoff bool
	if targetStepID != "" && targetStepID != currentStepID {
		var toStepName sql.NullString
		_ = tx.QueryRowContext(ctx, r.db.Rebind(`SELECT name FROM workflow_steps WHERE id = ?`), targetStepID).Scan(&toStepName)
		if (toStepName.Valid && strings.EqualFold(strings.TrimSpace(toStepName.String), "implement")) ||
			strings.EqualFold(strings.TrimSpace(targetStepID), "implement") ||
			strings.Contains(strings.ToLower(targetStepID), "implement") {
			var fromStepName sql.NullString
			if currentStepID != "" {
				_ = tx.QueryRowContext(ctx, r.db.Rebind(`SELECT name FROM workflow_steps WHERE id = ?`), currentStepID).Scan(&fromStepName)
			}
			if !fromStepName.Valid || strings.EqualFold(strings.TrimSpace(fromStepName.String), "architect") ||
				strings.Contains(strings.ToLower(currentStepID), "architect") || currentStepID == "" {
				isArchitectHandoff = true
			}
		}
	}
	if !isTerminal && !isArchitectHandoff {
		return nil
	}

	snapshot, err := r.readTaskCompletionGateTx(ctx, tx, taskID, true)
	if err != nil {
		return err
	}

	if isArchitectHandoff {
		scoped, _ := r.isScopedWorkflowTx(ctx, tx, taskID)
		// The handoff only fails closed when no plan increment set has been
		// enrolled or the enrolled plan is stale. Unverified criteria are the
		// normal state here: plan increments are verified by the Review step
		// after implementation, so snapshot.Blocked must not gate the handoff.
		if scoped && (snapshot.PlanStale || len(snapshot.Criteria) == 0) {
			override, ok := models.TaskCompletionMoveOverrideFromContext(ctx)
			if !ok {
				return repoerrors.ErrTaskCompletionGateBlocked
			}
			if override.TaskID != taskID || override.WorkspaceID != snapshot.WorkspaceID ||
				override.ExpectedRevision != snapshot.Revision ||
				override.SourceWorkflowID != currentWorkflowID || override.SourceStepID != currentStepID ||
				override.TargetWorkflowID != targetWorkflowID || override.TargetStepID != targetStepID ||
				strings.TrimSpace(override.ActorID) == "" || strings.TrimSpace(override.Reason) == "" {
				return repoerrors.ErrTaskCompletionCriteriaConflict
			}
			now := r.nowUTC()
			details, _ := json.Marshal(snapshot.Blockers)
			return insertCompletionHistoryTx(ctx, tx, r.db.Rebind, models.TaskCompletionGateHistory{
				ID: uuid.NewString(), TaskID: taskID, WorkspaceID: snapshot.WorkspaceID,
				Revision: snapshot.Revision, Action: "handoff_overridden", ActorKind: completionGateActorHuman,
				ActorID: override.ActorID, Reason: strings.TrimSpace(override.Reason),
				Details: string(details), CreatedAt: now,
			})
		}
	}

	if isTerminal {
		if len(snapshot.OpenItems) > 0 {
			return &repoerrors.ErrTaskCompletionOpenItemsBlocked{
				TaskID:        taskID,
				OpenItemCount: len(snapshot.OpenItems),
				FirstTitle:    snapshot.OpenItems[0].Title,
				FirstSeverity: snapshot.OpenItems[0].Severity,
			}
		}
		if !snapshot.Blocked || len(snapshot.Blockers) == 0 {
			return nil
		}
		override, ok := models.TaskCompletionMoveOverrideFromContext(ctx)
		if !ok {
			return repoerrors.ErrTaskCompletionGateBlocked
		}
		if override.TaskID != taskID || override.WorkspaceID != snapshot.WorkspaceID ||
			override.ExpectedRevision != snapshot.Revision ||
			override.SourceWorkflowID != currentWorkflowID || override.SourceStepID != currentStepID ||
			override.TargetWorkflowID != targetWorkflowID || override.TargetStepID != targetStepID ||
			strings.TrimSpace(override.ActorID) == "" || strings.TrimSpace(override.Reason) == "" {
			return repoerrors.ErrTaskCompletionCriteriaConflict
		}
		now := r.nowUTC()
		details, _ := json.Marshal(snapshot.Blockers)
		return insertCompletionHistoryTx(ctx, tx, r.db.Rebind, models.TaskCompletionGateHistory{
			ID: uuid.NewString(), TaskID: taskID, WorkspaceID: snapshot.WorkspaceID,
			Revision: snapshot.Revision, Action: "completion_overridden", ActorKind: completionGateActorHuman,
			ActorID: override.ActorID, Reason: strings.TrimSpace(override.Reason),
			Details: string(details), CreatedAt: now,
		})
	}
	return nil
}

func (r *Repository) isScopedWorkflowTx(ctx context.Context, tx *sql.Tx, taskID string) (bool, error) {
	var wfName sql.NullString
	var planCount, receiptCount, roleStepCount int
	err := tx.QueryRowContext(ctx, r.db.Rebind(`
		SELECT w.name,
		       (SELECT COUNT(*) FROM task_plans WHERE task_id = t.id),
		       (SELECT COUNT(*) FROM task_plan_approval_receipts
		         WHERE task_id = t.id AND decision = 'approve' AND subject_edited = 0
		           AND `+planReceiptAuthorityPredicate+`),
		       (SELECT COUNT(*) FROM workflow_steps ws WHERE ws.workflow_id = t.workflow_id AND LOWER(ws.name) IN ('architect', 'implement', 'review'))
		FROM tasks t
		LEFT JOIN workflows w ON t.workflow_id = w.id
		WHERE t.id = ?
	`), taskID).Scan(&wfName, &planCount, &receiptCount, &roleStepCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if receiptCount > 0 || planCount > 0 {
		return true, nil
	}
	if wfName.Valid && strings.EqualFold(strings.TrimSpace(wfName.String), "Role Pipeline") {
		return true, nil
	}
	// A structural role-pipeline signature requires all three role steps; a
	// workflow that merely happens to have one or two similarly named steps
	// stays on the legacy no-criteria path.
	if roleStepCount >= 3 {
		return true, nil
	}
	return false, nil
}

//nolint:cyclop // The snapshot reads criteria, evidence, and actor-visible state together.
func (r *Repository) readTaskCompletionGateTx(ctx context.Context, tx *sql.Tx, taskID string, lockEvidence bool) (*models.TaskCompletionGateSnapshot, error) {
	snapshot := &models.TaskCompletionGateSnapshot{TaskID: taskID, Criteria: []models.TaskCompletionCriterion{}, Blockers: []models.TaskCompletionBlocker{}}
	if err := tx.QueryRowContext(ctx, r.db.Rebind(`SELECT workspace_id FROM tasks WHERE id = ?`), taskID).Scan(&snapshot.WorkspaceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
		}
		return nil, err
	}
	var planRevisionID, planWriteVersion, setDecisionID sql.NullString
	var setDecisionReversed int
	if err := tx.QueryRowContext(ctx, r.db.Rebind(`
		SELECT s.revision, s.plan_revision_id, s.plan_write_version, s.delegation_decision_id,
		       CASE WHEN s.delegation_decision_id <> '' AND EXISTS (
		         SELECT 1 FROM delegation_decision_reversals rv WHERE rv.decision_id = s.delegation_decision_id
		       ) THEN 1 ELSE 0 END
		  FROM task_completion_sets s WHERE s.task_id = ?
	`), taskID).Scan(&snapshot.Revision, &planRevisionID, &planWriteVersion, &setDecisionID, &setDecisionReversed); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if setDecisionReversed != 0 {
		snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{
			CriterionID: "plan",
			Reason:      "completion_gate.delegation_decision_reversed: the criteria set was written under a reversed delegated decision; the owner must submit a compensating set",
		})
	}
	if planRevisionID.Valid {
		snapshot.PlanRevisionID = planRevisionID.String
	}
	if planWriteVersion.Valid {
		snapshot.PlanWriteVersion = planWriteVersion.String
	}
	rows, err := tx.QueryContext(ctx, r.db.Rebind(`
		SELECT c.criterion_id, c.description, c.criterion_revision, c.subject_kind, c.subject_id,
			c.verified_revision, c.evidence_kind, c.evidence_id, c.evidence_revision, c.evidence_summary,
			c.evidence_reference, c.evidence_command, c.evidence_artifact, c.evidence_observed_result,
			c.evidence_outcome, c.verifier_kind, c.verifier_id, c.verified_at, c.delegation_decision_id,
			c.required_level, c.critical_path, c.evidence_level, c.evidence_tool_call_id,
			c.waived_by_source, c.waived_at, c.changed_in_revision,
			CASE WHEN c.delegation_decision_id <> '' AND EXISTS (
				SELECT 1 FROM delegation_decision_reversals rv WHERE rv.decision_id = c.delegation_decision_id
			) THEN 1 ELSE 0 END
		FROM task_completion_criteria c WHERE c.task_id = ? ORDER BY c.criterion_id
	`), taskID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var item models.TaskCompletionCriterion
		var evidenceKind, evidenceID, evidenceRevision, evidenceSummary, evidenceReference string
		var evidenceCommand, evidenceArtifact, evidenceObservedResult, evidenceOutcome string
		var evidenceLevel, evidenceToolCallID string
		var verifiedAt, waivedAt sql.NullTime
		var reversed, criticalPath int
		if err := rows.Scan(&item.ID, &item.Description, &item.CriterionRevision,
			&item.EvidenceSubject.Kind, &item.EvidenceSubject.ID, &item.VerifiedRevision,
			&evidenceKind, &evidenceID, &evidenceRevision, &evidenceSummary, &evidenceReference,
			&evidenceCommand, &evidenceArtifact, &evidenceObservedResult, &evidenceOutcome,
			&item.VerifierKind, &item.VerifierID, &verifiedAt, &item.DelegationDecisionID,
			&item.RequiredLevel, &criticalPath, &evidenceLevel, &evidenceToolCallID,
			&item.WaivedBySource, &waivedAt, &item.ChangedInRevision, &reversed); err != nil {
			_ = rows.Close()
			return nil, err
		}
		item.CriticalPath = criticalPath != 0
		if waivedAt.Valid {
			item.WaivedAt = &waivedAt.Time
		}
		if reversed != 0 {
			item.WaivedBySource = ""
			item.WaivedAt = nil
			// A reversed delegated decision withdraws the evidence on read.
			// Stored rows are never rewritten.
			item.VerifiedRevision = 0
			item.Evidence = nil
			item.VerifierKind = ""
			item.VerifierID = ""
			item.VerifiedAt = nil
			evidenceKind = ""
		}
		if evidenceKind != "" {
			item.Evidence = &models.TaskCompletionEvidence{
				Subject: models.TaskCompletionEvidenceSubject{Kind: evidenceKind, ID: evidenceID, Revision: evidenceRevision},
				Summary: evidenceSummary, Reference: evidenceReference,
				Command: evidenceCommand, Artifact: evidenceArtifact, ObservedResult: evidenceObservedResult,
				Outcome: models.EvidenceOutcome(evidenceOutcome),
				Level:   models.EvidenceLevel(evidenceLevel), ToolCallID: evidenceToolCallID,
			}
		}
		if verifiedAt.Valid {
			item.VerifiedAt = &verifiedAt.Time
		}
		snapshot.Criteria = append(snapshot.Criteria, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for index, criterion := range snapshot.Criteria {
		blocked, err := r.completionCriterionBlockedTx(ctx, tx, taskID, criterion, lockEvidence)
		if err != nil {
			return nil, err
		}
		state := models.CriterionStateVerified
		if criterion.WaivedBySource != "" {
			state = models.CriterionStateWaived
		}
		if blocked {
			var reason string
			if criterion.VerifiedRevision != criterion.CriterionRevision || criterion.Evidence == nil {
				reason = models.CriterionStateUnverified
			} else {
				reason = models.CriterionStateStale
			}
			state = reason
			snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{CriterionID: criterion.ID, Reason: reason})
		}
		snapshot.Criteria[index].State = state
	}
	var currentHeadWriteVersion string
	headErr := tx.QueryRowContext(ctx, r.db.Rebind(`SELECT write_version FROM task_plans WHERE task_id = ?`), taskID).Scan(&currentHeadWriteVersion)
	if headErr == nil && currentHeadWriteVersion != "" {
		var latestRevID, latestRevWriteVersion string
		revErr := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT id, write_version FROM task_plan_revisions
			WHERE task_id = ? ORDER BY revision_number DESC LIMIT 1
		`), taskID).Scan(&latestRevID, &latestRevWriteVersion)
		if revErr == nil && latestRevID != "" && latestRevWriteVersion == currentHeadWriteVersion {
			if approved, appErr := r.hasApprovedTaskPlanRevisionTx(ctx, tx, taskID, latestRevID, currentHeadWriteVersion); appErr == nil && approved {
				snapshot.ApprovedHead = true
			}
		}
	}
	if snapshot.PlanRevisionID != "" {
		if headErr == nil {
			snapshot.CurrentPlanWriteVersion = currentHeadWriteVersion
		}
		if headErr == nil && snapshot.PlanWriteVersion != "" && currentHeadWriteVersion != snapshot.PlanWriteVersion {
			snapshot.PlanStale = true
			snapshot.Blocked = true
			snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{
				CriterionID: "plan",
				Reason:      "plan_revision_stale: task plan was modified after criteria enrollment",
			})
		}
	}
	if len(snapshot.Criteria) == 0 {
		var approvedReceiptCount int
		err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT COUNT(*) FROM task_plan_approval_receipts
			WHERE task_id = ? AND decision = 'approve' AND subject_edited = 0
			  AND `+planReceiptAuthorityPredicate+`
		`), taskID).Scan(&approvedReceiptCount)
		if err == nil && approvedReceiptCount > 0 {
			snapshot.Blocked = true
			snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{
				CriterionID: "plan",
				Reason:      "unenrolled_plan: task plan is approved but completion criteria have not been enrolled",
			})
		} else {
			scoped, _ := r.isScopedWorkflowTx(ctx, tx, taskID)
			if scoped {
				snapshot.Blocked = true
				snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{
					CriterionID: "plan",
					Reason:      "unenrolled_plan: task plan is required for scoped workflow but completion criteria have not been enrolled",
				})
			}
		}
	}
	// Keep the pre-existing "criteria AND blockers" rule, extended so the
	// set-level reversed-decision blocker also blocks when zero criteria exist.
	// Every other blocker site already marks the snapshot blocked itself.
	if len(snapshot.Blockers) > 0 && (len(snapshot.Criteria) > 0 || setDecisionReversed != 0) {
		snapshot.Blocked = true
	}
	required, assigned, err := r.readRequiredSubtaskAssignmentsTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	if required > assigned {
		snapshot.Blockers = append(snapshot.Blockers, models.TaskCompletionBlocker{CriterionID: "required-subtask-assignments", Reason: "required_assignments_incomplete"})
	}
	openItems, err := r.readOpenBlockingReviewItemsTx(ctx, tx, taskID)
	if err != nil {
		return nil, err
	}
	snapshot.OpenItems = openItems
	snapshot.Blocked = len(snapshot.Blockers) > 0 || len(snapshot.OpenItems) > 0
	return snapshot, nil
}

func (r *Repository) readOpenBlockingReviewItemsTx(ctx context.Context, tx *sql.Tx, taskID string) ([]models.TaskReviewOpenItem, error) {
	rows, err := tx.QueryContext(ctx, r.db.Rebind(`
		SELECT id, run_id, severity, category, title, file_path, status
		FROM task_review_findings
		WHERE task_id = ? AND status = ?
		ORDER BY repository_name, file_path, start_line, id
	`), taskID, string(models.ReviewFindingOpen))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]models.TaskReviewOpenItem, 0)
	for rows.Next() {
		var finding models.TaskReviewFinding
		if scanErr := rows.Scan(
			&finding.ID, &finding.RunID, &finding.Severity, &finding.Category,
			&finding.Title, &finding.FilePath, &finding.Status,
		); scanErr != nil {
			return nil, scanErr
		}
		if !models.BlockingReviewItem(&finding) {
			continue
		}
		items = append(items, models.TaskReviewOpenItem{
			FindingID: finding.ID,
			Severity:  string(finding.Severity),
			Title:     finding.Title,
			FilePath:  finding.FilePath,
			Category:  finding.Category,
			RunID:     finding.RunID,
		})
	}
	return items, rows.Err()
}

func (r *Repository) completionCriterionBlockedTx(ctx context.Context, tx *sql.Tx, taskID string, criterion models.TaskCompletionCriterion, lockEvidence ...bool) (bool, error) {
	if completionCriterionBlocked(criterion, true) {
		return true, nil
	}
	lock := len(lockEvidence) > 0 && lockEvidence[0]
	current, err := r.evidenceSubjectCurrentTx(ctx, tx, taskID, criterion.Evidence.Subject, lock)
	return completionCriterionBlocked(criterion, current), err
}

func completionCriterionBlocked(criterion models.TaskCompletionCriterion, evidenceCurrent bool) bool {
	return criterion.VerifiedRevision != criterion.CriterionRevision || criterion.Evidence == nil || !evidenceCurrent
}

func completionEvidenceSubjectCurrent(
	subject models.TaskCompletionEvidenceSubject,
	taskUpdatedAt *time.Time,
	liveRevision string,
	rowExists bool,
) bool {
	if !validEvidenceSubject(subject) {
		return false
	}
	switch subject.Kind {
	case models.TaskCompletionEvidenceTaskRevision:
		if taskUpdatedAt == nil {
			return false
		}
		observed, err := time.Parse(time.RFC3339Nano, subject.Revision)
		return err == nil && observed.Equal(*taskUpdatedAt)
	case models.TaskCompletionEvidenceGitHubPRHead:
		return rowExists && liveRevision == subject.Revision
	case models.TaskCompletionEvidenceExecution:
		return rowExists && subject.Revision == subject.ID
	case models.TaskCompletionEvidenceArtifact:
		return subject.Revision != ""
	default:
		return false
	}
}

func (r *Repository) evidenceSubjectCurrentTx(ctx context.Context, tx *sql.Tx, taskID string, subject models.TaskCompletionEvidenceSubject, lock bool) (bool, error) {
	if !validEvidenceSubject(subject) {
		return false, nil
	}
	switch subject.Kind {
	case models.TaskCompletionEvidenceTaskRevision:
		var updatedAt time.Time
		if err := tx.QueryRowContext(ctx, r.db.Rebind(`SELECT updated_at FROM tasks WHERE id = ?`), taskID).Scan(&updatedAt); err != nil {
			return false, err
		}
		return completionEvidenceSubjectCurrent(subject, &updatedAt, "", true), nil
	case models.TaskCompletionEvidenceGitHubPRHead:
		query := `SELECT head_sha FROM github_task_prs WHERE id = ? AND task_id = ?`
		if lock && dialect.IsPostgres(r.db.DriverName()) {
			query += forUpdateClause
		}
		var head string
		if err := tx.QueryRowContext(ctx, r.db.Rebind(query), subject.ID, taskID).Scan(&head); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return completionEvidenceSubjectCurrent(subject, nil, "", false), nil
			}
			return false, err
		}
		return completionEvidenceSubjectCurrent(subject, nil, head, true), nil
	case models.TaskCompletionEvidenceExecution:
		var exists int
		err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT 1 FROM task_session_turns WHERE id = ? AND task_id = ? AND completed_at IS NOT NULL
		`), subject.ID, taskID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return completionEvidenceSubjectCurrent(subject, nil, "", false), nil
		}
		return completionEvidenceSubjectCurrent(subject, nil, "", err == nil), err
	case models.TaskCompletionEvidenceArtifact:
		// Artifact revisions are immutable host-issued identifiers. The exact
		// artifact query that issued one owns its lifetime; evidence stores that
		// revision rather than dereferencing a plugin during completion.
		return completionEvidenceSubjectCurrent(subject, nil, "", true), nil
	case models.TaskCompletionEvidenceHumanAttestation:
		// A human attestation has no external source to dereference; currency is
		// governed solely by the criterion's own revision. It is always current.
		return true, nil
	case models.TaskCompletionEvidencePlanIncrement:
		var liveRevision int64
		err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT criterion_revision FROM task_completion_criteria
			WHERE task_id = ? AND criterion_id = ?
		`), taskID, subject.ID).Scan(&liveRevision)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return err == nil && subject.Revision == strconv.FormatInt(liveRevision, 10), err
	default:
		return false, nil
	}
}

//nolint:nestif // The no-op task update establishes portable row serialization for the gate check.
func (r *Repository) lockCompletionTask(ctx context.Context, tx *sql.Tx, taskID string) (string, error) {
	query := `SELECT workspace_id FROM tasks WHERE id = ?`
	if dialect.IsPostgres(r.db.DriverName()) {
		query += forUpdateClause
	} else {
		if result, err := tx.ExecContext(ctx, r.db.Rebind(`UPDATE tasks SET updated_at = updated_at WHERE id = ?`), taskID); err != nil {
			return "", err
		} else if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
		}
	}
	var workspaceID string
	if err := tx.QueryRowContext(ctx, r.db.Rebind(query), taskID).Scan(&workspaceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
		}
		return "", err
	}
	return workspaceID, nil
}

func (r *Repository) lockCompletionTaskForChange(
	ctx context.Context,
	tx *sql.Tx,
	taskID, workspaceID, expectedTaskVersion string,
	fence models.TaskManagementClaimFence,
	exact bool,
) (string, error) {
	if !exact {
		return r.lockCompletionTask(ctx, tx, taskID)
	}
	expected, err := time.Parse(time.RFC3339Nano, expectedTaskVersion)
	if err != nil {
		return "", repoerrors.ErrTaskVersionConflict
	}
	query := completionGateTaskVersionQuery
	if dialect.IsPostgres(r.db.DriverName()) {
		query += forUpdateClause
	}
	var currentWorkspaceID string
	var currentVersion time.Time
	if err := tx.QueryRowContext(ctx, r.db.Rebind(query), taskID).Scan(&currentWorkspaceID, &currentVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: %s", repoerrors.ErrTaskNotFound, taskID)
		}
		return "", err
	}
	if currentWorkspaceID != workspaceID || !currentVersion.Equal(expected) {
		return "", repoerrors.ErrTaskVersionConflict
	}
	if !dialect.IsPostgres(r.db.DriverName()) {
		result, err := tx.ExecContext(ctx, r.db.Rebind(`
			UPDATE tasks SET updated_at = updated_at
			WHERE id = ? AND workspace_id = ? AND updated_at = ?
		`), taskID, workspaceID, currentVersion)
		if err != nil {
			return "", err
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			if err != nil {
				return "", err
			}
			return "", repoerrors.ErrTaskVersionConflict
		}
	}
	if err := r.checkTaskManagementClaimFence(ctx, tx, taskID, fence); err != nil {
		return "", err
	}
	return currentWorkspaceID, nil
}

func validCompletionGateOperation(operationID, payloadDigest, expectedTaskVersion string) bool {
	if strings.TrimSpace(operationID) == "" || len(payloadDigest) != 71 || !strings.HasPrefix(payloadDigest, "sha256:") {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, expectedTaskVersion)
	return err == nil
}

func validExactCompletionGateActor(
	taskID, workspaceID, actorKind, actorID string,
	fence models.TaskManagementClaimFence,
) bool {
	return strings.TrimSpace(taskID) != "" && strings.TrimSpace(workspaceID) != "" &&
		actorKind == completionGateActorPlugin && fence.InstallationID != "" && actorID == "plugin:"+fence.InstallationID &&
		fence.Generation >= 0 && (fence.Generation == 0 || strings.TrimSpace(fence.InstanceKey) != "")
}

func (r *Repository) replayCompletionGateOperationTx(
	ctx context.Context,
	tx *sql.Tx,
	operationID, workspaceID, taskID, action, payloadDigest string,
) (*models.TaskCompletionGateSnapshot, bool, error) {
	var storedWorkspaceID, storedTaskID, storedAction, storedDigest, resultJSON string
	err := tx.QueryRowContext(ctx, r.db.Rebind(`
		SELECT workspace_id, task_id, action, payload_digest, result_json
		FROM task_completion_gate_operations WHERE operation_id = ?
	`), operationID).Scan(&storedWorkspaceID, &storedTaskID, &storedAction, &storedDigest, &resultJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if storedWorkspaceID != workspaceID || storedTaskID != taskID || storedAction != action || storedDigest != payloadDigest {
		return nil, false, repoerrors.ErrTaskOperationConflict
	}
	var snapshot models.TaskCompletionGateSnapshot
	if err := json.Unmarshal([]byte(resultJSON), &snapshot); err != nil {
		return nil, false, fmt.Errorf("decode task completion operation result: %w", err)
	}
	return &snapshot, true, nil
}

func (r *Repository) recordCompletionGateOperationTx(
	ctx context.Context,
	tx *sql.Tx,
	operationID, workspaceID, taskID, action, payloadDigest string,
	snapshot *models.TaskCompletionGateSnapshot,
	createdAt time.Time,
) error {
	result, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode task completion operation result: %w", err)
	}
	_, err = tx.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO task_completion_gate_operations (
			operation_id, workspace_id, task_id, action, payload_digest, result_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`), operationID, workspaceID, taskID, action, payloadDigest, string(result), createdAt)
	return err
}

func insertCompletionHistoryTx(ctx context.Context, tx *sql.Tx, rebind func(string) string, history models.TaskCompletionGateHistory) error {
	_, err := tx.ExecContext(ctx, rebind(`
		INSERT INTO task_completion_gate_history (
			id, task_id, workspace_id, revision, action, actor_kind, actor_id, reason, details,
			delegation_decision_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), history.ID, history.TaskID, history.WorkspaceID, history.Revision, history.Action,
		history.ActorKind, history.ActorID, history.Reason, history.Details,
		history.DelegationDecisionID, history.CreatedAt)
	return err
}

func validateCompletionCriteria(criteria []models.TaskCompletionCriterion) error {
	if len(criteria) > maxCompletionCriteria {
		return fmt.Errorf("a task can have at most %d completion criteria", maxCompletionCriteria)
	}
	seen := make(map[string]struct{}, len(criteria))
	for _, criterion := range criteria {
		id := strings.TrimSpace(criterion.ID)
		description := strings.TrimSpace(criterion.Description)
		if id == "" || len(id) > 128 || description == "" || len(description) > 2000 || !validRequiredEvidenceSubject(criterion.EvidenceSubject) {
			return fmt.Errorf("completion criterion is invalid")
		}
		if !criterion.RequiredLevel.Valid() {
			return fmt.Errorf("required_level must be focused, integration, browser or live")
		}
		if criterion.EvidenceSubject.Kind == models.TaskCompletionEvidencePlanIncrement {
			if strings.TrimSpace(criterion.EvidenceSubject.ID) != id {
				return fmt.Errorf("plan_increment evidence subject ID %q must match criterion ID %q", criterion.EvidenceSubject.ID, id)
			}
		}
		if _, exists := seen[id]; exists {
			return fmt.Errorf("completion criterion IDs must be unique")
		}
		seen[id] = struct{}{}
	}
	return nil
}

func validRequiredEvidenceSubject(subject models.TaskCompletionEvidenceSubject) bool {
	return validEvidenceSubject(models.TaskCompletionEvidenceSubject{Kind: subject.Kind, ID: subject.ID, Revision: "immutable"})
}

func validEvidenceSubject(subject models.TaskCompletionEvidenceSubject) bool {
	if strings.TrimSpace(subject.ID) == "" || len(subject.ID) > 256 || len(subject.Revision) > 256 {
		return false
	}
	switch subject.Kind {
	case models.TaskCompletionEvidenceTaskRevision, models.TaskCompletionEvidenceExecution,
		models.TaskCompletionEvidenceArtifact, models.TaskCompletionEvidenceGitHubPRHead,
		models.TaskCompletionEvidencePlanIncrement, models.TaskCompletionEvidenceHumanAttestation:
		return true
	default:
		return false
	}
}

func completionCriterionEquivalent(previous, next models.TaskCompletionCriterion) bool {
	return completionCriterionSameMeaning(previous, next) &&
		previous.RequiredLevel.OrFocused() == next.RequiredLevel.OrFocused() &&
		previous.CriticalPath == next.CriticalPath
}

func evidenceField(evidence *models.TaskCompletionEvidence, selectValue func(models.TaskCompletionEvidence) string) string {
	if evidence == nil {
		return ""
	}
	return selectValue(*evidence)
}
