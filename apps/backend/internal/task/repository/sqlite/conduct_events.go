// @doc-scout owner="task/repository/sqlite" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// Append-only conduct ledger storage. There is deliberately no update or
// delete method: the audit value comes from the record being immutable, so a
// guardrail that needs to change its mind appends another event instead.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/common/securityutil"
	"github.com/kandev/kandev/internal/steptelemetry"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"go.uber.org/zap"
)

const conductEventsSchema = `
	CREATE TABLE IF NOT EXISTS conduct_events (
		id         TEXT PRIMARY KEY,
		task_id    TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		rule       TEXT NOT NULL,
		kind       TEXT NOT NULL,
		actor      TEXT NOT NULL,
		detail     TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_conduct_events_task ON conduct_events(task_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS git_hook_bypass_waivers (
		id          TEXT PRIMARY KEY,
		task_id     TEXT NOT NULL,
		session_id  TEXT NOT NULL DEFAULT '',
		flag        TEXT NOT NULL,
		command     TEXT NOT NULL,
		reason      TEXT NOT NULL,
		approved_by TEXT NOT NULL,
		created_at  TIMESTAMP NOT NULL,
		consumed_at TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_git_hook_bypass_waivers_task ON git_hook_bypass_waivers(task_id, consumed_at);
`

// ensureConductSchema is applied through the migration runner so the table
// exists on both SQLite and PostgreSQL without a separate create-only path.
func (r *Repository) ensureConductSchema() error {
	if _, err := r.db.Exec(conductEventsSchema); err != nil {
		return fmt.Errorf("ensure conduct event schema: %w", err)
	}
	return nil
}

// AppendConductEvent inserts one refusal or waiver record.
func (r *Repository) AppendConductEvent(ctx context.Context, event *models.ConductEvent) error {
	if event == nil {
		return fmt.Errorf("conduct event is required")
	}
	if event.TaskID == "" || event.Kind == "" || event.Rule == "" {
		return fmt.Errorf("conduct event requires task_id, rule, and kind")
	}
	createdAt := event.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	id := event.ID
	if id == "" {
		id = fmt.Sprintf("conduct-%d-%s", createdAt.UnixNano(), event.Kind)
	}
	_, err := r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO conduct_events (id, task_id, session_id, rule, kind, class, actor, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), id, event.TaskID, event.SessionID, string(event.Rule), string(event.Kind), string(event.Kind.Class()), event.Actor, event.Detail, createdAt)
	if err != nil {
		return fmt.Errorf("append conduct event: %w", err)
	}
	return nil
}

