// Resource-subscription authorization for the MCP task-state resource channel.
//
// The MCP transport host (backend external endpoint or agentctl) cannot read a
// task row and must not decide visibility itself, so every
// resources/subscribe and every resources/read pre-check round-trips here. The
// handler resolves the URI's task and asks the task service, whose
// authorizeTaskID path applies authz.ResolveWorkspace for the caller identity
// already on the context (PAT identity for the external endpoint, the
// task-owner principal for the in-session stream).
//
// A foreign task and a nonexistent task return the same NotFound error, so a
// refusal never reveals whether the task exists.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	ws "github.com/kandev/kandev/pkg/websocket"
	"go.uber.org/zap"
)

const (
	taskResourceURIPrefix = "tasks://"
	taskResourceBoardPath = "board"
	// taskResourceNotVisibleMessage is the single refusal message for both a
	// foreign task and a miss. It names the rule ("not visible to this
	// caller") instead of describing a lookup failure.
	taskResourceNotVisibleMessage = "task resource is not visible to this caller"
	taskResourceMalformedMessage  = "uri must match tasks://{task_id} or tasks://board"
)

// registerResourceHandlers registers the resource authorization action.
func (h *Handlers) registerResourceHandlers(d *guardedMCPDispatcher) {
	d.RegisterFunc(ws.ActionMCPResourceAuthorizeSubscribe, h.handleAuthorizeResource)
}

// parseTaskResourceURI splits a task-resource URI into its task ID. board
// reports the concrete tasks://board resource, which every caller may read
// because the board read itself is scoped by the task service. ok=false means
// the URI is not a task-resource URI at all.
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

// handleAuthorizeResource applies the shared workspace read rule to one
// resource URI. Success is an empty response; any denial is a NotFound error
// carrying the named rule.
func (h *Handlers) handleAuthorizeResource(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	taskID, board, ok := parseTaskResourceURI(req.URI)
	if !ok {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, taskResourceMalformedMessage, nil)
	}
	if board {
		// The board read lists only the caller's visible workspaces, so the
		// board URI itself carries no per-task authorization decision.
		return ws.NewResponse(msg.ID, msg.Action, struct{}{})
	}
	if h.taskSvc == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "task service is not configured", nil)
	}
	if _, err := h.taskSvc.GetTask(ctx, taskID); err != nil {
		if !errors.Is(err, repoerrors.ErrTaskNotFound) {
			h.logger.Error("resource authorization failed",
				zap.String("task_id", taskID), zap.Error(err))
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError,
				"resource authorization failed", nil)
		}
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, taskResourceNotVisibleMessage, nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, struct{}{})
}
