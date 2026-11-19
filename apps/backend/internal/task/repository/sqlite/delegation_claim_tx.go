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

	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/db/dialect"
	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
	"go.uber.org/zap"
)

// delegationGrantQuotaLockNamespace is the advisory-lock key prefix that
// serializes the grant quota check on PostgreSQL. It is scoped to one grant so
// two grants never contend on the same lock.
const delegationGrantQuotaLockNamespace = "delegation_grant:"

// persistDelegatedDecisionTx authorizes and records one delegated approval
// decision inside the bundle-claim transaction. Every fact used by the guard
// is re-derived here from stored rows: the caller-supplied actor only names the
// session and the grant, and the resolver-filled decision and reason are
// cross-checked against the claimed bundle. A refusal rolls back the claim, so
// a refused answer leaves the bundle pending and writes no audit row.
func (r *Repository) persistDelegatedDecisionTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
		ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
		QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
	},
	rebind func(string) string,
	messages []*models.Message,
	actor protocol.AnswerActor,
) (*delegation.Decision, error) {
	return r.evaluateDelegatedDecisionTx(ctx, tx, rebind, messages, actor, delegation.OutcomeApplied)
}

// RecordShadowDelegatedDecision records the decision a shadow grant would take
// without claiming the bundle or changing any subject. It runs the same guard
// as an applied decision, so a shadow record never claims authority the grant
// does not have.
func (r *Repository) RecordShadowDelegatedDecision(
	ctx context.Context, messages []*models.Message, actor protocol.AnswerActor,
) (*delegation.Decision, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	decision, err := r.evaluateDelegatedDecisionTx(ctx, tx, r.db.Rebind, messages, actor, delegation.OutcomeShadow)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit shadow delegation decision: %w", err)
	}
	return decision, nil
}

// cannot reach the insert by skipping one of them.
//
//nolint:cyclop,funlen // Every guard fact is re-derived here in one place so a caller
func (r *Repository) evaluateDelegatedDecisionTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
		ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
		QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
	},
	rebind func(string) string,
	messages []*models.Message,
	actor protocol.AnswerActor,
	outcome string,
) (*delegation.Decision, error) {
	meta, requestingSessionID, subjectTaskID, err := approvalBundleFacts(messages)
	if err != nil {
		return nil, err
	}
	if meta == nil || !protocol.IsDelegableApprovalSubject(meta.Subject) {
		return nil, delegation.NewRefusal(delegation.CodeBundleNotApproval,
			"the subject is not an approval the delegate may decide")
	}
	if strings.TrimSpace(actor.GrantID) == "" || strings.TrimSpace(actor.SessionID) == "" ||
		strings.TrimSpace(actor.DecisionID) == "" {
		return nil, delegation.NewRefusal(delegation.CodeMissing, "the delegated answer has no authority identity")
	}
	grant, err := r.readDelegationGrantTx(ctx, tx, rebind, actor.GrantID)
	if err != nil {
		return nil, err
	}
	now := r.nowUTC()
	if grant.RevokedAt != nil {
		return nil, delegation.NewRefusal(delegation.CodeRevoked, "the grant was revoked")
	}
	if !grant.ExpiresAt.After(now) {
		return nil, delegation.NewRefusal(delegation.CodeExpired, "the grant expired")
	}
	if outcome == delegation.OutcomeApplied && grant.Mode != delegation.ModeActive {
		return nil, delegation.NewRefusal(delegation.CodePolicyRefused,
			"the grant is in shadow mode and cannot apply a decision")
	}
	if !grant.AllowsSubject(meta.Subject) {
		return nil, delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
	}
	session, err := r.readDelegationSessionTx(ctx, tx, rebind, actor.SessionID)
	if err != nil {
		return nil, err
	}
	if session.profileID != grant.DelegateProfileID {
		return nil, delegation.NewRefusal(delegation.CodeSelfApprovalRefused,
			"the session does not match the delegated profile")
	}
	if grant.DelegateTaskID != "" && grant.DelegateTaskID != session.taskID {
		return nil, delegation.NewRefusal(delegation.CodeDelegateTaskMismatch,
			"the grant is bound to a different delegate task")
	}
	workspaceID, err := r.readTaskWorkspaceTx(ctx, tx, rebind, subjectTaskID)
	if err != nil {
		return nil, err
	}
	if workspaceID != grant.WorkspaceID {
		return nil, delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is outside the granted workspace")
	}
	subject, err := r.delegatedDecisionSubjectTx(ctx, tx, rebind, meta, requestingSessionID)
	if err != nil {
		return nil, err
	}
	if err := authorizeDelegationSubject(actor, grant, session, requestingSessionID, subjectTaskID, subject); err != nil {
		return nil, err
	}
	if err := delegation.ValidateReason(grant.Policy, actor.Decision, actor.Reason); err != nil {
		return nil, err
	}
	if outcome == delegation.OutcomeApplied {
		if err := r.checkDelegationQuotaTx(ctx, tx, rebind, grant, now); err != nil {
			return nil, err
		}
	}
	decision := &delegation.Decision{
		ID:                actor.DecisionID,
		GrantID:           grant.ID,
		DelegatorUserID:   grant.DelegatorUserID,
		DelegatorKind:     grant.DelegatorKind,
		WorkspaceID:       grant.WorkspaceID,
		DelegateProfileID: session.profileID,
		DelegateSessionID: session.id,
		DelegateTaskID:    session.taskID,
		SubjectKind:       subject.Kind,
		SubjectID:         subject.ID,
		SubjectRevision:   subject.Revision,
		Decision:          actor.Decision,
		Reason:            actor.Reason,
		PolicyVersion:     grant.PolicyVersion,
		GrantExpiresAt:    grant.ExpiresAt,
		Mode:              grant.Mode,
		Outcome:           outcome,
		PendingID:         models.StringFromAny(messages[0].Metadata["pending_id"]),
		CreatedAt:         now,
	}
	if err := insertDelegationDecisionTx(ctx, tx, rebind, decision); err != nil {
		return nil, err
	}
	if r.log != nil {
		r.log.Info("delegation.decision.recorded",
			zap.String("outcome", outcome),
			zap.String("decision_id", decision.ID),
			zap.String("grant_id", decision.GrantID),
			zap.String("subject", decision.SubjectKind))
	}
	return decision, nil
}

