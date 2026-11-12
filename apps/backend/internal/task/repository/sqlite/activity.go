package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/kandev/kandev/internal/task/models"
)

// Activity projection defaults.
const (
	defaultActivityLimit = 50
	maxActivityLimit     = 100
)

func (r *Repository) initTaskActivityIndexes() error {
	if err := r.migrate.Apply("task_activity.step_visits_index", `CREATE INDEX IF NOT EXISTS idx_task_step_visits_activity ON task_step_visits(task_id, entered_at DESC, visit_id DESC)`); err != nil {
		return fmt.Errorf("create task activity step visit index: %w", err)
	}
	if err := r.migrate.Apply("task_activity.gate_history_index", `CREATE INDEX IF NOT EXISTS idx_task_completion_gate_history_activity ON task_completion_gate_history(task_id, created_at DESC, id DESC)`); err != nil {
		return fmt.Errorf("create task activity completion gate index: %w", err)
	}
	return r.migrate.Err()
}

func normalizeActivityLimit(limit int) int {
	if limit <= 0 {
		return defaultActivityLimit
	}
	if limit > maxActivityLimit {
		return maxActivityLimit
	}
	return limit
}

// activityTieBoundaryQuery keeps each source bounded while including every row
// tied with the source's limit+1 boundary timestamp and one older row as a
// has-more sentinel. That guarantees the merge paginator sees both the full
// timestamp group and whether older durable events remain.
func activityTieBoundaryQuery(table, columns, where, timestamp, id string) string {
	return `WITH bounded AS (
		SELECT ` + timestamp + ` FROM ` + table + ` WHERE ` + where + `
		ORDER BY ` + timestamp + ` DESC, ` + id + ` DESC LIMIT ?
	), boundary AS (SELECT MIN(` + timestamp + `) AS at FROM bounded), older AS (
		SELECT ` + id + ` FROM ` + table + ` WHERE ` + where + `
			AND ` + timestamp + ` < (SELECT at FROM boundary)
		ORDER BY ` + timestamp + ` DESC, ` + id + ` DESC LIMIT 1
	)
	SELECT ` + columns + ` FROM ` + table + ` WHERE ` + where + `
		AND ` + timestamp + ` >= (SELECT at FROM boundary)
	UNION ALL
	SELECT ` + columns + ` FROM ` + table + ` WHERE ` + where + `
		AND ` + id + ` = (SELECT ` + id + ` FROM older)
	ORDER BY ` + timestamp + ` DESC, ` + id + ` DESC`
}

func activityTieBoundaryArgs(whereArgs []interface{}, limit int) []interface{} {
	args := make([]interface{}, 0, len(whereArgs)*4+1)
	args = append(args, whereArgs...)
	args = append(args, limit+1)
	args = append(args, whereArgs...)
	args = append(args, whereArgs...)
	args = append(args, whereArgs...)
	return args
}

// ListTaskActivityTransitions returns committed step transitions for a task,
// newest first by (occurred_at, id), optionally narrowed to a destination step
// and/or bounded by an exclusive cursor timestamp.
func (r *Repository) ListTaskActivityTransitions(
	ctx context.Context,
	taskID string,
	filter models.TaskActivityFilter,
) ([]*models.TaskStepTransition, error) {
	limit := normalizeActivityLimit(filter.Limit)
	columns := `id, task_id, session_id, from_workflow_id, from_workflow_step_id,
			to_workflow_id, to_workflow_step_id, trigger, actor_kind, actor_id,
			trigger_detail, contract_version, occurred_at`
	where := `task_id = ?`
	args := []interface{}{taskID}
	if filter.StepID != "" {
		where += " AND to_workflow_step_id = ?"
		args = append(args, filter.StepID)
	}
	if filter.Before != nil {
		where += " AND occurred_at < ?"
		args = append(args, *filter.Before)
	}
	query := activityTieBoundaryQuery("task_step_transitions", columns, where, "occurred_at", "id")
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), activityTieBoundaryArgs(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list task activity transitions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]*models.TaskStepTransition, 0, limit+1)
	for rows.Next() {
		row := &models.TaskStepTransition{}
		var sessionID, fromWF, fromStep, toWF, toStep, actorID, detail sql.NullString
		if err := rows.Scan(
			&row.ID, &row.TaskID, &sessionID, &fromWF, &fromStep, &toWF, &toStep,
			&row.Trigger, &row.ActorKind, &actorID, &detail, &row.ContractVersion, &row.OccurredAt,
		); err != nil {
			return nil, err
		}
		row.SessionID = nullStringPtr(sessionID)
		row.FromWorkflowID = fromWF.String
		row.FromWorkflowStepID = fromStep.String
		row.ToWorkflowID = toWF.String
		row.ToWorkflowStepID = toStep.String
		row.ActorID = actorID.String
		row.TriggerDetail = detail.String
		result = append(result, row)
	}
	return result, rows.Err()
}

