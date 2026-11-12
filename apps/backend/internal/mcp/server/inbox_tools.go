package mcp

import (
	"context"

	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerManageInboxItemTool registers the Needs-you Inbox mutation tool. It is
// external and automation only: a task agent must not dismiss, snooze, or
// restore a question, including its own.
func (s *Server) registerManageInboxItemTool() {
	s.mcpServer.AddTool(
		mcp.NewTool("manage_inbox_item_kandev",
			mcp.WithDescription("Dismiss, snooze, or restore one Needs-you Inbox item for the caller's user scope. Uses the same authorization, per-user sidecar, and snooze durations (1h, 4h, 24h) as the web UI. Restore is idempotent."),
			mcp.WithString("pending_id", mcp.Required(), mcp.Description("The inbox bundle's pending_id.")),
			mcp.WithString("action", mcp.Required(), mcp.Enum("dismiss", "snooze", "restore"), mcp.Description("Action to apply.")),
			mcp.WithString("snooze_duration", mcp.Description("Snooze duration: 1h, 4h, or 24h. Defaults to 4h. Only used with action=snooze.")),
		),
		s.wrapHandler("manage_inbox_item_kandev", s.manageInboxItemHandler()),
	)
}

func (s *Server) manageInboxItemHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		pendingID, err := req.RequireString("pending_id")
		if err != nil {
			return mcp.NewToolResultError("pending_id is required"), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError("action is required"), nil
		}
		payload := map[string]interface{}{"pending_id": pendingID, "action": action}
		if value := req.GetString("snooze_duration", ""); value != "" {
			payload["snooze_duration"] = value
		}
		return s.forwardToBackend(ctx, ws.ActionMCPManageInboxItem, payload)
	}
}