// ListConductEvents returns the newest bounded events for one task.
func (r *Repository) ListConductEvents(ctx context.Context, taskID string, limit int) ([]*models.ConductEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryxContext(ctx, r.db.Rebind(`
		SELECT id, task_id, session_id, rule, kind, class, actor, detail, created_at
		FROM conduct_events
		WHERE task_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?
	`), taskID, limit)
	if err != nil {
		return nil, fmt.Errorf("list conduct events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	events := make([]*models.ConductEvent, 0, limit)
	for rows.Next() {
		var event models.ConductEvent
		var rule, kind string
		if err := rows.Scan(&event.ID, &event.TaskID, &event.SessionID, &rule, &kind, &event.Class, &event.Actor, &event.Detail, &event.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan conduct event: %w", err)
		}
		event.Rule = models.ConductRule(rule)
		event.Kind = models.ConductEventKind(kind)
		events = append(events, &event)
	}
	return events, rows.Err()
}

// AppendConductEventIfAbsent inserts event when its ID is not already present.
// Used by idempotent defense-in-depth subscribers keyed by (session_id, tool_call_id).
func (r *Repository) AppendConductEventIfAbsent(ctx context.Context, event *models.ConductEvent) (bool, error) {
	if event == nil {
		return false, fmt.Errorf("conduct event is required")
	}
	if event.TaskID == "" || event.Kind == "" || event.Rule == "" {
		return false, fmt.Errorf("conduct event requires task_id, rule, and kind")
	}
	createdAt := event.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	id := strings.TrimSpace(event.ID)
	if id == "" {
		id = fmt.Sprintf("conduct-%d-%s", createdAt.UnixNano(), event.Kind)
	}
	res, err := r.db.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO conduct_events (id, task_id, session_id, rule, kind, class, actor, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING
	`), id, event.TaskID, event.SessionID, string(event.Rule), string(event.Kind), string(event.Kind.Class()), event.Actor, event.Detail, createdAt)
	if err != nil {
		return false, fmt.Errorf("append conduct event if absent: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, nil
	}
	return affected > 0, nil
}

// CreateGitHookBypassWaiver stores a human-approved one-shot hook bypass waiver
// and records its authoring in the append-only conduct ledger.
func (r *Repository) CreateGitHookBypassWaiver(ctx context.Context, waiver *models.GitHookBypassWaiver) error {
	if waiver == nil {
		return fmt.Errorf("git hook bypass waiver is required")
	}
	if err := validateGitHookBypassWaiver(waiver); err != nil {
		return err
	}
	now := r.nowUTC()
	if waiver.ID == "" {
		waiver.ID = "waiver-" + uuid.NewString()
	}
	if waiver.CreatedAt.IsZero() {
		waiver.CreatedAt = now
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO git_hook_bypass_waivers (id, task_id, session_id, flag, command, reason, approved_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`), waiver.ID, waiver.TaskID, waiver.SessionID, waiver.Flag, strings.TrimSpace(waiver.Command), strings.TrimSpace(waiver.Reason), waiver.ApprovedBy, waiver.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert git hook bypass waiver: %w", err)
	}
	eventID := "conduct-waiver-" + waiver.ID
	detail := fmt.Sprintf("waiver %s recorded by %s for %s: %s", waiver.ID, waiver.ApprovedBy, waiver.Flag, strings.TrimSpace(waiver.Reason))
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO conduct_events (id, task_id, session_id, rule, kind, class, actor, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), eventID, waiver.TaskID, waiver.SessionID, string(models.ConductRuleHookBypass), string(models.ConductKindGitHookBypassWaived), string(models.ConductKindGitHookBypassWaived.Class()), waiver.ApprovedBy, detail, now); err != nil {
		return fmt.Errorf("append waiver conduct event: %w", err)
	}
	return tx.Commit()
}

