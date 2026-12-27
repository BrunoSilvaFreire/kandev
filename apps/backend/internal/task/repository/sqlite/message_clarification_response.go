package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/kandev/kandev/internal/auth/authn"
	clarificationprotocol "github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/db/dialect"
	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
)

const (
	clarificationStatusAnswered = "answered"
	clarificationStatusPending  = "pending"
	clarificationStatusRejected = "rejected"
	// clarificationStatusResponding is an intra-transaction claim marker.
	// CompleteActiveClarificationBundle never commits it independently.
	clarificationStatusResponding = "responding"

	clarificationResponseDeliveryPendingKey = "response_delivery_pending"
)

func nonTerminalSessionPredicate(messageAlias string) string {
	return fmt.Sprintf(`EXISTS (
		SELECT 1
		FROM task_sessions session_row
		WHERE session_row.id = %s.task_session_id
		  AND session_row.state NOT IN ('%s', '%s', '%s')
	)`,
		messageAlias,
		models.TaskSessionStateCompleted,
		models.TaskSessionStateFailed,
		models.TaskSessionStateCancelled,
	)
}

// DetachActiveClarificationMessagesBySessionID atomically marks only pending,
// current-turn clarification rows as detached and returns the rows that changed.
func (r *Repository) DetachActiveClarificationMessagesBySessionID(
	ctx context.Context,
	sessionID string,
) ([]*models.Message, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin clarification detach: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	drv := r.db.DriverName()
	if err := lockSessionTurnWrites(ctx, tx, drv, sessionID); err != nil {
		return nil, err
	}
	updatedAt := r.nowUTC()
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	query := fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = %s, updated_at = ?
		WHERE task_session_id = ?
		  AND type = 'clarification_request'
		  AND COALESCE(%s, '') IN ('', 'pending')
		  AND %s
		  AND turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = task_session_messages.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  )
		RETURNING id, task_session_id, task_id, turn_id, author_type, author_id,
		          content, requests_input, type, metadata, created_at, updated_at
	`, clarificationDetachedMetadataExpr(drv),
		dialect.JSONExtract(drv, "task_session_messages.metadata", "status"),
		clarificationNotDetachedPredicate(drv),
		predicate, orderBy)
	rows, err := tx.QueryxContext(ctx, r.db.Rebind(query), updatedAt, sessionID)
	if err != nil {
		return nil, fmt.Errorf("detach active clarification messages: %w", err)
	}
	messages, _, err := scanMessageRows(rows, 0)
	closeErr := rows.Close()
	if err != nil {
		return nil, fmt.Errorf("scan detached clarification messages: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close detached clarification rows: %w", closeErr)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit clarification detach: %w", err)
	}
	return messages, nil
}

// ExpireActiveClarificationBundle atomically expires one exact pending bundle
// only while it belongs to the session's current durable turn. The status and
// pending-ID predicates are evaluated by the UPDATE, so a stale expiry can
// never overwrite a concurrent answer or a newer bundle.
func (r *Repository) ExpireActiveClarificationBundle(
	ctx context.Context,
	sessionID, pendingID string,
) ([]*models.Message, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin clarification expiry: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	drv := r.db.DriverName()
	if err := lockSessionTurnWrites(ctx, tx, drv, sessionID); err != nil {
		return nil, err
	}
	updatedAt := r.nowUTC()
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	sessionResumeExpr := dialect.JSONExtract(drv, "task_session_messages.metadata", "session_resume")
	query := fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = %s, updated_at = ?
		WHERE task_session_id = ?
		  AND type = 'clarification_request'
		  AND COALESCE(%s, '') IN ('', 'pending')
		  AND %s = ?
		  AND (turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = task_session_messages.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  ) OR %s IS NOT NULL)
		RETURNING id, task_session_id, task_id, turn_id, author_type, author_id,
		          content, requests_input, type, metadata, created_at, updated_at
	`, clarificationExpiredMetadataExpr(drv),
		dialect.JSONExtract(drv, "task_session_messages.metadata", "status"),
		dialect.JSONExtract(drv, "task_session_messages.metadata", "pending_id"),
		predicate, orderBy, sessionResumeExpr)
	rows, err := tx.QueryxContext(ctx, r.db.Rebind(query), updatedAt, sessionID, pendingID)
	if err != nil {
		return nil, fmt.Errorf("expire active clarification messages: %w", err)
	}
	messages, _, err := scanMessageRows(rows, 0)
	closeErr := rows.Close()
	if err != nil {
		return nil, fmt.Errorf("scan expired clarification messages: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close expired clarification rows: %w", closeErr)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit clarification expiry: %w", err)
	}
	return messages, nil
}

