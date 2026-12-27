// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: storage for the task contract and for handoff stamps.
// Connections: schema applied from base_migrations.go; models in
// models/task_contract.go; rules in service/contract_service.go.
// Caveats: every contract change goes through changeTaskContract, which
// compares and raises the revision in the same transaction. The backfill runs
// on every start and only touches handoffs that still lack a value.

package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

const taskContractSchema = `
	CREATE TABLE IF NOT EXISTS task_contracts (
		task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
		revision INTEGER NOT NULL DEFAULT 1,
		objective TEXT NOT NULL,
		objective_message_id TEXT NOT NULL DEFAULT '',
		resume_point TEXT NOT NULL DEFAULT '',
		resume_point_session_id TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	CREATE TABLE IF NOT EXISTS task_contract_constraints (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL REFERENCES task_contracts(task_id) ON DELETE CASCADE,
		text TEXT NOT NULL,
		origin_state TEXT NOT NULL CHECK (origin_state IN ('verified','confirmed_by_user','origin_unverified')),
		message_id TEXT NOT NULL DEFAULT '',
		message_at TIMESTAMP,
		claimed_source TEXT NOT NULL DEFAULT '',
		retired_at TIMESTAMP,
		created_at TIMESTAMP NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_task_contract_constraints_task
		ON task_contract_constraints(task_id, created_at);
	CREATE TABLE IF NOT EXISTS task_contract_authorizations (
		task_id TEXT NOT NULL REFERENCES task_contracts(task_id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('commit','push','production','heavy_tests','network')),
		decision TEXT NOT NULL CHECK (decision IN ('allowed','denied')),
		scope TEXT NOT NULL DEFAULT '',
		source_id TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL,
		PRIMARY KEY (task_id, kind)
	);
`

var handoffStampColumns = []struct{ name, definition string }{
	{"plan_revision", "INTEGER"},
	{"plan_hash", "TEXT NOT NULL DEFAULT ''"},
	{"contract_revision", "INTEGER"},
	{"superseded_by", "TEXT NOT NULL DEFAULT ''"},
	{"superseded_at", "TIMESTAMP"},
	{"reconciled_plan_revision", "INTEGER"},
}

// migrateTaskContracts creates the contract tables, adds the handoff stamp
// columns and stamps the handoffs written before they existed.
func (r *Repository) migrateTaskContracts(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, taskContractSchema); err != nil {
		return fmt.Errorf("ensure task contract schema: %w", err)
	}
	for _, column := range handoffStampColumns {
		_ = r.migrate.Apply("task_documents."+column.name,
			"ALTER TABLE task_documents ADD COLUMN "+column.name+" "+column.definition)
	}
	if err := r.migrate.Err(); err != nil {
		return fmt.Errorf("add handoff stamp columns: %w", err)
	}
	return r.backfillHandoffStamps(ctx)
}

type handoffBackfillRow struct {
	ID           string        `db:"id"`
	TaskID       string        `db:"task_id"`
	Key          string        `db:"key"`
	UpdatedAt    time.Time     `db:"updated_at"`
	PlanRevision sql.NullInt64 `db:"plan_revision"`
	SupersededBy string        `db:"superseded_by"`
}

func (r *Repository) backfillHandoffStamps(ctx context.Context) error {
	var rows []handoffBackfillRow
	if err := r.db.SelectContext(ctx, &rows, r.db.Rebind(`
		SELECT id, task_id, key, updated_at, plan_revision, superseded_by
		FROM task_documents WHERE type = ?
		ORDER BY task_id, updated_at DESC, id DESC`), models.DocumentTypeHandoff); err != nil {
		return fmt.Errorf("list handoffs for backfill: %w", err)
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin handoff backfill: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	currentTask, currentKey := "", ""
	for _, row := range rows {
		if row.TaskID != currentTask {
			currentTask, currentKey = row.TaskID, row.Key
		} else if row.SupersededBy == "" {
			if _, err := tx.ExecContext(ctx, tx.Rebind(`
				UPDATE task_documents SET superseded_by = ?, superseded_at = ? WHERE id = ?`),
				currentKey, r.nowUTC(), row.ID); err != nil {
				return fmt.Errorf("mark handoff superseded: %w", err)
			}
		}
		if row.PlanRevision.Valid {
			continue
		}
		revision, content, err := planRevisionAt(ctx, tx, row.TaskID, &row.UpdatedAt)
		if err != nil {
			return err
		}
		if revision == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, tx.Rebind(`
			UPDATE task_documents SET plan_revision = ?, plan_hash = ? WHERE id = ?`),
			revision, contentHash(content), row.ID); err != nil {
			return fmt.Errorf("stamp handoff: %w", err)
		}
	}
	return tx.Commit()
}

func contentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// planRevisionAt returns the task's newest plan revision, or the newest one
// created at or before a time. Revision 0 means there is none.
func planRevisionAt(ctx context.Context, q sqlx.ExtContext, taskID string, at *time.Time) (int, string, error) {
	query := `SELECT revision_number, content FROM task_plan_revisions WHERE task_id = ?`
	args := []any{taskID}
	if at != nil {
		query += ` AND created_at <= ?`
		args = append(args, *at)
	}
	var revision int
	var content string
	err := q.QueryRowxContext(ctx, q.Rebind(query+` ORDER BY revision_number DESC LIMIT 1`), args...).Scan(&revision, &content)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("read plan revision: %w", err)
	}
	return revision, content, nil
}

// stampHandoffInTx records what a handoff was written against and makes it the
// task's current one.
func stampHandoffInTx(ctx context.Context, tx *sqlx.Tx, taskID, key string, now time.Time) error {
	revision, content, err := planRevisionAt(ctx, tx, taskID, nil)
	if err != nil {
		return err
	}
	var planRevision, contractRevision sql.NullInt64
	hash := ""
	if revision > 0 {
		planRevision = sql.NullInt64{Int64: int64(revision), Valid: true}
		hash = contentHash(content)
	}
	err = tx.QueryRowxContext(ctx, tx.Rebind(`SELECT revision FROM task_contracts WHERE task_id = ?`), taskID).Scan(&contractRevision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read contract revision: %w", err)
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(`
		UPDATE task_documents
		SET plan_revision = ?, plan_hash = ?, contract_revision = ?,
		    superseded_by = '', superseded_at = NULL, reconciled_plan_revision = NULL
		WHERE task_id = ? AND key = ?`),
		planRevision, hash, contractRevision, taskID, key); err != nil {
		return fmt.Errorf("stamp handoff: %w", err)
	}
	if _, err := tx.ExecContext(ctx, tx.Rebind(`
		UPDATE task_documents SET superseded_by = ?, superseded_at = ?
		WHERE task_id = ? AND type = ? AND key <> ? AND superseded_by = ''`),
		key, now, taskID, models.DocumentTypeHandoff, key); err != nil {
		return fmt.Errorf("supersede earlier handoffs: %w", err)
	}
	return nil
}

