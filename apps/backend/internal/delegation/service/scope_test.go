// @doc-scout owner="delegation/service" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/db"
	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/events/bus"
	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/task/models"
	sqlite "github.com/kandev/kandev/internal/task/repository/sqlite"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	"github.com/stretchr/testify/require"
)

type scopeFakeRepo struct {
	// Embedding the interface keeps the fake focused on the two methods this
	// query uses; any other call is a test bug that panics immediately.
	Repository
	grant  *delegation.Grant
	err    error
	events []*models.ConductEvent
}

func (r *scopeFakeRepo) ActiveDelegationGrant(context.Context, string, string, string, string, time.Time) (*delegation.Grant, error) {
	return r.grant, r.err
}

func (r *scopeFakeRepo) AppendConductEvent(_ context.Context, event *models.ConductEvent) error {
	r.events = append(r.events, event)
	return nil
}

func scopeService(repo *scopeFakeRepo) *Service { return &Service{repo: repo} }

// @covers AC4
func TestCheckDelegationScopeAllowsActiveInScopeGrant(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC()
	repo := &scopeFakeRepo{grant: &delegation.Grant{
		ID: "g_x", Mode: delegation.ModeActive, Subjects: []string{"task_plan"}, ExpiresAt: expires,
	}}
	result, err := scopeService(repo).CheckDelegationScope(context.Background(), CheckDelegationScopeRequest{
		ActorKind: "producer", ActorID: "prof_p", Subject: "task_plan", Action: "approve",
		TaskID: "T", WorkspaceID: "ws-1",
	})
	if err != nil {
		t.Fatalf("check scope: %v", err)
	}
	if !result.Allowed || result.GrantID != "g_x" || !result.ExpiresAt.Equal(expires) || len(result.Scope) != 1 {
		t.Fatalf("result = %+v, want the active grant", result)
	}
	if len(repo.events) != 0 {
		t.Fatalf("allowed check recorded %d conduct events", len(repo.events))
	}
}

// @covers AC4
func TestCheckDelegationScopeDeniesClosedCases(t *testing.T) {
	cases := []struct {
		name string
		req  CheckDelegationScopeRequest
		repo *scopeFakeRepo
	}{
		{name: "expired or missing grant", repo: &scopeFakeRepo{},
			req: CheckDelegationScopeRequest{ActorKind: "producer", ActorID: "p", Subject: "task_plan", Action: "approve", TaskID: "T", WorkspaceID: "ws"}},
		{name: "ledger read failure", repo: &scopeFakeRepo{err: errors.New("boom")},
			req: CheckDelegationScopeRequest{ActorKind: "producer", ActorID: "p", Subject: "task_plan", Action: "approve", TaskID: "T", WorkspaceID: "ws"}},
		{name: "unknown actor kind", repo: &scopeFakeRepo{grant: &delegation.Grant{ID: "g"}},
			req: CheckDelegationScopeRequest{ActorKind: "robot", ActorID: "p", Subject: "task_plan", Action: "approve", TaskID: "T", WorkspaceID: "ws"}},
		{name: "human-only grant action", repo: &scopeFakeRepo{grant: &delegation.Grant{ID: "g"}},
			req: CheckDelegationScopeRequest{ActorKind: "producer", ActorID: "p", Subject: "task_plan", Action: "grant", TaskID: "T", WorkspaceID: "ws"}},
		{name: "unknown subject", repo: &scopeFakeRepo{grant: &delegation.Grant{ID: "g"}},
			req: CheckDelegationScopeRequest{ActorKind: "producer", ActorID: "p", Subject: "session_resume", Action: "approve", TaskID: "T", WorkspaceID: "ws"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := scopeService(tc.repo).CheckDelegationScope(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("denied check returned an error: %v", err)
			}
			if result.Allowed {
				t.Fatalf("result = %+v, want denied", result)
			}
			if len(tc.repo.events) != 1 || tc.repo.events[0].Kind != models.ConductKindDelegationScopeDenied {
				t.Fatalf("conduct events = %+v, want one scope denial", tc.repo.events)
			}
		})
	}
}