// CountCommittedTransitionPairs aggregates successfully committed transitions
// by directed (from_step_id, to_step_id) for a task. Rows with an empty source
// (the genesis/initial entry) are excluded, since they are not a configured
// edge. Blocked/evaluated attempts never write ledger rows, so every counted
// row is a committed invocation.
func (r *Repository) CountCommittedTransitionPairs(
	ctx context.Context,
	taskID string,
) ([]models.StepTransitionCount, error) {
	query := `SELECT from_workflow_step_id, to_workflow_step_id, COUNT(*)
		FROM task_step_transitions
		WHERE task_id = ? AND from_workflow_step_id IS NOT NULL AND from_workflow_step_id <> ''
			AND to_workflow_step_id IS NOT NULL AND to_workflow_step_id <> ''
		GROUP BY from_workflow_step_id, to_workflow_step_id`
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), taskID)
	if err != nil {
		return nil, fmt.Errorf("count committed transition pairs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var result []models.StepTransitionCount
	for rows.Next() {
		var pair models.StepTransitionCount
		if err := rows.Scan(&pair.FromStepID, &pair.ToStepID, &pair.Count); err != nil {
			return nil, err
		}
		result = append(result, pair)
	}
	return result, rows.Err()
}

// ListTaskActivityDocumentRevisions returns document revision metadata for a
// task (no bodies), newest first, optionally bounded by an exclusive cursor.
func (r *Repository) ListTaskActivityDocumentRevisions(
	ctx context.Context,
	taskID string,
	before *time.Time,
	limit int,
) ([]*models.TaskDocumentRevision, error) {
	limit = normalizeActivityLimit(limit)
	columns := `id, task_id, document_key, revision_number, title, author_kind,
			author_name, source_task_id, source_session_id, source_workflow_step_id,
			created_at, updated_at`
	where := `task_id = ?`
	args := []interface{}{taskID}
	if before != nil {
		where += " AND created_at < ?"
		args = append(args, *before)
	}
	query := activityTieBoundaryQuery("task_document_revisions", columns, where, "created_at", "id")
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), activityTieBoundaryArgs(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list task activity document revisions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]*models.TaskDocumentRevision, 0, limit+1)
	for rows.Next() {
		rev := &models.TaskDocumentRevision{}
		var sourceTask, sourceSession, sourceStep sql.NullString
		if err := rows.Scan(
			&rev.ID, &rev.TaskID, &rev.DocumentKey, &rev.RevisionNumber, &rev.Title,
			&rev.AuthorKind, &rev.AuthorName, &sourceTask, &sourceSession, &sourceStep,
			&rev.CreatedAt, &rev.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rev.SourceTaskID = nullStringPtr(sourceTask)
		rev.SourceSessionID = nullStringPtr(sourceSession)
		rev.SourceWorkflowStepID = nullStringPtr(sourceStep)
		result = append(result, rev)
	}
	return result, rows.Err()
}

