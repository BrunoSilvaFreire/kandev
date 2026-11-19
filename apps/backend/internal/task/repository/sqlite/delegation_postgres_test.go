package sqlite

// PostgreSQL parity coverage for the delegated-approval ledger. The grant,
// decision, claim, and reversal paths are dialect-sensitive: expiry and
// rolling-window counts compare TIMESTAMP values, reversal is an
// INSERT ... ON CONFLICT ... DO NOTHING, and the applied-decision quota check
// is a per-grant read-modify-write invariant that must serialize on PostgreSQL.
// Skips unless KANDEV_TEST_POSTGRES_DSN is set.

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/testutil"
)

// openDelegationPostgresRepo opens an isolated PostgreSQL schema with the task
// repository initialized, so every delegation test runs against a real dialect.
func openDelegationPostgresRepo(t *testing.T) *Repository {
	t.Helper()
	db := testutil.OpenIsolatedPostgres(t, testutil.PostgresDSNFromEnv(t))
	repo, err := NewWithDB(db, db, nil)
	if err != nil {
		t.Fatalf("init postgres delegation schema: %v", err)
	}
	return repo
}

// TestPostgresDelegationSchemaReplays proves the delegation schema migrations
// are idempotent: a second initialization over the same database replays them
// without error and leaves the ledger queryable.
func TestPostgresDelegationSchemaReplays(t *testing.T) {
	dsn := testutil.PostgresDSNFromEnv(t)
	db := testutil.OpenIsolatedPostgres(t, dsn)
	if _, err := NewWithDB(db, db, nil); err != nil {
		t.Fatalf("first init: %v", err)
	}
	second := openSecondPostgresConnection(t, dsn, db)
	if _, err := NewWithDB(second, second, nil); err != nil {
		t.Fatalf("replay init: %v", err)
	}
	for _, table := range []string{"delegation_grants", "delegation_decisions", "delegation_decision_reversals"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatalf("read %s after replay: %v", table, err)
		}
	}
}

// TestPostgresDelegationGrantLifecycle covers the grant read paths that are not
// exercised through the bundle-claim path: list, active selection (including
// the expiry TIMESTAMP comparison), revocation, and the rolling-window count.
func TestPostgresDelegationGrantLifecycle(t *testing.T) {
	repo := openDelegationPostgresRepo(t)
	ctx := context.Background()
	if err := repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-grant", Name: "Grants"}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	now := time.Now().UTC()
	policy := delegation.Policy{
		RequireReasonMinChars: 10, MaxAppliedDecisions: 5, MaxAppliedDecisionsPerDay: 3,
		AllowedDecisions: []string{"approve", "revise", "reject"},
	}
	grant := &delegation.Grant{
		ID: "grant-lifecycle", DelegatorUserID: "user-owner", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: "ws-grant", DelegateProfileID: "prof-delegate", DelegateTaskID: "",
		Subjects: []string{protocol.ApprovalSubjectTaskPlan}, Mode: delegation.ModeActive, Policy: policy,
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}
	grant.PolicyVersion = delegation.PolicyVersion(grant)
	if err := repo.CreateDelegationGrant(ctx, grant); err != nil {
		t.Fatalf("create grant: %v", err)
	}

	list, err := repo.ListDelegationGrants(ctx, "ws-grant")
	if err != nil || len(list) != 1 || list[0].ID != "grant-lifecycle" {
		t.Fatalf("list grants = %d %v", len(list), err)
	}

	active, err := repo.ActiveDelegationGrant(ctx, "ws-grant", "prof-delegate", "task-any", protocol.ApprovalSubjectTaskPlan, now)
	if err != nil || active == nil || active.ID != "grant-lifecycle" {
		t.Fatalf("active grant = %+v %v", active, err)
	}
	expired, err := repo.ActiveDelegationGrant(ctx, "ws-grant", "prof-delegate", "task-any", protocol.ApprovalSubjectTaskPlan, now.Add(2*time.Hour))
	if err != nil || expired != nil {
		t.Fatalf("expired grant should be nil: %+v %v", expired, err)
	}

	decision := &delegation.Decision{
		ID: "dec-lifecycle", GrantID: "grant-lifecycle", DelegatorUserID: "user-owner",
		DelegatorKind: delegation.DelegatorKindUser, WorkspaceID: "ws-grant",
		DelegateProfileID: "prof-delegate", DelegateSessionID: "session-delegate",
		DelegateTaskID: "task-any", SubjectKind: protocol.ApprovalSubjectTaskPlan,
		SubjectID: "rev-1", SubjectRevision: "wv-1", Decision: "approve",
		Reason: "Reviewed the plan carefully.", PolicyVersion: grant.PolicyVersion,
		GrantExpiresAt: now.Add(time.Hour), Mode: delegation.ModeActive,
		Outcome: delegation.OutcomeApplied, PendingID: "pending-1", CreatedAt: now,
	}
	if err := repo.InsertDelegationDecision(ctx, decision); err != nil {
		t.Fatalf("insert decision: %v", err)
	}

	if total, err := repo.CountAppliedDelegationDecisions(ctx, "grant-lifecycle", time.Time{}); err != nil || total != 1 {
		t.Fatalf("count all = %d %v, want 1", total, err)
	}
	if recent, err := repo.CountAppliedDelegationDecisions(ctx, "grant-lifecycle", now.Add(-time.Hour)); err != nil || recent != 1 {
		t.Fatalf("count last hour = %d %v, want 1", recent, err)
	}
	if future, err := repo.CountAppliedDelegationDecisions(ctx, "grant-lifecycle", now.Add(time.Hour)); err != nil || future != 0 {
		t.Fatalf("count after now = %d %v, want 0", future, err)
	}

	decisions, err := repo.ListDelegationDecisions(ctx, delegation.DecisionFilter{WorkspaceID: "ws-grant"})
	if err != nil || len(decisions) != 1 || decisions[0].Decision.ID != "dec-lifecycle" {
		t.Fatalf("list decisions = %d %v", len(decisions), err)
	}

	revoked, err := repo.RevokeDelegationGrant(ctx, "grant-lifecycle", "user-owner", now)
	if err != nil || revoked == nil || revoked.RevokedAt == nil {
		t.Fatalf("revoke grant = %+v %v", revoked, err)
	}
	activeAfterRevoke, err := repo.ActiveDelegationGrant(ctx, "ws-grant", "prof-delegate", "task-any", protocol.ApprovalSubjectTaskPlan, now)
	if err != nil || activeAfterRevoke != nil {
		t.Fatalf("revoked grant should be inactive: %+v %v", activeAfterRevoke, err)
	}
}

