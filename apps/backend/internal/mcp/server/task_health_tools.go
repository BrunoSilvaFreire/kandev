package mcp

import (
	"context"

	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerResumeSessionWithHandoffTool registers the kanban-only resume tool.
// The server injects its own bound task as caller_task_id; the backend refuses a
// session outside that task or its direct children.
func (s *Server) registerResumeSessionWithHandoffTool() {
	s.mcpServer.AddTool(
		mcp.NewTool("resume_session_with_handoff_kandev",
			mcp.WithDescription("Resume an eligible session with an extracted handoff. A session of the caller's task or a direct child resumes immediately. Any other same-workspace session returns approval_required and creates a human approval request in the Needs-you Inbox; use get_session_resume_approval_kandev to read its status. The utility agent extracts a context-dense handoff, the live context is reset, and the handoff plus optional instructions is dispatched as the next prompt. Eligibility and error codes match the human resume action."),
			mcp.WithString("session_id", mcp.Required(), mcp.Description("The session to resume. It may belong to another task in the same workspace; that path requires human approval.")),
			mcp.WithString("instructions", mcp.Description("Optional additional instructions appended to the extracted handoff (maximum 32 KiB).")),
			mcp.WithArray("attached_session_ids", mcp.MaxItems(3), mcp.Items(map[string]any{"type": "string"}), mcp.Description("Up to three other sessions of the same task to attach as context. Their stored transcripts are read; they need not be running.")),
			mcp.WithString("discovery", mcp.Description("Bounded discovery scope for the extractor: none (default), task (this task's other sessions and documents), or related (also related tasks)."), mcp.Enum("none", "task", "related")),
		),
		s.wrapHandler("resume_session_with_handoff_kandev", s.resumeSessionWithHandoffHandler()),
	)
}

// registerTaskHealthTools registers the read-only task health and agent profile
// utilization tools.
func (s *Server) registerTaskHealthTools() {
	s.mcpServer.AddTool(
		mcp.NewTool("get_task_health_kandev",
			mcp.WithDescription("Read one task health summary: state, current step, sessions with last activity and an estimated prompt-cache status, completion-gate blockers and unverified criteria, pending questions, and the last transition failure. The cache status is an estimate, not a provider value."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithOpenWorldHintAnnotation(false),
			mcp.WithString("task_id", mcp.Required(), mcp.Description("The task ID")),
		),
		s.wrapHandler("get_task_health_kandev", s.getTaskHealthHandler()),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("get_session_resume_approval_kandev",
			mcp.WithDescription("Read the status and audit of a cross-task session-resume approval request created by resume_session_with_handoff_kandev. Returns pending, approved, rejected, expired, executed, or failed without reading the target transcript."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithOpenWorldHintAnnotation(false),
			mcp.WithString("approval_id", mcp.Required(), mcp.Description("The approval id returned by resume_session_with_handoff_kandev.")),
		),
		s.wrapHandler("get_session_resume_approval_kandev", s.getSessionResumeApprovalHandler()),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("get_agent_profile_utilization_kandev",
			mcp.WithDescription("Read remaining subscription quota for up to 50 agent profiles before starting work. Provider errors are per-profile; one unavailable profile never fails the batch."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithOpenWorldHintAnnotation(false),
			mcp.WithArray("profile_ids", mcp.Required(), mcp.MinItems(1), mcp.MaxItems(50), mcp.Items(map[string]any{"type": "string"}), mcp.Description("Agent profile IDs to read, 1 to 50.")),
		),
		s.wrapHandler("get_agent_profile_utilization_kandev", s.getAgentProfileUtilizationHandler()),
	)
}

func (s *Server) resumeSessionWithHandoffHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sessionID, err := req.RequireString("session_id")
		if err != nil {
			return mcp.NewToolResultError("session_id is required"), nil
		}
		payload := map[string]interface{}{
			"session_id":        sessionID,
			"caller_task_id":    s.taskID,
			"caller_session_id": s.sessionID,
		}
		if value := req.GetString("instructions", ""); value != "" {
			payload["instructions"] = value
		}
		if attached := stringArrayArg(req, "attached_session_ids"); len(attached) > 0 {
			payload["attached_session_ids"] = attached
		}
		if discovery := req.GetString("discovery", ""); discovery != "" {
			payload["discovery"] = discovery
		}
		return s.forwardToBackend(ctx, ws.ActionMCPResumeSessionWithHandoff, payload)
	}
}

func (s *Server) getSessionResumeApprovalHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		approvalID, err := req.RequireString("approval_id")
		if err != nil {
			return mcp.NewToolResultError("approval_id is required"), nil
		}
		return s.forwardToBackend(ctx, ws.ActionMCPGetSessionResumeApproval, map[string]string{
			"approval_id":    approvalID,
			"caller_task_id": s.taskID,
		})
	}
}

func (s *Server) getTaskHealthHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID, err := req.RequireString("task_id")
		if err != nil {
			return mcp.NewToolResultError("task_id is required"), nil
		}
		return s.forwardToBackend(ctx, ws.ActionMCPGetTaskHealth, map[string]string{"task_id": taskID})
	}
}

func (s *Server) getAgentProfileUtilizationHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		profileIDs := stringArrayArg(req, "profile_ids")
		if len(profileIDs) == 0 {
			return mcp.NewToolResultError("profile_ids must contain at least one profile"), nil
		}
		return s.forwardToBackend(ctx, ws.ActionMCPGetAgentProfileUtilization, map[string]interface{}{"profile_ids": profileIDs})
	}
}
