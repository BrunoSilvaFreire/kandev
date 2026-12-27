// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: register the task contract tools and reconcile_handoff_kandev.
// Connections: handled by mcp/handlers/task_contract.go; listed in
// mcp/profile/builtin_catalog.go and in the sysprompt tool index.

package mcp

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	ws "github.com/kandev/kandev/pkg/websocket"
)

func (s *Server) registerTaskContractTools() {
	taskID := mcp.WithString(mcpKeyTaskID, mcp.Description("Target task. Defaults to the current task."))
	revision := mcp.WithNumber("expected_revision", mcp.Required(),
		mcp.Description("Contract revision you read; 0 when none is stored yet. A different current revision returns contract_conflict."))
	s.addContractTool("get_task_contract_kandev", ws.ActionMCPGetTaskContract,
		mcp.WithDescription("Read the task contract: the objective, the user's constraints quoted from their messages, what is authorized (commit, push, production, heavy tests, network) and the current plan state. A kind that is not listed as allowed is not authorized."),
		mcp.WithReadOnlyHintAnnotation(true), mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true), mcp.WithOpenWorldHintAnnotation(false),
		taskID)
	s.addContractTool("add_contract_constraint_kandev", ws.ActionMCPAddContractConstraint,
		mcp.WithDescription("Record a rule the user stated. With message_id, text must be an exact quote from that user message. Without it the rule is stored as unverified until the user confirms it in the web UI."),
		taskID, revision,
		mcp.WithString("text", mcp.Required(), mcp.Description("The user's words, quoted exactly.")),
		mcp.WithString("message_id", mcp.Description("Kandev message the user sent to this task.")),
		mcp.WithString("claimed_source", mcp.Description("Where the text came from when no message_id exists, for example opencode:msg_123.")))
	s.addContractTool("record_contract_authorization_kandev", ws.ActionMCPRecordContractAuthorization,
		mcp.WithDescription("Record that the user allowed or denied one kind of action. Cite the message in which they said so. A new record replaces the earlier one for that kind."),
		taskID, revision,
		mcp.WithString("kind", mcp.Required(), mcp.Enum("commit", "push", "production", "heavy_tests", "network"), mcp.Description("Kind of action.")),
		mcp.WithString("decision", mcp.Required(), mcp.Enum("allowed", "denied"), mcp.Description("What the user decided.")),
		mcp.WithString("scope", mcp.Description("Limits the user set, for example one repository or command.")),
		mcp.WithString("source_id", mcp.Required(), mcp.Description("ID of the user message that decides it.")))
	s.addContractTool("set_contract_resume_point_kandev", ws.ActionMCPSetContractResumePoint,
		mcp.WithDescription("Set the one place where the next agent continues. Replaces the earlier resume point."),
		taskID, revision,
		mcp.WithString("resume_point", mcp.Required(), mcp.Description("The next concrete action, with file paths or increment IDs.")))
	s.addContractTool("reconcile_handoff_kandev", ws.ActionMCPReconcileHandoff,
		mcp.WithDescription("State that the current handoff still holds for the latest plan revision, after checking it against that plan. Clears handoff_stale. If the handoff no longer holds, write a new one instead."),
		taskID,
		mcp.WithString("document_key", mcp.Required(), mcp.Description("Key of the current handoff document.")),
		mcp.WithNumber("plan_revision", mcp.Required(), mcp.Description("The latest plan revision, which you checked the handoff against.")),
		mcp.WithString("summary", mcp.Required(), mcp.Description("What changed in the plan and why the handoff still holds. Appended to the handoff.")))
}

func (s *Server) addContractTool(name, action string, options ...mcp.ToolOption) {
	s.mcpServer.AddTool(mcp.NewTool(name, options...), s.wrapHandler(name, s.contractToolHandler(action)))
}

func (s *Server) contractToolHandler(action string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID, err := s.resolveDocumentTaskID(req)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		payload := make(map[string]any, len(req.GetArguments())+2)
		for key, value := range req.GetArguments() {
			payload[key] = value
		}
		payload["task_id"], payload["caller_task_id"] = taskID, s.taskID
		return s.forwardToBackend(ctx, action, payload)
	}
}