// ReattachActiveClarificationBundle clears the detached marker from one exact
// pending bundle after a live waiter re-adopted it, so the projection and the
// orchestrator's live-clarification guard stop treating the bundle as
// abandoned. Only pending, currently detached rows on the session's current
// durable turn change; a superseded, terminal, or never-detached bundle is
// left untouched and yields no rows.
func (r *Repository) ReattachActiveClarificationBundle(
	ctx context.Context,
	sessionID, pendingID string,
) ([]*models.Message, bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("begin clarification reattach: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	drv := r.db.DriverName()
	if err := lockSessionTurnWrites(ctx, tx, drv, sessionID); err != nil {
		return nil, false, err
	}
	if err := lockClarificationSessionRow(ctx, tx, drv, sessionID); err != nil {
		return nil, false, err
	}
	updatedAt := r.nowUTC()
	bundlePendingIDExpr := dialect.JSONExtract(drv, "bundle.metadata", "pending_id")
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	query := fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = %s, updated_at = ?
		WHERE task_session_id = ?
		  AND type = 'clarification_request'
		  AND COALESCE(%s, '') IN ('', 'pending')
		  AND %s = ?
		  AND %s
		  AND NOT (%s)
		  AND turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = task_session_messages.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  )
		  AND NOT EXISTS (
			SELECT 1
			FROM task_session_messages bundle
			WHERE %s = ?
			  AND (
				bundle.type != 'clarification_request'
				OR bundle.task_session_id != task_session_messages.task_session_id
				OR bundle.turn_id != task_session_messages.turn_id
			  )
		  )
		RETURNING id, task_session_id, task_id, turn_id, author_type, author_id,
		          content, requests_input, type, metadata, created_at, updated_at
	`, clarificationReattachedMetadataExpr(drv),
		dialect.JSONExtract(drv, "task_session_messages.metadata", "status"),
		dialect.JSONExtract(drv, "task_session_messages.metadata", "pending_id"),
		nonTerminalSessionPredicate("task_session_messages"),
		clarificationNotDetachedPredicate(drv),
		predicate, orderBy, bundlePendingIDExpr)
	rows, err := tx.QueryxContext(ctx, r.db.Rebind(query), updatedAt, sessionID, pendingID, pendingID)
	if err != nil {
		return nil, false, fmt.Errorf("reattach active clarification messages: %w", err)
	}
	messages, _, err := scanMessageRows(rows, 0)
	closeErr := rows.Close()
	if err != nil {
		return nil, false, fmt.Errorf("scan reattached clarification messages: %w", err)
	}
	if closeErr != nil {
		return nil, false, fmt.Errorf("close reattached clarification rows: %w", closeErr)
	}
	active, err := r.activeClarificationBundleExists(ctx, tx, drv, sessionID, pendingID)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit clarification reattach: %w", err)
	}
	return messages, active, nil
}

func (r *Repository) activeClarificationBundleExists(
	ctx context.Context,
	tx *sqlx.Tx,
	drv, sessionID, pendingID string,
) (bool, error) {
	pendingIDExpr := dialect.JSONExtract(drv, "m.metadata", "pending_id")
	statusExpr := dialect.JSONExtract(drv, "m.metadata", "status")
	bundlePendingIDExpr := dialect.JSONExtract(drv, "bundle.metadata", "pending_id")
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	query := fmt.Sprintf(`
		SELECT EXISTS (
			SELECT 1
			FROM task_session_messages m
			WHERE m.task_session_id = ?
			  AND m.type = 'clarification_request'
			  AND %[1]s = ?
			  AND COALESCE(%[2]s, '') IN ('', 'pending')
			  AND %[3]s
			  AND m.turn_id = (
				SELECT turn_row.id
				FROM task_session_turns turn_row
				WHERE turn_row.task_session_id = m.task_session_id
				  AND %[4]s
				ORDER BY %[5]s
				LIMIT 1
			  )
			  AND NOT EXISTS (
				SELECT 1
				FROM task_session_messages bundle
				WHERE %[6]s = ?
				  AND (
					bundle.type != 'clarification_request'
					OR bundle.task_session_id != m.task_session_id
					OR bundle.turn_id != m.turn_id
				  )
			  )
		)
	`, pendingIDExpr, statusExpr, nonTerminalSessionPredicate("m"), predicate, orderBy, bundlePendingIDExpr)
	var active bool
	if err := tx.GetContext(ctx, &active, r.db.Rebind(query), sessionID, pendingID, pendingID); err != nil {
		return false, fmt.Errorf("check active clarification bundle: %w", err)
	}
	return active, nil
}

func clarificationDetachedMetadataExpr(driverName string) string {
	if dialect.IsPostgres(driverName) {
		return "jsonb_set(metadata::jsonb, '{agent_disconnected}', 'true'::jsonb)::text"
	}
	return "json_set(metadata, '$.agent_disconnected', json('true'))"
}

// clarificationReattachedMetadataExpr removes the detached marker so the row
// reads exactly like a bundle whose waiter never went away.
func clarificationReattachedMetadataExpr(driverName string) string {
	if dialect.IsPostgres(driverName) {
		return "(metadata::jsonb - 'agent_disconnected')::text"
	}
	return "json_remove(metadata, '$.agent_disconnected')"
}

func clarificationExpiredMetadataExpr(driverName string) string {
	if dialect.IsPostgres(driverName) {
		return "jsonb_set(jsonb_set(metadata::jsonb, '{agent_disconnected}', 'true'::jsonb), " +
			"'{status}', '\"expired\"'::jsonb)::text"
	}
	return "json_set(metadata, '$.agent_disconnected', json('true'), '$.status', 'expired')"
}

func clarificationNotDetachedPredicate(driverName string) string {
	value := dialect.JSONExtract(driverName, "task_session_messages.metadata", "agent_disconnected")
	return fmt.Sprintf("CAST(COALESCE(%s, '') AS TEXT) NOT IN ('true', '1')", value)
}

func clarificationResponseDeliveryPendingPredicate(driverName, messageAlias string) string {
	value := dialect.JSONExtract(
		driverName,
		messageAlias+".metadata",
		clarificationResponseDeliveryPendingKey,
	)
	return fmt.Sprintf("CAST(COALESCE(%s, '') AS TEXT) IN ('true', '1')", value)
}

// CompleteActiveClarificationBundle atomically claims a current-turn pending
// bundle and persists its terminal state. Exactly one concurrent responder can
// transition the rows; superseded or already-terminal bundles return claimed=false.
func (r *Repository) CompleteActiveClarificationBundle(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
) ([]*models.Message, bool, error) {
	messages, claimed, _, err := r.completeActiveClarificationBundle(ctx, pendingID, status, responses, nil,
		clarificationprotocol.AnswerActor{Kind: clarificationprotocol.AnswerActorHuman})
	return messages, claimed, err
}

// CompleteActiveClarificationBundleWithAttachments claims the response and
// adopts the complete answer-file set inside the same transaction. Removed
// retry claims are returned for best-effort byte release after commit.
func (r *Repository) CompleteActiveClarificationBundleWithAttachments(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
	claims []models.ClarificationAttachmentClaim,
	scope models.ClarificationAttachmentScope,
) ([]*models.Message, bool, []string, error) {
	plan := &clarificationAttachmentPlan{scope: scope, claims: claims}
	return r.completeActiveClarificationBundle(ctx, pendingID, status, responses, plan,
		clarificationprotocol.AnswerActor{Kind: clarificationprotocol.AnswerActorHuman})
}

// CompleteActiveClarificationBundleWithActor is the actor-aware claim. A
// delegate answer writes its audit decision in the same transaction as the
// claim and the subject effect; a human answer records its actor kind on the
// receipt or attestation it produces.
func (r *Repository) CompleteActiveClarificationBundleWithActor(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
	actor clarificationprotocol.AnswerActor,
) ([]*models.Message, bool, error) {
	messages, claimed, _, err := r.completeActiveClarificationBundle(ctx, pendingID, status, responses, nil, actor)
	return messages, claimed, err
}

// CompleteActiveClarificationBundleWithActorAndAttachments combines the actor-
// aware claim with the complete answer-file set in one transaction.
func (r *Repository) CompleteActiveClarificationBundleWithActorAndAttachments(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
	claims []models.ClarificationAttachmentClaim,
	scope models.ClarificationAttachmentScope,
	actor clarificationprotocol.AnswerActor,
) ([]*models.Message, bool, []string, error) {
	plan := &clarificationAttachmentPlan{scope: scope, claims: claims}
	return r.completeActiveClarificationBundle(ctx, pendingID, status, responses, plan, actor)
}

func (r *Repository) completeActiveClarificationBundle(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
	plan *clarificationAttachmentPlan,
	actor clarificationprotocol.AnswerActor,
) ([]*models.Message, bool, []string, error) {
	if status != clarificationStatusAnswered && status != clarificationStatusRejected {
		return nil, false, nil, fmt.Errorf("invalid clarification terminal status %q", status)
	}
	queueTablePresent, err := r.clarificationAttachmentQueueTablePresent(ctx, plan)
	if err != nil {
		return nil, false, nil, err
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, false, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	drv := r.db.DriverName()
	if err := r.lockClarificationBundleTurnWrites(ctx, tx, drv, pendingID); err != nil {
		return nil, false, nil, err
	}
	if err := r.lockClarificationAnswerTask(ctx, tx, plan); err != nil {
		return nil, false, nil, err
	}

	claimedRows, err := r.claimActiveClarificationBundle(ctx, tx, drv, pendingID)
	if err != nil {
		return nil, false, nil, err
	}
	if claimedRows == 0 {
		return nil, false, nil, nil
	}
	messages, err := r.loadClaimedClarificationBundle(ctx, tx, drv, pendingID)
	if err != nil {
		return nil, false, nil, err
	}
	if int64(len(messages)) != claimedRows {
		return nil, false, nil, fmt.Errorf("claimed %d clarification rows but loaded %d", claimedRows, len(messages))
	}
	var delegated *delegation.Decision
	if actor.IsDelegate() {
		delegated, err = r.persistDelegatedDecisionTx(ctx, tx, r.db.Rebind, messages, actor)
		if err != nil {
			return nil, false, nil, err
		}
	}
	released, err := r.completeClarificationClaim(
		ctx, tx, drv, messages, status, responses, plan, queueTablePresent,
	)
	if err != nil {
		return nil, false, nil, err
	}
	if err := r.persistPlanApprovalReceiptsInTx(ctx, tx, drv, messages, status, responses, actor, delegated); err != nil {
		return nil, false, nil, err
	}
	if err := r.persistCriterionApprovalInTx(ctx, tx, messages, status, responses, actor, delegated); err != nil {
		return nil, false, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, nil, fmt.Errorf("commit clarification bundle completion: %w", err)
	}
	return messages, true, released, nil
}

// RestoreActiveClarificationBundle reopens a current-turn terminal bundle when
// its detached resume event could not be published and returns the committed
// pending rows. The status check makes the rollback idempotent and prevents an
// older turn from becoming active again.
func (r *Repository) RestoreActiveClarificationBundle(
	ctx context.Context,
	pendingID, terminalStatus string,
	claimedMessages []*models.Message,
) ([]*models.Message, bool, error) {
	if terminalStatus != clarificationStatusAnswered && terminalStatus != clarificationStatusRejected {
		return nil, false, fmt.Errorf("invalid clarification terminal status %q", terminalStatus)
	}
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	claimIDs, err := clarificationClaimIDs(claimedMessages)
	if err != nil {
		return nil, false, err
	}
	drv := r.db.DriverName()
	if err := r.lockClarificationBundleTurnWrites(ctx, tx, drv, pendingID); err != nil {
		return nil, false, err
	}
	messages, err := r.loadRestorableClarificationBundle(ctx, tx, drv, pendingID)
	if err != nil {
		return nil, false, err
	}
	restorable := make([]*models.Message, 0, len(claimIDs))
	for _, message := range messages {
		if _, claimed := claimIDs[message.ID]; !claimed {
			continue
		}
		if status, _ := message.Metadata["status"].(string); status != terminalStatus {
			return nil, false, nil
		}
		restorable = append(restorable, message)
	}
	if len(restorable) != len(claimIDs) {
		return nil, false, nil
	}
	if err := r.restoreClarificationMessages(
		ctx,
		tx,
		drv,
		restorable,
		terminalStatus,
	); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("commit clarification bundle restore: %w", err)
	}
	return restorable, true, nil
}

func (r *Repository) lockClarificationBundleTurnWrites(
	ctx context.Context,
	tx *sqlx.Tx,
	driverName, pendingID string,
) error {
	if !dialect.IsPostgres(driverName) {
		return nil
	}
	pendingIDExpr := dialect.JSONExtract(driverName, "metadata", "pending_id")
	query := fmt.Sprintf(`
		SELECT DISTINCT task_session_id
		FROM task_session_messages
		WHERE type = 'clarification_request'
		  AND %s = ?
	`, pendingIDExpr)
	var sessionIDs []string
	if err := tx.SelectContext(ctx, &sessionIDs, r.db.Rebind(query), pendingID); err != nil {
		return fmt.Errorf("load clarification bundle sessions: %w", err)
	}
	sort.Strings(sessionIDs)
	if err := lockSessionTurnWrites(ctx, tx, driverName, sessionIDs...); err != nil {
		return err
	}
	// Terminal session writers acquire row locks through UPDATE. Locking the
	// same rows before evaluating the non-terminal claim predicate forces one
	// side to observe the other's committed state.
	for _, sessionID := range sessionIDs {
		if err := lockClarificationSessionRow(ctx, tx, driverName, sessionID); err != nil {
			return err
		}
	}
	return nil
}

func lockClarificationSessionRow(
	ctx context.Context,
	tx *sqlx.Tx,
	driverName, sessionID string,
) error {
	if !dialect.IsPostgres(driverName) {
		return nil
	}
	var lockedSessionID string
	if err := tx.GetContext(
		ctx,
		&lockedSessionID,
		`SELECT id FROM task_sessions WHERE id = $1 FOR UPDATE`,
		sessionID,
	); err != nil {
		return fmt.Errorf("lock clarification session %q: %w", sessionID, err)
	}
	return nil
}

func clarificationClaimIDs(messages []*models.Message) (map[string]struct{}, error) {
	if len(messages) == 0 {
		return nil, fmt.Errorf("clarification restore requires claimed messages")
	}
	ids := make(map[string]struct{}, len(messages))
	for _, message := range messages {
		if message == nil || message.ID == "" {
			return nil, fmt.Errorf("clarification restore received an empty message id")
		}
		if _, duplicate := ids[message.ID]; duplicate {
			return nil, fmt.Errorf("clarification restore received duplicate message %s", message.ID)
		}
		ids[message.ID] = struct{}{}
	}
	return ids, nil
}

func (r *Repository) loadRestorableClarificationBundle(
	ctx context.Context,
	tx *sqlx.Tx,
	drv, pendingID string,
) ([]*models.Message, error) {
	pendingIDExpr := dialect.JSONExtract(drv, "m.metadata", "pending_id")
	bundlePendingIDExpr := dialect.JSONExtract(drv, "bundle.metadata", "pending_id")
	sessionResumeExpr := dialect.JSONExtract(drv, "m.metadata", "session_resume")
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	// A pending ID spanning message types, sessions, or turns is malformed. The
	// NOT EXISTS guard intentionally makes the whole bundle ineligible to restore.
	query := fmt.Sprintf(`
		SELECT m.id, m.task_session_id, m.task_id, m.turn_id, m.author_type, m.author_id,
		       m.content, m.requests_input, m.type, m.metadata, m.created_at, m.updated_at
		FROM task_session_messages m
		WHERE %s = ?
		  AND m.type = 'clarification_request'
		  AND %s
		  AND %s
		  AND (m.turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = m.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  ) OR %s IS NOT NULL)
		  AND NOT EXISTS (
			SELECT 1
			FROM task_session_messages bundle
			WHERE %s = ?
			  AND (
				bundle.type != 'clarification_request'
				OR bundle.task_session_id != m.task_session_id
				OR bundle.turn_id != m.turn_id
			  )
		  )
		ORDER BY m.created_at ASC, m.id ASC
	`, pendingIDExpr,
		nonTerminalSessionPredicate("m"),
		clarificationResponseDeliveryPendingPredicate(drv, "m"),
		predicate, orderBy, sessionResumeExpr,
		bundlePendingIDExpr,
	)
	rows, err := tx.QueryxContext(
		ctx,
		r.db.Rebind(query),
		pendingID,
		pendingID,
	)
	if err != nil {
		return nil, fmt.Errorf("load restorable clarification bundle: %w", err)
	}
	defer func() { _ = rows.Close() }()
	messages, _, scanErr := scanMessageRows(rows, 0)
	if scanErr != nil {
		return nil, fmt.Errorf("scan restorable clarification bundle: %w", scanErr)
	}
	return messages, nil
}

func (r *Repository) restoreClarificationMessages(
	ctx context.Context,
	tx *sqlx.Tx,
	drv string,
	messages []*models.Message,
	terminalStatus string,
) error {
	updatedAt := r.nowUTC()
	statusExpr := dialect.JSONExtract(drv, "metadata", "status")
	sessionResumeExpr := dialect.JSONExtract(drv, "metadata", "session_resume")
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	updateQuery := r.db.Rebind(fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = ?, updated_at = ?
		WHERE id = ? AND %s = ?
		  AND %s
		  AND %s
		  AND (turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = task_session_messages.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  ) OR %s IS NOT NULL)
	`,
		statusExpr,
		clarificationResponseDeliveryPendingPredicate(drv, "task_session_messages"),
		nonTerminalSessionPredicate("task_session_messages"),
		predicate, orderBy, sessionResumeExpr,
	))
	restoredMetadataByMessage := make([]map[string]interface{}, len(messages))
	for i, message := range messages {
		restoredMetadata := maps.Clone(message.Metadata)
		restoredMetadata["status"] = clarificationStatusPending
		delete(restoredMetadata, "response")
		delete(restoredMetadata, clarificationResponseDeliveryPendingKey)
		metadataJSON, marshalErr := json.Marshal(restoredMetadata)
		if marshalErr != nil {
			return fmt.Errorf("marshal clarification message %s for restore: %w", message.ID, marshalErr)
		}
		result, updateErr := tx.ExecContext(
			ctx,
			updateQuery,
			string(metadataJSON),
			updatedAt,
			message.ID,
			terminalStatus,
		)
		if updateErr != nil {
			return fmt.Errorf("restore clarification message %s: %w", message.ID, updateErr)
		}
		updatedRows, rowsErr := result.RowsAffected()
		if rowsErr != nil {
			return fmt.Errorf("count restored clarification message %s: %w", message.ID, rowsErr)
		}
		if updatedRows != 1 {
			return fmt.Errorf("clarification message %s lost its terminal claim", message.ID)
		}
		restoredMetadataByMessage[i] = restoredMetadata
	}
	for i, message := range messages {
		message.Metadata = restoredMetadataByMessage[i]
		message.UpdatedAt = updatedAt
	}
	return nil
}