// ConsumeGitHookBypassWaiver atomically claims one matching unconsumed waiver
// for (taskID, sessionID, flag, command) and appends a conduct event.
func (r *Repository) ConsumeGitHookBypassWaiver(
	ctx context.Context,
	taskID, sessionID, flag, command, actor, toolCallID, detail string,
) (*models.GitHookBypassWaiver, bool, error) {
	trimmedCommand := strings.TrimSpace(command)
	if taskID == "" || flag == "" || trimmedCommand == "" {
		return nil, false, nil
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var waiver models.GitHookBypassWaiver
	err = tx.QueryRowxContext(ctx, r.db.Rebind(`
		SELECT id, task_id, session_id, flag, command, reason, approved_by, created_at
		FROM git_hook_bypass_waivers
		WHERE task_id = ? AND flag = ? AND command = ? AND (session_id = '' OR session_id = ?) AND consumed_at IS NULL
		ORDER BY created_at ASC, id ASC
		LIMIT 1
	`), taskID, flag, trimmedCommand, sessionID).Scan(
		&waiver.ID,
		&waiver.TaskID,
		&waiver.SessionID,
		&waiver.Flag,
		&waiver.Command,
		&waiver.Reason,
		&waiver.ApprovedBy,
		&waiver.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("query git hook bypass waiver: %w", err)
	}

	now := r.nowUTC()
	res, err := tx.ExecContext(ctx, r.db.Rebind(`
		UPDATE git_hook_bypass_waivers
		SET consumed_at = ?
		WHERE id = ? AND consumed_at IS NULL
	`), now, waiver.ID)
	if err != nil {
		return nil, false, fmt.Errorf("consume git hook bypass waiver: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil || affected != 1 {
		return nil, false, nil
	}
	waiver.ConsumedAt = &now

	eventID := HookBypassConductEventID(sessionID, toolCallID)
	if eventID == "" {
		eventID = "conduct-waived-" + waiver.ID
	}
	if actor == "" {
		actor = sessionID
	}
	if actor == "" {
		actor = waiver.ApprovedBy
	}
	if detail == "" {
		detail = fmt.Sprintf("waiver %s consumed for %s: %s", waiver.ID, flag, trimmedCommand)
	}
	if _, err := tx.ExecContext(ctx, r.db.Rebind(`
		INSERT INTO conduct_events (id, task_id, session_id, rule, kind, class, actor, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING
	`), eventID, taskID, sessionID, string(models.ConductRuleHookBypass), string(models.ConductKindGitHookBypassWaived), string(models.ConductKindGitHookBypassWaived.Class()), actor, detail, now); err != nil {
		return nil, false, fmt.Errorf("append waiver consumption conduct event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &waiver, true, nil
}

// HookBypassConductEventID returns the deterministic conduct-event ID for a
// (sessionID, toolCallID) permission check.
func HookBypassConductEventID(sessionID, toolCallID string) string {
	return models.HookBypassConductEventID(sessionID, toolCallID)
}

func validateGitHookBypassWaiver(w *models.GitHookBypassWaiver) error {
	if strings.TrimSpace(w.TaskID) == "" {
		return fmt.Errorf("task_id is required")
	}
	if w.Flag != securityutil.GitHookBypassFlagNoVerify && w.Flag != securityutil.GitHookBypassFlagNoGPGSign {
		return fmt.Errorf("flag must be %s or %s", securityutil.GitHookBypassFlagNoVerify, securityutil.GitHookBypassFlagNoGPGSign)
	}
	if strings.TrimSpace(w.Command) == "" {
		return fmt.Errorf("command is required")
	}
	if strings.TrimSpace(w.Reason) == "" {
		return fmt.Errorf("reason is required")
	}
	if strings.TrimSpace(w.ApprovedBy) == "" {
		return fmt.Errorf("approved_by is required")
	}
	return nil
}

// rollbackAndAuditOpenItemsBlock rolls back tx first so SQLite releases any
// transaction lock before writing an A3 open-items conduct event on retErr.
func (r *Repository) rollbackAndAuditOpenItemsBlock(ctx context.Context, tx *sql.Tx, retErr error) {
	if tx != nil {
		_ = tx.Rollback()
	}
	if retErr == nil {
		return
	}
	var openErr *repoerrors.ErrTaskCompletionOpenItemsBlocked
	if !errors.As(retErr, &openErr) || openErr.TaskID == "" {
		return
	}
	r.recordOpenItemsBlockFromContext(ctx, openErr)
}

func (r *Repository) recordOpenItemsBlockFromContext(ctx context.Context, openErr *repoerrors.ErrTaskCompletionOpenItemsBlocked) {
	sessionID, actor := resolveSQLiteConductActor(ctx)
	event := &models.ConductEvent{
		TaskID:    openErr.TaskID,
		SessionID: sessionID,
		Rule:      models.ConductRuleOpenItems,
		Kind:      models.ConductKindOpenItemsBlock,
		Actor:     actor,
		Detail:    openErr.Detail(),
	}
	if err := r.AppendConductEvent(ctx, event); err != nil && r.log != nil {
		r.log.Warn("failed to record terminal open-items conduct refusal",
			zap.String("task_id", openErr.TaskID), zap.Error(err))
	}
}

func resolveSQLiteConductActor(ctx context.Context) (sessionID, actor string) {
	if ca, ok := models.ConductActorFromContext(ctx); ok {
		sessionID = ca.SessionID
		if ca.Actor != "" {
			return sessionID, ca.Actor
		}
	}
	attr := steptelemetry.FromContext(ctx)
	if sessionID == "" {
		sessionID = strings.TrimSpace(attr.SessionID)
	}
	if id := strings.TrimSpace(attr.ActorID); id != "" {
		return sessionID, id
	}
	if identity, ok := authn.IdentityFromContext(ctx); ok {
		if id := strings.TrimSpace(identity.UserID); id != "" {
			return sessionID, id
		}
	}
	if sessionID != "" {
		return sessionID, sessionID
	}
	return "", "system"
}
