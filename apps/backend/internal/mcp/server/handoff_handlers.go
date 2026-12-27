package mcp

import (
	"context"
	"encoding/json"
	"errors"

	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerRelatedTasksTool registers list_related_tasks_kandev, which lets an
// agent discover parent / child / sibling / blocker task IDs. Useful in both
// kanban (ModeTask) and office (ModeOffice) modes — kanban agents commonly use
// it to find a sibling task to send a follow-up to via message_task_kandev.
//
// The advertised boundary mirrors ListRelatedForCaller: any target other than
// the bound task must pass the same relation/workspace guard the document
// tools use. verbose only controls descriptions and never widens access.
func (s *Server) registerRelatedTasksTool() {
	s.mcpServer.AddTool(
		mcp.NewTool("list_related_tasks_kandev",
			mcp.WithDescription(`List a task's parent, children, siblings, blockers, and blocked tasks, with IDs, states, PRs, and Office document keys. task_id defaults to self. Another target must be an ancestor, descendant, sibling with a shared non-empty parent, or blocker of the caller, in the same workspace. Unrelated tasks are denied. Descriptions require verbose=true. verbose changes output only, never access.`),
			mcp.WithString("task_id", mcp.Description(
				"Target task to inspect. Defaults to the current task; another target must be a permitted relation in the same workspace.")),
			mcp.WithBoolean("verbose", mcp.Description(
				"Include each related task's full description. Defaults to false, which returns the compact projection. verbose changes output only and never grants access.")),
		),
		s.wrapHandler("list_related_tasks_kandev", s.listRelatedTasksHandler()),
	)
}

// registerTaskDocumentTools registers the keyed, revisioned task-document tools:
// list_task_documents_kandev, get_task_document_kandev, write_task_document_kandev.
// They are available in both kanban (ModeTask) and office (ModeOffice) modes.
// Office uses them for parent/child coordination; a kanban workflow step uses
// them to persist a durable role artifact (e.g. a spike report) without
// competing for the single task plan. task_id is optional on all three and
// defaults to the calling session's task.
func (s *Server) registerTaskDocumentTools() {
	s.mcpServer.AddTool(
		mcp.NewTool("list_task_documents_kandev",
			mcp.WithDescription(
				`List documents for a task (key + title + author + size; no content).
Allowed for the current task itself, the current task's ancestors/descendants in the same workspace,
and siblings sharing a non-empty parent. Returns access_denied for unrelated tasks.`,
			),
			mcp.WithString("task_id", mcp.Description("Target task to list documents for. Defaults to the current task.")),
			mcp.WithBoolean("include_superseded", mcp.Description("Include handoffs that a newer one replaced. Defaults to false; superseded_hidden counts them.")),
		),
		s.wrapHandler("list_task_documents_kandev", s.listTaskDocumentsHandler()),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("get_task_document_kandev",
			mcp.WithDescription(
				`Fetch a single task document (with content). Same access rules as list_task_documents_kandev:
self, ancestors, descendants in the same workspace, or siblings with a shared non-empty parent.`,
			),
			mcp.WithString("task_id", mcp.Description("Target task that owns the document. Defaults to the current task.")),
			mcp.WithString("document_key", mcp.Required(), mcp.Description("Document key. Custom keys are first-class; plan, spec, spike, notes, review, and handoff are conventions.")),
		),
		s.wrapHandler("get_task_document_kandev", s.getTaskDocumentHandler()),
	)
	s.mcpServer.AddTool(
		mcp.NewTool("write_task_document_kandev",
			mcp.WithDescription(
				`Create or update a document on a target task. Allowed for the current task itself or any
ancestor (child→parent coordination writes). Sibling and descendant writes are denied — publish
coordination docs to the shared parent. Custom document keys are first-class; plan, spec, spike, notes, review,
and handoff are conventions. Reusing an existing document_key replaces that document (prior
content is kept as revisions); use a new key (e.g. 'spike-2', 'notes-perf') for a separate document of
the same type. Investigation/spike reports use document_key 'spike' with type 'spike'; the implementation
plan belongs to the task-plan tools, not here. Writing type handoff makes that document the task's current
handoff and marks the earlier one superseded. The key task-contract is read-only.`,
			),
			mcp.WithString("task_id", mcp.Description("Target task to write to. Must be self or an ancestor. Defaults to the current task.")),
			mcp.WithString("document_key", mcp.Required(), mcp.Description("Document key.")),
			mcp.WithString("title", mcp.Description("Optional title; defaults to the document key.")),
			mcp.WithString("content", mcp.Required(), mcp.Description("Full document content.")),
			mcp.WithString("type", mcp.Description("Optional document type (plan, spec, notes, review, spike, handoff, custom); defaults to 'custom'.")),
		),
		s.wrapHandler("write_task_document_kandev", s.writeTaskDocumentHandler()),
	)
}

// resolveDocumentTaskID applies the optional task_id contract: empty or
// "self" resolves to the calling session's task. An empty resolution (no task
// context) returns an error rather than letting a blank id reach the lookup.
func (s *Server) resolveDocumentTaskID(req mcp.CallToolRequest) (string, error) {
	taskID := req.GetString("task_id", "")
	if taskID == "" || taskID == selfTaskSentinel {
		taskID = s.taskID
	}
	if taskID == "" {
		return "", errors.New("task_id is required (no current task context)")
	}
	return taskID, nil
}

func (s *Server) listRelatedTasksHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID := req.GetString("task_id", "")
		if taskID == "" || taskID == "self" {
			taskID = s.taskID
		}
		if taskID == "" {
			return mcp.NewToolResultError("task_id is required (no current task context)"), nil
		}
		payload := map[string]string{
			"task_id":        taskID,
			"caller_task_id": s.taskID,
		}
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPListRelatedTasks, payload, &result); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if !req.GetBool("verbose", false) {
			stripRelatedTaskDescriptions(result)
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(data)), nil
	}
}