func (r *Repository) claimActiveClarificationBundle(
	ctx context.Context,
	tx *sqlx.Tx,
	drv, pendingID string,
) (int64, error) {
	// A pending ID spanning message types, sessions, or turns is malformed. The
	// NOT EXISTS guard intentionally makes the whole bundle ineligible to claim.
	// Detached rows are intentionally eligible: agent_disconnected means the
	// live waiter is gone, not that the current-turn question was resolved.
	// The responding marker cannot be stranded by a later terminal transition;
	// it is replaced with the requested terminal status before this transaction
	// commits or is rolled back with the transaction.
	claimAt := r.nowUTC()
	claimQuery := clarificationClaimQuery(drv)
	// pendingID is bound once for the outer bundle and once for the malformed-
	// bundle NOT EXISTS guard.
	result, err := tx.ExecContext(ctx, r.db.Rebind(claimQuery), claimAt, pendingID, pendingID)
	if err != nil {
		return 0, fmt.Errorf("claim active clarification bundle: %w", err)
	}
	claimedRows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count claimed clarification rows: %w", err)
	}
	return claimedRows, nil
}

// clarificationClaimQuery builds the shared claim statement for execution and
// the query-plan regression test. Both paths must use the same predicates.
func clarificationClaimQuery(driverName string) string {
	pendingIDExpr := dialect.JSONExtract(driverName, "task_session_messages.metadata", "pending_id")
	statusExpr := dialect.JSONExtract(driverName, "task_session_messages.metadata", "status")
	bundlePendingIDExpr := dialect.JSONExtract(driverName, "bundle.metadata", "pending_id")
	sessionResumeExpr := dialect.JSONExtract(driverName, "task_session_messages.metadata", "session_resume")
	predicate, orderBy := currentTurnAuthority(driverName, "turn_row")
	return fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = %s, updated_at = ?
		WHERE %s = ?
		  AND type = 'clarification_request'
		  AND COALESCE(%s, '') IN ('', 'pending')
		  AND %s
		  AND (turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = task_session_messages.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  ) OR %s IS NOT NULL)
		  AND NOT EXISTS (
			SELECT 1
			FROM task_session_messages bundle
			WHERE %s = ?
			  AND (
				bundle.type != 'clarification_request'
				OR bundle.task_session_id != task_session_messages.task_session_id
				OR bundle.turn_id != task_session_messages.turn_id
			  )
		  )
	`, dialect.JSONSet(driverName, "metadata", "status", clarificationStatusResponding), pendingIDExpr, statusExpr,
		nonTerminalSessionPredicate("task_session_messages"),
		predicate, orderBy, sessionResumeExpr, bundlePendingIDExpr)
}

func (r *Repository) loadClaimedClarificationBundle(
	ctx context.Context,
	tx *sqlx.Tx,
	drv, pendingID string,
) ([]*models.Message, error) {
	claimedStatusExpr := dialect.JSONExtract(drv, "m.metadata", "status")
	sessionResumeExpr := dialect.JSONExtract(drv, "m.metadata", "session_resume")
	predicate, orderBy := currentTurnAuthority(drv, "turn_row")
	rows, err := tx.QueryxContext(ctx, r.db.Rebind(fmt.Sprintf(`
		SELECT m.id, m.task_session_id, m.task_id, m.turn_id, m.author_type, m.author_id,
		       m.content, m.requests_input, m.type, m.metadata, m.created_at, m.updated_at
		FROM task_session_messages m
		WHERE %s = ? AND %s = ?
		  AND (m.turn_id = (
			SELECT turn_row.id
			FROM task_session_turns turn_row
			WHERE turn_row.task_session_id = m.task_session_id
			  AND %s
			ORDER BY %s
			LIMIT 1
		  ) OR %s IS NOT NULL)
		ORDER BY m.created_at ASC, m.id ASC
	`, dialect.JSONExtract(drv, "m.metadata", "pending_id"), claimedStatusExpr,
		predicate, orderBy, sessionResumeExpr)), pendingID, clarificationStatusResponding)
	if err != nil {
		return nil, fmt.Errorf("load claimed clarification bundle: %w", err)
	}
	defer func() { _ = rows.Close() }()
	messages, _, scanErr := scanMessageRows(rows, 0)
	if scanErr != nil {
		return nil, fmt.Errorf("scan claimed clarification bundle: %w", scanErr)
	}
	return messages, nil
}

func (r *Repository) completeClaimedClarificationMessages(
	ctx context.Context,
	tx *sqlx.Tx,
	drv string,
	messages []*models.Message,
	status string,
	responses map[string]interface{},
) error {
	return r.completeClaimedClarificationMessagesWithManifests(ctx, tx, drv, messages, status, responses, nil)
}

func (r *Repository) completeClaimedClarificationMessagesWithManifests(
	ctx context.Context,
	tx *sqlx.Tx,
	drv string,
	messages []*models.Message,
	status string,
	responses map[string]interface{},
	manifests map[string][]models.ClarificationAnswerAttachment,
) error {
	updatedAt := r.nowUTC()
	claimedStatusExpr := dialect.JSONExtract(drv, "metadata", "status")
	updateQuery := r.db.Rebind(fmt.Sprintf(`
		UPDATE task_session_messages
		SET metadata = ?, updated_at = ?
		WHERE id = ? AND %s = ?
	`, claimedStatusExpr))
	completedMetadataByMessage := make([]map[string]interface{}, len(messages))
	for i, message := range messages {
		questionID, _ := message.Metadata["question_id"].(string)
		if questionID == "" {
			return fmt.Errorf("clarification message %s is missing question_id", message.ID)
		}
		completedMetadata := maps.Clone(message.Metadata)
		completedMetadata["status"] = status
		completedMetadata[clarificationResponseDeliveryPendingKey] = true
		manifest := manifests[questionID]
		if manifests != nil {
			if manifest == nil {
				delete(completedMetadata, "attachments")
			} else {
				completedMetadata["attachments"] = manifest
			}
		}
		if status == clarificationStatusAnswered {
			response, ok := responses[questionID]
			if !ok {
				return fmt.Errorf("missing response for clarification question %s", questionID)
			}
			if manifests != nil {
				canonical, canonicalErr := canonicalClarificationResponse(response, questionID, manifest)
				if canonicalErr != nil {
					return canonicalErr
				}
				response = canonical
			}
			completedMetadata["response"] = response
		}
		metadataJSON, marshalErr := json.Marshal(completedMetadata)
		if marshalErr != nil {
			return fmt.Errorf("marshal clarification message %s: %w", message.ID, marshalErr)
		}
		updateResult, updateErr := tx.ExecContext(
			ctx,
			updateQuery,
			string(metadataJSON), updatedAt, message.ID, clarificationStatusResponding,
		)
		if updateErr != nil {
			return fmt.Errorf("complete clarification message %s: %w", message.ID, updateErr)
		}
		updatedRows, rowsErr := updateResult.RowsAffected()
		if rowsErr != nil {
			return fmt.Errorf("count completed clarification message %s: %w", message.ID, rowsErr)
		}
		if updatedRows != 1 {
			return fmt.Errorf("clarification message %s lost its claim", message.ID)
		}
		completedMetadataByMessage[i] = completedMetadata
	}
	for i, message := range messages {
		message.Metadata = completedMetadataByMessage[i]
		message.UpdatedAt = updatedAt
	}
	return nil
}

// persistCriterionApprovalInTx auto-applies an approved
// task_completion_criterion request by marking the named criterion met as an
// attestation, inside the same transaction that claims the bundle.
// revise/reject leave no criteria change. The answering principal (human or
// verified delegate) is the verifier.
func (r *Repository) persistCriterionApprovalInTx(
	ctx context.Context,
	tx *sqlx.Tx,
	messages []*models.Message,
	status string,
	responses map[string]interface{},
	actor clarificationprotocol.AnswerActor,
	delegated *delegation.Decision,
) error {
	if status != clarificationStatusAnswered || len(messages) == 0 {
		return nil
	}
	actorKind, actorID, decisionID := r.approvalActorAttribution(ctx, actor, delegated)
	for _, message := range messages {
		if message == nil || message.Type != "clarification_request" || message.Metadata == nil {
			continue
		}
		rawApproval, ok := message.Metadata["approval"]
		if !ok || rawApproval == nil {
			continue
		}
		subject, criterionID := approvalSubjectAndCriterion(rawApproval)
		if (subject != clarificationprotocol.ApprovalSubjectTaskCompletionCriterion && subject != clarificationprotocol.ApprovalSubjectTaskCompletionCriteriaChange) ||
			(subject == clarificationprotocol.ApprovalSubjectTaskCompletionCriterion && criterionID == "") {
			continue
		}
		questionID, _ := message.Metadata["question_id"].(string)
		resp, hasResp := responses[questionID]
		if !hasResp {
			continue
		}
		decision, _ := extractApprovalResponse(resp)
		if subject == clarificationprotocol.ApprovalSubjectTaskCompletionCriteriaChange {
			if err := r.persistCriteriaChangeApprovalTx(ctx, tx, message.TaskID, rawApproval, resp, decision, actorKind, actorID, decisionID); err != nil {
				return fmt.Errorf("apply completion criteria change approval: %w", err)
			}
			continue
		}
		if decision != "approve" {
			continue
		}
		if err := r.applyAttestationTx(ctx, tx.Tx, message.TaskID, criterionID, actorKind, actorID, "", decisionID, message.ID); err != nil {
			return fmt.Errorf("auto-apply criterion approval: %w", err)
		}
	}
	return nil
}

// approvalActorAttribution resolves the actor kind, actor ID, and decision ID
// a receipt, attestation, or history row must cite. Delegate attribution comes
// only from a decision the transaction just wrote; a human attribution falls
// back to the authenticated identity for legacy callers.
func (r *Repository) approvalActorAttribution(
	ctx context.Context, actor clarificationprotocol.AnswerActor, delegated *delegation.Decision,
) (kind, actorID, decisionID string) {
	if delegated != nil {
		return completionGateActorDelegate, delegated.DelegateProfileID, delegated.ID
	}
	kind = actor.Kind
	if kind == "" || kind == clarificationprotocol.AnswerActorDelegate {
		kind = completionGateActorHuman
	}
	actorID = strings.TrimSpace(actor.UserID)
	if actorID == "" {
		actorID = r.clarificationHumanActor(ctx)
	}
	return kind, actorID, ""
}

// its history in a single transaction; each check has its own failure mode.
//
//nolint:cyclop,funlen // One approval runs several exact-revision checks and appends
func (r *Repository) persistCriteriaChangeApprovalTx(
	ctx context.Context, tx *sqlx.Tx, taskID string, rawApproval, rawResponse interface{},
	decision, actorKind, actorID, decisionID string,
) error {
	if actorKind == completionGateActorHuman {
		identity, ok := authn.IdentityFromContext(ctx)
		// Auth-disabled mode injects the synthetic default-user admin as the
		// local human operator; it is accepted here, matching other human
		// actions such as coordinator override and criteria attestation.
		if !ok || strings.TrimSpace(identity.UserID) == "" {
			return fmt.Errorf("authenticated human identity is required")
		}
		actorID = identity.UserID
	} else if actorKind != completionGateActorDelegate || strings.TrimSpace(decisionID) == "" {
		return fmt.Errorf("authenticated human identity or delegated authority is required")
	}
	data, err := json.Marshal(rawApproval)
	if err != nil {
		return err
	}
	var meta clarificationprotocol.ApprovalMeta
	if err := json.Unmarshal(data, &meta); err != nil || meta.CriteriaChange == nil {
		return fmt.Errorf("criteria change approval metadata is invalid")
	}
	change := meta.CriteriaChange
	current, err := r.readTaskCompletionGateTx(ctx, tx.Tx, taskID, false)
	if err != nil {
		return err
	}
	if decision != clarificationprotocol.ApprovalDecisionApprove {
		feedback := approvalFeedback(rawResponse)
		if feedback == "" {
			return fmt.Errorf("a reason is required")
		}
		if decision == clarificationprotocol.ApprovalDecisionReject {
			details, _ := json.Marshal(map[string]interface{}{
				"old_criteria": change.OldCriteria, "new_criteria": change.ProposedCriteria,
				"expected_revision": change.ExpectedRevision, "current_revision": current.Revision,
				"plan_revision_id": change.PlanRevisionID, "plan_write_version": change.PlanWriteVersion,
				"decision": decision,
			})
			if err := insertCompletionHistoryTx(ctx, tx.Tx, r.db.Rebind, models.TaskCompletionGateHistory{
				ID: uuid.NewString(), TaskID: taskID, WorkspaceID: current.WorkspaceID, Revision: current.Revision,
				Action: "criteria_change_rejected", ActorKind: actorKind, ActorID: actorID,
				DelegationDecisionID: decisionID,
				Reason:               feedback, Details: string(details), CreatedAt: r.nowUTC(),
			}); err != nil {
				return err
			}
		}
		return nil
	}
	if current.Revision != change.ExpectedRevision || current.CurrentPlanWriteVersion != change.PlanWriteVersion {
		return repoerrors.ErrTaskCompletionCriteriaConflict
	}
	approvedCurrentPlan, err := r.hasApprovedTaskPlanRevisionTx(ctx, tx.Tx, taskID, change.PlanRevisionID, change.PlanWriteVersion)
	if err != nil {
		return err
	}
	if !approvedCurrentPlan {
		return repoerrors.ErrTaskCompletionGateBlocked
	}
	// TODO: extract one protocol/model -> scope-only criterion helper; the three conversion loops below are identical.
	proposedOld := make([]models.TaskCompletionCriterion, len(change.OldCriteria))
	for i, item := range change.OldCriteria {
		proposedOld[i] = models.TaskCompletionCriterion{ID: item.ID, Description: item.Description,
			EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: item.EvidenceSubject.Kind, ID: item.EvidenceSubject.ID}}
	}
	oldSnapshot := make([]models.TaskCompletionCriterion, len(current.Criteria))
	for i, item := range current.Criteria {
		oldSnapshot[i] = models.TaskCompletionCriterion{ID: item.ID, Description: item.Description,
			EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: item.EvidenceSubject.Kind, ID: item.EvidenceSubject.ID}}
	}
	oldScope, _ := json.Marshal(oldSnapshot)
	expectedOld, _ := json.Marshal(proposedOld)
	if string(oldScope) != string(expectedOld) {
		return repoerrors.ErrTaskCompletionCriteriaConflict
	}
	proposed := make([]models.TaskCompletionCriterion, len(change.ProposedCriteria))
	for i, item := range change.ProposedCriteria {
		proposed[i] = models.TaskCompletionCriterion{ID: item.ID, Description: item.Description,
			EvidenceSubject: models.TaskCompletionEvidenceSubject{Kind: item.EvidenceSubject.Kind, ID: item.EvidenceSubject.ID}}
	}
	feedback := approvalFeedback(rawResponse)
	if strings.TrimSpace(feedback) == "" {
		return fmt.Errorf("a reason is required")
	}
	details, _ := json.Marshal(map[string]interface{}{
		"old_criteria": proposedOld, "new_criteria": proposed,
		"expected_revision": change.ExpectedRevision, "current_revision": current.Revision,
		"plan_revision_id": change.PlanRevisionID, "plan_write_version": change.PlanWriteVersion,
		"decision": decision,
	})
	gateChange := models.TaskCompletionCriteriaChange{
		TaskID: taskID, WorkspaceID: current.WorkspaceID, ExpectedRevision: change.ExpectedRevision,
		ReplacementIntent: true, PlanRevisionID: change.PlanRevisionID, PlanWriteVersion: change.PlanWriteVersion,
		Criteria: proposed, ActorKind: actorKind, ActorID: actorID,
		DelegationDecisionID: decisionID, HistoryDetails: string(details),
	}
	// Only a human answer carries human confirmation. A delegated answer must
	// be rejected exactly like an agent when the change weakens or removes
	// unmet criteria, so it never supplies the fields the human guard checks.
	if actorKind == completionGateActorHuman {
		gateChange.HumanConfirmationRevision = change.ExpectedRevision
		gateChange.HumanConfirmationReason = feedback
	}
	if _, _, err := r.setTaskCompletionCriteriaTx(ctx, tx.Tx, gateChange, false); err != nil {
		return err
	}
	return nil
}

func approvalFeedback(response interface{}) string {
	data, err := json.Marshal(response)
	if err != nil {
		return ""
	}
	var payload map[string]interface{}
	if json.Unmarshal(data, &payload) != nil {
		return ""
	}
	if value, ok := payload["custom_text"].(string); ok {
		return strings.TrimSpace(value)
	}
	if answer, ok := payload["answer"].(map[string]interface{}); ok {
		if value, ok := answer["custom_text"].(string); ok {
			return strings.TrimSpace(value)
		}
	}
	if approval, ok := payload["approval"].(map[string]interface{}); ok {
		if value, ok := approval["feedback"].(string); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// clarificationHumanActor resolves the answering human identity from the
// request context, falling back to a synthetic human id when none is present.
func (r *Repository) clarificationHumanActor(ctx context.Context) string {
	if identity, ok := authn.IdentityFromContext(ctx); ok && identity.UserID != "" {
		return identity.UserID
	}
	return "human"
}

// approvalSubjectAndCriterion reads subject and criterion_id from a serialized
// approval metadata value.
func approvalSubjectAndCriterion(raw interface{}) (subject, criterionID string) {
	switch a := raw.(type) {
	case map[string]interface{}:
		subject, _ = a["subject"].(string)
		criterionID, _ = a["criterion_id"].(string)
	default:
		data, err := json.Marshal(raw)
		if err == nil {
			var m map[string]interface{}
			if err := json.Unmarshal(data, &m); err == nil {
				subject, _ = m["subject"].(string)
				criterionID, _ = m["criterion_id"].(string)
			}
		}
	}
	return subject, criterionID
}

//nolint:cyclop,funlen,gocognit // The transaction persists one receipt per winning approval answer in a single pass.
func (r *Repository) persistPlanApprovalReceiptsInTx(
	ctx context.Context,
	tx *sqlx.Tx,
	drv string,
	messages []*models.Message,
	status string,
	responses map[string]interface{},
	actor clarificationprotocol.AnswerActor,
	delegated *delegation.Decision,
) error {
	if status != clarificationStatusAnswered || len(messages) == 0 {
		return nil
	}
	actorKind, actorUserID, decisionID := r.approvalActorAttribution(ctx, actor, delegated)
	now := r.nowUTC()
	for _, message := range messages {
		if message == nil || message.Type != "clarification_request" || message.Metadata == nil {
			continue
		}
		rawApproval, ok := message.Metadata["approval"]
		if !ok || rawApproval == nil {
			continue
		}
		var subject, versionAtRequest, planRevisionID string
		switch a := rawApproval.(type) {
		case map[string]interface{}:
			subject, _ = a["subject"].(string)
			versionAtRequest, _ = a["version_at_request"].(string)
			planRevisionID, _ = a["plan_revision_id"].(string)
		default:
			data, err := json.Marshal(rawApproval)
			if err == nil {
				var m map[string]interface{}
				if err := json.Unmarshal(data, &m); err == nil {
					subject, _ = m["subject"].(string)
					versionAtRequest, _ = m["version_at_request"].(string)
					planRevisionID, _ = m["plan_revision_id"].(string)
				}
			}
		}
		if subject != "task_plan" || versionAtRequest == "" {
			continue
		}
		questionID, _ := message.Metadata["question_id"].(string)
		resp, hasResp := responses[questionID]
		if !hasResp {
			continue
		}
		decision, subjectEdited := extractApprovalResponse(resp)
		if decision != "approve" || subjectEdited {
			continue
		}
		if planRevisionID == "" {
			_ = tx.QueryRowContext(ctx, r.db.Rebind(`
				SELECT id FROM task_plan_revisions
				WHERE task_id = ? AND write_version = ?
				ORDER BY revision_number DESC LIMIT 1
			`), message.TaskID, versionAtRequest).Scan(&planRevisionID)
		}
		if planRevisionID == "" {
			continue
		}
		var planWriteVersion string
		err := tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plans WHERE task_id = ?
		`), message.TaskID).Scan(&planWriteVersion)
		if err != nil || planWriteVersion != versionAtRequest {
			continue
		}
		var revWriteVersion string
		err = tx.QueryRowContext(ctx, r.db.Rebind(`
			SELECT write_version FROM task_plan_revisions WHERE id = ? AND task_id = ?
		`), planRevisionID, message.TaskID).Scan(&revWriteVersion)
		if err != nil || revWriteVersion != versionAtRequest {
			continue
		}
		receiptID := message.ID
		if receiptID == "" {
			receiptID = uuid.NewString()
		}
		_, err = tx.ExecContext(ctx, r.db.Rebind(`
			INSERT INTO task_plan_approval_receipts
				(id, task_id, plan_revision_id, write_version, decision, subject_edited,
				 actor_kind, actor_user_id, delegation_decision_id, created_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?)
			ON CONFLICT(id) DO NOTHING
		`), receiptID, message.TaskID, planRevisionID, versionAtRequest, decision,
			actorKind, actorUserID, decisionID, now)
		if err != nil {
			return fmt.Errorf("persist plan approval receipt: %w", err)
		}
	}
	return nil
}