// approvalBundleApprovalMeta decodes the request-side approval metadata.
func approvalBundleApprovalMeta(raw interface{}) *protocol.ApprovalMeta {
	if raw == nil {
		return nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var meta protocol.ApprovalMeta
	if err := json.Unmarshal(data, &meta); err != nil || meta.Subject == "" {
		return nil
	}
	return &meta
}

// approvalBundleFacts derives the requesting session and subject task from the
// bundle's own rows.
func approvalBundleFacts(messages []*models.Message) (*protocol.ApprovalMeta, string, string, error) {
	if len(messages) == 0 {
		return nil, "", "", delegation.NewRefusal(delegation.CodeBundleNotApproval,
			"the bundle has no messages")
	}
	var meta *protocol.ApprovalMeta
	requestingSessionID := ""
	subjectTaskID := ""
	for _, message := range messages {
		if message == nil {
			continue
		}
		if requestingSessionID == "" && message.TaskSessionID != "" {
			requestingSessionID = message.TaskSessionID
		}
		if subjectTaskID == "" && message.TaskID != "" {
			subjectTaskID = message.TaskID
		}
		if meta == nil && message.Metadata != nil {
			if raw, ok := message.Metadata["approval"]; ok {
				meta = approvalBundleApprovalMeta(raw)
			}
		}
	}
	if subjectTaskID == "" {
		return nil, "", "", delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the bundle has no subject task")
	}
	return meta, requestingSessionID, subjectTaskID, nil
}

type delegationSessionFacts struct {
	id        string
	taskID    string
	profileID string
}

func (r *Repository) readDelegationSessionTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	sessionID string,
) (delegationSessionFacts, error) {
	var facts delegationSessionFacts
	err := tx.QueryRowContext(ctx, rebind(`
		SELECT id, task_id, agent_profile_id FROM task_sessions WHERE id = ?
	`), sessionID).Scan(&facts.id, &facts.taskID, &facts.profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return facts, delegation.NewRefusal(delegation.CodeMissing, "the delegated session is not active")
	}
	if err != nil {
		return facts, err
	}
	return facts, nil
}

