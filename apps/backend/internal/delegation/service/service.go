// Package service implements the tool-facing delegated-approval operations.
// This file owns the principal boundary: grant, revoke, and reverse are human
// operations on the external MCP surface, and every one of them refuses a
// task-bound agent principal even if a raw websocket caller reaches the
// handler. The repository remains the authority for what a grant permits; this
// service decides who may ask and validates workspace-scoped references before
// writing.
package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/agent/settings/models"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/delegation"
	mcporigin "github.com/kandev/kandev/internal/mcp/origin"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	taskmodels "github.com/kandev/kandev/internal/task/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Repository is the delegation ledger surface. Implemented by the task SQLite
// repository so the decision row and the bundle claim share one transaction.
type Repository interface {
	CreateDelegationGrant(ctx context.Context, grant *delegation.Grant) error
	RevokeDelegationGrant(ctx context.Context, grantID, revokedBy string, now time.Time) (*delegation.Grant, error)
	GetDelegationGrant(ctx context.Context, id string) (*delegation.Grant, error)
	ListDelegationGrants(ctx context.Context, workspaceID string) ([]*delegation.Grant, error)
	ActiveDelegationGrant(ctx context.Context, workspaceID, profileID, taskID, subject string, now time.Time) (*delegation.Grant, error)
	CountAppliedDelegationDecisions(ctx context.Context, grantID string, since time.Time) (int, error)
	InsertDelegationDecision(ctx context.Context, decision *delegation.Decision) error
	RecordShadowDelegatedDecision(ctx context.Context, messages []*taskmodels.Message, actor protocol.AnswerActor) (*delegation.Decision, error)
	ListDelegationDecisions(ctx context.Context, filter delegation.DecisionFilter) ([]*delegation.ReversedDecision, error)
	GetDelegationDecision(ctx context.Context, id string) (*delegation.ReversedDecision, error)
	ReverseDelegationDecision(ctx context.Context, decisionID, reversedBy, reason string, now time.Time) (bool, error)
}

// ProfileReader resolves a stored agent profile for grant validation.
type ProfileReader interface {
	GetAgentProfile(ctx context.Context, id string) (*models.AgentProfile, error)
}

// WorkspaceAuthorizer applies the shared workspace visibility check.
type WorkspaceAuthorizer interface {
	AuthorizeWorkspaceScope(ctx context.Context, workspaceID string, scope authz.Scope) error
}

// TaskReader reads the task and session rows a grant references.
type TaskReader interface {
	GetTask(ctx context.Context, id string) (*taskmodels.Task, error)
	GetTaskSession(ctx context.Context, id string) (*taskmodels.TaskSession, error)
}

// ApprovalAnswerer resolves a pending bundle through the clarification
// resolver with an explicit answer actor. Implemented by
// *clarification.Resolver.
type ApprovalAnswerer interface {
	ResolveBundleWithActor(
		ctx context.Context,
		pendingID string,
		outcome clarification.Outcome,
		actor clarification.AnswerActor,
	) (*clarification.Resolution, bool, error)
}

// Service implements delegated-approval operations.
type Service struct {
	repo        Repository
	profiles    ProfileReader
	workspaces  WorkspaceAuthorizer
	tasks       TaskReader
	approvals   ApprovalAnswerer
	bundles     BundleReader
	enabled     func() bool
	now         func() time.Time
	log         *logger.Logger
}

// New builds the service. enabled is required: a nil enabled is treated as
// disabled so a wiring mistake cannot expose the capability.
func New(
	repo Repository,
	profiles ProfileReader,
	workspaces WorkspaceAuthorizer,
	tasks TaskReader,
	enabled func() bool,
	log *logger.Logger,
) *Service {
	logger := log
	if logger == nil {
		logger = loggerDefault()
	}
	return &Service{
		repo:       repo,
		profiles:   profiles,
		workspaces: workspaces,
		tasks:      tasks,
		enabled:    enabled,
		now:        func() time.Time { return time.Now().UTC() },
		log:        logger.WithFields(zap.String("component", "delegation-service")),
	}
}

// SetApprovalAnswerer wires the clarification resolver for delegated answers.
func (s *Service) SetApprovalAnswerer(answerer ApprovalAnswerer) { s.approvals = answerer }

func (s *Service) isEnabled() bool {
	return s != nil && s.enabled != nil && s.enabled()
}

