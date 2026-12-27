// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: storage for evidence levels, waivers, review verdicts, conduct
// classes and agent-filed issues.
// Connections: schema applied from base_migrations.go; the gate transactions
// themselves are in completion_gates.go.
// Caveats: agent_filed_issues has no foreign keys, so it outlives its task.

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

var evidenceRuleColumns = []struct{ table, name, definition string }{
	{"task_completion_criteria", "required_level", "TEXT NOT NULL DEFAULT 'focused'"},
	{"task_completion_criteria", "evidence_level", "TEXT NOT NULL DEFAULT ''"},
	{"task_completion_criteria", "evidence_tool_call_id", "TEXT NOT NULL DEFAULT ''"},
	{"task_completion_criteria", "critical_path", "INTEGER NOT NULL DEFAULT 0"},
	{"task_completion_criteria", "waived_by_source", "TEXT NOT NULL DEFAULT ''"},
	{"task_completion_criteria", "waived_at", "TIMESTAMP"},
	{"task_completion_criteria", "changed_in_revision", "INTEGER NOT NULL DEFAULT 0"},
	{"task_review_runs", "verdict", "TEXT NOT NULL DEFAULT ''"},
	{"task_review_runs", "round_question_id", "TEXT NOT NULL DEFAULT ''"},
	{"task_review_findings", "plan_scope", "TEXT NOT NULL DEFAULT 'in_plan'"},
	{"conduct_events", "class", "TEXT NOT NULL DEFAULT 'telemetry'"},
}

const agentFiledIssuesSchema = `
	CREATE TABLE IF NOT EXISTS agent_filed_issues (
		id TEXT PRIMARY KEY,
		task_id TEXT NOT NULL,
		session_id TEXT NOT NULL,
		finding_id TEXT NOT NULL,
		agent TEXT NOT NULL,
		reason TEXT NOT NULL,
		repository TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('recorded','opened','failed')),
		issue_url TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_agent_filed_issues_finding ON agent_filed_issues(finding_id);
`