func (r *Repository) readTaskWorkspaceTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	taskID string,
) (string, error) {
	var workspaceID string
	err := tx.QueryRowContext(ctx, rebind(`SELECT workspace_id FROM tasks WHERE id = ?`), taskID).Scan(&workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", delegation.NewRefusal(delegation.CodeSubjectNotAllowed, "the subject task is not available")
	}
	if err != nil {
		return "", err
	}
	return workspaceID, nil
}

// delegatedDecisionSubjectTx resolves the exact subject revision and its
// recorded producing identity. Missing producing identity is a fail-closed
// refusal, never an implicit "nobody wrote it".
func (r *Repository) delegatedDecisionSubjectTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	meta *protocol.ApprovalMeta,
	requestingSessionID string,
) (delegation.DecisionSubject, error) {
	switch meta.Subject {
	case protocol.ApprovalSubjectTaskPlan:
		return r.planDecisionSubjectTx(ctx, tx, rebind, meta)
	case protocol.ApprovalSubjectTaskCompletionCriteriaChange:
		return criteriaChangeDecisionSubject(meta)
	case protocol.ApprovalSubjectTaskCompletionCriterion:
		return r.criterionDecisionSubjectTx(ctx, tx, rebind, meta, requestingSessionID)
	default:
		return delegation.DecisionSubject{}, delegation.NewRefusal(delegation.CodeSubjectNotAllowed,
			"the subject is not delegated by this grant")
	}
}

func (r *Repository) planDecisionSubjectTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	meta *protocol.ApprovalMeta,
) (delegation.DecisionSubject, error) {
	subject := delegation.DecisionSubject{
		Kind: meta.Subject, ID: strings.TrimSpace(meta.PlanRevisionID),
		Revision: strings.TrimSpace(meta.VersionAtRequest),
	}
	if subject.ID == "" || subject.Revision == "" {
		return subject, delegation.NewRefusal(delegation.CodeSubjectAuthorshipUnavailable,
			"the subject has no recorded producing identity")
	}
	var sessionID, profileID string
	err := tx.QueryRowContext(ctx, rebind(`
		SELECT author_session_id, author_profile_id FROM task_plan_revisions WHERE id = ?
	`), subject.ID).Scan(&sessionID, &profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return subject, delegation.NewRefusal(delegation.CodeSubjectAuthorshipUnavailable,
			"the subject has no recorded producing identity")
	}
	if err != nil {
		return subject, err
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(profileID) == "" {
		return subject, delegation.NewRefusal(delegation.CodeSubjectAuthorshipUnavailable,
			"the subject has no recorded producing identity")
	}
	subject.ProducingSessionID = sessionID
	subject.ProducingProfileID = profileID
	return subject, nil
}

func criteriaChangeDecisionSubject(meta *protocol.ApprovalMeta) (delegation.DecisionSubject, error) {
	subject := delegation.DecisionSubject{
		Kind: meta.Subject, ID: strings.TrimSpace(meta.PlanRevisionID),
		ProducingSessionID: strings.TrimSpace(meta.ProposedBySessionID),
		ProducingProfileID: strings.TrimSpace(meta.ProposedByProfileID),
	}
	if meta.CriteriaChange != nil {
		subject.Revision = strconv.FormatInt(meta.CriteriaChange.ExpectedRevision, 10)
	}
	if subject.ID == "" || subject.ProducingSessionID == "" || subject.ProducingProfileID == "" {
		return subject, delegation.NewRefusal(delegation.CodeSubjectAuthorshipUnavailable,
			"the subject has no recorded producing identity")
	}
	return subject, nil
}

func (r *Repository) criterionDecisionSubjectTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	meta *protocol.ApprovalMeta,
	requestingSessionID string,
) (delegation.DecisionSubject, error) {
	subject := delegation.DecisionSubject{
		Kind: meta.Subject, ID: strings.TrimSpace(meta.CriterionID),
		Revision: strings.TrimSpace(meta.VersionAtRequest), ProducingSessionID: requestingSessionID,
	}
	var profileID string
	err := tx.QueryRowContext(ctx, rebind(`
		SELECT agent_profile_id FROM task_sessions WHERE id = ?
	`), requestingSessionID).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) || strings.TrimSpace(profileID) == "" {
		return subject, delegation.NewRefusal(delegation.CodeSubjectAuthorshipUnavailable,
			"the subject has no recorded producing identity")
	}
	if err != nil {
		return subject, err
	}
	subject.ProducingProfileID = profileID
	return subject, nil
}

