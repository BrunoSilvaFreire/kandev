package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	delegationsvc "github.com/kandev/kandev/internal/delegation/service"
	"github.com/kandev/kandev/internal/delegation"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// DelegationService is the delegated-approval surface these handlers call.
// Defined here so dispatch tests can supply a fake.
type DelegationService interface {
	CreateGrant(ctx context.Context, request delegationsvc.CreateGrantRequest) (*delegation.Grant, error)
	RevokeGrant(ctx context.Context, grantID string) (*delegation.Grant, error)
	ListGrants(ctx context.Context, workspaceID string) ([]*delegation.Grant, error)
	GetGrant(ctx context.Context, grantID string) (*delegation.Grant, []*delegation.ReversedDecision, error)
	ListDecisions(ctx context.Context, filter delegation.DecisionFilter) ([]*delegation.ReversedDecision, error)
	ReverseDecision(ctx context.Context, decisionID, reason string) (bool, error)
	ListMyGrants(ctx context.Context) ([]*delegation.Grant, error)
	AnswerApproval(ctx context.Context, request delegationsvc.AnswerApprovalRequest) (*delegationsvc.AnswerApprovalResult, error)
}

// SetDelegationService wires the delegated-approval service. Leave it unset
// when the feature is off so no delegation action is registered at all.
func (h *Handlers) SetDelegationService(svc DelegationService) {
	h.delegationSvc = svc
}

// registerDelegationHandlers registers the delegation actions only when the
// service is wired. The execution-time automation allowlist separately decides
// which of them an automation agent may reach.
func (h *Handlers) registerDelegationHandlers(d *guardedMCPDispatcher) {
	if h.delegationSvc == nil {
		return
	}
	d.RegisterFunc(ws.ActionMCPGrantDelegation, h.handleGrantDelegation)
	d.RegisterFunc(ws.ActionMCPRevokeDelegation, h.handleRevokeDelegation)
	d.RegisterFunc(ws.ActionMCPListDelegations, h.handleListDelegations)
	d.RegisterFunc(ws.ActionMCPGetDelegation, h.handleGetDelegation)
	d.RegisterFunc(ws.ActionMCPListDelegatedDecisions, h.handleListDelegatedDecisions)
	d.RegisterFunc(ws.ActionMCPReverseDelegatedDecision, h.handleReverseDelegatedDecision)
	d.RegisterFunc(ws.ActionMCPListMyDelegations, h.handleListMyDelegations)
	d.RegisterFunc(ws.ActionMCPAnswerApprovalAsDelegate, h.handleAnswerApprovalAsDelegate)
}

type grantDelegationRequest struct {
	WorkspaceID       string             `json:"workspace_id"`
	DelegateProfileID string             `json:"delegate_profile_id"`
	DelegateTaskID    string             `json:"delegate_task_id"`
	Subjects          []string           `json:"subjects"`
	Mode              string             `json:"mode"`
	ExpiresAt         string             `json:"expires_at"`
	Policy            *delegation.Policy `json:"policy"`
	DelegatorUserID   string             `json:"delegator_user_id"`
	DelegatorKind     string             `json:"delegator_kind"`
}

func (h *Handlers) handleGrantDelegation(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	if h.delegationSvc == nil {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeDisabled, "delegated approvals are disabled"))
	}
	var req grantDelegationRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "invalid payload"))
	}
	if strings.TrimSpace(req.DelegatorUserID) != "" || strings.TrimSpace(req.DelegatorKind) != "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeGrantRequiresHuman,
			"delegation grants may only be created by a human on the external surface"))
	}
	expiresAt, err := time.Parse(time.RFC3339, strings.TrimSpace(req.ExpiresAt))
	if err != nil {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidGrant,
			"expires_at must be an RFC3339 timestamp"))
	}
	policy := delegation.Policy{}
	if req.Policy != nil {
		policy = *req.Policy
	}
	grant, err := h.delegationSvc.CreateGrant(ctx, delegationsvc.CreateGrantRequest{
		WorkspaceID:       req.WorkspaceID,
		DelegateProfileID: req.DelegateProfileID,
		DelegateTaskID:    req.DelegateTaskID,
		Subjects:          req.Subjects,
		Mode:              req.Mode,
		Policy:            policy,
		ExpiresAt:         expiresAt,
	})
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, delegationGrantView(grant, time.Now().UTC()))
}