// ListHandoffStamps returns a task's handoffs, newest first, and its latest
// plan revision (0 without a plan).
func (r *Repository) ListHandoffStamps(ctx context.Context, taskID string) ([]models.HandoffStamp, int, error) {
	planRevision, _, err := planRevisionAt(ctx, r.ro, taskID, nil)
	if err != nil {
		return nil, 0, err
	}
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT key, plan_revision, reconciled_plan_revision, contract_revision, superseded_by, superseded_at, updated_at
		FROM task_documents WHERE task_id = ? AND type = ?
		ORDER BY updated_at DESC, id DESC`), taskID, models.DocumentTypeHandoff)
	if err != nil {
		return nil, 0, fmt.Errorf("list handoff stamps: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var stamps []models.HandoffStamp
	for rows.Next() {
		var stamp models.HandoffStamp
		var plan, reconciled, contract sql.NullInt64
		var supersededAt sql.NullTime
		if err := rows.Scan(&stamp.Key, &plan, &reconciled, &contract, &stamp.SupersededBy, &supersededAt, &stamp.UpdatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan handoff stamp: %w", err)
		}
		stamp.PlanRevision = nullIntPtr(plan)
		stamp.ReconciledPlanRevision = nullIntPtr(reconciled)
		stamp.ContractRevision = nullIntPtr(contract)
		stamp.SupersededAt = contractTimePtr(supersededAt)
		stamps = append(stamps, stamp)
	}
	return stamps, planRevision, rows.Err()
}

func nullIntPtr(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	out := int(value.Int64)
	return &out
}

func contractTimePtr(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	out := value.Time.UTC()
	return &out
}

// ReconcileHandoff records that a handoff still holds for planRevision and
// appends note to it as a new revision. The plan check runs in the same
// transaction, so a plan written meanwhile is not covered by accident.
func (r *Repository) ReconcileHandoff(
	ctx context.Context, head *models.TaskDocument, rev *models.TaskDocumentRevision, planRevision int,
) error {
	return r.runRevisionTx(ctx, "handoff reconciliation", nil,
		func(ctx context.Context, tx *sqlx.Tx, now time.Time) error {
			latest, _, err := planRevisionAt(ctx, tx, head.TaskID, nil)
			if err != nil {
				return err
			}
			if latest != planRevision {
				return &models.PlanRevisionNotLatestError{Latest: latest}
			}
			if err := upsertDocumentHead(ctx, tx, r.db, head, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, tx.Rebind(`
				UPDATE task_documents SET reconciled_plan_revision = ? WHERE task_id = ? AND key = ?`),
				planRevision, head.TaskID, head.Key)
			return err
		},
		nil,
		func(ctx context.Context, tx *sqlx.Tx, now time.Time) error {
			return insertNewDocRevisionInTx(ctx, tx, r.db, rev, now)
		})
}

// GetTaskContractView loads the stored contract, or one derived from the task
// at revision 0, together with the live plan state.
func (r *Repository) GetTaskContractView(ctx context.Context, taskID string) (*models.TaskContractView, error) {
	contract, err := loadTaskContract(ctx, r.ro, taskID)
	if err != nil {
		return nil, err
	}
	view := &models.TaskContractView{
		TaskContract:   *contract,
		Constraints:    []models.TaskContractConstraint{},
		Authorizations: []models.TaskContractAuthorization{},
	}
	if err := r.loadContractConstraints(ctx, view); err != nil {
		return nil, err
	}
	if err := r.loadContractAuthorizations(ctx, view); err != nil {
		return nil, err
	}
	if err := r.loadContractLive(ctx, view); err != nil {
		return nil, err
	}
	return view, nil
}

func loadTaskContract(ctx context.Context, q sqlx.ExtContext, taskID string) (*models.TaskContract, error) {
	contract := &models.TaskContract{TaskID: taskID}
	err := q.QueryRowxContext(ctx, q.Rebind(`
		SELECT revision, objective, objective_message_id, resume_point, resume_point_session_id, created_at, updated_at
		FROM task_contracts WHERE task_id = ?`), taskID).Scan(
		&contract.Revision, &contract.Objective, &contract.ObjectiveMessageID,
		&contract.ResumePoint, &contract.ResumePointSessionID, &contract.CreatedAt, &contract.UpdatedAt)
	if err == nil {
		return contract, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load task contract: %w", err)
	}
	return deriveTaskContract(ctx, q, taskID)
}

// deriveTaskContract states the objective from the task itself, so the contract
// can be read before anything was recorded.
func deriveTaskContract(ctx context.Context, q sqlx.ExtContext, taskID string) (*models.TaskContract, error) {
	contract := &models.TaskContract{TaskID: taskID}
	var title, description string
	err := q.QueryRowxContext(ctx, q.Rebind(
		`SELECT title, COALESCE(description, ''), created_at, updated_at FROM tasks WHERE id = ?`), taskID).
		Scan(&title, &description, &contract.CreatedAt, &contract.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", repoerrors.ErrTaskNotFound, taskID)
	}
	if err != nil {
		return nil, fmt.Errorf("load task for contract: %w", err)
	}
	contract.Objective = strings.TrimSpace(title)
	if description = strings.TrimSpace(description); description != "" && description != contract.Objective {
		contract.Objective += "\n\n" + description
	}
	err = q.QueryRowxContext(ctx, q.Rebind(`
		SELECT m.id FROM task_session_messages m
		JOIN task_sessions s ON s.id = m.task_session_id
		WHERE s.task_id = ? AND m.author_type = 'user' AND m.type = 'message'
		ORDER BY m.created_at, m.id LIMIT 1`), taskID).Scan(&contract.ObjectiveMessageID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("find first user message: %w", err)
	}
	return contract, nil
}

func (r *Repository) loadContractConstraints(ctx context.Context, view *models.TaskContractView) error {
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT id, text, origin_state, message_id, message_at, claimed_source, retired_at, created_at
		FROM task_contract_constraints WHERE task_id = ? ORDER BY created_at, id`), view.TaskID)
	if err != nil {
		return fmt.Errorf("list contract constraints: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		c := models.TaskContractConstraint{TaskID: view.TaskID}
		var messageAt, retiredAt sql.NullTime
		if err := rows.Scan(&c.ID, &c.Text, &c.OriginState, &c.MessageID, &messageAt, &c.ClaimedSource, &retiredAt, &c.CreatedAt); err != nil {
			return fmt.Errorf("scan contract constraint: %w", err)
		}
		c.MessageAt, c.RetiredAt = contractTimePtr(messageAt), contractTimePtr(retiredAt)
		view.Constraints = append(view.Constraints, c)
	}
	return rows.Err()
}

