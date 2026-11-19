package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	settingsmodels "github.com/kandev/kandev/internal/agent/settings/models"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/delegation"
	delegationsvc "github.com/kandev/kandev/internal/delegation/service"
	mcporigin "github.com/kandev/kandev/internal/mcp/origin"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	taskmodels "github.com/kandev/kandev/internal/task/models"
)

type fakeRepo struct {
	grants    map[string]*delegation.Grant
	decisions []*delegation.Decision
	shadow    []*delegation.Decision
}

func newFakeRepo() *fakeRepo { return &fakeRepo{grants: map[string]*delegation.Grant{}} }

func (r *fakeRepo) CreateDelegationGrant(_ context.Context, grant *delegation.Grant) error {
	copy := *grant
	r.grants[grant.ID] = &copy
	return nil
}

func (r *fakeRepo) RevokeDelegationGrant(_ context.Context, grantID, revokedBy string, now time.Time) (*delegation.Grant, error) {
	grant, ok := r.grants[grantID]
	if !ok {
		return nil, delegation.NewRefusal(delegation.CodeNotFound, "delegation grant not found")
	}
	if grant.RevokedAt == nil {
		value := now
		grant.RevokedAt = &value
		grant.RevokedBy = revokedBy
	}
	return grant, nil
}

func (r *fakeRepo) GetDelegationGrant(_ context.Context, id string) (*delegation.Grant, error) {
	return r.grants[id], nil
}

func (r *fakeRepo) ListDelegationGrants(_ context.Context, workspaceID string) ([]*delegation.Grant, error) {
	var out []*delegation.Grant
	for _, grant := range r.grants {
		if grant.WorkspaceID == workspaceID {
			out = append(out, grant)
		}
	}
	return out, nil
}

func (r *fakeRepo) ActiveDelegationGrant(_ context.Context, workspaceID, profileID, taskID, subject string, now time.Time) (*delegation.Grant, error) {
	for _, grant := range r.grants {
		if grant.WorkspaceID != workspaceID || grant.DelegateProfileID != profileID ||
			grant.Status(now) != delegation.StatusActive || !grant.AllowsSubject(subject) {
			continue
		}
		if grant.DelegateTaskID != "" && grant.DelegateTaskID != taskID {
			continue
		}
		return grant, nil
	}
	return nil, nil
}

func (r *fakeRepo) CountAppliedDelegationDecisions(context.Context, string, time.Time) (int, error) {
	return 0, nil
}

func (r *fakeRepo) InsertDelegationDecision(_ context.Context, decision *delegation.Decision) error {
	r.decisions = append(r.decisions, decision)
	return nil
}

func (r *fakeRepo) RecordShadowDelegatedDecision(_ context.Context, _ []*taskmodels.Message, actor protocol.AnswerActor) (*delegation.Decision, error) {
	decision := &delegation.Decision{
		ID: actor.DecisionID, GrantID: actor.GrantID, DelegateProfileID: actor.DelegateProfileID,
		Decision: actor.Decision, Reason: actor.Reason, Outcome: delegation.OutcomeShadow,
		DelegatorUserID: "user-1",
	}
	r.shadow = append(r.shadow, decision)
	return decision, nil
}

func (r *fakeRepo) ListDelegationDecisions(context.Context, delegation.DecisionFilter) ([]*delegation.ReversedDecision, error) {
	return nil, nil
}

func (r *fakeRepo) GetDelegationDecision(_ context.Context, id string) (*delegation.ReversedDecision, error) {
	for _, decision := range r.decisions {
		if decision.ID == id {
			return &delegation.ReversedDecision{Decision: decision}, nil
		}
	}
	return nil, nil
}

func (r *fakeRepo) ReverseDelegationDecision(context.Context, string, string, string, time.Time) (bool, error) {
	return true, nil
}

type fakeProfiles struct {
	profiles map[string]*settingsmodels.AgentProfile
}

func (p *fakeProfiles) GetAgentProfile(_ context.Context, id string) (*settingsmodels.AgentProfile, error) {
	return p.profiles[id], nil
}

type fakeAuthz struct{ deny bool }

func (a *fakeAuthz) AuthorizeWorkspaceScope(context.Context, string, authz.Scope) error {
	if a.deny {
		return errors.New("denied")
	}
	return nil
}

type fakeTasks struct {
	tasks    map[string]*taskmodels.Task
	sessions map[string]*taskmodels.TaskSession
}

func (f *fakeTasks) GetTask(_ context.Context, id string) (*taskmodels.Task, error) {
	return f.tasks[id], nil
}

