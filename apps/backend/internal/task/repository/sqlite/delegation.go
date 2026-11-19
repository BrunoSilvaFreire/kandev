package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/kandev/kandev/internal/delegation"
)

// CreateDelegationGrant persists one immutable grant. The caller has already
// validated its shape through CreateGrantInput.Validate; this method only
// refuses obviously incomplete rows so a direct caller cannot write a grant
// the tool would never have produced.
func (r *Repository) CreateDelegationGrant(ctx context.Context, grant *delegation.Grant) error {
	if grant == nil || grant.ID == "" || grant.WorkspaceID == "" || grant.DelegateProfileID == "" ||
		grant.PolicyVersion == "" || len(grant.Subjects) == 0 {
		return errors.New("delegation grant identity is incomplete")
	}
	subjects, err := json.Marshal(grant.Subjects)
	if err != nil {
		return fmt.Errorf("encode grant subjects: %w", err)
	}
	policy, err := json.Marshal(grant.Policy)
	if err != nil {
		return fmt.Errorf("encode grant policy: %w", err)
	}
	_, err = r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO delegation_grants
			(id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id, delegate_task_id,
			 subjects, mode, policy, policy_version, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), grant.ID, grant.DelegatorUserID, grant.DelegatorKind, grant.WorkspaceID, grant.DelegateProfileID,
		grant.DelegateTaskID, string(subjects), grant.Mode, string(policy), grant.PolicyVersion,
		grant.ExpiresAt, grant.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert delegation grant: %w", err)
	}
	return nil
}

// RevokeDelegationGrant appends a revocation and is idempotent: the first
// revocation wins, and a later call returns the existing revocation without
// rewriting the timestamp or the revoking user.
func (r *Repository) RevokeDelegationGrant(ctx context.Context, grantID, revokedBy string, now time.Time) (*delegation.Grant, error) {
	result, err := r.db.ExecContext(ctx, r.db.Rebind(`
		UPDATE delegation_grants
		   SET revoked_at = ?, revoked_by = ?
		 WHERE id = ? AND revoked_at IS NULL
	`), now, revokedBy, grantID)
	if err != nil {
		return nil, fmt.Errorf("revoke delegation grant: %w", err)
	}
	rows, _ := result.RowsAffected()
	grant, err := r.GetDelegationGrant(ctx, grantID)
	if err != nil {
		return nil, err
	}
	if grant == nil {
		return nil, delegation.NewRefusal(delegation.CodeNotFound, "delegation grant not found")
	}
	if rows == 0 && grant.RevokedAt == nil {
		return nil, fmt.Errorf("revoke delegation grant: row disappeared")
	}
	return grant, nil
}