// humanCaller resolves the authenticated human on whose behalf a grant
// operation runs. It refuses any task-bound MCP principal unconditionally, and
// refuses a context that did not arrive through the trusted external MCP
// boundary. With authentication disabled the synthetic single-user owner is
// accepted and recorded as single_user_owner, never as an authenticated user.
func (s *Service) humanCaller(ctx context.Context) (userID, kind string, err error) {
	if !s.isEnabled() {
		return "", "", delegation.NewRefusal(delegation.CodeDisabled,
			"delegated approvals are disabled")
	}
	if _, hasPrincipal := mcpscope.PrincipalFromContext(ctx); hasPrincipal {
		return "", "", delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"delegation grants may only be created by a human on the external surface")
	}
	if !mcporigin.IsTrustedExternalTransport(ctx) {
		return "", "", delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"delegation grants may only be created by a human on the external surface")
	}
	identity, ok := authn.IdentityFromContext(ctx)
	if !ok || strings.TrimSpace(identity.UserID) == "" {
		return "", "", delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"delegation grants require an authenticated human owner")
	}
	if identity.Synthetic {
		return identity.UserID, delegation.DelegatorKindSingleUserOwner, nil
	}
	return identity.UserID, delegation.DelegatorKindUser, nil
}

// delegatePrincipal resolves the trusted in-session caller of a delegate
// operation. The task, session, and profile all come from the server-derived
// principal and the stored session row, never from tool arguments.
func (s *Service) delegatePrincipal(ctx context.Context) (*taskmodels.TaskSession, string, error) {
	if !s.isEnabled() {
		return nil, "", delegation.NewRefusal(delegation.CodeDisabled,
			"delegated approvals are disabled")
	}
	principal, ok := mcpscope.PrincipalFromContext(ctx)
	if !ok || principal.CallerSessionID == "" || principal.CallerTaskID == "" {
		return nil, "", delegation.NewRefusal(delegation.CodeMissing,
			"a delegate operation requires an agent session")
	}
	session, err := s.tasks.GetTaskSession(ctx, principal.CallerSessionID)
	if err != nil || session == nil {
		return nil, "", delegation.NewRefusal(delegation.CodeMissing, "the calling session is not active")
	}
	if session.TaskID != principal.CallerTaskID {
		return nil, "", delegation.NewRefusal(delegation.CodeMissing, "the calling session is inconsistent")
	}
	task, err := s.tasks.GetTask(ctx, principal.CallerTaskID)
	if err != nil || task == nil || task.WorkspaceID == "" {
		return nil, "", delegation.NewRefusal(delegation.CodeMissing, "the calling task has no workspace")
	}
	return session, task.WorkspaceID, nil
}

// CreateGrantRequest is the validated tool input. Delegator identity is not a
// field: it comes from the authenticated caller.
type CreateGrantRequest struct {
	WorkspaceID       string
	DelegateProfileID string
	DelegateTaskID    string
	Subjects          []string
	Mode              string
	Policy            delegation.Policy
	ExpiresAt         time.Time
}

// CreateGrant validates references and persists one immutable grant.
func (s *Service) CreateGrant(ctx context.Context, request CreateGrantRequest) (*delegation.Grant, error) {
	userID, kind, err := s.humanCaller(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeWorkspace(ctx, request.WorkspaceID); err != nil {
		return nil, err
	}
	if err := s.validateProfile(ctx, request.WorkspaceID, request.DelegateProfileID); err != nil {
		return nil, err
	}
	if err := s.validateDelegateTask(ctx, request.WorkspaceID, request.DelegateTaskID); err != nil {
		return nil, err
	}
	input := delegation.CreateGrantInput{
		DelegatorUserID:   userID,
		DelegatorKind:     kind,
		WorkspaceID:       request.WorkspaceID,
		DelegateProfileID: request.DelegateProfileID,
		DelegateTaskID:    request.DelegateTaskID,
		Subjects:          request.Subjects,
		Mode:              request.Mode,
		Policy:            request.Policy,
		ExpiresAt:         request.ExpiresAt,
		Now:               s.now(),
	}
	grant, err := input.Validate()
	if err != nil {
		return nil, err
	}
	grant.ID = newGrantID()
	if err := s.repo.CreateDelegationGrant(ctx, grant); err != nil {
		return nil, err
	}
	s.log.Info("delegation.grant.created",
		zap.String("grant_id", grant.ID),
		zap.String("workspace_id", grant.WorkspaceID),
		zap.String("delegate_profile_id", grant.DelegateProfileID),
		zap.String("mode", grant.Mode),
		zap.Time("expires_at", grant.ExpiresAt))
	return grant, nil
}

// RevokeGrant appends a revocation. Only the delegator may revoke.
func (s *Service) RevokeGrant(ctx context.Context, grantID string) (*delegation.Grant, error) {
	userID, _, err := s.humanCaller(ctx)
	if err != nil {
		return nil, err
	}
	grant, err := s.repo.GetDelegationGrant(ctx, grantID)
	if err != nil {
		return nil, err
	}
	if grant == nil {
		return nil, delegation.NewRefusal(delegation.CodeNotFound, "delegation grant not found")
	}
	if err := s.authorizeWorkspace(ctx, grant.WorkspaceID); err != nil {
		return nil, err
	}
	if grant.DelegatorUserID != userID {
		return nil, delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"only the delegating owner may revoke this grant")
	}
	revoked, err := s.repo.RevokeDelegationGrant(ctx, grantID, userID, s.now())
	if err != nil {
		return nil, err
	}
	s.log.Info("delegation.grant.revoked",
		zap.String("grant_id", grantID), zap.String("revoked_by", userID))
	return revoked, nil
}