func (r *Repository) loadContractAuthorizations(ctx context.Context, view *models.TaskContractView) error {
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT kind, decision, scope, source_id, created_at
		FROM task_contract_authorizations WHERE task_id = ? ORDER BY kind`), view.TaskID)
	if err != nil {
		return fmt.Errorf("list contract authorizations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		a := models.TaskContractAuthorization{TaskID: view.TaskID}
		if err := rows.Scan(&a.Kind, &a.Decision, &a.Scope, &a.SourceID, &a.CreatedAt); err != nil {
			return fmt.Errorf("scan contract authorization: %w", err)
		}
		view.Authorizations = append(view.Authorizations, a)
	}
	return rows.Err()
}

func (r *Repository) loadContractLive(ctx context.Context, view *models.TaskContractView) error {
	revision, content, err := planRevisionAt(ctx, r.ro, view.TaskID, nil)
	if err != nil {
		return err
	}
	live := models.TaskContractLive{PlanRevision: revision, OpenFindings: []models.TaskContractIssue{}}
	if revision > 0 {
		live.PlanHash = contentHash(content)
	}
	stamps, _, err := r.ListHandoffStamps(ctx, view.TaskID)
	if err != nil {
		return err
	}
	for i := range stamps {
		if stamps[i].SupersededBy == "" {
			live.CurrentHandoff = &stamps[i]
			break
		}
	}
	if err := r.loadContractIncrements(ctx, view.TaskID, &live); err != nil {
		return err
	}
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT id, severity, title FROM task_review_findings
		WHERE task_id = ? AND status = 'open' ORDER BY created_at, id`), view.TaskID)
	if err != nil {
		return fmt.Errorf("list open findings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var issue models.TaskContractIssue
		if err := rows.Scan(&issue.ID, &issue.Severity, &issue.Title); err != nil {
			return fmt.Errorf("scan open finding: %w", err)
		}
		live.OpenFindings = append(live.OpenFindings, issue)
	}
	view.Live = live
	return rows.Err()
}

func (r *Repository) loadContractIncrements(ctx context.Context, taskID string, live *models.TaskContractLive) error {
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(`
		SELECT criterion_id, description, verified_revision >= criterion_revision
		FROM task_completion_criteria WHERE task_id = ? AND subject_kind = 'plan_increment'
		ORDER BY LENGTH(criterion_id), criterion_id`), taskID)
	if err != nil {
		return fmt.Errorf("list plan increments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, description string
		var done bool
		if err := rows.Scan(&id, &description, &done); err != nil {
			return fmt.Errorf("scan plan increment: %w", err)
		}
		live.IncrementsTotal++
		if done {
			live.IncrementsDone++
		} else if live.NextIncrement == "" {
			live.NextIncrement = id + " " + description
		}
	}
	return rows.Err()
}

// changeTaskContract applies one change at expectedRevision and raises the
// revision. The first change creates the row and expects revision 0.
func (r *Repository) changeTaskContract(
	ctx context.Context, taskID string, expectedRevision int, apply func(tx *sqlx.Tx, now time.Time) error,
) (int, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin contract change: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := r.nowUTC()
	current, err := loadTaskContract(ctx, tx, taskID)
	if err != nil {
		return 0, err
	}
	if current.Revision != expectedRevision {
		return 0, &models.ContractConflictError{Current: current.Revision}
	}
	next := current.Revision + 1
	var result sql.Result
	if current.Revision == 0 {
		result, err = tx.ExecContext(ctx, tx.Rebind(`
			INSERT INTO task_contracts (task_id, revision, objective, objective_message_id, created_at, updated_at)
			VALUES (?, 1, ?, ?, ?, ?) ON CONFLICT(task_id) DO NOTHING`),
			taskID, current.Objective, current.ObjectiveMessageID, now, now)
	} else {
		result, err = tx.ExecContext(ctx, tx.Rebind(`
			UPDATE task_contracts SET revision = ?, updated_at = ? WHERE task_id = ? AND revision = ?`),
			next, now, taskID, current.Revision)
	}
	if err != nil {
		return 0, fmt.Errorf("raise contract revision: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return 0, &models.ContractConflictError{Current: next}
	}
	if err := apply(tx, now); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit contract change: %w", err)
	}
	return next, nil
}