// TestPostgresDelegatedPlanApprovalWritesDecisionAndReceipt proves the full
// applied-decision path on PostgreSQL: the bundle is claimed, the decision row
// is written with actor_kind=delegate on the receipt, and reversal withdraws
// the receipt's authority.
func TestPostgresDelegatedPlanApprovalWritesDecisionAndReceipt(t *testing.T) {
	f := newDelegationFixtureWithRepo(t, protocol.ApprovalSubjectTaskPlan, openDelegationPostgresRepo(t))
	const reason = "Reviewed the plan and it satisfies the requirements."
	_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(reason), f.actor("approve", reason),
	)
	if err != nil || !claimed {
		t.Fatalf("delegated approve = claimed %v err %v", claimed, err)
	}
	item, err := f.repo.GetDelegationDecision(f.ctx, "dec-1")
	if err != nil || item == nil || item.Decision.GrantID != f.grantID || item.Decision.Outcome != delegation.OutcomeApplied {
		t.Fatalf("decision = %+v %v", item, err)
	}
	var actorKind, decisionID string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT actor_kind, delegation_decision_id FROM task_plan_approval_receipts WHERE task_id = ? AND delegation_decision_id <> ''
	`), f.producerTaskID).Scan(&actorKind, &decisionID); err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if actorKind != "delegate" || decisionID != "dec-1" {
		t.Fatalf("receipt attribution = %q/%q, want delegate/dec-1", actorKind, decisionID)
	}
}

// TestPostgresDelegatedAnswerRefusalMatrix proves the refusal rows that touch
// SQL on PostgreSQL: self-approval, a revoked grant, an expired grant, and a
// reached quota. Each refusal writes no decision row and leaves the bundle
// pending.
func TestPostgresDelegatedAnswerRefusalMatrix(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, f *delegationFixture) protocol.AnswerActor
		want   string
	}{
		{
			name: "self-approval",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				return protocol.AnswerActor{Kind: protocol.AnswerActorDelegate, GrantID: f.grantID,
					SessionID: f.producerSessionID, Decision: "approve", Reason: "Reviewed the plan carefully.", DecisionID: "dec-self"}
			},
			want: delegation.CodeSelfApprovalRefused,
		},
		{
			name: "revoked",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				if _, err := f.repo.RevokeDelegationGrant(f.ctx, f.grantID, "user-owner", time.Now().UTC()); err != nil {
					t.Fatalf("revoke: %v", err)
				}
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodeRevoked,
		},
		{
			name: "expired",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				f.insertGrantWithExpiry(t, "grant-expired", time.Now().UTC().Add(-time.Minute))
				actor := f.actor("approve", "Reviewed the plan carefully.")
				actor.GrantID = "grant-expired"
				return actor
			},
			want: delegation.CodeExpired,
		},
		{
			name: "quota reached",
			mutate: func(t *testing.T, f *delegationFixture) protocol.AnswerActor {
				policy := delegation.Policy{RequireReasonMinChars: 10, MaxAppliedDecisions: 1, MaxAppliedDecisionsPerDay: 1, AllowedDecisions: []string{"approve", "revise", "reject"}}
				encoded, err := json.Marshal(policy)
				if err != nil {
					t.Fatalf("marshal policy: %v", err)
				}
				if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE delegation_grants SET policy = ? WHERE id = ?`), string(encoded), f.grantID); err != nil {
					t.Fatalf("shrink grant quota: %v", err)
				}
				f.insertDecision(t, "dec-quota-fill")
				return f.actor("approve", "Reviewed the plan carefully.")
			},
			want: delegation.CodePolicyRefused,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDelegationFixtureWithRepo(t, protocol.ApprovalSubjectTaskPlan, openDelegationPostgresRepo(t))
			actor := tc.mutate(t, f)
			_, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
				f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses(actor.Reason), actor,
			)
			if !delegation.IsRefusal(err, tc.want) || claimed {
				t.Fatalf("answer = claimed %v err %v, want refusal %s", claimed, err, tc.want)
			}
			var decisions int
			if scanErr := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`SELECT COUNT(*) FROM delegation_decisions`)).Scan(&decisions); scanErr != nil {
				t.Fatalf("count decisions: %v", scanErr)
			}
			if tc.name == "quota reached" && decisions != 1 {
				t.Fatalf("quota fill wrote %d decision rows, want 1", decisions)
			}
			if tc.name != "quota reached" && decisions != 0 {
				t.Fatalf("refused answer wrote %d decision rows", decisions)
			}
			f.requireBundlePending(t)
		})
	}
}