func (r *Repository) migrateEvidenceRules(ctx context.Context) error {
	for _, column := range evidenceRuleColumns {
		_ = r.migrate.Apply(column.table+"."+column.name,
			"ALTER TABLE "+column.table+" ADD COLUMN "+column.name+" "+column.definition)
	}
	if err := r.migrate.Err(); err != nil {
		return fmt.Errorf("add evidence rule columns: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, agentFiledIssuesSchema); err != nil {
		return fmt.Errorf("ensure agent-filed issue schema: %w", err)
	}
	// Events written before classes existed get the class of their kind.
	for _, kind := range models.ConductBreachKinds() {
		if _, err := r.db.ExecContext(ctx, r.db.Rebind(
			`UPDATE conduct_events SET class = ? WHERE kind = ? AND class <> ?`),
			string(models.ConductClassBreach), string(kind), string(models.ConductClassBreach)); err != nil {
			return fmt.Errorf("classify conduct events: %w", err)
		}
	}
	return nil
}

// ListSessionShellCommands returns the commands a session ran, newest first.
func (r *Repository) ListSessionShellCommands(ctx context.Context, sessionID string) ([]models.ShellCommandRecord, error) {
	return r.listShellCommands(ctx, `task_session_id = ?`, sessionID)
}

// ListTaskShellCommands returns the commands every session of a task ran.
func (r *Repository) ListTaskShellCommands(ctx context.Context, taskID string) ([]models.ShellCommandRecord, error) {
	return r.listShellCommands(ctx, `task_session_id IN (SELECT id FROM task_sessions WHERE task_id = ?)`, taskID)
}

func (r *Repository) listShellCommands(ctx context.Context, where, id string) ([]models.ShellCommandRecord, error) {
	var rows []string
	if err := r.ro.SelectContext(ctx, &rows, r.ro.Rebind(`
		SELECT metadata FROM task_session_messages
		WHERE `+where+` AND type = ?
		ORDER BY created_at DESC`), id, string(models.MessageTypeToolExecute)); err != nil {
		return nil, fmt.Errorf("list shell commands: %w", err)
	}
	records := make([]models.ShellCommandRecord, 0, len(rows))
	for _, row := range rows {
		var metadata struct {
			ToolCallID string `json:"tool_call_id"`
			Status     string `json:"status"`
			Normalized struct {
				ShellExec struct {
					Command string `json:"command"`
					Output  struct {
						ExitCode *int `json:"exit_code"`
					} `json:"output"`
				} `json:"shell_exec"`
			} `json:"normalized"`
		}
		if json.Unmarshal([]byte(row), &metadata) != nil {
			continue
		}
		records = append(records, models.ShellCommandRecord{
			ToolCallID: metadata.ToolCallID, Status: metadata.Status,
			Command: metadata.Normalized.ShellExec.Command, ExitCode: metadata.Normalized.ShellExec.Output.ExitCode,
		})
	}
	return records, nil
}

// LatestPlanApprovalAt returns when the task's plan was last approved, or the
// zero time.
func (r *Repository) LatestPlanApprovalAt(ctx context.Context, taskID string) (time.Time, error) {
	var at time.Time
	err := r.ro.QueryRowxContext(ctx, r.ro.Rebind(`
		SELECT created_at FROM task_plan_approval_receipts
		WHERE task_id = ? AND decision = 'approve' AND subject_edited = 0
		ORDER BY created_at DESC LIMIT 1`), taskID).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return at, err
}

// SetReviewRoundQuestion links a review run to the question raised for it.
func (r *Repository) SetReviewRoundQuestion(ctx context.Context, runID, pendingID string) error {
	_, err := r.db.ExecContext(ctx, r.db.Rebind(
		`UPDATE task_review_runs SET round_question_id = ? WHERE id = ?`), pendingID, runID)
	return err
}

// RecordAgentFiledIssue writes the audit row before the issue is opened. It
// returns the existing row when this finding was already filed.
func (r *Repository) RecordAgentFiledIssue(ctx context.Context, issue *models.AgentFiledIssue) (*models.AgentFiledIssue, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var existing models.AgentFiledIssue
	err = tx.GetContext(ctx, &existing, tx.Rebind(`
		SELECT * FROM agent_filed_issues WHERE finding_id = ? AND state <> ?
		ORDER BY created_at DESC LIMIT 1`), issue.FindingID, models.AgentIssueFailed)
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	issue.ID, issue.State, issue.CreatedAt = uuid.NewString(), models.AgentIssueRecorded, r.nowUTC()
	if _, err := tx.NamedExecContext(ctx, `
		INSERT INTO agent_filed_issues (id, task_id, session_id, finding_id, agent, reason, repository, state, issue_url, created_at)
		VALUES (:id, :task_id, :session_id, :finding_id, :agent, :reason, :repository, :state, :issue_url, :created_at)`, issue); err != nil {
		return nil, fmt.Errorf("record agent-filed issue: %w", err)
	}
	return nil, tx.Commit()
}

// FinishAgentFiledIssue stores how opening the issue ended.
func (r *Repository) FinishAgentFiledIssue(ctx context.Context, id, state, issueURL string) error {
	_, err := r.db.ExecContext(ctx, r.db.Rebind(
		`UPDATE agent_filed_issues SET state = ?, issue_url = ? WHERE id = ?`), state, issueURL, id)
	return err
}

// inheritCriterionRequirements fills what a caller left out from the enrolled
// criterion: an omitted level keeps the old one, and a critical path stays one
// until the criterion is removed.
func inheritCriterionRequirements(previous, next models.TaskCompletionCriterion) models.TaskCompletionCriterion {
	if next.RequiredLevel == "" {
		next.RequiredLevel = previous.RequiredLevel.OrFocused()
	}
	next.CriticalPath = next.CriticalPath || previous.CriticalPath
	return next
}

// criterionOnlyStrengthened reports a change that asks for more proof of the
// same thing. It needs no human confirmation.
func criterionOnlyStrengthened(previous, next models.TaskCompletionCriterion) bool {
	return completionCriterionSameMeaning(previous, next) && next.RequiredLevel.Satisfies(previous.RequiredLevel)
}

func completionCriterionSameMeaning(previous, next models.TaskCompletionCriterion) bool {
	return previous.Description == strings.TrimSpace(next.Description) &&
		previous.EvidenceSubject.Kind == strings.TrimSpace(next.EvidenceSubject.Kind) &&
		previous.EvidenceSubject.ID == strings.TrimSpace(next.EvidenceSubject.ID)
}

func gateConflict(snapshot *models.TaskCompletionGateSnapshot, expected int64, problem string) error {
	return &models.CompletionCriteriaConflictError{
		CurrentRevision: snapshot.Revision, Problem: problem,
		ChangedCriteria: models.ChangedCriteriaSince(snapshot.Criteria, expected),
		Cause:           repoerrors.ErrTaskCompletionCriteriaConflict,
	}
}

// evidenceRevisionAccepted lets a write through when the gate moved on but the
// criterion it verifies did not. Without a revision, the caller must name the
// criterion revision it saw.
func evidenceRevisionAccepted(snapshot *models.TaskCompletionGateSnapshot, criterion models.TaskCompletionCriterion, change models.TaskCompletionEvidenceChange, exact bool) bool {
	if change.ExpectedRevision == snapshot.Revision && !change.RevisionMissing {
		return true
	}
	if exact || criterion.ID == "" {
		return false
	}
	if change.RevisionMissing {
		return change.CriterionRevision > 0 && change.CriterionRevision == criterion.CriterionRevision
	}
	return change.ExpectedRevision >= 0 && change.ExpectedRevision < snapshot.Revision &&
		criterion.UnchangedSince(change.ExpectedRevision)
}