func authorizeDelegationSubject(
	actor protocol.AnswerActor,
	grant *delegation.Grant,
	session delegationSessionFacts,
	requestingSessionID, subjectTaskID string,
	subject delegation.DecisionSubject,
) error {
	if actor.SessionID == requestingSessionID || session.id == requestingSessionID {
		return delegation.NewRefusal(delegation.CodeSelfApprovalRefused,
			"the delegate may not decide an artifact it produced")
	}
	if session.taskID == subjectTaskID {
		return delegation.NewRefusal(delegation.CodeSelfApprovalRefused,
			"the delegate may not decide an artifact its own task produced")
	}
	if subject.ProducingProfileID == grant.DelegateProfileID ||
		subject.ProducingSessionID == actor.SessionID {
		return delegation.NewRefusal(delegation.CodeSelfApprovalRefused,
			"the delegate may not decide an artifact it produced")
	}
	return nil
}

func (r *Repository) checkDelegationQuotaTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
		ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
	},
	rebind func(string) string,
	grant *delegation.Grant,
	now time.Time,
) error {
	// The count-then-insert that follows is a read-modify-write invariant. On
	// SQLite the single writer serializes it, but on PostgreSQL under READ
	// COMMITTED two delegated answers can both read count = max-1 and both
	// insert, exceeding the grant's quota. Serialize per grant so concurrent
	// claims observe one another's committed decision.
	if dialect.IsPostgres(r.db.DriverName()) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
			delegationGrantQuotaLockNamespace+grant.ID); err != nil {
			return fmt.Errorf("lock delegation grant quota: %w", err)
		}
	}
	var total, today int
	if err := tx.QueryRowContext(ctx, rebind(`
		SELECT COUNT(*) FROM delegation_decisions WHERE grant_id = ? AND outcome = 'applied'
	`), grant.ID).Scan(&total); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, rebind(`
		SELECT COUNT(*) FROM delegation_decisions WHERE grant_id = ? AND outcome = 'applied' AND created_at >= ?
	`), grant.ID, now.Add(-24*time.Hour)).Scan(&today); err != nil {
		return err
	}
	if total >= grant.Policy.MaxAppliedDecisions {
		return delegation.NewRefusal(delegation.CodePolicyRefused,
			"the grant has reached its applied-decision limit")
	}
	if today >= grant.Policy.MaxAppliedDecisionsPerDay {
		return delegation.NewRefusal(delegation.CodePolicyRefused,
			"the grant has reached its daily decision limit")
	}
	return nil
}

type delegationTx interface {
	QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
}

func (r *Repository) readDelegationGrantTx(
	ctx context.Context,
	tx interface {
		QueryRowContext(context.Context, string, ...interface{}) *sql.Row
	},
	rebind func(string) string,
	grantID string,
) (*delegation.Grant, error) {
	row := tx.QueryRowContext(ctx, rebind(`
		SELECT id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id, delegate_task_id,
		       subjects, mode, policy, policy_version, expires_at, created_at, revoked_at, revoked_by
		  FROM delegation_grants WHERE id = ?
	`), grantID)
	grant, err := scanDelegationGrant(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, delegation.NewRefusal(delegation.CodeMissing, "no active delegation grant")
	}
	if err != nil {
		return nil, err
	}
	return grant, nil
}

func insertDelegationDecisionTx(
	ctx context.Context, tx delegationTx, rebind func(string) string, decision *delegation.Decision,
) error {
	_, err := tx.ExecContext(ctx, rebind(`
		INSERT INTO delegation_decisions
			(id, grant_id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id,
			 delegate_session_id, delegate_task_id, subject_kind, subject_id, subject_revision,
			 decision, reason, policy_version, grant_expires_at, mode, outcome, pending_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), decision.ID, decision.GrantID, decision.DelegatorUserID, decision.DelegatorKind,
		decision.WorkspaceID, decision.DelegateProfileID, decision.DelegateSessionID,
		decision.DelegateTaskID, decision.SubjectKind, decision.SubjectID, decision.SubjectRevision,
		decision.Decision, decision.Reason, decision.PolicyVersion, decision.GrantExpiresAt,
		decision.Mode, decision.Outcome, decision.PendingID, decision.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert delegation decision: %w", err)
	}
	return nil
}
