package sqlite

// ensureDelegationSchema creates the delegated-approval ledger and the
// provenance columns its decisions cite. Everything here is additive and
// idempotent, runs from runMigrations (never only from CREATE TABLE in schema
// init), and stays dialect-neutral for PostgreSQL.
//
// Columns that existed before delegated approval keep working: receipts and
// evidence default to actor_kind "human" and an empty decision id, which is
// truthful for every historical row.
func (r *Repository) ensureDelegationSchema() {
	_ = r.migrate.Apply("delegation_grants.table", `
		CREATE TABLE IF NOT EXISTS delegation_grants (
			id TEXT PRIMARY KEY,
			delegator_user_id TEXT NOT NULL,
			delegator_kind TEXT NOT NULL DEFAULT 'user',
			workspace_id TEXT NOT NULL,
			delegate_profile_id TEXT NOT NULL,
			delegate_task_id TEXT NOT NULL DEFAULT '',
			subjects TEXT NOT NULL,
			mode TEXT NOT NULL,
			policy TEXT NOT NULL,
			policy_version TEXT NOT NULL,
			expires_at TIMESTAMP NOT NULL,
			created_at TIMESTAMP NOT NULL,
			revoked_at TIMESTAMP,
			revoked_by TEXT NOT NULL DEFAULT '',
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
		)`)
	_ = r.migrate.Apply("delegation_grants.workspace_lookup", `
		CREATE INDEX IF NOT EXISTS idx_delegation_grants_workspace
			ON delegation_grants(workspace_id, delegate_profile_id, created_at)`)
	_ = r.migrate.Apply("delegation_decisions.table", `
		CREATE TABLE IF NOT EXISTS delegation_decisions (
			id TEXT PRIMARY KEY,
			grant_id TEXT NOT NULL,
			delegator_user_id TEXT NOT NULL,
			delegator_kind TEXT NOT NULL DEFAULT 'user',
			workspace_id TEXT NOT NULL,
			delegate_profile_id TEXT NOT NULL,
			delegate_session_id TEXT NOT NULL,
			delegate_task_id TEXT NOT NULL,
			subject_kind TEXT NOT NULL,
			subject_id TEXT NOT NULL,
			subject_revision TEXT NOT NULL DEFAULT '',
			decision TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			policy_version TEXT NOT NULL,
			grant_expires_at TIMESTAMP NOT NULL,
			mode TEXT NOT NULL,
			outcome TEXT NOT NULL,
			pending_id TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL,
			FOREIGN KEY (grant_id) REFERENCES delegation_grants(id) ON DELETE CASCADE,
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
		)`)
	_ = r.migrate.Apply("delegation_decisions.grant_lookup", `
		CREATE INDEX IF NOT EXISTS idx_delegation_decisions_grant
			ON delegation_decisions(grant_id, created_at)`)
	_ = r.migrate.Apply("delegation_decisions.workspace_lookup", `
		CREATE INDEX IF NOT EXISTS idx_delegation_decisions_workspace
			ON delegation_decisions(workspace_id, created_at)`)
	_ = r.migrate.Apply("delegation_decisions.pending_lookup", `
		CREATE INDEX IF NOT EXISTS idx_delegation_decisions_pending
			ON delegation_decisions(pending_id)`)
	_ = r.migrate.Apply("delegation_decision_reversals.table", `
		CREATE TABLE IF NOT EXISTS delegation_decision_reversals (
			decision_id TEXT PRIMARY KEY,
			reversed_by TEXT NOT NULL,
			reason TEXT NOT NULL,
			created_at TIMESTAMP NOT NULL,
			FOREIGN KEY (decision_id) REFERENCES delegation_decisions(id) ON DELETE CASCADE
		)`)

	_ = r.migrate.Apply("task_plan_revisions.author_session_id", `ALTER TABLE task_plan_revisions ADD COLUMN author_session_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_plan_revisions.author_profile_id", `ALTER TABLE task_plan_revisions ADD COLUMN author_profile_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_plan_approval_receipts.actor_kind", `ALTER TABLE task_plan_approval_receipts ADD COLUMN actor_kind TEXT NOT NULL DEFAULT 'human'`)
	_ = r.migrate.Apply("task_plan_approval_receipts.actor_user_id", `ALTER TABLE task_plan_approval_receipts ADD COLUMN actor_user_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_plan_approval_receipts.delegation_decision_id", `ALTER TABLE task_plan_approval_receipts ADD COLUMN delegation_decision_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_completion_sets.delegation_decision_id", `ALTER TABLE task_completion_sets ADD COLUMN delegation_decision_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_completion_criteria.delegation_decision_id", `ALTER TABLE task_completion_criteria ADD COLUMN delegation_decision_id TEXT NOT NULL DEFAULT ''`)
	_ = r.migrate.Apply("task_completion_gate_history.delegation_decision_id", `ALTER TABLE task_completion_gate_history ADD COLUMN delegation_decision_id TEXT NOT NULL DEFAULT ''`)
}