// ListTaskActivityStepVisits returns recorded visit entries with timestamps.
func (r *Repository) ListTaskActivityStepVisits(ctx context.Context, taskID string, before *time.Time, limit int) ([]*models.TaskStepVisit, error) {
	limit = normalizeActivityLimit(limit)
	columns := `visit_id, task_id, workflow_id, step_id, entry_ordinal, entered_at, provenance`
	where := `task_id = ? AND entered_at IS NOT NULL`
	args := []interface{}{taskID}
	if before != nil {
		where += " AND entered_at < ?"
		args = append(args, *before)
	}
	query := activityTieBoundaryQuery("task_step_visits", columns, where, "entered_at", "visit_id")
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), activityTieBoundaryArgs(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list task activity step visits: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]*models.TaskStepVisit, 0, limit+1)
	for rows.Next() {
		row := new(models.TaskStepVisit)
		var entered time.Time
		if err := rows.Scan(&row.ID, &row.TaskID, &row.WorkflowID, &row.StepID, &row.Ordinal, &entered, &row.Provenance); err != nil {
			return nil, err
		}
		row.EnteredAt = &entered
		result = append(result, row)
	}
	return result, rows.Err()
}

// ListTaskActivityGateHistory returns immutable completion-gate audit rows.
func (r *Repository) ListTaskActivityGateHistory(ctx context.Context, taskID string, before *time.Time, limit int) ([]*models.TaskCompletionGateHistory, error) {
	limit = normalizeActivityLimit(limit)
	columns := `id, task_id, workspace_id, revision, action, actor_kind, actor_id, reason, details, created_at`
	where := `task_id = ?`
	args := []interface{}{taskID}
	if before != nil {
		where += " AND created_at < ?"
		args = append(args, *before)
	}
	query := activityTieBoundaryQuery("task_completion_gate_history", columns, where, "created_at", "id")
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), activityTieBoundaryArgs(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list task activity completion gate history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]*models.TaskCompletionGateHistory, 0, limit+1)
	for rows.Next() {
		row := new(models.TaskCompletionGateHistory)
		if err := rows.Scan(&row.ID, &row.TaskID, &row.WorkspaceID, &row.Revision, &row.Action, &row.ActorKind, &row.ActorID, &row.Reason, &row.Details, &row.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// CountStepEntriesByTask returns, per destination step, the number of committed
// entries for a task. The genesis row (empty source) is included: it is a real
// visit to the initial step even though it is not a configured edge.
func (r *Repository) CountStepEntriesByTask(
	ctx context.Context,
	taskID string,
) ([]models.StepVisitSummary, error) {
	query := `SELECT to_workflow_step_id, COUNT(*)
		FROM task_step_transitions
		WHERE task_id = ? AND to_workflow_step_id IS NOT NULL AND to_workflow_step_id <> ''
		GROUP BY to_workflow_step_id`
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), taskID)
	if err != nil {
		return nil, fmt.Errorf("count step entries by task: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var result []models.StepVisitSummary
	for rows.Next() {
		var visit models.StepVisitSummary
		if err := rows.Scan(&visit.StepID, &visit.Count); err != nil {
			return nil, err
		}
		result = append(result, visit)
	}
	return result, rows.Err()
}

// ListTaskActivityReviewRuns returns a task's review runs newest-first,
// optionally bounded by an exclusive cursor timestamp. Bounding in SQL is
// required for cursor pagination: fetching the newest `limit` rows and
// filtering the page in memory would silently skip older runs.
func (r *Repository) ListTaskActivityReviewRuns(
	ctx context.Context,
	taskID string,
	stepID string,
	before *time.Time,
	limit int,
) ([]*models.TaskReviewRun, error) {
	limit = normalizeActivityLimit(limit)
	where := `task_id = ?`
	args := []interface{}{taskID}
	if stepID != "" {
		where += " AND workflow_step_id = ?"
		args = append(args, stepID)
	}
	if before != nil {
		where += " AND created_at < ?"
		args = append(args, *before)
	}
	query := activityTieBoundaryQuery("task_review_runs", reviewRunColumns, where, "created_at", "id")
	rows, err := r.ro.QueryContext(ctx, r.ro.Rebind(query), activityTieBoundaryArgs(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list task activity review runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return collectReviewRuns(rows)
}