// relatedTaskGroups are the explicit keys of the ActionMCPListRelatedTasks
// response that carry task projections — "task" and "parent" hold a single
// object, the rest arrays. Keep this list in sync when that response gains a
// new relationship group so compact-mode stripping remains complete.
var relatedTaskGroups = []string{"task", "parent", "children", "siblings", "blockers", "blocked_by"}

// stripRelatedTaskDescriptions drops the description from every projected task
// in the response. Descriptions are the bulk of the payload — a task with five
// children easily returns tens of thousands of characters — and a caller
// looking up relatives usually wants the ids and states, not the prose. The
// verbose flag restores them for the dependency-metadata case.
func stripRelatedTaskDescriptions(result map[string]interface{}) {
	for _, group := range relatedTaskGroups {
		switch node := result[group].(type) {
		case map[string]interface{}:
			delete(node, "description")
		case []interface{}:
			for _, item := range node {
				if task, ok := item.(map[string]interface{}); ok {
					delete(task, "description")
				}
			}
		}
	}
}

func (s *Server) listTaskDocumentsHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID, err := s.resolveDocumentTaskID(req)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		payload := map[string]interface{}{
			"task_id":        taskID,
			"caller_task_id": s.taskID,
		}
		if req.GetBool("include_superseded", false) {
			payload["include_superseded"] = true
		}
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPListTaskDocuments, payload, &result); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(data)), nil
	}
}

func (s *Server) getTaskDocumentHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID, err := s.resolveDocumentTaskID(req)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		key, err := req.RequireString("document_key")
		if err != nil {
			return mcp.NewToolResultError("document_key is required"), nil
		}
		payload := map[string]string{
			"task_id":        taskID,
			"document_key":   key,
			"caller_task_id": s.taskID,
		}
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPGetTaskDocument, payload, &result); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		// If a 'content' field is present, return it directly so the agent
		// reads markdown — same affordance get_task_plan_kandev offers.
		if content, ok := result["content"].(string); ok && content != "" {
			return mcp.NewToolResultText(content), nil
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(data)), nil
	}
}

func (s *Server) writeTaskDocumentHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		taskID, err := s.resolveDocumentTaskID(req)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		key, err := req.RequireString("document_key")
		if err != nil {
			return mcp.NewToolResultError("document_key is required"), nil
		}
		content, err := req.RequireString("content")
		if err != nil {
			return mcp.NewToolResultError("content is required"), nil
		}
		payload := map[string]interface{}{
			"task_id":        taskID,
			"document_key":   key,
			"title":          req.GetString("title", ""),
			"type":           req.GetString("type", ""),
			"content":        content,
			"caller_task_id": s.taskID,
		}
		var result map[string]interface{}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPWriteTaskDocument, payload, &result); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		data, _ := json.MarshalIndent(result, "", "  ")
		return mcp.NewToolResultText(string(data)), nil
	}
}
