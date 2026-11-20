// @doc-scout owner="delegation/service" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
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
		ID: "g_x", Subjects: []string{"task_plan"}, ExpiresAt: expires,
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