// GetDelegationGrant returns one grant or (nil, nil) when it does not exist.
func (r *Repository) GetDelegationGrant(ctx context.Context, id string) (*delegation.Grant, error) {
	row := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id, delegate_task_id,
		       subjects, mode, policy, policy_version, expires_at, created_at, revoked_at, revoked_by
		  FROM delegation_grants WHERE id = ?
	`), id)
	grant, err := scanDelegationGrant(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read delegation grant: %w", err)
	}
	return grant, nil
}

// ListDelegationGrants returns every grant in one workspace, newest first.
func (r *Repository) ListDelegationGrants(ctx context.Context, workspaceID string) ([]*delegation.Grant, error) {
	rows, err := r.db.QueryContext(ctx, r.db.Rebind(`
		SELECT id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id, delegate_task_id,
		       subjects, mode, policy, policy_version, expires_at, created_at, revoked_at, revoked_by
		  FROM delegation_grants
		 WHERE workspace_id = ?
		 ORDER BY created_at DESC, id DESC
	`), workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list delegation grants: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*delegation.Grant
	for rows.Next() {
		grant, scanErr := scanDelegationGrant(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan delegation grant: %w", scanErr)
		}
		out = append(out, grant)
	}
	return out, rows.Err()
}

// ActiveDelegationGrant selects the authority a session currently holds for a
// subject. Active grants win over shadow grants; within a mode the newest
// grant wins. A task-bound grant only matches its own task. Returns (nil, nil)
// when no unrevoked, unexpired grant matches.
func (r *Repository) ActiveDelegationGrant(
	ctx context.Context, workspaceID, profileID, taskID, subject string, now time.Time,
) (*delegation.Grant, error) {
	rows, err := r.db.QueryContext(ctx, r.db.Rebind(`
		SELECT id, delegator_user_id, delegator_kind, workspace_id, delegate_profile_id, delegate_task_id,
		       subjects, mode, policy, policy_version, expires_at, created_at, revoked_at, revoked_by
		  FROM delegation_grants
		 WHERE workspace_id = ? AND delegate_profile_id = ? AND revoked_at IS NULL AND expires_at > ?
		   AND (delegate_task_id = '' OR delegate_task_id = ?)
		 ORDER BY CASE WHEN mode = 'active' THEN 0 ELSE 1 END, created_at DESC, id DESC
	`), workspaceID, profileID, now, taskID)
	if err != nil {
		return nil, fmt.Errorf("select delegation grant: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		grant, scanErr := scanDelegationGrant(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan delegation grant: %w", scanErr)
		}
		if grant.AllowsSubject(subject) {
			return grant, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nil, nil
}

// CountAppliedDelegationDecisions counts committed, effectful decisions for a
// grant, optionally within a rolling window. Shadow decisions never count
// against a quota.
func (r *Repository) CountAppliedDelegationDecisions(ctx context.Context, grantID string, since time.Time) (int, error) {
	query := `SELECT COUNT(*) FROM delegation_decisions WHERE grant_id = ? AND outcome = 'applied'`
	args := []interface{}{grantID}
	if !since.IsZero() {
		query += ` AND created_at >= ?`
		args = append(args, since)
	}
	var count int
	if err := r.db.QueryRowContext(ctx, r.db.Rebind(query), args...).Scan(&count); err != nil {
		return 0, fmt.Errorf("count delegation decisions: %w", err)
	}
	return count, nil
}

// InsertDelegationDecision appends one audit row and returns its ID.
func (r *Repository) InsertDelegationDecision(ctx context.Context, decision *delegation.Decision) error {
	if decision == nil || decision.GrantID == "" || decision.SubjectKind == "" ||
		decision.DelegateSessionID == "" || decision.Outcome == "" {
		return errors.New("delegation decision identity is incomplete")
	}
	if decision.ID == "" {
		decision.ID = uuid.NewString()
	}
	_, err := r.db.ExecContext(ctx, r.db.Rebind(`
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

// ListDelegationDecisions returns the audit ledger for one workspace. A
// reversed filter joins the append-only reversal table; the decision row is
// never modified.
func (r *Repository) ListDelegationDecisions(ctx context.Context, filter delegation.DecisionFilter) ([]*delegation.ReversedDecision, error) {
	if filter.WorkspaceID == "" {
		return nil, errors.New("workspace_id is required")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	query := `
		SELECT d.id, d.grant_id, d.delegator_user_id, d.delegator_kind, d.workspace_id,
		       d.delegate_profile_id, d.delegate_session_id, d.delegate_task_id, d.subject_kind,
		       d.subject_id, d.subject_revision, d.decision, d.reason, d.policy_version,
		       d.grant_expires_at, d.mode, d.outcome, d.pending_id, d.created_at,
		       rv.decision_id, rv.reversed_by, rv.reason, rv.created_at
		  FROM delegation_decisions d
		  LEFT JOIN delegation_decision_reversals rv ON rv.decision_id = d.id
		 WHERE d.workspace_id = ?`
	args := []interface{}{filter.WorkspaceID}
	appendFilter := func(clause string, value interface{}) {
		query += clause
		args = append(args, value)
	}
	if filter.GrantID != "" {
		appendFilter(` AND d.grant_id = ?`, filter.GrantID)
	}
	if filter.TaskID != "" {
		appendFilter(` AND d.delegate_task_id = ?`, filter.TaskID)
	}
	if filter.Subject != "" {
		appendFilter(` AND d.subject_kind = ?`, filter.Subject)
	}
	if filter.Decision != "" {
		appendFilter(` AND d.decision = ?`, filter.Decision)
	}
	if filter.Mode != "" {
		appendFilter(` AND d.mode = ?`, filter.Mode)
	}
	if filter.Outcome != "" {
		appendFilter(` AND d.outcome = ?`, filter.Outcome)
	}
	if filter.Reversed != nil {
		if *filter.Reversed {
			query += ` AND rv.decision_id IS NOT NULL`
		} else {
			query += ` AND rv.decision_id IS NULL`
		}
	}
	query += ` ORDER BY d.created_at DESC, d.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, r.db.Rebind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list delegation decisions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []*delegation.ReversedDecision
	for rows.Next() {
		item, scanErr := scanDelegationDecision(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan delegation decision: %w", scanErr)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetDelegationDecision returns one decision with its reversal state.
func (r *Repository) GetDelegationDecision(ctx context.Context, id string) (*delegation.ReversedDecision, error) {
	row := r.db.QueryRowContext(ctx, r.db.Rebind(`
		SELECT d.id, d.grant_id, d.delegator_user_id, d.delegator_kind, d.workspace_id,
		       d.delegate_profile_id, d.delegate_session_id, d.delegate_task_id, d.subject_kind,
		       d.subject_id, d.subject_revision, d.decision, d.reason, d.policy_version,
		       d.grant_expires_at, d.mode, d.outcome, d.pending_id, d.created_at,
		       rv.decision_id, rv.reversed_by, rv.reason, rv.created_at
		  FROM delegation_decisions d
		  LEFT JOIN delegation_decision_reversals rv ON rv.decision_id = d.id
		 WHERE d.id = ?
	`), id)
	item, err := scanDelegationDecision(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read delegation decision: %w", err)
	}
	return item, nil
}

// ReverseDelegationDecision appends one reversal. The decision row is never
// modified. Repeating the reversal is a no-op that returns false and appends
// nothing.
func (r *Repository) ReverseDelegationDecision(
	ctx context.Context, decisionID, reversedBy, reason string, now time.Time,
) (bool, error) {
	result, err := r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO delegation_decision_reversals (decision_id, reversed_by, reason, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(decision_id) DO NOTHING
	`), decisionID, reversedBy, reason, now)
	if err != nil {
		return false, fmt.Errorf("insert delegation reversal: %w", err)
	}
	rows, _ := result.RowsAffected()
	return rows > 0, nil
}