// ListGrants returns every grant in one workspace.
func (s *Service) ListGrants(ctx context.Context, workspaceID string) ([]*delegation.Grant, error) {
	if _, _, err := s.humanCaller(ctx); err != nil {
		return nil, err
	}
	if err := s.authorizeWorkspace(ctx, workspaceID); err != nil {
		return nil, err
	}
	return s.repo.ListDelegationGrants(ctx, workspaceID)
}

// GetGrant returns one grant and its decisions.
func (s *Service) GetGrant(ctx context.Context, grantID string) (*delegation.Grant, []*delegation.ReversedDecision, error) {
	if _, _, err := s.humanCaller(ctx); err != nil {
		return nil, nil, err
	}
	grant, err := s.repo.GetDelegationGrant(ctx, grantID)
	if err != nil {
		return nil, nil, err
	}
	if grant == nil {
		return nil, nil, delegation.NewRefusal(delegation.CodeNotFound, "delegation grant not found")
	}
	if err := s.authorizeWorkspace(ctx, grant.WorkspaceID); err != nil {
		return nil, nil, err
	}
	decisions, err := s.repo.ListDelegationDecisions(ctx, delegation.DecisionFilter{
		WorkspaceID: grant.WorkspaceID, GrantID: grant.ID, Limit: 100,
	})
	if err != nil {
		return nil, nil, err
	}
	return grant, decisions, nil
}

// ListMyGrants returns the caller's active grants, resolved from its own
// session and profile.
func (s *Service) ListMyGrants(ctx context.Context) ([]*delegation.Grant, error) {
	session, workspaceID, err := s.delegatePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := s.repo.ListDelegationGrants(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make([]*delegation.Grant, 0, len(grants))
	for _, grant := range grants {
		if grant.DelegateProfileID != session.AgentProfileID {
			continue
		}
		if grant.DelegateTaskID != "" && grant.DelegateTaskID != session.TaskID {
			continue
		}
		if grant.Status(now) != delegation.StatusActive && grant.Status(now) != delegation.StatusShadow {
			continue
		}
		out = append(out, grant)
	}
	return out, nil
}

func (s *Service) authorizeWorkspace(ctx context.Context, workspaceID string) error {
	if strings.TrimSpace(workspaceID) == "" {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "workspace_id is required")
	}
	if err := s.workspaces.AuthorizeWorkspaceScope(ctx, workspaceID, authz.ScopeWorkspaceManage); err != nil {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "workspace is not available to the caller")
	}
	return nil
}

func (s *Service) validateProfile(ctx context.Context, workspaceID, profileID string) error {
	if strings.TrimSpace(profileID) == "" {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "delegate_profile_id is required")
	}
	profile, err := s.profiles.GetAgentProfile(ctx, profileID)
	if err != nil {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "delegate profile is not available")
	}
	if profile == nil {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "delegate profile is not available")
	}
	if profile.WorkspaceID != "" && profile.WorkspaceID != workspaceID {
		return delegation.NewRefusal(delegation.CodeInvalidGrant,
			"delegate profile belongs to a different workspace")
	}
	return nil
}

func (s *Service) validateDelegateTask(ctx context.Context, workspaceID, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil
	}
	task, err := s.tasks.GetTask(ctx, taskID)
	if err != nil || task == nil {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "delegate task is not available")
	}
	if task.WorkspaceID != workspaceID {
		return delegation.NewRefusal(delegation.CodeInvalidGrant, "delegate task belongs to a different workspace")
	}
	return nil
}

// ErrDisabled is a sentinel used by wiring tests.
var ErrDisabled = errors.New("delegated approvals are disabled")

func newGrantID() string { return "grant_" + uuid.NewString() }

func loggerDefault() *logger.Logger { return logger.Default() }