// AddContractConstraint stores one constraint and returns the new revision.
func (r *Repository) AddContractConstraint(ctx context.Context, c *models.TaskContractConstraint, expectedRevision int) (int, error) {
	return r.changeTaskContract(ctx, c.TaskID, expectedRevision, func(tx *sqlx.Tx, now time.Time) error {
		if c.ID == "" {
			c.ID = uuid.NewString()
		}
		c.CreatedAt = now
		_, err := tx.ExecContext(ctx, tx.Rebind(`
			INSERT INTO task_contract_constraints
				(id, task_id, text, origin_state, message_id, message_at, claimed_source, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
			c.ID, c.TaskID, c.Text, string(c.OriginState), c.MessageID, c.MessageAt, c.ClaimedSource, c.CreatedAt)
		if err != nil {
			return fmt.Errorf("insert contract constraint: %w", err)
		}
		return nil
	})
}

// RecordContractAuthorization stores or replaces the decision for one kind.
func (r *Repository) RecordContractAuthorization(ctx context.Context, a *models.TaskContractAuthorization, expectedRevision int) (int, error) {
	return r.changeTaskContract(ctx, a.TaskID, expectedRevision, func(tx *sqlx.Tx, now time.Time) error {
		a.CreatedAt = now
		_, err := tx.ExecContext(ctx, tx.Rebind(`
			INSERT INTO task_contract_authorizations (task_id, kind, decision, scope, source_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(task_id, kind) DO UPDATE SET
				decision = excluded.decision, scope = excluded.scope,
				source_id = excluded.source_id, created_at = excluded.created_at`),
			a.TaskID, a.Kind, a.Decision, a.Scope, a.SourceID, a.CreatedAt)
		if err != nil {
			return fmt.Errorf("record contract authorization: %w", err)
		}
		return nil
	})
}

// SetContractResumePoint replaces the resume point.
func (r *Repository) SetContractResumePoint(ctx context.Context, taskID, resumePoint, sessionID string, expectedRevision int) (int, error) {
	return r.changeTaskContract(ctx, taskID, expectedRevision, func(tx *sqlx.Tx, _ time.Time) error {
		_, err := tx.ExecContext(ctx, tx.Rebind(`
			UPDATE task_contracts SET resume_point = ?, resume_point_session_id = ? WHERE task_id = ?`),
			resumePoint, sessionID, taskID)
		return err
	})
}

// ConfirmContractConstraint marks an unverified constraint as confirmed by the
// user. Only the web UI reaches this.
func (r *Repository) ConfirmContractConstraint(ctx context.Context, taskID, constraintID string, expectedRevision int) (int, error) {
	return r.changeTaskContract(ctx, taskID, expectedRevision, func(tx *sqlx.Tx, _ time.Time) error {
		return updateOneConstraint(ctx, tx, `
			UPDATE task_contract_constraints SET origin_state = 'confirmed_by_user'
			WHERE id = ? AND task_id = ? AND retired_at IS NULL AND origin_state = 'origin_unverified'`,
			constraintID, taskID)
	})
}

// RetireContractConstraint takes a constraint out of force and keeps the row.
// Only the web UI reaches this.
func (r *Repository) RetireContractConstraint(ctx context.Context, taskID, constraintID string, expectedRevision int) (int, error) {
	return r.changeTaskContract(ctx, taskID, expectedRevision, func(tx *sqlx.Tx, now time.Time) error {
		return updateOneConstraint(ctx, tx, `
			UPDATE task_contract_constraints SET retired_at = ?
			WHERE id = ? AND task_id = ? AND retired_at IS NULL`,
			now, constraintID, taskID)
	})
}

func updateOneConstraint(ctx context.Context, tx *sqlx.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, tx.Rebind(query), args...)
	if err != nil {
		return fmt.Errorf("update contract constraint: %w", err)
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return models.ErrContractConstraintNotFound
	}
	return nil
}
