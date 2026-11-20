// @doc-scout owner="task/repository/sqlite" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// Append-only conduct ledger storage. There is deliberately no update or
// delete method: the audit value comes from the record being immutable, so a
// guardrail that needs to change its mind appends another event instead.
package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/kandev/kandev/internal/task/models"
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
		INSERT INTO conduct_events (id, task_id, session_id, rule, kind, actor, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`), id, event.TaskID, event.SessionID, string(event.Rule), string(event.Kind), event.Actor, event.Detail, createdAt)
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
		SELECT id, task_id, session_id, rule, kind, actor, detail, created_at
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
		if err := rows.Scan(&event.ID, &event.TaskID, &event.SessionID, &rule, &kind, &event.Actor, &event.Detail, &event.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan conduct event: %w", err)
		}
		event.Rule = models.ConductRule(rule)
		event.Kind = models.ConductEventKind(kind)
		events = append(events, &event)
	}
	return events, rows.Err()
}
