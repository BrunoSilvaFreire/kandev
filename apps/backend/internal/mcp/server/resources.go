// Task-state MCP resources: registration, read handlers, and the
// notifications/resources/updated push.
//
// Kandev exposes its task state to agents as two MCP resources:
//
//   - the tasks://{task_id} template, whose read returns the already-scoped
//     mcp.get_task_health payload unchanged, and
//   - the concrete tasks://board resource, whose read returns the tasks the
//     caller can see.
//
// Both reads reuse backend actions that already authorize the caller
// (internal/mcp/handlers), so this file owns no access control of its own. The
// subscribe refusal lives in subscription_interceptor.go because mcp-go offers
// no hook that can reject a subscribe.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"go.uber.org/zap"
)

const (
	taskResourceURIPrefix = "tasks://"
	taskResourceBoardPath = "board"
	// taskResourceBoardURI is the one concrete resource; everything else in the
	// tasks:// space is the template.
	taskResourceBoardURI = taskResourceURIPrefix + taskResourceBoardPath
	// taskResourceMIMEType is the payload type of every task resource.
	taskResourceMIMEType = "application/json"
	// notifications/resources/updated is URI-only per the MCP specification: a
	// client must resources/read to learn what changed.
	resourceUpdatedMethod = "notifications/resources/updated"
	// maxBoardResourceTasks bounds one board read. The board is a discovery aid,
	// not a paging API, and an unbounded read would walk every workflow of every
	// visible workspace.
	maxBoardResourceTasks = 500
)

// registerResources publishes the resource template, the concrete board
// resource, and their read handlers. mcp-go requires a handler at registration
// time; the interceptor is what enforces refusals before these run.
func (s *Server) registerResources() {
	s.mcpServer.AddResourceTemplate(
		mcp.NewResourceTemplate(
			taskResourceURIPrefix+"{task_id}",
			"Task state",
			mcp.WithTemplateDescription("Live state of a Kandev task: state, current step, completion gate, pending questions, last activity."),
			mcp.WithTemplateMIMEType(taskResourceMIMEType),
		),
		func(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
			return s.readTaskResource(ctx, request.Params.URI)
		},
	)
	s.mcpServer.AddResource(
		mcp.NewResource(
			taskResourceBoardURI,
			"Task board",
			mcp.WithResourceDescription("The tasks visible to this caller."),
			mcp.WithMIMEType(taskResourceMIMEType),
		),
		func(ctx context.Context, request mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
			return s.readBoardResource(ctx, request.Params.URI)
		},
	)
}

// resourceSurfaceAllowed reports whether a profile surface exposes task-state
// resources. The task and external surfaces are the approved ones; Office,
// Automation, configuration, and managed-conversation profiles never advertise
// or serve this channel.
func resourceSurfaceAllowed(surface mcpprofile.Surface) bool {
	return surface == mcpprofile.SurfaceKanbanTask || surface == mcpprofile.SurfaceExternal
}

// resourcesEnabled reports whether the current profile surface may serve
// resources. It also gates delivery, so a session that switches away from a
// task surface stops receiving task state.
func (s *Server) resourcesEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return resourceSurfaceAllowed(s.profile.Surface)
}

// notifyResource delivers notifications/resources/updated to every session
// subscribed to uri. mcp-go's per-session channel is bounded (100 slots) and
// drops rather than blocks, so a dead subscriber cannot stall the caller.
//
// delivered counts sessions that accepted the notification; dropped counts
// subscribed sessions whose channel was full or already closed.
func (s *Server) notifyResource(uri string) (delivered, dropped int) {
	for _, sessionID := range s.subscriptions.sessionsForURI(uri) {
		if err := s.mcpServer.SendNotificationToSpecificClient(
			sessionID, resourceUpdatedMethod, map[string]any{"uri": uri},
		); err != nil {
			dropped++
			s.logger.Debug("MCP resource notification dropped",
				zap.String("uri", uri), zap.Error(err))
			continue
		}
		delivered++
	}
	return delivered, dropped
}

// NotifyResource is the delivery entry point used by the event broker. It is
// safe to call with no subscribers and from any goroutine.
func (s *Server) NotifyResource(uri string) (delivered, dropped int) {
	if s == nil || s.mcpServer == nil || uri == "" || !s.resourcesEnabled() {
		return 0, 0
	}
	return s.notifyResource(uri)
}

// readTaskResource returns the scoped task-health payload as one text
// ResourceContents.
func (s *Server) readTaskResource(ctx context.Context, uri string) ([]mcp.ResourceContents, error) {
	taskID, board, ok := parseTaskResourceURI(uri)
	if !ok || board {
		return nil, fmt.Errorf("unsupported task resource uri %q", uri)
	}
	var payload json.RawMessage
	if err := s.backend.RequestPayload(ctx, ws.ActionMCPGetTaskHealth,
		map[string]string{"task_id": taskID}, &payload); err != nil {
		return nil, err
	}
	text := string(payload)
	if text == "" {
		text = "{}"
	}
	return []mcp.ResourceContents{taskResourceContents(uri, text)}, nil
}