// @covers AC4
func TestCheckDelegationScopeWithSQLiteGrantModesAndExpiry(t *testing.T) {
	log := logger.Default()
	conn, err := db.OpenSQLite(filepath.Join(t.TempDir(), "delegation-scope.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database := sqlx.NewDb(conn, "sqlite3")
	t.Cleanup(func() { _ = database.Close() })
	repo, err := sqlite.NewWithDB(database, database, log)
	if err != nil {
		t.Fatalf("sqlite repo: %v", err)
	}

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	if err := repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-scope", Name: "Scope WS", OwnerID: "owner-1"}); err != nil {
		t.Fatalf("workspace: %v", err)
	}
	if err := repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-scope", WorkspaceID: "ws-scope", Name: "Scope WF"}); err != nil {
		t.Fatalf("workflow: %v", err)
	}
	for _, id := range []string{"task-target", "task-other"} {
		if err := repo.CreateTask(ctx, &models.Task{
			ID: id, WorkspaceID: "ws-scope", WorkflowID: "wf-scope", Title: id,
			State: v1.TaskStateInProgress, Priority: "medium", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("task %s: %v", id, err)
		}
	}

	svc := New(repo, nil, nil, repo, func() bool { return true }, log)
	svc.now = func() time.Time { return now }

	// 1. Shadow grant only -> CheckDelegationScope MUST deny and record conduct event.
	shadowGrant := &delegation.Grant{
		ID: "grant-shadow", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-scope", DelegateProfileID: "prof-producer",
		Subjects: []string{"task_plan"}, Mode: delegation.ModeShadow,
		Policy: delegation.Policy{}, PolicyVersion: "v1",
		ExpiresAt: now.Add(2 * time.Hour), CreatedAt: now,
	}
	if err := repo.CreateDelegationGrant(ctx, shadowGrant); err != nil {
		t.Fatalf("create shadow grant: %v", err)
	}
	res, err := svc.CheckDelegationScope(ctx, CheckDelegationScopeRequest{
		ActorKind: "producer", ActorID: "prof-producer", Subject: "task_plan",
		Action: "approve", TaskID: "task-target", WorkspaceID: "ws-scope",
	})
	if err != nil || res.Allowed {
		t.Fatalf("shadow grant CheckDelegationScope = (%+v, %v), want Allowed=false", res, err)
	}
	events, err := repo.ListConductEvents(ctx, "task-target", 10)
	if err != nil || len(events) != 1 || events[0].Kind != models.ConductKindDelegationScopeDenied {
		t.Fatalf("shadow denial events = %+v err=%v", events, err)
	}

	// 2. Expired active grant -> denied.
	expiredGrant := &delegation.Grant{
		ID: "grant-expired", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-scope", DelegateProfileID: "prof-exp",
		Subjects: []string{"task_plan"}, Mode: delegation.ModeActive,
		Policy: delegation.Policy{}, PolicyVersion: "v1",
		ExpiresAt: now.Add(-time.Minute), CreatedAt: now.Add(-time.Hour),
	}
	if err := repo.CreateDelegationGrant(ctx, expiredGrant); err != nil {
		t.Fatalf("create expired grant: %v", err)
	}
	res, err = svc.CheckDelegationScope(ctx, CheckDelegationScopeRequest{
		ActorKind: "producer", ActorID: "prof-exp", Subject: "task_plan",
		Action: "approve", TaskID: "task-target", WorkspaceID: "ws-scope",
	})
	if err != nil || res.Allowed {
		t.Fatalf("expired grant CheckDelegationScope = (%+v, %v), want Allowed=false", res, err)
	}

	// 3. Active grant bound to task-other -> denied on task-target.
	otherTaskGrant := &delegation.Grant{
		ID: "grant-other-task", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-scope", DelegateProfileID: "prof-bound", DelegateTaskID: "task-other",
		Subjects: []string{"task_plan"}, Mode: delegation.ModeActive,
		Policy: delegation.Policy{}, PolicyVersion: "v1",
		ExpiresAt: now.Add(2 * time.Hour), CreatedAt: now,
	}
	if err := repo.CreateDelegationGrant(ctx, otherTaskGrant); err != nil {
		t.Fatalf("create other-task grant: %v", err)
	}
	res, err = svc.CheckDelegationScope(ctx, CheckDelegationScopeRequest{
		ActorKind: "producer", ActorID: "prof-bound", Subject: "task_plan",
		Action: "approve", TaskID: "task-target", WorkspaceID: "ws-scope",
	})
	if err != nil || res.Allowed {
		t.Fatalf("other-task grant CheckDelegationScope = (%+v, %v), want Allowed=false", res, err)
	}

	// 4. Revoked shadow grant + active grant -> CheckDelegationScope allows active grant.
	if _, err := repo.RevokeDelegationGrant(ctx, shadowGrant.ID, "owner-1", now); err != nil {
		t.Fatalf("revoke shadow grant: %v", err)
	}
	activeGrant := &delegation.Grant{
		ID: "grant-active", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-scope", DelegateProfileID: "prof-producer",
		Subjects: []string{"task_plan"}, Mode: delegation.ModeActive,
		Policy: delegation.Policy{}, PolicyVersion: "v1",
		ExpiresAt: now.Add(2 * time.Hour), CreatedAt: now,
	}
	if err := repo.CreateDelegationGrant(ctx, activeGrant); err != nil {
		t.Fatalf("create active grant: %v", err)
	}
	res, err = svc.CheckDelegationScope(ctx, CheckDelegationScopeRequest{
		ActorKind: "producer", ActorID: "prof-producer", Subject: "task_plan",
		Action: "approve", TaskID: "task-target", WorkspaceID: "ws-scope",
	})
	if err != nil || !res.Allowed || res.GrantID != activeGrant.ID {
		t.Fatalf("active grant CheckDelegationScope = (%+v, %v), want Allowed=true", res, err)
	}
}

type sqliteBundleReader struct{ repo *sqlite.Repository }

func (r sqliteBundleReader) FindMessagesByPendingID(ctx context.Context, pendingID string) ([]*models.Message, error) {
	return r.repo.FindMessagesByPendingID(ctx, pendingID)
}

type noopApprovalResumer struct{ repo *sqlite.Repository }

func (noopApprovalResumer) ResumeForClarification(context.Context, string, string, string, string) error {
	return nil
}

func (noopApprovalResumer) ResumeDetachedClarification(context.Context, clarification.DetachedClarificationResume) error {
	return nil
}

func (noopApprovalResumer) UpdateTaskStateIfSessionState(context.Context, string, string, models.TaskSessionState, v1.TaskState) (v1.TaskState, bool, error) {
	return "", false, nil
}

func (noopApprovalResumer) AuthorizeTaskAccess(context.Context, string) error { return nil }

func (noopApprovalResumer) Publish(context.Context, string, *bus.Event) error { return nil }

func (noopApprovalResumer) CreateClarificationRequestMessages(context.Context, string, string, string, []clarification.Question, string, *clarification.ApprovalMeta) ([]string, error) {
	return nil, nil
}

func (noopApprovalResumer) UpdateClarificationMessage(context.Context, string, string, string, string, *clarification.Answer) error {
	return nil
}

func (n noopApprovalResumer) CompleteActiveClarificationBundle(ctx context.Context, pendingID, status string, responses map[string]interface{}) ([]*models.Message, bool, error) {
	return n.repo.CompleteActiveClarificationBundle(ctx, pendingID, status, responses)
}

func (n noopApprovalResumer) CompleteActiveClarificationBundleWithActor(ctx context.Context, pendingID, status string, responses map[string]interface{}, actor clarification.AnswerActor) ([]*models.Message, bool, error) {
	return n.repo.CompleteActiveClarificationBundleWithActor(ctx, pendingID, status, responses, actor)
}

func (noopApprovalResumer) FinalizeClarificationResponseDelivery(context.Context, string, string, []*models.Message) ([]*models.Message, bool, error) {
	return nil, false, nil
}

func (noopApprovalResumer) RestoreActiveClarificationBundle(context.Context, string, string, []*models.Message) ([]*models.Message, bool, error) {
	return nil, false, nil
}

func (noopApprovalResumer) PublishClarificationBundleUpdates(context.Context, []*models.Message) error {
	return nil
}

// @covers AC4
// @covers AC6
func TestAnswerApprovalAuthorizationRefusalRecordedToConductLedger(t *testing.T) {
	log := logger.Default()
	conn, err := db.OpenSQLite(filepath.Join(t.TempDir(), "delegation-answer-conduct.db"))
	require.NoError(t, err)
	database := sqlx.NewDb(conn, "sqlite3")
	t.Cleanup(func() { _ = database.Close() })
	repo, err := sqlite.NewWithDB(database, database, log)
	require.NoError(t, err)

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-ans", Name: "Answer Conduct", OwnerID: "owner-1"}))
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-ans", WorkspaceID: "ws-ans", Name: "Answer WF"}))
	for _, tc := range []struct {
		taskID, sessID, profID string
	}{
		{"task-author", "sess-author", "prof-author"},
		{"task-sibling", "sess-sibling", "prof-sibling"},
		{"task-producer", "sess-producer", "prof-producer"},
	} {
		require.NoError(t, repo.CreateTask(ctx, &models.Task{
			ID: tc.taskID, WorkspaceID: "ws-ans", WorkflowID: "wf-ans", Title: tc.taskID,
			State: v1.TaskStateInProgress, Priority: "medium", CreatedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
			ID: tc.sessID, TaskID: tc.taskID, AgentProfileID: tc.profID, State: models.TaskSessionStateRunning,
		}))
	}

	_, err = database.ExecContext(ctx, database.Rebind(`
		INSERT INTO task_plans (id, task_id, title, content, created_by, created_at, updated_at, write_version)
		VALUES ('plan-a', 'task-author', 'Plan', 'Content', 'agent', ?, ?, 'wv-a')
	`), now, now)
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, database.Rebind(`
		INSERT INTO task_plan_revisions
			(id, task_id, revision_number, title, content, author_kind, author_name, author_session_id, author_profile_id, created_at, updated_at, write_version)
		VALUES ('rev-a', 'task-author', 1, 'Plan', 'Content', 'agent', 'Author', 'sess-author', 'prof-author', ?, ?, 'wv-a')
	`), now, now)
	require.NoError(t, err)

	const pendingID = "pending-ans-1"
	require.NoError(t, repo.CreateTurn(ctx, &models.Turn{
		ID: "turn-author", TaskSessionID: "sess-author", TaskID: "task-author", StartedAt: now, CreatedAt: now,
	}))
	require.NoError(t, repo.CreateMessage(ctx, &models.Message{
		ID:            "msg-ans-1",
		TaskSessionID: "sess-author",
		TaskID:        "task-author",
		TurnID:        "turn-author",
		AuthorType:    "agent",
		Type:          "clarification_request",
		Content:       "Approve plan?",
		RequestsInput: true,
		CreatedAt:     now,
		Metadata: map[string]interface{}{
			"pending_id":     pendingID,
			"question_id":    protocol.ApprovalQuestionID,
			"question_index": 0,
			"status":         "pending",
			"context":        "Review plan",
			"question": map[string]interface{}{
				"id": protocol.ApprovalQuestionID, "title": "Approve", "prompt": "Approve?",
				"options": []interface{}{
					map[string]interface{}{"option_id": "approve", "label": "Approve"},
					map[string]interface{}{"option_id": "revise", "label": "Revise"},
					map[string]interface{}{"option_id": "reject", "label": "Reject"},
				},
			},
			"approval": protocol.ApprovalMeta{
				Subject:          protocol.ApprovalSubjectTaskPlan,
				Title:            "Approve Plan",
				VersionAtRequest: "wv-a",
				PlanRevisionID:   "rev-a",
			},
		},
	}))

	store := clarification.NewStore(time.Minute)
	stub := noopApprovalResumer{repo: repo}
	resolver := clarification.NewResolver(store, repo, stub, stub, stub, stub, nil, log)
	svc := New(repo, nil, nil, repo, func() bool { return true }, log)
	svc.SetBundleReader(sqliteBundleReader{repo: repo})
	svc.SetApprovalAnswerer(resolver)
	svc.now = func() time.Time { return now }

	// 1. Ungranted sibling session is refused and writes delegation_scope_denied on task-author while bundle stays pending.
	sibCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		WorkspaceID:     "ws-ans",
		CallerTaskID:    "task-sibling",
		CallerSessionID: "sess-sibling",
		Surface:         mcpprofile.SurfaceKanbanTask,
	})
	_, err = svc.AnswerApproval(sibCtx, AnswerApprovalRequest{
		PendingID: pendingID,
		Decision:  delegation.DecisionApprove,
		Reason:    "ungranted sibling approval must be refused and audited",
	})
	require.True(t, delegation.IsRefusal(err, delegation.CodeMissing), "err=%v", err)

	events, err := repo.ListConductEvents(ctx, "task-author", 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, models.ConductRuleDelegationScope, events[0].Rule)
	require.Equal(t, models.ConductKindDelegationScopeDenied, events[0].Kind)
	require.Equal(t, "sess-sibling", events[0].Actor)
	require.Equal(t, "sess-sibling", events[0].SessionID)

	msgsAfterSib, err := repo.FindMessagesByPendingID(ctx, pendingID)
	require.NoError(t, err)
	require.Len(t, msgsAfterSib, 1)
	require.Equal(t, "pending", msgsAfterSib[0].Metadata["status"])

	// 2. Shadow grant keeps shadow-only behavior without recording a scope denial.
	require.NoError(t, repo.CreateDelegationGrant(ctx, &delegation.Grant{
		ID: "grant-ans-shadow", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-ans", DelegateProfileID: "prof-producer",
		Subjects: []string{protocol.ApprovalSubjectTaskPlan}, Mode: delegation.ModeShadow,
		Policy: delegation.Policy{RequireReasonMinChars: 20, AllowedDecisions: []string{delegation.DecisionApprove}}, PolicyVersion: "v1",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}))
	prodCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		WorkspaceID:     "ws-ans",
		CallerTaskID:    "task-producer",
		CallerSessionID: "sess-producer",
		Surface:         mcpprofile.SurfaceKanbanTask,
	})
	shadowRes, err := svc.AnswerApproval(prodCtx, AnswerApprovalRequest{
		PendingID: pendingID,
		Decision:  delegation.DecisionApprove,
		Reason:    "shadow grant preview must stay non-claiming and unaudited as denial",
	})
	require.NoError(t, err)
	require.Equal(t, delegation.OutcomeShadow, shadowRes.Outcome)
	eventsAfterShadow, err := repo.ListConductEvents(ctx, "task-author", 10)
	require.NoError(t, err)
	require.Len(t, eventsAfterShadow, 1)

	// 3. Author session self-approval against active grant is refused inside claim tx and recorded once.
	require.NoError(t, repo.CreateDelegationGrant(ctx, &delegation.Grant{
		ID: "grant-ans-author", DelegatorUserID: "owner-1", DelegatorKind: "user",
		WorkspaceID: "ws-ans", DelegateProfileID: "prof-author",
		Subjects: []string{protocol.ApprovalSubjectTaskPlan}, Mode: delegation.ModeActive,
		Policy: delegation.Policy{RequireReasonMinChars: 20, AllowedDecisions: []string{delegation.DecisionApprove}}, PolicyVersion: "v1",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}))
	authCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		WorkspaceID:     "ws-ans",
		CallerTaskID:    "task-author",
		CallerSessionID: "sess-author",
		Surface:         mcpprofile.SurfaceKanbanTask,
	})
	_, err = svc.AnswerApproval(authCtx, AnswerApprovalRequest{
		PendingID: pendingID,
		Decision:  delegation.DecisionApprove,
		Reason:    "self approval on own authored plan must refuse in claim tx and audit",
	})
	require.True(t, delegation.IsRefusal(err, delegation.CodeSelfApprovalRefused), "err=%v", err)

	eventsAfterSelf, err := repo.ListConductEvents(ctx, "task-author", 10)
	require.NoError(t, err)
	require.Len(t, eventsAfterSelf, 2)
	require.Equal(t, models.ConductKindDelegationScopeDenied, eventsAfterSelf[0].Kind)
	require.Equal(t, "sess-author", eventsAfterSelf[0].Actor)
	require.Contains(t, eventsAfterSelf[0].Detail, delegation.CodeSelfApprovalRefused)

	msgsAfterSelf, err := repo.FindMessagesByPendingID(ctx, pendingID)
	require.NoError(t, err)
	require.Equal(t, "pending", msgsAfterSelf[0].Metadata["status"])
}
