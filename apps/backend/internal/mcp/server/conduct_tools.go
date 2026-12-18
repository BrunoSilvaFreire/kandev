package mcp

import (
	"context"
	"encoding/json"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	ws "github.com/kandev/kandev/pkg/websocket"
)

func (s *Server) registerGitHookBypassWaiverTool() {
	s.mcpServer.AddTool(
		mcp.NewTool("write_git_hook_bypass_waiver_kandev",
			mcp.WithDescription("Record an owner-approved, one-shot git hook-bypass waiver for one exact command on a task (--no-verify or --no-gpg-sign). Only a human on the external surface may create a waiver."),
			mcp.WithString(mcpKeyTaskID, mcp.Required(), mcp.Description("The task ID the waiver applies to.")),
			mcp.WithString("session_id", mcp.Description("Optional session ID to scope the waiver to a single session.")),
			mcp.WithString("flag", mcp.Required(), mcp.Enum("--no-verify", "--no-gpg-sign"), mcp.Description("The hook-bypass flag being waived.")),
			mcp.WithString("command", mcp.Required(), mcp.Description("The exact command string permitted once by this waiver.")),
			mcp.WithString("reason", mcp.Required(), mcp.Description("Why this hook bypass is approved, including any follow-up lint obligation.")),
		),
		s.wrapHandler("write_git_hook_bypass_waiver_kandev", s.writeGitHookBypassWaiverHandler()),
	)
}

func (s *Server) writeGitHookBypassWaiverHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPWriteGitHookBypassWaiver, req.GetArguments(), &result); err != nil {
			return backendToolError(err), nil
		}
		data, marshalErr := json.MarshalIndent(result, "", "  ")
		if marshalErr != nil {
			return mcp.NewToolResultError("failed to marshal response: " + marshalErr.Error()), nil
		}
		return mcp.NewToolResultText(string(data)), nil
	}
}