func (f *fakeTasks) GetTaskSession(_ context.Context, id string) (*taskmodels.TaskSession, error) {
	return f.sessions[id], nil
}

func serviceFixture(t *testing.T, enabled bool) (*delegationsvc.Service, *fakeRepo) {
	t.Helper()
	repo := newFakeRepo()
	profiles := &fakeProfiles{profiles: map[string]*settingsmodels.AgentProfile{
		"prof-1": {ID: "prof-1", WorkspaceID: "ws-1"},
		"prof-2": {ID: "prof-2", WorkspaceID: "ws-other"},
	}}
	tasks := &fakeTasks{
		tasks: map[string]*taskmodels.Task{
			"task-1": {ID: "task-1", WorkspaceID: "ws-1"},
			"task-2": {ID: "task-2", WorkspaceID: "ws-other"},
		},
		sessions: map[string]*taskmodels.TaskSession{
			"session-1": {ID: "session-1", TaskID: "task-1", AgentProfileID: "prof-1"},
		},
	}
	svc := delegationsvc.New(repo, profiles, &fakeAuthz{}, tasks, func() bool { return enabled }, nil)
	return svc, repo
}

func humanContext(synthetic bool) context.Context {
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "user-1", Synthetic: synthetic})
	return mcporigin.WithTrustedExternalTransport(ctx)
}

func validGrantRequest() delegationsvc.CreateGrantRequest {
	return delegationsvc.CreateGrantRequest{
		WorkspaceID: "ws-1", DelegateProfileID: "prof-1",
		Subjects:  []string{protocol.ApprovalSubjectTaskPlan},
		Mode:      delegation.ModeActive,
		ExpiresAt: time.Now().Add(24 * time.Hour),
	}
}

func TestCreateGrantAllowed(t *testing.T) {
	svc, repo := serviceFixture(t, true)
	grant, err := svc.CreateGrant(humanContext(false), validGrantRequest())
	if err != nil {
		t.Fatalf("create grant: %v", err)
	}
	if grant.DelegatorKind != delegation.DelegatorKindUser || grant.DelegatorUserID != "user-1" {
		t.Fatalf("delegator = %s/%s", grant.DelegatorKind, grant.DelegatorUserID)
	}
	if !strings.HasPrefix(grant.ID, "grant_") || repo.grants[grant.ID] == nil {
		t.Fatalf("grant was not persisted: %+v", grant)
	}

	synthetic, err := svc.CreateGrant(humanContext(true), validGrantRequest())
	if err != nil {
		t.Fatalf("synthetic owner grant: %v", err)
	}
	if synthetic.DelegatorKind != delegation.DelegatorKindSingleUserOwner {
		t.Fatalf("synthetic delegator kind = %q", synthetic.DelegatorKind)
	}
}

func TestCreateGrantRefusesNonHumanCallers(t *testing.T) {
	svc, _ := serviceFixture(t, true)
	cases := map[string]context.Context{
		"agent principal": mcporigin.WithTrustedExternalTransport(
			mcpscope.WithPrincipal(humanContext(false), mcpscope.Principal{
				CallerTaskID: "task-1", CallerSessionID: "session-1", Surface: "kanban-task",
			}),
		),
		"untrusted transport": authn.WithIdentity(context.Background(), authn.Identity{UserID: "user-1"}),
		"no identity":         mcporigin.WithTrustedExternalTransport(context.Background()),
	}
	for name, ctx := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateGrant(ctx, validGrantRequest())
			if !delegation.IsRefusal(err, delegation.CodeGrantRequiresHuman) {
				t.Fatalf("err = %v, want grant_requires_human", err)
			}
		})
	}
}