func (h *Handlers) handleRevokeDelegation(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		GrantID string `json:"grant_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.GrantID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "grant_id is required"))
	}
	grant, err := h.delegationSvc.RevokeGrant(ctx, req.GrantID)
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, delegationGrantView(grant, time.Now().UTC()))
}

func (h *Handlers) handleListDelegations(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.WorkspaceID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "workspace_id is required"))
	}
	grants, err := h.delegationSvc.ListGrants(ctx, req.WorkspaceID)
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	now := time.Now().UTC()
	views := make([]map[string]interface{}, 0, len(grants))
	for _, grant := range grants {
		views = append(views, delegationGrantView(grant, now))
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"grants": views})
}

func (h *Handlers) handleGetDelegation(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		GrantID string `json:"grant_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.GrantID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "grant_id is required"))
	}
	grant, decisions, err := h.delegationSvc.GetGrant(ctx, req.GrantID)
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{
		"grant":     delegationGrantView(grant, time.Now().UTC()),
		"decisions": decisions,
	})
}

func (h *Handlers) handleListDelegatedDecisions(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		GrantID     string `json:"grant_id"`
		TaskID      string `json:"task_id"`
		Subject     string `json:"subject"`
		Decision    string `json:"decision"`
		Mode        string `json:"mode"`
		Outcome     string `json:"outcome"`
		Reversed    *bool  `json:"reversed"`
		Limit       int    `json:"limit"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.WorkspaceID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "workspace_id is required"))
	}
	decisions, err := h.delegationSvc.ListDecisions(ctx, delegation.DecisionFilter{
		WorkspaceID: req.WorkspaceID, GrantID: req.GrantID, TaskID: req.TaskID,
		Subject: req.Subject, Decision: req.Decision, Mode: req.Mode,
		Outcome: req.Outcome, Reversed: req.Reversed, Limit: req.Limit,
	})
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"decisions": decisions})
}

func (h *Handlers) handleReverseDelegatedDecision(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		DecisionID string `json:"decision_id"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.DecisionID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "decision_id is required"))
	}
	reversed, err := h.delegationSvc.ReverseDecision(ctx, req.DecisionID, req.Reason)
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{
		"decision_id": req.DecisionID, "reversed": reversed,
	})
}

func (h *Handlers) handleListMyDelegations(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	grants, err := h.delegationSvc.ListMyGrants(ctx)
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	now := time.Now().UTC()
	views := make([]map[string]interface{}, 0, len(grants))
	for _, grant := range grants {
		views = append(views, delegationGrantView(grant, now))
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"grants": views})
}

func (h *Handlers) handleAnswerApprovalAsDelegate(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		PendingID string `json:"pending_id"`
		Decision  string `json:"decision"`
		Reason    string `json:"reason"`
		Feedback  string `json:"feedback"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil || strings.TrimSpace(req.PendingID) == "" {
		return delegationHandlerError(msg, delegation.NewRefusal(delegation.CodeInvalidRequest, "pending_id is required"))
	}
	result, err := h.delegationSvc.AnswerApproval(ctx, delegationsvc.AnswerApprovalRequest{
		PendingID: req.PendingID, Decision: req.Decision, Reason: req.Reason, Feedback: req.Feedback,
	})
	if err != nil {
		return delegationHandlerError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, result)
}

func delegationGrantView(grant *delegation.Grant, now time.Time) map[string]interface{} {
	return map[string]interface{}{
		"grant_id":             grant.ID,
		"delegator_user_id":    grant.DelegatorUserID,
		"delegator_kind":       grant.DelegatorKind,
		"workspace_id":         grant.WorkspaceID,
		"delegate_profile_id":  grant.DelegateProfileID,
		"delegate_task_id":     grant.DelegateTaskID,
		"subjects":             grant.Subjects,
		"mode":                 grant.Mode,
		"policy":               grant.Policy,
		"policy_version":       grant.PolicyVersion,
		"expires_at":           grant.ExpiresAt,
		"status":               grant.Status(now),
		"created_at":           grant.CreatedAt,
		"revoked_at":           grant.RevokedAt,
		"revoked_by":           grant.RevokedBy,
	}
}

// delegationHandlerError maps a typed delegation refusal to its stable code and
// keeps every other failure internal. It never echoes an internal error to the
// agent surface because those messages can carry database detail.
func delegationHandlerError(msg *ws.Message, err error) (*ws.Message, error) {
	if refusal, ok := delegation.AsRefusal(err); ok {
		return ws.NewError(msg.ID, msg.Action, refusal.Code, refusal.Message, nil)
	}
	return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "delegation operation failed", nil)
}