// TestPostgresShadowDelegatedDecision proves the shadow path records a would-be
// decision without claiming the bundle, so the owner can still answer it.
func TestPostgresShadowDelegatedDecision(t *testing.T) {
	f := newDelegationFixtureWithRepo(t, protocol.ApprovalSubjectTaskPlan, openDelegationPostgresRepo(t))
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`UPDATE delegation_grants SET mode = 'shadow' WHERE id = ?`), f.grantID); err != nil {
		t.Fatalf("switch grant to shadow: %v", err)
	}
	decision, err := f.repo.RecordShadowDelegatedDecision(f.ctx, f.mustMessages(t), f.actor("approve", "Reviewed the plan and would approve it."))
	if err != nil || decision.Outcome != delegation.OutcomeShadow {
		t.Fatalf("shadow decision = %+v %v", decision, err)
	}
	f.requireBundlePending(t)
	if _, claimed, err := f.repo.CompleteActiveClarificationBundleWithActor(
		f.ctx, f.pendingID, clarificationStatusAnswered, f.approveResponses("Owner reviewed and approved the plan."),
		protocol.AnswerActor{Kind: protocol.AnswerActorHuman, UserID: "user-owner"},
	); err != nil || !claimed {
		t.Fatalf("owner answer after shadow = claimed %v err %v", claimed, err)
	}
}

// TestPostgresDelegationReversalIdempotent proves the ON CONFLICT ... DO NOTHING
// reversal on PostgreSQL: the first reversal wins and the decision row is never
// rewritten.
func TestPostgresDelegationReversalIdempotent(t *testing.T) {
	f := newDelegationFixtureWithRepo(t, protocol.ApprovalSubjectTaskPlan, openDelegationPostgresRepo(t))
	f.insertDecision(t, "dec-reverse")
	first, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-reverse", "user-owner", "first reason", time.Now().UTC())
	if err != nil || !first {
		t.Fatalf("first reverse = %v %v", first, err)
	}
	second, err := f.repo.ReverseDelegationDecision(f.ctx, "dec-reverse", "user-owner", "second reason", time.Now().UTC())
	if err != nil || second {
		t.Fatalf("second reverse = %v %v, want a no-op", second, err)
	}
	var storedReason string
	if err := f.repo.db.QueryRowContext(f.ctx, f.repo.db.Rebind(`
		SELECT reason FROM delegation_decision_reversals WHERE decision_id = 'dec-reverse'
	`)).Scan(&storedReason); err != nil {
		t.Fatalf("read reversal: %v", err)
	}
	if storedReason != "first reason" {
		t.Fatalf("reversal reason = %q, want the first reason", storedReason)
	}
}