func extractApprovalResponse(resp interface{}) (decision string, subjectEdited bool) {
	if resp == nil {
		return "", false
	}
	switch v := resp.(type) {
	case map[string]interface{}:
		if appr, ok := v["approval"].(map[string]interface{}); ok {
			if d, ok := appr["decision"].(string); ok {
				decision = d
			}
			if se, ok := appr["subject_edited"].(bool); ok {
				subjectEdited = se
			}
		}
		if decision == "" {
			if sel, ok := v["selected_options"].([]string); ok && len(sel) > 0 {
				decision = sel[0]
			} else if sel, ok := v["selected_options"].([]interface{}); ok && len(sel) > 0 {
				if d, ok := sel[0].(string); ok {
					decision = d
				}
			}
		}
	default:
		data, err := json.Marshal(resp)
		if err == nil {
			var m map[string]interface{}
			if err := json.Unmarshal(data, &m); err == nil {
				return extractApprovalResponse(m)
			}
		}
	}
	return decision, subjectEdited
}

// canonicalClarificationResponse rewrites one stored answer so its attachment
// descriptors exactly match the canonical registry set adopted above.
func canonicalClarificationResponse(
	response interface{},
	questionID string,
	manifest []models.ClarificationAnswerAttachment,
) (interface{}, error) {
	raw, err := json.Marshal(response)
	if err != nil {
		return nil, fmt.Errorf("marshal clarification response for %s: %w", questionID, err)
	}
	canonical := map[string]interface{}{}
	if err := json.Unmarshal(raw, &canonical); err != nil {
		return nil, fmt.Errorf("decode clarification response for %s: %w", questionID, err)
	}
	canonical["question_id"] = questionID
	if len(manifest) == 0 {
		delete(canonical, "attachments")
	} else {
		canonical["attachments"] = manifest
	}
	return canonical, nil
}