// taskBoardWorkspace is the subset of a listed workspace the board read needs.
type taskBoardWorkspace struct {
	ID string `json:"id"`
}

type taskBoardWorkflow struct {
	ID string `json:"id"`
}

type taskBoardTask struct {
	ID            string                 `json:"id"`
	Title         string                 `json:"title"`
	State         string                 `json:"state"`
	ConductEvents []*models.ConductEvent `json:"conduct_events,omitempty"`
}

// taskBoardEntry is one task row in the board payload.
type taskBoardEntry struct {
	TaskID        string                 `json:"task_id"`
	Title         string                 `json:"title"`
	State         string                 `json:"state"`
	ConductEvents []*models.ConductEvent `json:"conduct_events,omitempty"`
}

type taskBoardPayload struct {
	Tasks []taskBoardEntry `json:"tasks"`
}

// readBoardResource lists the tasks the caller can see. Every backend action
// used here is already scoped (visible workspaces → their workflows → their
// tasks), so the board inherits the caller's reach without a second rule.
func (s *Server) readBoardResource(ctx context.Context, uri string) ([]mcp.ResourceContents, error) {
	var workspaces struct {
		Workspaces []taskBoardWorkspace `json:"workspaces"`
	}
	if err := s.backend.RequestPayload(ctx, ws.ActionMCPListWorkspaces, map[string]any{}, &workspaces); err != nil {
		return nil, err
	}
	entries := make([]taskBoardEntry, 0, 16)
	for _, workspace := range workspaces.Workspaces {
		if len(entries) >= maxBoardResourceTasks {
			break
		}
		workflowEntries, err := s.boardEntriesForWorkspace(ctx, workspace.ID, maxBoardResourceTasks-len(entries))
		if err != nil {
			return nil, err
		}
		entries = append(entries, workflowEntries...)
	}
	encoded, err := json.Marshal(taskBoardPayload{Tasks: entries})
	if err != nil {
		return nil, err
	}
	return []mcp.ResourceContents{taskResourceContents(uri, string(encoded))}, nil
}

// boardEntriesForWorkspace walks one workspace's workflows and reduces each
// task list to the board projection, stopping at remaining entries.
func (s *Server) boardEntriesForWorkspace(ctx context.Context, workspaceID string, remaining int) ([]taskBoardEntry, error) {
	var workflows struct {
		Workflows []taskBoardWorkflow `json:"workflows"`
	}
	if err := s.backend.RequestPayload(ctx, ws.ActionMCPListWorkflows,
		map[string]string{"workspace_id": workspaceID}, &workflows); err != nil {
		return nil, err
	}
	entries := make([]taskBoardEntry, 0, 8)
	for _, workflow := range workflows.Workflows {
		if len(entries) >= remaining {
			break
		}
		var tasks struct {
			Tasks []taskBoardTask `json:"tasks"`
		}
		if err := s.backend.RequestPayload(ctx, ws.ActionMCPListTasks,
			map[string]string{"workflow_id": workflow.ID}, &tasks); err != nil {
			return nil, err
		}
		for _, task := range tasks.Tasks {
			if len(entries) >= remaining {
				break
			}
			entries = append(entries, taskBoardEntry{
				TaskID:        task.ID,
				Title:         task.Title,
				State:         task.State,
				ConductEvents: task.ConductEvents,
			})
		}
	}
	return entries, nil
}

func taskResourceContents(uri, text string) mcp.ResourceContents {
	return mcp.TextResourceContents{URI: uri, MIMEType: taskResourceMIMEType, Text: text}
}

// parseTaskResourceURI splits a task-resource URI into its task ID. board
// reports the concrete tasks://board resource. ok=false means the URI does not
// match the tasks://{task_id} or tasks://board form.
//
// This parser is deliberately duplicated in internal/mcp/handlers: the two
// processes that host an MCP server (backend and agentctl) must not import each
// other, and the backend re-validates the URI it is asked to authorize.
func parseTaskResourceURI(uri string) (taskID string, board bool, ok bool) {
	if !strings.HasPrefix(uri, taskResourceURIPrefix) {
		return "", false, false
	}
	segment := strings.TrimPrefix(uri, taskResourceURIPrefix)
	if segment == "" || strings.ContainsAny(segment, "/?#\t\n\r ") {
		return "", false, false
	}
	if segment == taskResourceBoardPath {
		return "", true, true
	}
	return segment, false, true
}

// taskURI builds the canonical resource URI for one task ID.
func taskURI(taskID string) string {
	return taskResourceURIPrefix + taskID
}