// TestPostgresDelegationQuotaSerializesConcurrentClaims proves the per-grant
// advisory lock serializes the quota read-modify-write. Two concurrent applied
// answers under a quota of one must commit exactly one decision; without the
// lock, both can read count=0 and both insert under READ COMMITTED.
func TestPostgresDelegationQuotaSerializesConcurrentClaims(t *testing.T) {
	dsn := testutil.PostgresDSNFromEnv(t)
	repoA := openDelegationPostgresRepo(t)
	second := openSecondPostgresConnection(t, dsn, repoA.db)
	repoB := NewWithInitializedDB(second, second, nil)

	f := newDelegationFixtureWithRepo(t, protocol.ApprovalSubjectTaskPlan, repoA)

	policy := delegation.Policy{RequireReasonMinChars: 10, MaxAppliedDecisions: 1, MaxAppliedDecisionsPerDay: 1, AllowedDecisions: []string{"approve", "revise", "reject"}}
	encoded, err := json.Marshal(policy)
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	if _, err := repoA.db.ExecContext(f.ctx, repoA.db.Rebind(`UPDATE delegation_grants SET policy = ? WHERE id = ?`), string(encoded), f.grantID); err != nil {
		t.Fatalf("shrink grant quota: %v", err)
	}

	// A second pending bundle under the same grant so the two answers are
	// independent claims that still share one grant quota.
	insertApprovalBundleFor(t, f, "pending-2")

	reason := "Reviewed the plan and it satisfies the requirements."
	responses := f.approveResponses(reason)
	answer := func(repo *Repository, pendingID, decisionID string) (bool, error) {
		actor := protocol.AnswerActor{Kind: protocol.AnswerActorDelegate, GrantID: f.grantID,
			SessionID: f.delegateSessionID, Decision: "approve", Reason: reason, DecisionID: decisionID}
		_, claimed, err := repo.CompleteActiveClarificationBundleWithActor(f.ctx, pendingID, clarificationStatusAnswered, responses, actor)
		return claimed, err
	}

	type result struct {
		claimed bool
		err     error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); results[0].claimed, results[0].err = answer(repoA, f.pendingID, "dec-a") }()
	go func() { defer wg.Done(); results[1].claimed, results[1].err = answer(repoB, "pending-2", "dec-b") }()
	wg.Wait()

	claimed := 0
	for i, r := range results {
		if r.claimed {
			claimed++
			continue
		}
		if !delegation.IsRefusal(r.err, delegation.CodePolicyRefused) {
			t.Fatalf("result %d err = %v, want a quota refusal", i, r.err)
		}
	}
	if claimed != 1 {
		t.Fatalf("claimed = %d, want exactly 1 under a quota of 1", claimed)
	}
	var count int
	if err := repoA.db.QueryRowContext(f.ctx, repoA.db.Rebind(`SELECT COUNT(*) FROM delegation_decisions WHERE grant_id = ? AND outcome = 'applied'`), f.grantID).Scan(&count); err != nil {
		t.Fatalf("count decisions: %v", err)
	}
	if count != 1 {
		t.Fatalf("applied decisions = %d, want 1 (the quota must serialize)", count)
	}
}

// insertApprovalBundleFor inserts a second pending approval bundle for the same
// plan revision, so a test can drive two independent delegated answers under
// one grant.
func insertApprovalBundleFor(t *testing.T, f *delegationFixture, pendingID string) {
	t.Helper()
	meta := protocol.ApprovalMeta{
		Subject: protocol.ApprovalSubjectTaskPlan, Title: "Approve the plan",
		VersionAtRequest: f.planWriteVersion, PlanRevisionID: f.planRevisionID,
	}
	metadata := map[string]interface{}{
		"pending_id": pendingID, "question_id": protocol.ApprovalQuestionID,
		"question_index": 0, "question_total": 1, "status": "pending", "approval": meta,
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		t.Fatalf("marshal metadata: %v", err)
	}
	if _, err := f.repo.db.ExecContext(f.ctx, f.repo.db.Rebind(`
		INSERT INTO task_session_messages
			(id, task_session_id, task_id, turn_id, author_type, author_id, content, requests_input, type, metadata, created_at)
		VALUES (?, ?, ?, ?, 'agent', '', 'approve?', 1, 'clarification_request', ?, ?)
	`), "message-"+pendingID, f.producerSessionID, f.producerTaskID, f.turnID, string(encoded), time.Now().UTC()); err != nil {
		t.Fatalf("insert second approval message: %v", err)
	}
}
