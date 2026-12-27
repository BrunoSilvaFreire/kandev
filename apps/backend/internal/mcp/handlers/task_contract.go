// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: MCP handlers for the task contract and for reconciling handoffs.
// Connections: rules in task/service/contract_service.go; tools registered in
// mcp/server/task_contract_tools.go.
// Caveats: access follows task documents: read related tasks, write only your
// own task or an ancestor. There is deliberately no tool to confirm or retire
// a constraint.

package handlers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kandev/kandev/internal/task/contractview"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type taskContractRequest struct {
	TaskID           string `json:"task_id"`
	CallerTaskID     string `json:"caller_task_id"`
	ExpectedRevision *int   `json:"expected_revision"`
	Text             string `json:"text"`
	MessageID        string `json:"message_id"`
	ClaimedSource    string `json:"claimed_source"`
	Kind             string `json:"kind"`
	Decision         string `json:"decision"`
	Scope            string `json:"scope"`
	SourceID         string `json:"source_id"`
	ResumePoint      string `json:"resume_point"`
	DocumentKey      string `json:"document_key"`
	PlanRevision     int    `json:"plan_revision"`
	Summary          string `json:"summary"`
}

func (h *Handlers) registerTaskContractHandlers(d *guardedMCPDispatcher) {
	d.RegisterFunc(ws.ActionMCPGetTaskContract, h.handleGetTaskContract)
	d.RegisterFunc(ws.ActionMCPAddContractConstraint, h.contractChange(h.addContractConstraint))
	d.RegisterFunc(ws.ActionMCPRecordContractAuthorization, h.contractChange(h.recordContractAuthorization))
	d.RegisterFunc(ws.ActionMCPSetContractResumePoint, h.contractChange(h.setContractResumePoint))
	d.RegisterFunc(ws.ActionMCPReconcileHandoff, h.handleReconcileHandoff)
}

// decodeContractRequest parses the payload and applies the document access rule.
func (h *Handlers) decodeContractRequest(ctx context.Context, msg *ws.Message, write bool) (*taskContractRequest, *ws.Message, error) {
	if h.handoffSvc == nil {
		out, err := ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "handoff service not configured", nil)
		return nil, out, err
	}
	var req taskContractRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		out, err := ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
		return nil, out, err
	}
	if req.TaskID == "" {
		out, err := ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
		return nil, out, err
	}
	if req.CallerTaskID == "" {
		req.CallerTaskID = req.TaskID
	}
	allowed, err := h.handoffSvc.CanReadTask(ctx, req.CallerTaskID, req.TaskID)
	if write && err == nil {
		allowed, err = h.handoffSvc.CanWriteTask(ctx, req.CallerTaskID, req.TaskID)
	}
	if err == nil && !allowed {
		err = service.ErrAccessDenied
	}
	if err != nil {
		out, mapErr := mapContractError(msg, err)
		return nil, out, mapErr
	}
	return &req, nil, nil
}

func (h *Handlers) handleGetTaskContract(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	req, refusal, err := h.decodeContractRequest(ctx, msg, false)
	if req == nil {
		return refusal, err
	}
	view, err := h.handoffSvc.Documents().GetContract(ctx, req.TaskID)
	if err != nil {
		return mapContractError(msg, err)
	}
	return contractResponse(msg, view)
}

func contractResponse(msg *ws.Message, view *models.TaskContractView) (*ws.Message, error) {
	return ws.NewResponse(msg.ID, msg.Action, map[string]any{
		"revision": view.Revision, "contract": view, "rendered": contractview.Render(view),
	})
}

type contractMutation func(context.Context, *taskContractRequest) (*models.TaskContractView, error)

func (h *Handlers) contractChange(apply contractMutation) ws.HandlerFunc {
	return func(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
		req, refusal, err := h.decodeContractRequest(ctx, msg, true)
		if req == nil {
			return refusal, err
		}
		if req.ExpectedRevision == nil {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "expected_revision is required; read it with get_task_contract_kandev", nil)
		}
		view, err := apply(ctx, req)
		if err != nil {
			return mapContractError(msg, err)
		}
		return contractResponse(msg, view)
	}
}

func (h *Handlers) addContractConstraint(ctx context.Context, req *taskContractRequest) (*models.TaskContractView, error) {
	return h.handoffSvc.Documents().AddConstraint(ctx, service.AddConstraintInput{
		TaskID: req.TaskID, Text: req.Text, MessageID: req.MessageID,
		ClaimedSource: req.ClaimedSource, ExpectedRevision: *req.ExpectedRevision,
	})
}

func (h *Handlers) recordContractAuthorization(ctx context.Context, req *taskContractRequest) (*models.TaskContractView, error) {
	return h.handoffSvc.Documents().RecordAuthorization(ctx, models.TaskContractAuthorization{
		TaskID: req.TaskID, Kind: req.Kind, Decision: req.Decision, Scope: req.Scope, SourceID: req.SourceID,
	}, *req.ExpectedRevision)
}

func (h *Handlers) setContractResumePoint(ctx context.Context, req *taskContractRequest) (*models.TaskContractView, error) {
	sessionID := h.documentWriteProvenance(ctx, req.CallerTaskID).SourceSessionID
	return h.handoffSvc.Documents().SetResumePoint(ctx, req.TaskID, req.ResumePoint, sessionID, *req.ExpectedRevision)
}

func (h *Handlers) handleReconcileHandoff(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	req, refusal, err := h.decodeContractRequest(ctx, msg, true)
	if req == nil {
		return refusal, err
	}
	doc, err := h.handoffSvc.Documents().ReconcileHandoff(ctx, service.ReconcileHandoffInput{
		TaskID: req.TaskID, Key: req.DocumentKey, PlanRevision: req.PlanRevision, Summary: req.Summary,
		AuthorName: "Agent", Provenance: h.documentWriteProvenance(ctx, req.CallerTaskID),
	})
	if err != nil {
		return mapContractError(msg, err)
	}
	doc.Content = ""
	return ws.NewResponse(msg.ID, msg.Action, doc)
}

func mapContractError(msg *ws.Message, err error) (*ws.Message, error) {
	var conflict *models.ContractConflictError
	var notLatest *models.PlanRevisionNotLatestError
	switch {
	case errors.As(err, &conflict):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, err.Error(), map[string]any{"current_revision": conflict.Current})
	case errors.As(err, &notLatest):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, err.Error(), map[string]any{"latest_plan_revision": notLatest.Latest})
	case errors.Is(err, service.ErrConstraintTextMismatch),
		errors.Is(err, service.ErrConstraintOriginNotUser),
		errors.Is(err, service.ErrAuthorizationSourceInvalid),
		errors.Is(err, service.ErrContractInputInvalid),
		errors.Is(err, service.ErrHandoffReconciliationInvalid):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, err.Error(), nil)
	}
	return mapHandoffError(msg, err)
}