type delegationGrantScanner interface {
	Scan(dest ...interface{}) error
}

func scanDelegationGrant(row delegationGrantScanner) (*delegation.Grant, error) {
	grant := &delegation.Grant{}
	var subjects, policy string
	var revokedAt sql.NullTime
	if err := row.Scan(
		&grant.ID, &grant.DelegatorUserID, &grant.DelegatorKind, &grant.WorkspaceID,
		&grant.DelegateProfileID, &grant.DelegateTaskID, &subjects, &grant.Mode, &policy,
		&grant.PolicyVersion, &grant.ExpiresAt, &grant.CreatedAt, &revokedAt, &grant.RevokedBy,
	); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(subjects), &grant.Subjects); err != nil {
		return nil, fmt.Errorf("decode grant subjects: %w", err)
	}
	if err := json.Unmarshal([]byte(policy), &grant.Policy); err != nil {
		return nil, fmt.Errorf("decode grant policy: %w", err)
	}
	if revokedAt.Valid {
		value := revokedAt.Time
		grant.RevokedAt = &value
	}
	return grant, nil
}

type delegationDecisionScanner interface {
	Scan(dest ...interface{}) error
}

func scanDelegationDecision(row delegationDecisionScanner) (*delegation.ReversedDecision, error) {
	decision := &delegation.Decision{}
	var reversalID, reversedBy, reversalReason sql.NullString
	var reversalAt sql.NullTime
	if err := row.Scan(
		&decision.ID, &decision.GrantID, &decision.DelegatorUserID, &decision.DelegatorKind,
		&decision.WorkspaceID, &decision.DelegateProfileID, &decision.DelegateSessionID,
		&decision.DelegateTaskID, &decision.SubjectKind, &decision.SubjectID, &decision.SubjectRevision,
		&decision.Decision, &decision.Reason, &decision.PolicyVersion, &decision.GrantExpiresAt,
		&decision.Mode, &decision.Outcome, &decision.PendingID, &decision.CreatedAt,
		&reversalID, &reversedBy, &reversalReason, &reversalAt,
	); err != nil {
		return nil, err
	}
	item := &delegation.ReversedDecision{Decision: decision}
	if reversalID.Valid {
		item.Reversal = &delegation.Reversal{
			DecisionID: reversalID.String,
			ReversedBy: reversedBy.String,
			Reason:     reversalReason.String,
			CreatedAt:  reversalAt.Time,
		}
	}
	return item, nil
}