func TestCreateGrantRefusesInvalidReferences(t *testing.T) {
	svc, _ := serviceFixture(t, true)
	cases := []struct {
		name   string
		mutate func(*delegationsvc.CreateGrantRequest)
		code   string
	}{
		{"unknown subject", func(r *delegationsvc.CreateGrantRequest) {
			r.Subjects = []string{"task_move"}
		}, delegation.CodeInvalidGrant},
		{"empty subjects", func(r *delegationsvc.CreateGrantRequest) { r.Subjects = nil }, delegation.CodeInvalidGrant},
		{"past expiry", func(r *delegationsvc.CreateGrantRequest) { r.ExpiresAt = time.Now().Add(-time.Hour) }, delegation.CodeInvalidGrant},
		{"over 30 days", func(r *delegationsvc.CreateGrantRequest) {
			r.ExpiresAt = time.Now().Add(31 * 24 * time.Hour)
		}, delegation.CodeInvalidGrant},
		{"unknown profile", func(r *delegationsvc.CreateGrantRequest) { r.DelegateProfileID = "prof-missing" }, delegation.CodeInvalidGrant},
		{"foreign profile", func(r *delegationsvc.CreateGrantRequest) { r.DelegateProfileID = "prof-2" }, delegation.CodeInvalidGrant},
		{"foreign task", func(r *delegationsvc.CreateGrantRequest) { r.DelegateTaskID = "task-2" }, delegation.CodeInvalidGrant},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := validGrantRequest()
			tc.mutate(&request)
			_, err := svc.CreateGrant(humanContext(false), request)
			if !delegation.IsRefusal(err, tc.code) {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestRevokeGrantIsAppendOnlyAndIdempotent(t *testing.T) {
	svc, _ := serviceFixture(t, true)
	ctx := humanContext(false)
	grant, err := svc.CreateGrant(ctx, validGrantRequest())
	if err != nil {
		t.Fatalf("create grant: %v", err)
	}
	revoked, err := svc.RevokeGrant(ctx, grant.ID)
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if revoked.Status(time.Now()) != delegation.StatusRevoked {
		t.Fatalf("status = %q", revoked.Status(time.Now()))
	}
	first := *revoked.RevokedAt
	revokedAgain, err := svc.RevokeGrant(ctx, grant.ID)
	if err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	if !revokedAgain.RevokedAt.Equal(first) {
		t.Fatalf("second revoke rewrote the revocation timestamp")
	}
}

func TestDisabledServiceRefusesEverything(t *testing.T) {
	svc, _ := serviceFixture(t, false)
	if _, err := svc.CreateGrant(humanContext(false), validGrantRequest()); !delegation.IsRefusal(err, delegation.CodeDisabled) {
		t.Fatalf("disabled create = %v", err)
	}
	if _, err := svc.ListGrants(humanContext(false), "ws-1"); !delegation.IsRefusal(err, delegation.CodeDisabled) {
		t.Fatalf("disabled list = %v", err)
	}
}

func TestListMyGrantsUsesServerDerivedSession(t *testing.T) {
	svc, repo := serviceFixture(t, true)
	ctx := humanContext(false)
	if _, err := svc.CreateGrant(ctx, validGrantRequest()); err != nil {
		t.Fatalf("create grant: %v", err)
	}
	agentCtx := mcporigin.WithTrustedExternalTransport(mcpscope.WithPrincipal(authn.WithIdentity(context.Background(), authn.Identity{UserID: "user-1"}), mcpscope.Principal{
		CallerTaskID: "task-1", CallerSessionID: "session-1", Surface: "kanban-task",
	}))
	grants, err := svc.ListMyGrants(agentCtx)
	if err != nil {
		t.Fatalf("list my grants: %v", err)
	}
	if len(grants) != 1 || grants[0].ID == "" || repo.grants[grants[0].ID] == nil {
		t.Fatalf("grants = %+v", grants)
	}
}

func TestReverseDecisionRequiresHumanAndReason(t *testing.T) {
	svc, repo := serviceFixture(t, true)
	grant, err := svc.CreateGrant(humanContext(false), validGrantRequest())
	if err != nil {
		t.Fatalf("create grant: %v", err)
	}
	decision := &delegation.Decision{
		ID: "dec-1", GrantID: grant.ID, DelegatorUserID: "user-1", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: "ws-1", DelegateProfileID: "prof-1", DelegateSessionID: "session-1", DelegateTaskID: "task-1",
		SubjectKind: protocol.ApprovalSubjectTaskPlan, SubjectID: "rev-1", Decision: "approve",
		Outcome: delegation.OutcomeApplied,
	}
	repo.decisions = append(repo.decisions, decision)

	if _, err := svc.ReverseDecision(humanContext(false), "dec-1", "   "); !delegation.IsRefusal(err, delegation.CodeInvalidRequest) {
		t.Fatalf("empty reversal reason = %v", err)
	}
	agentCtx := mcporigin.WithTrustedExternalTransport(mcpscope.WithPrincipal(
		authn.WithIdentity(context.Background(), authn.Identity{UserID: "user-1"}),
		mcpscope.Principal{CallerTaskID: "task-1", CallerSessionID: "session-1", Surface: "kanban-task"},
	))
	if _, err := svc.ReverseDecision(agentCtx, "dec-1", "I disagree with this decision."); !delegation.IsRefusal(err, delegation.CodeGrantRequiresHuman) {
		t.Fatalf("agent reversal = %v", err)
	}
	if _, err := svc.ReverseDecision(humanContext(false), "dec-1", "I disagree with this decision."); err != nil {
		t.Fatalf("human reversal: %v", err)
	}
}
