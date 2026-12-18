// @doc-scout owner="delegation/service" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package service

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/delegation"
	"github.com/kandev/kandev/internal/task/models"
)

// CheckDelegationScopeRequest asks whether one actor may perform one action on
// one subject under an active, unexpired, scope-matching grant.
type CheckDelegationScopeRequest struct {
	ActorKind   string
	ActorID     string
	Subject     string
	Action      string
	TaskID      string
	WorkspaceID string
}

// CheckDelegationScopeResult is the read-only answer. A denial is not an
// error: unknown kinds, missing grants, expired grants, wrong scope, and
// human-only actions all return Allowed=false.
type CheckDelegationScopeResult struct {
	Allowed   bool      `json:"allowed"`
	GrantID   string    `json:"grant_id,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Scope     []string  `json:"scope,omitempty"`
}

var delegatedScopeActorKinds = map[string]struct{}{
	"producer":      {},
	"secretary":     {},
	"agent_profile": {},
}

var delegatedScopeActions = map[string]struct{}{
	"approve": {},
	"decide":  {},
	"list":    {},
}

// scopeGrantReader is the single ledger read this query needs.
type scopeGrantReader interface {
	ActiveDelegationGrant(ctx context.Context, workspaceID, profileID, taskID, subject string, now time.Time) (*delegation.Grant, error)
}

// CheckDelegationScope answers one scope question and records the refusal when
// the answer is no. It is the only delegated-authority query the producer and
// secretary paths consult.
func (s *Service) CheckDelegationScope(ctx context.Context, req CheckDelegationScopeRequest) (CheckDelegationScopeResult, error) {
	if _, ok := delegatedScopeActorKinds[req.ActorKind]; !ok {
		s.recordScopeDenial(ctx, req, "unknown actor kind")
		return CheckDelegationScopeResult{}, nil
	}
	if req.ActorID == "" {
		s.recordScopeDenial(ctx, req, "actor id is required")
		return CheckDelegationScopeResult{}, nil
	}
	// Grant and revoke stay human-only: a delegate can never widen its own
	// authority, and this query refuses even when a grant names the subject.
	if _, ok := delegatedScopeActions[req.Action]; !ok {
		s.recordScopeDenial(ctx, req, "action is not delegated")
		return CheckDelegationScopeResult{}, nil
	}
	subjects, err := delegation.NormalizeSubjects([]string{req.Subject})
	if err != nil || len(subjects) == 0 {
		s.recordScopeDenial(ctx, req, "subject is not a known delegation subject")
		return CheckDelegationScopeResult{}, nil
	}
	workspaceID := req.WorkspaceID
	if workspaceID == "" && req.TaskID != "" && s.tasks != nil {
		if task, taskErr := s.tasks.GetTask(ctx, req.TaskID); taskErr == nil && task != nil {
			workspaceID = task.WorkspaceID
		}
	}
	if workspaceID == "" {
		s.recordScopeDenial(ctx, req, "workspace could not be resolved")
		return CheckDelegationScopeResult{}, nil
	}
	reader, ok := s.repo.(scopeGrantReader)
	if !ok {
		s.recordScopeDenial(ctx, req, "delegation ledger is unavailable")
		return CheckDelegationScopeResult{}, nil
	}
	now := time.Now().UTC()
	if s.now != nil {
		now = s.now()
	}
	grant, err := reader.ActiveDelegationGrant(ctx, workspaceID, req.ActorID, req.TaskID, subjects[0], now)
	if err != nil {
		s.recordScopeDenial(ctx, req, "delegation ledger read failed")
		return CheckDelegationScopeResult{}, nil
	}
	if grant == nil {
		s.recordScopeDenial(ctx, req, "no active grant covers this subject and scope")
		return CheckDelegationScopeResult{}, nil
	}
	if grant.Mode != delegation.ModeActive {
		s.recordScopeDenial(ctx, req, "shadow grant does not authorize delegated execution")
		return CheckDelegationScopeResult{}, nil
	}
	if grant.RevokedAt != nil || (!grant.ExpiresAt.IsZero() && !grant.ExpiresAt.After(now)) {
		s.recordScopeDenial(ctx, req, "delegation grant is no longer active")
		return CheckDelegationScopeResult{}, nil
	}
	if grant.DelegateTaskID != "" && grant.DelegateTaskID != req.TaskID {
		s.recordScopeDenial(ctx, req, "delegation grant is scoped to a different task")
		return CheckDelegationScopeResult{}, nil
	}
	return CheckDelegationScopeResult{
		Allowed:   true,
		GrantID:   grant.ID,
		ExpiresAt: grant.ExpiresAt,
		Scope:     append([]string(nil), grant.Subjects...),
	}, nil
}

// recordScopeDenial appends the refusal; the denial itself never depends on it.
func (s *Service) recordScopeDenial(ctx context.Context, req CheckDelegationScopeRequest, detail string) {
	recorder, ok := s.repo.(interface {
		AppendConductEvent(ctx context.Context, event *models.ConductEvent) error
	})
	if !ok || req.TaskID == "" {
		return
	}
	actor := req.ActorID
	if actor == "" {
		actor = req.ActorKind
	}
	if err := recorder.AppendConductEvent(ctx, &models.ConductEvent{
		TaskID: req.TaskID,
		Rule:   models.ConductRuleDelegationScope,
		Kind:   models.ConductKindDelegationScopeDenied,
		Actor:  actor,
		Detail: detail,
	}); err != nil && s.log != nil {
		s.log.Warn("failed to record delegation scope denial", zap.String("detail", detail))
	}
}
