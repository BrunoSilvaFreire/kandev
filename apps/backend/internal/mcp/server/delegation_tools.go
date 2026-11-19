package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	ws "github.com/kandev/kandev/pkg/websocket"
)

// registerDelegationHumanTools registers the human-only delegation controls on
// the external surface. They are never registered for a task agent: a grant,
// revoke, or reverse must come from the owner, and the backend service refuses
// a task-bound principal even if a raw websocket caller reaches the handler.
func (s *Server) registerDelegationHumanTools() {
	s.mcpServer.AddTool(
		mcp.NewTool("grant_delegation_kandev",
			mcp.WithDescription("Grant one agent profile time-boxed, subject-allowlisted authority to answer approvals on your behalf. Subjects are a non-empty subset of task_plan, task_completion_criteria_change, and task_completion_criterion. mode=shadow records would-be decisions without acting; mode=active applies them. Expiry is required and at most 30 days ahead. Only a human on the external surface can create a grant."),
			mcp.WithString("workspace_id", mcp.Required(), mcp.Description("The workspace the grant is scoped to.")),
			mcp.WithString("delegate_profile_id", mcp.Required(), mcp.Description("The agent profile the delegate session must run.")),
			mcp.WithString("delegate_task_id", mcp.Description("Optional task binding. When set, only sessions of that task may act under the grant.")),
			mcp.WithArray("subjects", mcp.Required(), mcp.Description("Non-empty allowlist drawn from task_plan, task_completion_criteria_change, task_completion_criterion."),
				mcp.Items(map[string]any{typeKey: stringType})),
			mcp.WithString("mode", mcp.Required(), mcp.Enum("shadow", "active"), mcp.Description("shadow records would-be decisions only; active applies them.")),
			mcp.WithString("expires_at", mcp.Required(), mcp.Description("RFC3339 expiry, later than now and at most 30 days ahead.")),
			mcp.WithObject("policy", mcp.Description("Optional policy: require_reason_min_chars, max_applied_decisions, max_applied_decisions_per_day, allowed_decisions.")),
			// Declared so a caller that tries to assert a delegator receives the
			// typed refusal instead of a generic schema error.
			mcp.WithString("delegator_user_id", mcp.Description("Not accepted. The delegator is the authenticated caller.")),
			mcp.WithString("delegator_kind", mcp.Description("Not accepted. The delegator kind is derived from the caller.")),
		),
		s.wrapHandler("grant_delegation_kandev", s.delegationForwardHandler(ws.ActionMCPGrantDelegation)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("revoke_delegation_kandev",
			mcp.WithDescription("Revoke a delegation grant. Revocation is append-only and immediate; only the delegating owner may revoke."),
			mcp.WithString("grant_id", mcp.Required(), mcp.Description("The grant to revoke.")),
		),
		s.wrapHandler("revoke_delegation_kandev", s.delegationForwardHandler(ws.ActionMCPRevokeDelegation)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("list_delegations_kandev",
			mcp.WithDescription("List delegation grants in one workspace, newest first, with their derived status and policy."),
			mcp.WithString("workspace_id", mcp.Required(), mcp.Description("The workspace to list.")),
		),
		s.wrapHandler("list_delegations_kandev", s.delegationForwardHandler(ws.ActionMCPListDelegations)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("get_delegation_kandev",
			mcp.WithDescription("Read one delegation grant together with its decisions and reversal state."),
			mcp.WithString("grant_id", mcp.Required(), mcp.Description("The grant to read.")),
		),
		s.wrapHandler("get_delegation_kandev", s.delegationForwardHandler(ws.ActionMCPGetDelegation)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("list_delegated_decisions_kandev",
			mcp.WithDescription("List the immutable delegated-decision audit ledger for one workspace. Filters are optional; results are newest first and bounded."),
			mcp.WithString("workspace_id", mcp.Required(), mcp.Description("The workspace to read.")),
			mcp.WithString("grant_id", mcp.Description("Optional grant filter.")),
			mcp.WithString("task_id", mcp.Description("Optional delegate-task filter.")),
			mcp.WithString("subject", mcp.Description("Optional subject filter.")),
			mcp.WithString("decision", mcp.Description("Optional decision filter: approve, revise, reject.")),
			mcp.WithString("mode", mcp.Description("Optional mode filter: shadow or active.")),
			mcp.WithString("outcome", mcp.Description("Optional outcome filter: applied or shadow.")),
			mcp.WithBoolean("reversed", mcp.Description("Optional reversal filter. Omit to return both.")),
			mcp.WithNumber("limit", mcp.Description("Optional page size (default 100, max 200).")),
		),
		s.wrapHandler("list_delegated_decisions_kandev", s.delegationForwardHandler(ws.ActionMCPListDelegatedDecisions)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("reverse_delegated_decision_kandev",
			mcp.WithDescription("Withdraw one delegated decision. The reversal is append-only; a reversed plan receipt stops authorizing enrollment, delegated evidence counts as unverified, and a reversed criteria-set change becomes a gate blocker. Only the delegating owner may reverse, and a reason is required."),
			mcp.WithString("decision_id", mcp.Required(), mcp.Description("The delegated decision to reverse.")),
			mcp.WithString("reason", mcp.Required(), mcp.Description("Why the decision is being withdrawn.")),
		),
		s.wrapHandler("reverse_delegated_decision_kandev", s.delegationForwardHandler(ws.ActionMCPReverseDelegatedDecision)),
	)
}

// registerDelegationDelegateTools registers the delegate-facing tools on the
// kanban, office, and automation surfaces. They take no grant, user, session,
// or profile argument: the server derives every identity from the calling
// session.
func (s *Server) registerDelegationDelegateTools() {
	s.mcpServer.AddTool(
		mcp.NewTool("list_my_delegations_kandev",
			mcp.WithDescription("List the active and shadow delegation grants that apply to this session's agent profile and task."),
		),
		s.wrapHandler("list_my_delegations_kandev", s.delegationForwardHandler(ws.ActionMCPListMyDelegations)),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("answer_approval_as_delegate_kandev",
			mcp.WithDescription("Answer one allowlisted approval bundle under an active delegation grant. decision is approve, revise, or reject; a nonempty reason is required. A shadow grant records would_decide without claiming the bundle. The server derives the grant, profile, and session; the delegate may never decide an artifact it or its profile produced."),
			mcp.WithString("pending_id", mcp.Required(), mcp.Description("The approval bundle's pending_id, from list_pending_questions_kandev.")),
			mcp.WithString("decision", mcp.Required(), mcp.Enum("approve", "revise", "reject"), mcp.Description("The delegated decision.")),
			mcp.WithString("reason", mcp.Required(), mcp.Description("Why this decision is correct. Minimum length comes from the grant policy.")),
			mcp.WithString("feedback", mcp.Description("Optional additional feedback delivered with revise or reject.")),
		),
		s.wrapHandler("answer_approval_as_delegate_kandev", s.delegationForwardHandler(ws.ActionMCPAnswerApprovalAsDelegate)),
	)
}

func (s *Server) delegationForwardHandler(action string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, action, req.GetArguments(), &result); err != nil {
			return delegationToolError(err), nil
		}
		data, marshalErr := json.MarshalIndent(result, "", "  ")
		if marshalErr != nil {
			return mcp.NewToolResultError("failed to marshal response: " + marshalErr.Error()), nil
		}
		return mcp.NewToolResultText(string(data)), nil
	}
}

// delegationToolError renders a typed delegation refusal as the stable
// {"error":{"code","message"}} shape. Any other backend error keeps its normal
// rendering.
func delegationToolError(err error) *mcp.CallToolResult {
	var backendErr *BackendError
	if errors.As(err, &backendErr) && len(backendErr.Code) > 0 {
		payload, marshalErr := json.Marshal(map[string]interface{}{
			"error": map[string]string{"code": backendErr.Code, "message": backendErr.Message},
		})
		if marshalErr == nil {
			return mcp.NewToolResultError(string(payload))
		}
	}
	return backendToolError(err)
}
