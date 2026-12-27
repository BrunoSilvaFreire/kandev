// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: the web UI's view of a task contract, and the two changes only the
// user may make: confirming a constraint and taking one out of force.
// Connections: task/service/contract_service.go; web component
// task-contract-constraints.tsx.

package handlers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type taskContractUIRequest struct {
	TaskID           string `json:"task_id"`
	ConstraintID     string `json:"constraint_id"`
	Action           string `json:"action"`
	ExpectedRevision int    `json:"expected_revision"`
}

func (h *TaskHandlers) wsGetTaskContract(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req taskContractUIRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if h.documentService == nil || !h.authorizeDocumentTask(ctx, req.TaskID) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task contract unavailable", nil)
	}
	view, err := h.documentService.GetContract(ctx, req.TaskID)
	if err != nil {
		return documentError(msg, err, "Failed to get task contract")
	}
	return ws.NewResponse(msg.ID, msg.Action, view)
}

func (h *TaskHandlers) wsChangeTaskContractConstraint(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req taskContractUIRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" || req.ConstraintID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id and constraint_id are required", nil)
	}
	if h.documentService == nil || h.service == nil || h.service.AuthorizeTaskScope(ctx, req.TaskID, authz.ScopeTaskWrite) != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task contract unavailable", nil)
	}
	if !humanCoordinatorOverrideAllowed(ctx) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "Only the user can change a constraint", nil)
	}
	var change func(context.Context, string, string, int) (*models.TaskContractView, error)
	switch req.Action {
	case "confirm":
		change = h.documentService.ConfirmConstraint
	case "retire":
		change = h.documentService.RetireConstraint
	default:
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "action must be confirm or retire", nil)
	}
	view, err := change(ctx, req.TaskID, req.ConstraintID, req.ExpectedRevision)
	var conflict *models.ContractConflictError
	if errors.As(err, &conflict) || errors.Is(err, models.ErrContractConstraintNotFound) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, err.Error(), nil)
	}
	if err != nil {
		return documentError(msg, err, "Failed to change the constraint")
	}
	return ws.NewResponse(msg.ID, msg.Action, view)
}
